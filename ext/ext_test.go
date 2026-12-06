package ext_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mmcdole/gofeed/v2/ext"
	"github.com/mmcdole/gofeed/v2/ext/dc"
	"github.com/mmcdole/gofeed/v2/ext/itunes"
	"github.com/mmcdole/gofeed/v2/ext/media"
)

func TestExtensionsQuery(t *testing.T) {
	exts := ext.Extensions{
		{
			Space:  "http://www.itunes.com/dtds/podcast-1.0.dtd",
			Prefix: "pod",
			Name:   "author",
			Value:  "Host",
		},
		{
			Space:  "",
			Prefix: "dc", // undeclared prefix
			Name:   "creator",
			Value:  "Alice",
		},
		{
			Name:  "customTag",
			Value: "plain",
			Attrs: []ext.Attr{
				{Space: "urn:other", Name: "id", Value: "ns-val"},
				{Name: "id", Value: "plain-val"},
			},
		},
		{
			Name:  "customTag",
			Value: "second",
		},
	}

	// Canonical prefix, declared prefix, and exact URI all match.
	if got := exts.Value("itunes", "author"); got != "Host" {
		t.Errorf("canonical prefix match = %q, want Host", got)
	}
	if got := exts.Value("pod", "author"); got != "Host" {
		t.Errorf("declared prefix match = %q, want Host", got)
	}
	if got := exts.Value("http://www.itunes.com/dtds/podcast-1.0.dtd", "author"); got != "Host" {
		t.Errorf("URI match = %q, want Host", got)
	}

	// Undeclared prefix matches by prefix, not as plain custom element.
	if got := exts.Value("dc", "creator"); got != "Alice" {
		t.Errorf("undeclared prefix match = %q, want Alice", got)
	}
	if got := exts.Find("", "creator"); len(got) != 0 {
		t.Errorf("undeclared prefix matched plain Find: %+v", got)
	}

	// Plain custom elements preserve order and unprefixed attr preference.
	customs := exts.Find("", "customTag")
	if len(customs) != 2 || customs[0].Value != "plain" || customs[1].Value != "second" {
		t.Fatalf("Find(\"\", customTag) = %+v", customs)
	}
	if got := customs[0].AttrValue("id"); got != "plain-val" {
		t.Errorf("AttrValue(id) = %q, want plain-val", got)
	}
	if got, ok := customs[0].AttrNS("urn:other", "id"); !ok || got != "ns-val" {
		t.Errorf("AttrNS(urn:other, id) = (%q, %v), want (ns-val, true)", got, ok)
	}
	if _, ok := customs[0].AttrNS("urn:missing", "id"); ok {
		t.Error("AttrNS(urn:missing, id) should be false")
	}
	if got := exts.Value("", "customTag"); got != "plain" {
		t.Errorf("Value(\"\", customTag) = %q, want plain", got)
	}
	if got := exts.Value("", "nonexistent"); got != "" {
		t.Errorf("Value(\"\", nonexistent) = %q", got)
	}
	if vals := exts.Values("itunes", "AUTHOR"); !reflect.DeepEqual(vals, []string{"Host"}) {
		t.Errorf("case-insensitive Values(itunes, AUTHOR) = %v", vals)
	}
	if got := exts.Value("itunes", "Author"); got != "Host" {
		t.Errorf("case-insensitive Value(itunes, Author) = %q", got)
	}
	if _, ok := exts.First("itunes", "missing"); ok {
		t.Error("First(itunes, missing) should be false")
	}
}

