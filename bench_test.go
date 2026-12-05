package gofeed_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/mmcdole/gofeed/v2"
)

func BenchmarkParse(b *testing.B) {
	samples := []struct {
		name string
		file string
	}{
		{"RSS2_Podcast_GoTime", "gotime_podcast_rss2.xml"},
		{"RSS2_Podcasting20", "podcasting20_rss2.xml"},
		{"RSS2_WordPress", "wordpress_rss2.xml"},
		{"RSS2_Minimal_HN", "hackernews_rss2.xml"},
		{"RDF10_ISO88591_Slashdot", "slashdot_iso88591_rdf10.xml"},
		{"Atom10_GoBlog", "go_blog_atom10.xml"},
		{"Atom10_YouTube_MediaRSS", "youtube_mediarss_atom10.xml"},
		{"JSONFeed11_Inessential", "jsonfeed_11.json"},
	}

	p := gofeed.NewParser()
	for _, s := range samples {
		data, err := os.ReadFile(filepath.Join("testdata/samples", s.file))
		if err != nil {
			b.Fatalf("ReadFile(%s): %v", s.file, err)
		}
		b.Run(s.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(data)))
			b.ResetTimer()
			for b.Loop() {
				if _, err := p.Parse(bytes.NewReader(data)); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
