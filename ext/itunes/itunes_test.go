package itunes_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/mmcdole/gofeed/v2/ext"
	"github.com/mmcdole/gofeed/v2/ext/itunes"
)

func TestDecodeFeed(t *testing.T) {
	if _, ok := itunes.DecodeFeed(nil); ok {
		t.Fatal("expected ok=false on empty extensions")
	}

	// Unrelated URI reusing the "itunes" prefix must NOT be decoded as iTunes.
	unrelated := ext.Extensions{{Space: "https://unrelated.example/", Prefix: "itunes", Name: "author", Value: "Fake"}}
	if _, ok := itunes.DecodeFeed(unrelated); ok {
		t.Fatal("unrelated URI with prefix 'itunes' must not match canonical iTunes")
	}

	exts := ext.Extensions{
		{Space: "https://www.itunes.com/dtds/podcast-1.0.dtd", Prefix: "pod", Name: "title", Value: "Show Title"},
		{Space: "https://www.itunes.com/dtds/podcast-1.0.dtd", Prefix: "pod", Name: "author", Value: "Host"},
		{Space: "https://www.itunes.com/dtds/podcast-1.0.dtd", Prefix: "pod", Name: "block", Value: "no"},
		{Space: "https://www.itunes.com/dtds/podcast-1.0.dtd", Prefix: "pod", Name: "block", Value: "yes"}, // second block must not override first "no"
		{Space: "https://www.itunes.com/dtds/podcast-1.0.dtd", Prefix: "pod", Name: "explicit", Value: "explicit"},
		{Space: "https://www.itunes.com/dtds/podcast-1.0.dtd", Prefix: "pod", Name: "keywords", Value: " go, , podcast , "},
		{Space: "https://www.itunes.com/dtds/podcast-1.0.dtd", Prefix: "pod", Name: "subtitle", Value: "Sub"},
		{Space: "https://www.itunes.com/dtds/podcast-1.0.dtd", Prefix: "pod", Name: "summary", Value: "Sum"},
		{Space: "https://www.itunes.com/dtds/podcast-1.0.dtd", Prefix: "pod", Name: "image", Value: "https://example.org/art.jpg"}, // text fallback when href omitted
		{Space: "https://www.itunes.com/dtds/podcast-1.0.dtd", Prefix: "pod", Name: "complete", Value: "true"},
		{Space: "https://www.itunes.com/dtds/podcast-1.0.dtd", Prefix: "pod", Name: "new-feed-url", Value: "https://example.org/new.xml"},
		{Space: "https://www.itunes.com/dtds/podcast-1.0.dtd", Prefix: "pod", Name: "type", Value: "serial"},
		{Space: "https://www.itunes.com/dtds/podcast-1.0.dtd", Prefix: "pod", Name: "owner", Children: []ext.Element{
			{Space: "https://other.example/", Prefix: "other", Name: "name", Value: "Noise"},
			{Name: "name", Value: "Jane"},
			{Name: "email", Value: "jane@example.org"},
		}},
		{Space: "https://www.itunes.com/dtds/podcast-1.0.dtd", Prefix: "pod", Name: "category", Attrs: []ext.Attr{{Name: "text", Value: "Tech"}}, Children: []ext.Element{
			{Space: "https://other.example/", Prefix: "other", Name: "category", Attrs: []ext.Attr{{Name: "text", Value: "Noise"}}},
			{Name: "category", Attrs: []ext.Attr{{Name: "text", Value: "Go"}}},
		}},
	}

	f, ok := itunes.DecodeFeed(exts)
	if !ok {
		t.Fatal("expected ok=true")
	}
	if f.Title != "Show Title" || f.Author != "Host" || f.Block || !f.Complete || f.Subtitle != "Sub" || f.Summary != "Sum" ||
		f.Image != "https://example.org/art.jpg" || f.NewFeedURL != "https://example.org/new.xml" || f.Type != "serial" {
		t.Errorf("unexpected feed: %+v", f)
	}
	if f.Explicit == nil || !*f.Explicit {
		t.Errorf("Explicit = %v, want true", f.Explicit)
	}
	if !reflect.DeepEqual(f.Keywords, []string{"go", "podcast"}) {
		t.Errorf("Keywords = %v", f.Keywords)
	}
	if f.Owner != (itunes.Owner{Name: "Jane", Email: "jane@example.org"}) {
		t.Errorf("Owner = %+v", f.Owner)
	}
	if len(f.Categories) != 1 || f.Categories[0].Text != "Tech" || len(f.Categories[0].Subcategories) != 1 || f.Categories[0].Subcategories[0].Text != "Go" {
		t.Errorf("Categories = %+v", f.Categories)
	}
}