func TestITunesDecode(t *testing.T) {
	exts := ext.Extensions{
		{Space: "http://www.itunes.com/dtds/podcast-1.0.dtd", Prefix: "pod", Name: "author", Value: "Host"},
		{Space: "http://www.itunes.com/dtds/podcast-1.0.dtd", Prefix: "pod", Name: "explicit", Value: "yes"},
		{Space: "http://www.itunes.com/dtds/podcast-1.0.dtd", Prefix: "pod", Name: "block", Value: "true"},
		{Space: "http://www.itunes.com/dtds/podcast-1.0.dtd", Prefix: "pod", Name: "keywords", Value: " go, , rss , "},
		{Space: "http://www.itunes.com/dtds/podcast-1.0.dtd", Prefix: "pod", Name: "image", Attrs: []ext.Attr{{Name: "href", Value: "https://example.org/art.jpg"}}},
		{Space: "http://www.itunes.com/dtds/podcast-1.0.dtd", Prefix: "pod", Name: "owner", Children: []ext.Element{
			{Name: "name", Value: "Jane"},
			{Name: "email", Value: "jane@example.org"},
		}},
		{Space: "http://www.itunes.com/dtds/podcast-1.0.dtd", Prefix: "pod", Name: "category", Attrs: []ext.Attr{{Name: "text", Value: "Tech"}}, Children: []ext.Element{
			{Name: "category", Attrs: []ext.Attr{{Name: "text", Value: "Podcasting"}}},
		}},
	}

	f, ok := itunes.DecodeFeed(exts)
	if !ok {
		t.Fatal("expected ok=true")
	}
	if f.Author != "Host" || !f.Block || f.Explicit == nil || !*f.Explicit {
		t.Errorf("unexpected feed: %+v", f)
	}
	if !reflect.DeepEqual(f.Keywords, []string{"go", "rss"}) {
		t.Errorf("keywords = %v", f.Keywords)
	}
	if f.Image != "https://example.org/art.jpg" || f.Owner != (itunes.Owner{Name: "Jane", Email: "jane@example.org"}) {
		t.Errorf("image/owner = %q / %+v", f.Image, f.Owner)
	}
	if len(f.Categories) != 1 || f.Categories[0].Text != "Tech" || len(f.Categories[0].Subcategories) != 1 || f.Categories[0].Subcategories[0].Text != "Podcasting" {
		t.Errorf("categories = %+v", f.Categories)
	}

	itemExts := ext.Extensions{
		{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "duration", Value: "01:02:03"},
		{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "episode", Value: "12"},
		{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "season", Value: "3"},
		{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "explicit", Value: "clean"},
	}
	it, ok := itunes.DecodeItem(itemExts)
	if !ok {
		t.Fatal("expected item ok=true")
	}
	wantDur := time.Hour + 2*time.Minute + 3*time.Second
	if it.Duration != wantDur || it.DurationRaw != "01:02:03" || it.Episode != 12 || it.Season != 3 {
		t.Errorf("unexpected item: %+v", it)
	}
	if it.Explicit == nil || *it.Explicit {
		t.Errorf("explicit = %v, want false", it.Explicit)
	}
}

func TestDCDecode(t *testing.T) {
	exts := ext.Extensions{
		{Space: "http://purl.org/dc/elements/1.1/", Prefix: "dc", Name: "creator", Value: "Alice"},
		{Space: "http://purl.org/dc/elements/1.1/", Prefix: "dc", Name: "creator", Value: "Bob"},
		{Space: "http://purl.org/dc/elements/1.1/", Prefix: "dc", Name: "subject", Value: "Go"},
	}
	d, ok := dc.Decode(exts)
	if !ok {
		t.Fatal("expected ok=true")
	}
	if !reflect.DeepEqual(d.Creator, []string{"Alice", "Bob"}) || !reflect.DeepEqual(d.Subject, []string{"Go"}) {
		t.Errorf("dc = %+v", d)
	}
}

