package media_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/mmcdole/gofeed/v2/ext"
	"github.com/mmcdole/gofeed/v2/ext/media"
)

func TestDecodeAndNestedContent(t *testing.T) {
	if _, ok := media.Decode(nil); ok {
		t.Fatal("expected ok=false on nil")
	}
	unrelated := ext.Extensions{{Space: "https://unrelated.example/", Prefix: "media", Name: "thumbnail", Attrs: []ext.Attr{{Name: "url", Value: "https://x/a.jpg"}}}}
	if _, ok := media.Decode(unrelated); ok {
		t.Fatal("unrelated URI with prefix 'media' must not match canonical media")
	}

	const ns = "https://search.yahoo.com/mrss/"
	exts := ext.Extensions{
		{
			Space: ns, Prefix: "media", Name: "content",
			Attrs: []ext.Attr{
				{Name: "url", Value: "https://example.org/v.mp4"},
				{Name: "type", Value: "video/mp4"},
				{Name: "medium", Value: "video"},
				{Name: "filesize", Value: "9999"},
				{Name: "duration", Value: "90.5"},
				{Name: "isdefault", Value: "true"},
			},
			Children: []ext.Element{
				{Space: ns, Name: "title", Value: "Clip"},
				{Space: ns, Name: "description", Value: "Desc"},
				{Space: ns, Name: "thumbnail", Attrs: []ext.Attr{
					{Name: "url", Value: "https://example.org/nested-thumb.jpg"},
					{Name: "width", Value: "640"},
					{Name: "height", Value: "360"},
				}},
			},
		},
		{Space: ns, Name: "title", Value: "Top Title"},
		{Space: ns, Name: "description", Value: "Top Desc"},
		{Space: ns, Name: "keywords", Value: "news, , video"},
		{Space: ns, Name: "credit", Attrs: []ext.Attr{{Name: "role", Value: "producer"}}, Value: "Alice"},
		{Space: ns, Name: "rating", Attrs: []ext.Attr{{Name: "scheme", Value: "urn:simple"}}, Value: "nonadult"},
		{Space: ns, Name: "category", Attrs: []ext.Attr{{Name: "label", Value: "Tech"}}, Value: "tech"},
		{Space: ns, Name: "player", Attrs: []ext.Attr{{Name: "url", Value: "https://example.org/player"}, {Name: "width", Value: "800"}, {Name: "height", Value: "450"}}},
	}

	m, ok := media.Decode(exts)
	if !ok {
		t.Fatal("expected ok=true")
	}
	if len(m.Content) != 1 {
		t.Fatalf("len(Content) = %d", len(m.Content))
	}
	c := m.Content[0]
	if c.FileSize != 9999 || c.Duration != 90*time.Second+500*time.Millisecond || !c.IsDefault || c.Title != "Clip" || c.Description != "Desc" {
		t.Errorf("unexpected content: %+v", c)
	}
	// FirstImage finds nested thumbnail inside media:content!
	u, w, h := m.FirstImage()
	if u != "https://example.org/nested-thumb.jpg" || w != 640 || h != 360 {
		t.Errorf("FirstImage = (%q, %d, %d)", u, w, h)
	}
	if !reflect.DeepEqual(m.Keywords, []string{"news", "video"}) {
		t.Errorf("Keywords = %v", m.Keywords)
	}
	if m.Player.URL != "https://example.org/player" || m.Player.Width != 800 || len(m.Credits) != 1 || len(m.Ratings) != 1 || len(m.Categories) != 1 {
		t.Errorf("unexpected metadata: %+v", m)
	}

	// Case-insensitive IMAGE/JPEG check.
	m2, _ := media.Decode(ext.Extensions{{
		Space: ns, Name: "content",
		Attrs: []ext.Attr{{Name: "url", Value: "https://example.org/pic.jpg"}, {Name: "type", Value: "IMAGE/JPEG"}},
	}})
	if img, _, _ := m2.FirstImage(); img != "https://example.org/pic.jpg" {
		t.Errorf("case-insensitive image type = %q", img)
	}
}
