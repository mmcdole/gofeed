package jsonfeed_test

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/mmcdole/gofeed/v2/jsonfeed"
)

func TestParser_Parse(t *testing.T) {
	in := "\xef\xbb\xbf" + `{
		"version": "https://jsonfeed.org/version/1.1",
		"title": "Example",
		"home_page_url": "/blog/",
		"feed_url": "/feed.json",
		"hubs": [{"type": "WebSub", "url": "/hub"}],
		"expired": "true",
		"_site": {"tier": 2},
		"items": [{
			"id": 42,
			"url": "/posts/42",
			"title": "Hello",
			"content_html": "<p>Hi</p>",
			"attachments": [{"url": "/a.mp3", "mime_type": "audio/mpeg", "size_in_bytes": "1234", "duration_in_seconds": 90.7}],
			"_meta": true
		}]
	}`

	f, err := jsonfeed.Parse(strings.NewReader(in), jsonfeed.WithBaseURL("https://example.org/feeds/main.json"))
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	if f.Title != "Example" || !f.Expired {
		t.Errorf("unexpected feed: %+v", f)
	}
	if f.HomePageURL != "https://example.org/blog/" || f.FeedURL != "https://example.org/feed.json" {
		t.Errorf("resolved URLs = %q / %q", f.HomePageURL, f.FeedURL)
	}
	if len(f.Hubs) != 1 || f.Hubs[0].URL != "https://example.org/hub" {
		t.Errorf("hubs = %+v", f.Hubs)
	}
	if string(f.Extensions["_site"]) != `{"tier": 2}` {
		t.Errorf("feed extensions = %v", f.Extensions)
	}
	if len(f.Items) != 1 || f.Items[0].ID != "42" || f.Items[0].URL != "https://example.org/posts/42" {
		t.Fatalf("items = %+v", f.Items)
	}
	att := f.Items[0].Attachments[0]
	if att.URL != "https://example.org/a.mp3" || att.SizeInBytes != 1234 || att.DurationInSeconds != 90.7 {
		t.Errorf("attachment = %+v", att)
	}
	if string(f.Items[0].Extensions["_meta"]) != "true" {
		t.Errorf("item extensions = %v", f.Items[0].Extensions)
	}
}

