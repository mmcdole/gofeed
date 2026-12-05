package gofeed_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mmcdole/gofeed/v2"
	"github.com/mmcdole/gofeed/v2/ext/dc"
	"github.com/mmcdole/gofeed/v2/ext/itunes"
	"github.com/mmcdole/gofeed/v2/ext/media"
)

func FuzzParse(f *testing.F) {
	// Seed from curated real-world samples.
	entries, err := os.ReadDir("testdata/samples")
	if err == nil {
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || strings.HasSuffix(name, ".golden.json") || strings.EqualFold(name, "README.md") {
				continue
			}
			if data, err := os.ReadFile(filepath.Join("testdata/samples", name)); err == nil {
				f.Add(data)
			}
		}
	}

	// Synthetic boundary seeds.
	f.Add([]byte(`<?xml version="1.0"?><rss version="2.0"><channel><title>T</title><item><title>I</title></item></channel></rss>`))
	f.Add([]byte(`<feed xmlns="http://www.w3.org/2005/Atom" xml:base="https://example.org/"><title type="xhtml"><div xmlns="http://www.w3.org/1999/xhtml"><a href="x">hi</a></div></title></feed>`))
	f.Add([]byte(`{"version":"https://jsonfeed.org/version/1.1","title":"T","items":[{"id":"1"}]}`))
	f.Add([]byte(`<!DOCTYPE html><html><body>Not a feed</body></html>`))
	f.Add([]byte("\xff\xfe<\x00r\x00s\x00s\x00/\x00>\x00"))
	f.Add([]byte{})

	p := gofeed.NewParser(
		gofeed.WithMaxDocumentSize(1<<20),
		gofeed.WithMaxDepth(64),
		gofeed.WithKeepSource(true),
	)

	f.Fuzz(func(t *testing.T, data []byte) {
		_ = gofeed.Detect(data)

		feed, err := p.Parse(bytes.NewReader(data), gofeed.WithBaseURL("https://example.org/feed"))
		if err != nil {
			return
		}
		if feed == nil {
			t.Fatal("Parse returned nil feed with nil error")
		}
		if feed.Format == gofeed.FormatUnknown {
			t.Errorf("Parse succeeded with FormatUnknown")
		}
		if feed.Items == nil {
			t.Errorf("Parse succeeded with nil Items slice")
		}
		if _, err := json.Marshal(feed); err != nil {
			t.Errorf("json.Marshal(feed) failed: %v", err)
		}
		_, _ = itunes.DecodeFeed(feed.Extensions)
		_, _ = dc.Decode(feed.Extensions)
		if m, ok := media.Decode(feed.Extensions); ok {
			_, _, _ = m.FirstImage()
		}
		if len(feed.Items) > 0 {
			_, _ = itunes.DecodeItem(feed.Items[0].Extensions)
			_, _ = dc.Decode(feed.Items[0].Extensions)
			if m, ok := media.Decode(feed.Items[0].Extensions); ok {
				_, _, _ = m.FirstImage()
			}
		}
	})
}

func FuzzParseDate(f *testing.F) {
	seeds := []string{
		"Mon, 02 Jan 2006 15:04:05 -0700",
		"Mon, 02 Jan 2006 15:04:05 EST",
		"2006-01-02T15:04:05Z",
		"2006-01-02t15:04:05z",
		"Sun, 07 Dec 2025 24:00:00 GMT",
		"Mon, 02 Aug 50 12:00:00 -0000",
		"Mon, 02 Jan 2006 15:04:05 -0500 (EST)",
		"",
		"not a date",
		"24:00:00",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		_, _ = gofeed.ParseDate(s)
	})
}
