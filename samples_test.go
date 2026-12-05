package gofeed_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mmcdole/gofeed/v2"
	"github.com/mmcdole/gofeed/v2/ext/dc"
	"github.com/mmcdole/gofeed/v2/ext/itunes"
	"github.com/mmcdole/gofeed/v2/ext/media"
)

var updateGolden = flag.Bool("update", false, "update curated sample golden files in testdata/samples")

// TestSampleFeeds verifies end-to-end parsing, translation, and JSON
// marshaling across a curated set of diverse real-world RSS, RDF, Atom,
// Podcast, Media RSS, and JSON Feed samples in testdata/samples/.
func TestSampleFeeds(t *testing.T) {
	entries, err := os.ReadDir("testdata/samples")
	if err != nil {
		t.Fatalf("ReadDir testdata/samples: %v", err)
	}

	p := gofeed.NewParser()
	parsed := make(map[string]*gofeed.Feed)

	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasSuffix(name, ".golden.json") || strings.EqualFold(name, "README.md") {
			continue
		}
		if !strings.HasSuffix(name, ".xml") && !strings.HasSuffix(name, ".json") {
			continue
		}

		t.Run(name, func(t *testing.T) {
			inPath := filepath.Join("testdata/samples", name)
			raw, err := os.ReadFile(inPath)
			if err != nil {
				t.Fatalf("ReadFile: %v", err)
			}

			feed, err := p.Parse(bytes.NewReader(raw))
			if err != nil {
				t.Fatalf("Parse(%s): %v", name, err)
			}
			parsed[name] = feed

			got, err := json.MarshalIndent(feed, "", "  ")
			if err != nil {
				t.Fatalf("json.MarshalIndent: %v", err)
			}
			got = append(got, '\n')

			goldenPath := filepath.Join("testdata/samples", strings.TrimSuffix(name, filepath.Ext(name))+".golden.json")
			if *updateGolden {
				if err := os.WriteFile(goldenPath, got, 0o644); err != nil {
					t.Fatalf("write golden: %v", err)
				}
				return
			}

			want, err := os.ReadFile(goldenPath)
			if err != nil {
				t.Fatalf("ReadFile(%s): %v (run `go test -run TestSampleFeeds -update` to create)", goldenPath, err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("output mismatch for %s (run `go test -run TestSampleFeeds -update` if intentional)\nfirst differing byte at offset %d", name, firstDiffOffset(got, want))
			}
		})
	}

	if len(parsed) < 10 {
		t.Fatalf("expected >= 10 curated sample feeds, got %d", len(parsed))
	}

	// Spot-check typed extension decoders on real-world sample feeds.
	t.Run("typed_extensions", func(t *testing.T) {
		if f := parsed["podcasting20_rss2.xml"]; f != nil {
			itFeed, ok := itunes.DecodeFeed(f.Extensions)
			if !ok || itFeed.Author == "" || len(itFeed.Categories) == 0 {
				t.Errorf("podcasting20 itunes feed = (%+v, %v)", itFeed, ok)
			}
			if len(f.Items) == 0 || len(f.Items[0].Enclosures) == 0 {
				t.Fatalf("podcasting20 missing items/enclosures")
			}
			if itItem, ok := itunes.DecodeItem(f.Items[0].Extensions); !ok || itItem.Image == "" {
				t.Errorf("podcasting20 item itunes = (%+v, %v)", itItem, ok)
			}
			if els := f.Extensions.Find("https://podcastindex.org/namespace/1.0", "locked"); len(els) == 0 {
				t.Errorf("podcasting20 missing podcast:locked extension")
			}
		}

		if f := parsed["gotime_podcast_rss2.xml"]; f != nil {
			if f.Format != gofeed.FormatRSS || f.Version != "2.0" {
				t.Errorf("gotime format/version = %q / %q", f.Format, f.Version)
			}
			if itFeed, ok := itunes.DecodeFeed(f.Extensions); !ok || itFeed.Image == "" {
				t.Errorf("gotime itunes feed = (%+v, %v)", itFeed, ok)
			}
			if len(f.Items) == 0 {
				t.Fatal("gotime missing items")
			}
			if itItem, ok := itunes.DecodeItem(f.Items[0].Extensions); !ok || itItem.Duration == 0 {
				t.Errorf("gotime item itunes = (%+v, %v)", itItem, ok)
			}
		}

		if f := parsed["youtube_mediarss_atom10.xml"]; f != nil {
			if f.Format != gofeed.FormatAtom || len(f.Items) == 0 {
				t.Fatalf("youtube format/items = %q / %d", f.Format, len(f.Items))
			}
			m, ok := media.Decode(f.Items[0].Extensions)
			if !ok || len(m.Groups) == 0 {
				t.Fatalf("youtube media = (%+v, %v)", m, ok)
			}
			if img, w, h := m.FirstImage(); img == "" || w == 0 || h == 0 {
				t.Errorf("youtube FirstImage = (%q, %d, %d)", img, w, h)
			}
			if f.Items[0].Image.URL == "" {
				t.Errorf("youtube item Image should be promoted from media:thumbnail")
			}
		}

		if f := parsed["wordpress_rss2.xml"]; f != nil {
			if len(f.Items) == 0 {
				t.Fatal("wordpress has no items")
			}
			if d, ok := dc.Decode(f.Items[0].Extensions); !ok || len(d.Creator) == 0 {
				t.Errorf("wordpress dc = (%+v, %v)", d, ok)
			}
		}

		if f := parsed["slashdot_iso88591_rdf10.xml"]; f != nil {
			if f.Format != gofeed.FormatRSS || f.Version != "1.0" || len(f.Items) == 0 {
				t.Errorf("slashdot = %q / %q / %d items", f.Format, f.Version, len(f.Items))
			}
		}

		if f := parsed["jsonfeed_11.json"]; f != nil {
			if f.Format != gofeed.FormatJSON || f.Version != "1.1" || len(f.Authors) == 0 {
				t.Errorf("jsonfeed_11 = %q / %q / authors=%+v", f.Format, f.Version, f.Authors)
			}
		}
	})
}

func firstDiffOffset(a, b []byte) int {
	n := min(len(a), len(b))
	for i := range n {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}