func TestParser_RejectsNonJSONFeedAndNullElements(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want error
	}{
		{"package.json rejected", `{"name":"pkg","version":"1.0.0"}`, jsonfeed.ErrNotJSONFeed},
		{"package.json with string author", `{"name":"pkg","version":"1.0.0","author":"Alice"}`, jsonfeed.ErrNotJSONFeed},
		{"numeric version non-feed", `{"version":1,"ok":true}`, jsonfeed.ErrNotJSONFeed},
		{"non-feed items with string author", `{"items":[{"id":"1","author":"alice"}]}`, jsonfeed.ErrNotJSONFeed},
		{"item version key cannot leak to root", `{"items":[{"title":123,"version":"https://jsonfeed.org/version/1.1"}]}`, jsonfeed.ErrNotJSONFeed},
		{"item type error with later root version", `{"items":[{"title":123}],"version":"https://jsonfeed.org/version/1.1"}`, nil},
		{"arbitrary error json", `{"error":"rate limited"}`, jsonfeed.ErrNotJSONFeed},
		{"rest api items without version", `{"total_count":1,"items":[{"name":"repo"}]}`, jsonfeed.ErrNotJSONFeed},
		{"empty items array without version", `{"items":[]}`, jsonfeed.ErrNotJSONFeed},
		{"rest api items with non-feed version", `{"version":"v1","items":[{"id":"1"}]}`, jsonfeed.ErrNotJSONFeed},
		{"empty object", `{}`, jsonfeed.ErrNotJSONFeed},
		{"items non-object without version", `{"items":[1,2,3]}`, jsonfeed.ErrNotJSONFeed},
		{"items null without version", `{"items":[null]}`, jsonfeed.ErrNotJSONFeed},
		{"top-level array", `[1,2,3]`, jsonfeed.ErrNotJSONFeed},
		{"top-level empty array", `[]`, jsonfeed.ErrNotJSONFeed},
		{"top-level string", `"hello"`, jsonfeed.ErrNotJSONFeed},
		{"top-level number", `42`, jsonfeed.ErrNotJSONFeed},
		{"top-level bool", `true`, jsonfeed.ErrNotJSONFeed},
		{"top-level null", `null`, jsonfeed.ErrNotJSONFeed},
		{"null item element", `{"version":"https://jsonfeed.org/version/1.1","items":[null]}`, nil},
		{"later null item element", `{"version":"https://jsonfeed.org/version/1.1","items":[{"id":"a"},null]}`, nil},
		{"items non-object with later version", `{"items":[1,2,3],"version":"https://jsonfeed.org/version/1.1"}`, nil},
		{"null author element", `{"version":"https://jsonfeed.org/version/1.1","authors":[null],"items":[]}`, nil},
		{"later null author element", `{"version":"https://jsonfeed.org/version/1.1","authors":[{"name":"Alice"},null],"items":[]}`, nil},
		{"null item author element", `{"version":"https://jsonfeed.org/version/1.1","items":[{"id":"1","authors":[null]}]}`, nil},
		{"later null item author element", `{"version":"https://jsonfeed.org/version/1.1","items":[{"id":"a"},{"id":"b","authors":[{"name":"Alice"},null]}]}`, nil},
		{"null attachment element", `{"version":"https://jsonfeed.org/version/1.1","items":[{"id":"1","attachments":[null]}]}`, nil},
		{"null hub element", `{"version":"https://jsonfeed.org/version/1.1","hubs":[null],"items":[]}`, nil},
		{"truncated json", `{"version": "1.0"`, nil},
		{"truncated after colon", `{"version":`, nil},
		{"truncated after comma", `{"version":"https://jsonfeed.org/version/1.1",`, nil},
		{"truncated after items colon", `{"version":"https://jsonfeed.org/version/1.1","items":`, nil},
		{"truncated after item comma", `{"version":"https://jsonfeed.org/version/1.1","items":[{"id":"1"},`, nil},
		{"truncated after ext colon", `{"_ext":`, nil},
		{"trailing garbage", `{"version":"https://jsonfeed.org/version/1.1","items":[]} extra`, nil},
		{"double utf8 bom", "\xef\xbb\xbf\xef\xbb\xbf" + `{"version":"https://jsonfeed.org/version/1.1","items":[]}`, nil},
	}
	p := jsonfeed.NewParser()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := p.Parse(strings.NewReader(tc.in))
			if err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			if errors.Is(err, io.EOF) {
				t.Errorf("err = %v, must not return bare io.EOF", err)
			}
			if tc.want != nil {
				if !errors.Is(err, tc.want) {
					t.Errorf("err = %v, want %v", err, tc.want)
				}
			} else if errors.Is(err, jsonfeed.ErrNotJSONFeed) {
				t.Errorf("err = %v, should not be ErrNotJSONFeed", err)
			}
		})
	}
}