func TestMediaDecodeAndOmitZero(t *testing.T) {
	exts := ext.Extensions{
		{
			Space:  "http://search.yahoo.com/mrss/",
			Prefix: "media",
			Name:   "group",
			Children: []ext.Element{
				{Name: "content", Attrs: []ext.Attr{{Name: "url", Value: "https://example.org/v.mp4"}, {Name: "type", Value: "video/mp4"}}},
				{Name: "thumbnail", Attrs: []ext.Attr{{Name: "url", Value: "https://example.org/t.jpg"}, {Name: "width", Value: "480"}, {Name: "height", Value: "360"}}},
			},
		},
	}
	m, ok := media.Decode(exts)
	if !ok {
		t.Fatal("expected ok=true")
	}
	img, ok := m.FirstImage()
	if !ok || img.URL != "https://example.org/t.jpg" || img.Width != 480 || img.Height != 360 {
		t.Errorf("FirstImage = (%+v, %v)", img, ok)
	}

	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"player"`) {
		t.Errorf("omitzero should omit zero Player struct: %s", b)
	}
}

func TestNamespaceNormalizationAndCollisionGuard(t *testing.T) {
	// Common real-world URI variations (Podcast capitalization, missing trailing slash, uppercase MRSS, CC URI).
	exts := ext.Extensions{
		{Space: "http://www.itunes.com/DTDs/Podcast-1.0.dtd", Prefix: "itunes", Name: "author", Value: "PodHost"},
		{Space: "http://purl.org/dc/elements/1.1", Prefix: "dublin", Name: "creator", Value: "Jane"},
		{Space: "http://search.yahoo.com/MRSS/", Prefix: "m", Name: "title", Value: "Clip"},
		{Space: "http://creativecommons.org/ns#", Prefix: "cc", Name: "license", Value: "https://creativecommons.org/licenses/by/4.0/"},
		// Spoofed dc prefix bound to unrelated URI must not match dc/DC.
		{Space: "https://evil.example/ns", Prefix: "dc", Name: "creator", Value: "Spoofed"},
		// Custom namespaces reusing common words like "image" or "search" must be queryable by prefix.
		{Space: "https://example.com/custom-image", Prefix: "image", Name: "caption", Value: "Hero"},
		{Space: "https://example.com/custom-search", Prefix: "search", Name: "query", Value: "go"},
		// Undeclared prefix queried by full URI.
		{Space: "", Prefix: "dc", Name: "subject", Value: "Tech"},
		// xml:lang / xlink:href attribute matching.
		{
			Space: "https://example.com/custom", Prefix: "ex", Name: "node",
			Attrs: []ext.Attr{
				{Space: "xml", Name: "lang", Value: "en"},
				{Space: "http://www.w3.org/1999/xlink", Name: "href", Value: "https://example.com"},
			},
		},
	}

	if got := exts.Value("itunes", "author"); got != "PodHost" {
		t.Errorf("itunes Podcast-1.0.dtd = %q, want PodHost", got)
	}
	if got := exts.Value("dc", "creator"); got != "Jane" {
		t.Errorf("dc without slash = %q, want Jane", got)
	}
	if got := exts.Value("DC", "creator"); got != "Jane" {
		t.Errorf("case-insensitive DC = %q, want Jane", got)
	}
	if vals := exts.Values("DC", "creator"); !reflect.DeepEqual(vals, []string{"Jane"}) {
		t.Errorf("DC collision guard leaked spoofed element: %v", vals)
	}
	if got := exts.Value("media", "title"); got != "Clip" {
		t.Errorf("MRSS uppercase = %q, want Clip", got)
	}
	if got := exts.Value("cc", "license"); got != "https://creativecommons.org/licenses/by/4.0/" {
		t.Errorf("cc ns# = %q", got)
	}
	if got := exts.Value("image", "caption"); got != "Hero" {
		t.Errorf("custom image prefix = %q, want Hero", got)
	}
	if got := exts.Value("search", "query"); got != "go" {
		t.Errorf("custom search prefix = %q, want go", got)
	}
	if got := exts.Value("http://purl.org/dc/elements/1.1/", "subject"); got != "Tech" {
		t.Errorf("undeclared prefix queried by URI = %q, want Tech", got)
	}
	if got := exts.Value("https://www.itunes.com/dtds/podcast-1.0.dtd", "author"); got != "PodHost" {
		t.Errorf("normalized URI query = %q, want PodHost", got)
	}

	node, ok := exts.First("ex", "node")
	if !ok {
		t.Fatal("missing ex:node")
	}
	if got, ok := node.AttrNS("http://www.w3.org/XML/1998/namespace", "lang"); !ok || got != "en" {
		t.Errorf("AttrNS(XMLNamespace, lang) = (%q, %v), want (en, true)", got, ok)
	}
	if got, ok := node.AttrNS("xml", "lang"); !ok || got != "en" {
		t.Errorf("AttrNS(xml, lang) = (%q, %v), want (en, true)", got, ok)
	}
	if got, ok := node.AttrNS("XLINK", "href"); !ok || got != "https://example.com" {
		t.Errorf("AttrNS(XLINK, href) = (%q, %v), want (https://example.com, true)", got, ok)
	}

	// Recursive query directly on el.Children (typed as ext.Extensions).
	parent := ext.Element{
		Name: "group",
		Children: ext.Extensions{
			{Space: "http://search.yahoo.com/mrss/", Prefix: "media", Name: "title", Value: "Nested"},
		},
	}
	if got := parent.Children.Value("media", "title"); got != "Nested" {
		t.Errorf("Children.Value = %q, want Nested", got)
	}
}
