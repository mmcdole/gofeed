package jsonfeed_test

import (
	"errors"
	"strings"
	"testing"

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

	p := jsonfeed.NewParser()
	f, err := p.Parse(strings.NewReader(in), jsonfeed.WithBaseURL("https://example.org/feeds/main.json"))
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
	if att.URL != "https://example.org/a.mp3" || att.SizeInBytes != 1234 || att.DurationInSeconds != 90 {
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
		{"arbitrary error json", `{"error":"rate limited"}`, jsonfeed.ErrNotJSONFeed},
		{"empty object", `{}`, jsonfeed.ErrNotJSONFeed},
		{"null item element", `{"version":"https://jsonfeed.org/version/1.1","items":[null]}`, nil},
		{"null author element", `{"version":"https://jsonfeed.org/version/1.1","authors":[null],"items":[]}`, nil},
		{"double utf8 bom", "\xef\xbb\xbf\xef\xbb\xbf" + `{"version":"https://jsonfeed.org/version/1.1","items":[]}`, nil},
	}
	p := jsonfeed.NewParser()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := p.Parse(strings.NewReader(tc.in))
			if err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
}