func TestParser_CoercionBoundariesAndLimits(t *testing.T) {
	in := `{
		"version": "http://jsonfeed.org/version/1",
		"title": "Coerce",
		"description": null,
		"author": {"name": "A", "_a": 1},
		"items": [{
			"id": 9007199254740993,
			"summary": null,
			"attachments": [
				{"url": "https://example.org/1", "size_in_bytes": 1e300, "duration_in_seconds": "NaN"},
				{"url": "https://example.org/2", "size_in_bytes": "1e300", "duration_in_seconds": "12.5"},
				{"url": "https://example.org/3", "size_in_bytes": 9223372036854775807, "duration_in_seconds": 3600.25, "_att": "ok"}
			]
		}]
	}`

	f, err := jsonfeed.NewParser().Parse(strings.NewReader(in))
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	if f.Items[0].ID != "9007199254740993" || string(f.Author.Extensions["_a"]) != "1" {
		t.Errorf("id/ext = %q / %v", f.Items[0].ID, f.Author.Extensions)
	}
	atts := f.Items[0].Attachments
	if atts[0].SizeInBytes != 0 || atts[0].DurationInSeconds != 0 {
		t.Errorf("overflow/NaN must coerce to 0, got %+v", atts[0])
	}
	if atts[1].SizeInBytes != 0 || atts[1].DurationInSeconds != 12.5 {
		t.Errorf("string boundary = %+v", atts[1])
	}
	if atts[2].SizeInBytes != 9223372036854775807 || atts[2].DurationInSeconds != 3600.25 || string(atts[2].Extensions["_att"]) != `"ok"` {
		t.Errorf("int64/float64 boundary = %+v", atts[2])
	}

	// ErrDocumentTooLarge and reader error propagation.
	if _, err := jsonfeed.NewParser(jsonfeed.WithMaxDocumentSize(10)).Parse(strings.NewReader(in)); !errors.Is(err, jsonfeed.ErrDocumentTooLarge) {
		t.Errorf("limit err = %v, want ErrDocumentTooLarge", err)
	}
	boom := errors.New("boom")
	r := io.MultiReader(strings.NewReader(`{"version":"https://jsonfeed.org/version/1"`), iotest.ErrReader(boom))
	if _, err := jsonfeed.NewParser().Parse(r); !errors.Is(err, boom) {
		t.Errorf("reader err = %v, want boom", err)
	}
}