func TestDecodeItemAndDurations(t *testing.T) {
	durations := []struct {
		raw  string
		want time.Duration
	}{
		{"90", 90 * time.Second},
		{"123.5", 123*time.Second + 500*time.Millisecond},
		{"05:30", 5*time.Minute + 30*time.Second},
		{"05:30.25", 5*time.Minute + 30*time.Second + 250*time.Millisecond},
		{"01:02:03", time.Hour + 2*time.Minute + 3*time.Second},
		{"01:02:03.5", time.Hour + 2*time.Minute + 3*time.Second + 500*time.Millisecond},
		{"01: 02", time.Minute + 2*time.Second},
		{"-5", 0},
		{"-0:30", 0},
		{"1_000", 0},
		{"0x1p4", 0},
		{"99999999999999999999", 0}, // overflow guard
		{"1:2:3:4", 0},
		{"garbage", 0},
	}

	for _, tc := range durations {
		exts := ext.Extensions{{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "duration", Value: tc.raw}}
		it, ok := itunes.DecodeItem(exts)
		if !ok || it.Duration != tc.want || it.DurationRaw != tc.raw {
			t.Errorf("duration(%q) = (%v, %q, %v), want %v", tc.raw, it.Duration, it.DurationRaw, ok, tc.want)
		}
	}

	exts := ext.Extensions{
		{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "title", Value: "Ep Title"},
		{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "author", Value: "Guest"},
		{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "block", Value: "yes"},
		{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "explicit", Value: "clean"},
		{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "keywords", Value: "a, b"},
		{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "subtitle", Value: "Sub"},
		{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "summary", Value: "Sum"},
		{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "image", Attrs: []ext.Attr{{Name: "href", Value: "https://example.org/ep.jpg"}}},
		{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "isclosedcaptioned", Value: "yes"},
		{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "episode", Value: "7"},
		{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "season", Value: "2"},
		{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "order", Value: "1"},
		{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "episodetype", Value: "trailer"},
	}
	it, ok := itunes.DecodeItem(exts)
	if !ok {
		t.Fatal("expected ok=true")
	}
	if it.Title != "Ep Title" || it.Author != "Guest" || !it.Block || !it.IsClosedCaptioned ||
		it.Episode != 7 || it.Season != 2 || it.Order != 1 || it.EpisodeType != "trailer" ||
		it.Explicit == nil || *it.Explicit {
		t.Errorf("unexpected item: %+v", it)
	}

	// Negative episode/season/order rejected; cross-level unrecognized elements return ok=false.
	neg, ok := itunes.DecodeItem(ext.Extensions{
		{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "episode", Value: "-1"},
		{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "season", Value: "0"},
		{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "order", Value: "-5"},
	})
	if !ok || neg.Episode != 0 || neg.Season != 0 || neg.Order != 0 {
		t.Errorf("negative ints = (%+v, %v)", neg, ok)
	}
	if _, ok := itunes.DecodeFeed(ext.Extensions{{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "duration", Value: "60"}}); ok {
		t.Error("DecodeFeed with only item-level duration should return ok=false")
	}
	if _, ok := itunes.DecodeItem(ext.Extensions{{Space: "http://www.itunes.com/DTDs/PodCast-1.0.dtd", Name: "owner"}}); ok {
		t.Error("DecodeItem with only feed-level owner should return ok=false")
	}
}
