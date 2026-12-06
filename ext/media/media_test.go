package media_test

import (
	"encoding/json"
	"reflect"
	"strings"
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
	img, ok := m.FirstImage()
	if !ok || img.URL != "https://example.org/nested-thumb.jpg" || img.Width != 640 || img.Height != 360 {
		t.Errorf("FirstImage = (%+v, %v)", img, ok)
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
	if img, ok := m2.FirstImage(); !ok || img.URL != "https://example.org/pic.jpg" {
		t.Errorf("case-insensitive image type = (%+v, %v)", img, ok)
	}

	// media:group decoding, medium="image", FirstImage fallbacks, and invalid duration.
	m3, ok := media.Decode(ext.Extensions{
		{
			Space: ns, Name: "group",
			Children: []ext.Element{
				{Space: ns, Name: "title", Value: "Group Title"},
				{Space: ns, Name: "description", Value: "Group Desc"},
				{Space: ns, Name: "content", Attrs: []ext.Attr{
					{Name: "url", Value: "https://example.org/v.mp4"},
					{Name: "type", Value: "video/mp4"},
					{Name: "duration", Value: "-5"},
				}},
				{Space: ns, Name: "thumbnail", Attrs: []ext.Attr{
					{Name: "url", Value: "https://example.org/group-thumb.jpg"},
					{Name: "width", Value: "320"},
					{Name: "height", Value: "180"},
					{Name: "time", Value: "00:00:05"},
				}},
			},
		},
	})
	if !ok || len(m3.Groups) != 1 {
		t.Fatalf("group decode = (%+v, %v)", m3, ok)
	}
	g := m3.Groups[0]
	if g.Title != "Group Title" || g.Description != "Group Desc" || len(g.Content) != 1 || g.Content[0].Duration != 0 {
		t.Errorf("group = %+v", g)
	}
	if len(g.Thumbnails) != 1 || g.Thumbnails[0].Time != "00:00:05" {
		t.Errorf("group thumbnails = %+v", g.Thumbnails)
	}
	if img, ok := m3.FirstImage(); !ok || img.URL != "https://example.org/group-thumb.jpg" || img.Width != 320 || img.Height != 180 {
		t.Errorf("group FirstImage = (%+v, %v)", img, ok)
	}

	// Direct media:thumbnail fallback and empty media FirstImage.
	m4, _ := media.Decode(ext.Extensions{{Space: ns, Name: "thumbnail", Attrs: []ext.Attr{{Name: "url", Value: "https://example.org/direct.jpg"}}}})
	if img, ok := m4.FirstImage(); !ok || img.URL != "https://example.org/direct.jpg" {
		t.Errorf("direct thumbnail = (%+v, %v)", img, ok)
	}
	m5, _ := media.Decode(ext.Extensions{{Space: ns, Name: "title", Value: "No images"}})
	if img, ok := m5.FirstImage(); ok {
		t.Errorf("empty FirstImage = (%+v, %v)", img, ok)
	}

	// Non-image MIME types containing "image" (e.g. .dmg / .iso) must NOT match FirstImage.
	dmg, ok := media.Decode(ext.Extensions{{
		Space: ns, Name: "content",
		Attrs: []ext.Attr{
			{Name: "url", Value: "https://example.org/app.dmg"},
			{Name: "type", Value: "application/x-apple-diskimage"},
			{Name: "fileSize", Value: "-10"},
			{Name: "width", Value: "-5"},
			{Name: "height", Value: "-5"},
			{Name: "duration", Value: "1_000"},
		},
		Children: ext.Extensions{
			{Space: "https://other.example/", Prefix: "other", Name: "title", Value: "Noise"},
			{Space: ns, Name: "credit", Attrs: []ext.Attr{{Name: "role", Value: "photographer"}}, Value: "Bob"},
			{Space: ns, Name: "player", Attrs: []ext.Attr{{Name: "url", Value: "https://example.org/embed"}}},
		},
	}})
	if !ok {
		t.Fatal("expected ok=true")
	}
	if img, ok := dmg.FirstImage(); ok {
		t.Errorf("diskimage falsely matched FirstImage: %+v", img)
	}
	dc := dmg.Content[0]
	if dc.FileSize != 0 || dc.Width != 0 || dc.Height != 0 || dc.Duration != 0 || dc.Title != "" {
		t.Errorf("negative/foreign content fields = %+v", dc)
	}
	if len(dc.Credits) != 1 || dc.Credits[0].Value != "Bob" || dc.Player.URL != "https://example.org/embed" {
		t.Errorf("nested MRSS credit/player missing: %+v", dc)
	}

	// Unrecognized media element must return ok=false.
	if _, ok := media.Decode(ext.Extensions{{Space: ns, Name: "copyright", Value: "2026"}}); ok {
		t.Error("Decode on undecoded MRSS tag should return ok=false")
	}

	// Zero Player struct must be omitted in JSON via omitzero.
	b, err := json.Marshal(m3)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"player"`) {
		t.Errorf("omitzero should omit zero Player struct: %s", b)
	}
}