func TestParser_AllFieldsBaseURLAndCoercion(t *testing.T) {
	// Issue #366: leading UTF-8 BOM is stripped, interior U+FEFF is preserved.
	in := "\xef\xbb\xbf" + `{
		"version": "https://jsonfeed.org/version/1.1",
		"title": "\ufeffFull Feed",
		"home_page_url": "/home",
		"feed_url": "/feed.json",
		"description": "Desc",
		"user_comment": "Comment",
		"next_url": "/feed.json?page=2",
		"icon": "/icon.png",
		"favicon": "/favicon.ico",
		"language": "en-US",
		"expired": "1",
		"authors": [{"name": "Alice", "url": "/alice", "avatar": "/alice.png"}],
		"items": [{
			"id": "item-1",
			"url": "/p/1",
			"external_url": "/ext/1",
			"title": "Post",
			"content_text": "before\ufeffafter",
			"content_html": "<p>HTML</p>",
			"summary": "Sum",
			"image": "/img.jpg",
			"banner_image": "/banner.jpg",
			"date_published": "2026-01-02T03:04:05Z",
			"date_modified": "2026-01-03T04:05:06Z",
			"language": "fr",
			"tags": ["go", "feeds"],
			"author": {"name": "Legacy", "url": "/legacy", "avatar": "/legacy.png"},
			"authors": [{"name": "Bob", "url": "/bob", "avatar": "/bob.png"}],
			"attachments": [{
				"url": "/ep.mp3",
				"mime_type": "audio/mpeg",
				"title": "Ep 1",
				"size_in_bytes": "not-a-number",
				"duration_in_seconds": "42.5"
			}]
		}]
	}`

	f, err := jsonfeed.NewParser().Parse(strings.NewReader(in), jsonfeed.WithBaseURL("https://example.org/feeds/main.json"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if f.Title != "\ufeffFull Feed" || f.UserComment != "Comment" || f.Language != "en-US" || !f.Expired {
		t.Errorf("feed header = %+v", f)
	}
	if f.NextURL != "https://example.org/feed.json?page=2" || f.Icon != "https://example.org/icon.png" || f.Favicon != "https://example.org/favicon.ico" {
		t.Errorf("resolved feed URLs: next=%q icon=%q fav=%q", f.NextURL, f.Icon, f.Favicon)
	}
	if len(f.Authors) != 1 || f.Authors[0].URL != "https://example.org/alice" || f.Authors[0].Avatar != "https://example.org/alice.png" {
		t.Errorf("feed authors = %+v", f.Authors)
	}
	it := f.Items[0]
	if it.ContentText != "before\ufeffafter" || it.ExternalURL != "https://example.org/ext/1" || it.Image != "https://example.org/img.jpg" || it.BannerImage != "https://example.org/banner.jpg" {
		t.Errorf("item = %+v", it)
	}
	if it.Language != "fr" || len(it.Tags) != 2 || it.DatePublishedRaw != "2026-01-02T03:04:05Z" || it.DatePublished.Year() != 2026 || it.DateModifiedRaw != "2026-01-03T04:05:06Z" || it.DateModified.Day() != 3 {
		t.Errorf("item metadata = %+v", it)
	}
	if it.Author.URL != "https://example.org/legacy" || len(it.Authors) != 1 || it.Authors[0].Avatar != "https://example.org/bob.png" {
		t.Errorf("item authors = %+v / %+v", it.Author, it.Authors)
	}
	if att := it.Attachments[0]; att.Title != "Ep 1" || att.SizeInBytes != 0 || att.DurationInSeconds != 42.5 {
		t.Errorf("attachment = %+v", att)
	}

	// Custom WithDateParser works on jsonfeed standalone.
	wantTime := time.Date(2026, 7, 8, 9, 10, 11, 0, time.UTC)
	cp := jsonfeed.NewParser(jsonfeed.WithDateParser(func(s string) (time.Time, error) {
		if s == "CUSTOM" {
			return wantTime, nil
		}
		return time.Time{}, errors.New("bad")
	}))
	cf, err := cp.Parse(strings.NewReader(`{"version":"https://jsonfeed.org/version/1.1","items":[{"id":"1","date_published":"CUSTOM","date_modified":"BAD"}]}`))
	if err != nil {
		t.Fatalf("custom date parse: %v", err)
	}
	if !cf.Items[0].DatePublished.Equal(wantTime) || !cf.Items[0].DateModified.IsZero() || cf.Items[0].DateModifiedRaw != "BAD" {
		t.Errorf("custom date item = %+v", cf.Items[0])
	}

	// Parse(nil) returns error instead of panicking.
	if _, err := jsonfeed.Parse(nil); err == nil || !strings.Contains(err.Error(), "jsonfeed:") {
		t.Errorf("Parse(nil) err = %v, want jsonfeed: error", err)
	}

	// Hub extensions, tags null-skipping/scalar coercion, numeric expired=1,
	// and negative/non-decimal attachment numbers rejected to 0.
	hardIn := `{
		"version": "https://jsonfeed.org/version/1.1",
		"expired": 1,
		"hubs": [{"type": "WebSub", "url": "/hub", "URL": "/ignored", "_hub": "ok"}],
		"items": [{
			"id": "1",
			"tags": ["go", null, 2026],
			"attachments": [
				{"url": "/a", "size_in_bytes": -100, "duration_in_seconds": -5.5},
				{"url": "/b", "size_in_bytes": "1_000", "duration_in_seconds": "0x1p4"}
			]
		}]
	}`
	hf, err := jsonfeed.Parse(strings.NewReader(hardIn), jsonfeed.WithBaseURL("https://example.org/feed.json"))
	if err != nil {
		t.Fatalf("hardening Parse: %v", err)
	}
	if !hf.Expired {
		t.Error("numeric expired=1 should parse as true")
	}
	if len(hf.Hubs) != 1 || hf.Hubs[0].URL != "https://example.org/hub" || string(hf.Hubs[0].Extensions["_hub"]) != `"ok"` {
		t.Errorf("hub = %+v", hf.Hubs)
	}
	if len(hf.Items[0].Tags) != 2 || hf.Items[0].Tags[0] != "go" || hf.Items[0].Tags[1] != "2026" {
		t.Errorf("tags = %v, want [go 2026]", hf.Items[0].Tags)
	}
	for i, att := range hf.Items[0].Attachments {
		if att.SizeInBytes != 0 || att.DurationInSeconds != 0 {
			t.Errorf("att[%d] = %+v, want 0/0", i, att)
		}
	}
}

func TestParser_SkipNestedValues(t *testing.T) {
	const root = `{"version":"https://jsonfeed.org/version/1",`
	f, err := jsonfeed.ParseString(root + `"unknown":[{},{"a":[1,null,"}"]}],"title":"after"}`)
	if err != nil {
		t.Fatal(err)
	}
	if f.Title != "after" {
		t.Fatalf("title after skipped value = %q", f.Title)
	}

	deep := strings.Repeat("[", 10_001) + strings.Repeat("]", 10_001)
	for name, input := range map[string]string{
		"root array":    deep,
		"unknown field": root + `"unknown":` + deep + `}`,
		"coercion":      root + `"expired":` + deep + `}`,
		"version scan":  `{"author":false,"unknown":` + deep + `}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := jsonfeed.ParseString(input); err == nil || errors.Is(err, jsonfeed.ErrNotJSONFeed) {
				t.Fatalf("expected nesting error, got %v", err)
			}
		})
	}
}

func TestParser_MaxDepth(t *testing.T) {
	const root = `{"version":"https://jsonfeed.org/version/1",`
	for _, tc := range []struct {
		name   string
		fields string
		depth  int
	}{
		{"items", `"items":[{},{}]`, 3},
		{"author", `"items":[{"authors":[{"name":"A"}]}]`, 5},
		{"unknown", `"items":[{"other":{"a":[1]}}]`, 5},
		{"coercion", `"expired":[{}]`, 3},
		{"extension", `"items":[{"_x":{"a":[1],"b":[]}}]`, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := root + tc.fields + "}"
			at := jsonfeed.NewParser(jsonfeed.WithMaxDepth(tc.depth))
			if _, err := at.ParseString(input); err != nil {
				t.Fatalf("at limit: %v", err)
			}
			below := jsonfeed.NewParser(jsonfeed.WithMaxDepth(tc.depth - 1))
			if _, err := below.ParseString(input); !errors.Is(err, jsonfeed.ErrMaxDepthExceeded) {
				t.Fatalf("over limit: got %v, want ErrMaxDepthExceeded", err)
			}
		})
	}

	p := jsonfeed.NewParser(jsonfeed.WithMaxDepth(1))
	const raw = `"[[[{\""`
	f, err := p.ParseString(root + `"_x":` + raw + "}")
	if err != nil || string(f.Extensions["_x"]) != raw {
		t.Fatalf("extension string should be preserved: feed=%v, err=%v", f, err)
	}
	if _, err := p.ParseString(`{"author":false,"other":[]}`); !errors.Is(err, jsonfeed.ErrMaxDepthExceeded) {
		t.Fatalf("version scan: got %v, want ErrMaxDepthExceeded", err)
	}
}

func TestParser_DepthDefaults(t *testing.T) {
	nested := func(depth int) string {
		return `{"version":"https://jsonfeed.org/version/1","other":` +
			strings.Repeat("[", depth-1) + strings.Repeat("]", depth-1) + "}"
	}
	if _, err := jsonfeed.ParseString(nested(128)); err != nil {
		t.Fatal(err)
	}
	if _, err := jsonfeed.ParseString(nested(129)); !errors.Is(err, jsonfeed.ErrMaxDepthExceeded) {
		t.Fatalf("default: got %v, want ErrMaxDepthExceeded", err)
	}
	for _, limit := range []int{-1, 20_000} {
		p := jsonfeed.NewParser(jsonfeed.WithMaxDepth(limit))
		if _, err := p.ParseString(nested(10_000)); err != nil {
			t.Fatalf("limit %d: %v", limit, err)
		}
		if _, err := p.ParseString(nested(10_001)); err == nil {
			t.Fatalf("limit %d bypassed the safety ceiling", limit)
		}
	}
}
