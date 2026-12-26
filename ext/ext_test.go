package ext_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/mmcdole/gofeed/v2/ext"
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

func TestElementMixedText(t *testing.T) {
	el := ext.Element{
		Name:     "p",
		Value:    "One  three",
		Children: ext.Extensions{{Name: "b", Value: "two"}},
	}
	in := []string{"One ", " three"}
	el.SetMixedText(in)
	in[0] = "mutated"

	got := el.MixedText()
	want := []string{"One ", " three"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("MixedText() = %#v, want %#v", got, want)
	}
	got[0] = "mutated"
	if !reflect.DeepEqual(el.MixedText(), want) {
		t.Errorf("MixedText() was not defensively copied: %#v", el.MixedText())
	}

	raw, err := json.Marshal(el)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "mixed") {
		t.Errorf("unexported mixedText leaked into JSON: %s", raw)
	}

	el.SetMixedText([]string{"wrong-length"})
	if el.MixedText() != nil {
		t.Errorf("expected nil after mismatched SetMixedText, got %#v", el.MixedText())
	}
}
