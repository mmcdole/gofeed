package gofeed_test

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/mmcdole/gofeed/v2"
	"github.com/mmcdole/gofeed/v2/ext/dc"
	"github.com/mmcdole/gofeed/v2/ext/itunes"
	"github.com/mmcdole/gofeed/v2/ext/media"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/unicode"
)

func TestParse_FormatDetection(t *testing.T) {
	mustEncode := func(t *testing.T, fn func([]byte) ([]byte, error), s string) []byte {
		t.Helper()
		b, err := fn([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	rssDoc := `<?xml version="1.0" encoding="UTF-16"?><rss version="2.0"><channel><title>Hi</title></channel></rss>`
	atomDoc := `<?xml version="1.0" encoding="UTF-16"?><feed xmlns="http://www.w3.org/2005/Atom"><title>Hi</title></feed>`

	valid := []struct {
		name string
		data []byte
		want gofeed.Format
	}{
		{"rss", []byte(`<rss version="2.0"><channel/></rss>`), gofeed.FormatRSS},
		{"rdf", []byte(`<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"/>`), gofeed.FormatRSS},
		{"atom", []byte(`<feed xmlns="http://www.w3.org/2005/Atom"/>`), gofeed.FormatAtom},
		{"json feed", []byte(`{"version":"https://jsonfeed.org/version/1.1","items":[]}`), gofeed.FormatJSON},
		{"json feed bom", append([]byte{0xEF, 0xBB, 0xBF}, []byte(`{"version":"https://jsonfeed.org/version/1.1","items":[]}`)...), gofeed.FormatJSON},
		{"utf16le bom rss", mustEncode(t, unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes, rssDoc), gofeed.FormatRSS},
		{"utf16be bom atom", mustEncode(t, unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewEncoder().Bytes, atomDoc), gofeed.FormatAtom},
		{"utf16le no bom rss", mustEncode(t, unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM).NewEncoder().Bytes, rssDoc), gofeed.FormatRSS},
		{"iso-2022-jp rss", mustEncode(t, japanese.ISO2022JP.NewEncoder().Bytes, `<?xml version="1.0" encoding="ISO-2022-JP"?><rss version="2.0"><channel><title>日本語</title></channel></rss>`), gofeed.FormatRSS},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			f, err := gofeed.Parse(bytes.NewReader(tc.data))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if f.Format != tc.want {
				t.Errorf("Format = %q, want %q", f.Format, tc.want)
			}
		})
	}

	rejected := []struct {
		name string
		data []byte
		want error
	}{
		{"arbitrary json error object", []byte(`{"error":"rate limited"}`), gofeed.ErrUnknownFormat},
		{"package.json rejected", []byte(`{"name":"foo","version":"1.0.0"}`), gofeed.ErrUnknownFormat},
		{"non-object items array rejected", []byte(`{"items":[1,2,3]}`), gofeed.ErrUnknownFormat},
		{"empty json object", []byte(`{}`), gofeed.ErrUnknownFormat},
		{"leading prose before rss", []byte(`hello <rss version="2.0"/>`), gofeed.ErrUnknownFormat},
		{"html", []byte(`<!DOCTYPE html><html></html>`), gofeed.ErrHTMLDocument},
		{"empty", nil, gofeed.ErrUnknownFormat},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			_, err := gofeed.Parse(bytes.NewReader(tc.data))
			if !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestParse_UniversalFormatsAndEntities(t *testing.T) {
	cases := []struct {
		name   string
		in     string
		format gofeed.Format
		title  string
	}{
		{"atom 0.3", `<feed version="0.3" xmlns="http://purl.org/atom/ns#"><title>Feed Title</title></feed>`, gofeed.FormatAtom, "Feed Title"},
		{"atom 1.0", `<feed xmlns="http://www.w3.org/2005/Atom"><title>Feed Title</title></feed>`, gofeed.FormatAtom, "Feed Title"},
		{"rss 2.0", `<rss version="2.0"><channel><title>Feed Title</title></channel></rss>`, gofeed.FormatRSS, "Feed Title"},
		{"rss utf8 bom", "\xef\xbb\xbf" + `<rss version="2.0"><channel><title>Feed Title</title></channel></rss>`, gofeed.FormatRSS, "Feed Title"},
		{"rss leading spaces", "   \n\t <rss version=\"2.0\"><channel><title>Feed Title</title></channel></rss>", gofeed.FormatRSS, "Feed Title"},
		{"rdf 1.0", `<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns="http://purl.org/rss/1.0/"><channel><title>Feed Title</title></channel></rdf:RDF>`, gofeed.FormatRSS, "Feed Title"},
		{"json 1.0", `{"version":"https://jsonfeed.org/version/1","title":"title","items":[]}`, gofeed.FormatJSON, "title"},
		{"json 1.1", `{"version":"https://jsonfeed.org/version/1.1","title":"title","items":[]}`, gofeed.FormatJSON, "title"},
		{
			"issue #368 HTML named & numeric entities across RSS/DC/iTunes",
			`<?xml version="1.0" encoding="UTF-8"?>
			<rss version="2.0" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:itunes="http://www.itunes.com/DTDs/PodCast-1.0.dtd">
				<channel>
					<title>Caf&eacute;</title>
					<dc:creator>Caf&eacute;</dc:creator>
					<itunes:owner><itunes:name>Zo&euml;</itunes:name></itunes:owner>
					<item><title>Caf&eacute;</title></item>
					<item><title>Caf&#233;</title></item>
				</channel>
			</rss>`,
			gofeed.FormatRSS, "Café",
		},
	}

	p := gofeed.NewParser()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, err := p.ParseString(tc.in)
			if err != nil {
				t.Fatalf("ParseString: %v", err)
			}
			if f.Format != tc.format || f.Title != tc.title {
				t.Errorf("got format=%q title=%q, want %q / %q", f.Format, f.Title, tc.format, tc.title)
			}
		})
	}

	for _, bad := range []struct{ name, in string }{
		{"empty", ""},
		{"unknown xml", `<unknown><title>X</title></unknown>`},
		{"invalid json", `{"version": "1.0"`},
	} {
		t.Run(bad.name, func(t *testing.T) {
			if _, err := p.ParseString(bad.in); err == nil {
				t.Errorf("ParseString(%s): expected error, got nil", bad.name)
			}
		})
	}
}

func TestParse_AtomCSVWithPreservedSpace(t *testing.T) {
	const in = `<feed xmlns="http://www.w3.org/2005/Atom" xml:space="preserve">
		<entry><content type="text/csv"> 042,17&#13;&#10;042,21 </content></entry>
	</feed>`
	f, err := gofeed.ParseString(in, gofeed.WithKeepSource())
	if err != nil {
		t.Fatal(err)
	}
	af, ok := f.Atom()
	if !ok || len(af.Entries) != 1 || len(f.Items) != 1 {
		t.Fatal("expected one item and its Atom source")
	}
	content := f.Items[0].Content
	if got := af.Entries[0].Content.Value; got != content {
		t.Errorf("source content = %q, translated content = %q", got, content)
	}
	rows, err := csv.NewReader(strings.NewReader(content)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || !slices.Equal(rows[0], []string{" 042", "17"}) || !slices.Equal(rows[1], []string{"042", "21 "}) {
		t.Errorf("unexpected CSV fields: %q", rows)
	}
}

func TestParse_KeepSourceAndConcurrency(t *testing.T) {
	p := gofeed.NewParser()
	const rssXML = `<rss version="2.0"><channel><title>RSS</title><item><title>I</title><guid isPermaLink="false">g1</guid></item></channel></rss>`
	const atomXML = `<feed xmlns="http://www.w3.org/2005/Atom"><title>Atom</title><id>urn:uuid:1</id><updated>2026-01-01T00:00:00Z</updated></feed>`
	const jsonDoc = `{"version":"https://jsonfeed.org/version/1.1","title":"JSON","items":[]}`

	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(3)
		go func() {
			defer wg.Done()
			f, err := p.ParseString(rssXML, gofeed.WithKeepSource())
			if err != nil {
				t.Error(err)
				return
			}
			rf, ok := f.RSS()
			if !ok || rf.Items[0].GUID.IsPermaLink {
				t.Errorf("unexpected RSS source: %+v, %v", rf, ok)
			}
		}()
		go func() {
			defer wg.Done()
			f, err := p.ParseString(atomXML, gofeed.WithKeepSource())
			if err != nil {
				t.Error(err)
				return
			}
			if af, ok := f.Atom(); !ok || af.ID != "urn:uuid:1" {
				t.Errorf("unexpected Atom source: %+v, %v", af, ok)
			}
		}()
		go func() {
			defer wg.Done()
			f, err := p.ParseString(jsonDoc, gofeed.WithKeepSource())
			if err != nil {
				t.Error(err)
				return
			}
			if jf, ok := f.JSONFeed(); !ok || jf.Version != "https://jsonfeed.org/version/1.1" {
				t.Errorf("unexpected JSONFeed source: %+v, %v", jf, ok)
			}
		}()
	}
	wg.Wait()
}

func TestParse_DefaultsAndOptions(t *testing.T) {
	t.Run("nil reader, multiline doctype HTML, and mid-stream context cancel", func(t *testing.T) {
		if _, err := gofeed.Parse(nil); err == nil || !strings.Contains(err.Error(), "gofeed:") {
			t.Errorf("Parse(nil) err = %v, want gofeed: error", err)
		}
		if _, err := gofeed.ParseString("<!DOCTYPE\n  html><html><body>hi</body></html>"); !errors.Is(err, gofeed.ErrHTMLDocument) {
			t.Errorf("multiline doctype err = %v, want ErrHTMLDocument", err)
		}
		mid := io.MultiReader(
			strings.NewReader(`<rss version="2.0"><channel><title>`+strings.Repeat("x", 5000)),
			iotest.ErrReader(context.Canceled),
		)
		_, err := gofeed.Parse(mid)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("mid-stream cancel err = %v, want context.Canceled", err)
		}
		var pe *gofeed.ParseError
		if errors.As(err, &pe) {
			t.Errorf("mid-stream context.Canceled should not be wrapped in *ParseError: %v", err)
		}
	})
	t.Run("content image scan is OFF by default and opt-in", func(t *testing.T) {
		in := `<rss version="2.0"><channel><title>T</title><item><title>I</title><description>&lt;p&gt;&lt;img src="https://example.org/pixel.gif"&gt;&lt;/p&gt;</description></item></channel></rss>`
		f, err := gofeed.Parse(strings.NewReader(in))
		if err != nil {
			t.Fatal(err)
		}
		if f.Items[0].Image.URL != "" {
			t.Errorf("expected no scraped HTML image, got %q", f.Items[0].Image.URL)
		}
	})

	t.Run("max document size and opt-out", func(t *testing.T) {
		big := `<rss version="2.0"><channel><title>` + strings.Repeat("x", 2000) + `</title></channel></rss>`
		pSmall := gofeed.NewParser(gofeed.WithMaxDocumentSize(500))
		if _, err := pSmall.Parse(strings.NewReader(big)); !errors.Is(err, gofeed.ErrDocumentTooLarge) {
			t.Fatalf("err = %v, want ErrDocumentTooLarge", err)
		}
		pDefault := gofeed.NewParser(gofeed.WithMaxDocumentSize(0))
		if _, err := pDefault.Parse(strings.NewReader(big)); err != nil {
			t.Fatalf("default limit parse failed: %v", err)
		}
		pUnlimited := gofeed.NewParser(gofeed.WithMaxDocumentSize(-1))
		if _, err := pUnlimited.Parse(strings.NewReader(big)); err != nil {
			t.Fatalf("unlimited parse failed: %v", err)
		}
	})

	t.Run("JSON depth limit", func(t *testing.T) {
		const input = `{"version":"https://jsonfeed.org/version/1","items":[{}]}`
		p := gofeed.NewParser(gofeed.WithMaxDepth(2))
		if _, err := p.ParseString(input); !errors.Is(err, gofeed.ErrMaxDepthExceeded) {
			t.Fatalf("got %v, want ErrMaxDepthExceeded", err)
		}

		// The root object and 128 arrays put this extension one level over the default.
		deep := `{"version":"https://jsonfeed.org/version/1","_x":` +
			strings.Repeat("[", 128) + strings.Repeat("]", 128) + "}"
		var zero gofeed.Parser
		for _, parser := range []*gofeed.Parser{&zero, gofeed.NewParser(gofeed.WithMaxDepth(0))} {
			if _, err := parser.ParseString(deep); !errors.Is(err, gofeed.ErrMaxDepthExceeded) {
				t.Fatalf("default limit: got %v, want ErrMaxDepthExceeded", err)
			}
		}
		for _, limit := range []int{129, -1} {
			parser := gofeed.NewParser(gofeed.WithMaxDepth(limit))
			if _, err := parser.ParseString(deep); err != nil {
				t.Fatalf("WithMaxDepth(%d): %v", limit, err)
			}
		}
	})

	t.Run("max depth limit", func(t *testing.T) {
		deep := `<rss version="2.0"><channel><title>t</title><item><x:a xmlns:x="urn:x">` +
			strings.Repeat("<x:a>", 40) + strings.Repeat("</x:a>", 40) +
			`</x:a></item></channel></rss>`
		p := gofeed.NewParser(gofeed.WithMaxDepth(20))
		if _, err := p.Parse(strings.NewReader(deep)); !errors.Is(err, gofeed.ErrMaxDepthExceeded) {
			t.Fatalf("err = %v, want ErrMaxDepthExceeded", err)
		}
		veryDeep := `<rss version="2.0"><channel><title>t</title><item><x:a xmlns:x="urn:x">` +
			strings.Repeat("<x:a>", 140) + strings.Repeat("</x:a>", 140) +
			`</x:a></item></channel></rss>`
		pDefault := gofeed.NewParser(gofeed.WithMaxDepth(0))
		if _, err := pDefault.Parse(strings.NewReader(veryDeep)); !errors.Is(err, gofeed.ErrMaxDepthExceeded) {
			t.Fatalf("WithMaxDepth(0) should keep default 128 depth limit, got %v", err)
		}
		pUnlimited := gofeed.NewParser(gofeed.WithMaxDepth(-1))
		if _, err := pUnlimited.Parse(strings.NewReader(veryDeep)); err != nil {
			t.Fatalf("WithMaxDepth(-1) should disable depth limit, got %v", err)
		}
	})

	t.Run("custom date parser composes with gofeed.ParseDate", func(t *testing.T) {
		p := gofeed.NewParser(gofeed.WithDateParser(func(s string) (time.Time, error) {
			if s == "SPECIAL" {
				return time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC), nil
			}
			return gofeed.ParseDate(s)
		}))
		in := `<rss version="2.0"><channel><title>t</title><item><title>i</title><pubDate>SPECIAL</pubDate></item></channel></rss>`
		f, err := p.Parse(strings.NewReader(in))
		if err != nil {
			t.Fatal(err)
		}
		if f.Items[0].Published.Year() != 2026 || f.Items[0].Published.Month() != time.June {
			t.Errorf("Published = %v", f.Items[0].Published)
		}
	})

	t.Run("reader I/O error surfaces directly", func(t *testing.T) {
		boom := errors.New("boom")
		r := io.MultiReader(strings.NewReader(`<rss version="2.0"><channel>`), iotest.ErrReader(boom))
		if _, err := gofeed.Parse(r); !errors.Is(err, boom) {
			t.Fatalf("err = %v, want boom", err)
		}
	})
}

func TestParse_TranslationRulesAndOmitZero(t *testing.T) {
	t.Run("atom preserves all links, does not fabricate Published from Updated, promotes media thumbnail", func(t *testing.T) {
		in := `<feed xmlns="http://www.w3.org/2005/Atom" xmlns:media="http://search.yahoo.com/mrss/">
			<title>YT</title>
			<id>urn:uuid:feed</id>
			<updated>2026-01-01T10:00:00+02:00</updated>
			<link rel="alternate" href="/home"/>
			<link rel="self" href="/feed.xml"/>
			<link rel="hub" href="/hub"/>
			<link rel="next" href="/page2.xml"/>
			<entry>
				<title>Video</title>
				<id>urn:uuid:1</id>
				<updated>2026-01-02T10:00:00+02:00</updated>
				<content type="html">&lt;p&gt;&lt;a href="rel.html"&gt;link&lt;/a&gt;&lt;/p&gt;</content>
				<media:group>
					<media:thumbnail url="/thumb.jpg" width="480" height="360"/>
				</media:group>
			</entry>
		</feed>`

		f, err := gofeed.Parse(strings.NewReader(in), gofeed.WithBaseURL("https://example.org/feeds/atom.xml"))
		if err != nil {
			t.Fatal(err)
		}
		if f.ID != "urn:uuid:feed" || f.Link != "https://example.org/home" || f.FeedLink != "https://example.org/feed.xml" {
			t.Errorf("feed links/id = %q / %q / %q", f.ID, f.Link, f.FeedLink)
		}
		if len(f.Links) != 4 || f.Links[2].Rel != "hub" || f.Links[3].Rel != "next" {
			t.Errorf("all links should be preserved: %+v", f.Links)
		}
		item := f.Items[0]
		if !item.Published.IsZero() || item.PublishedRaw != "" {
			t.Errorf("Published should stay zero when absent, got %v / %q", item.Published, item.PublishedRaw)
		}
		if item.Image.URL != "https://example.org/thumb.jpg" || item.Image.Width != 480 {
			t.Errorf("item Image = %+v", item.Image)
		}
		// Fallback BaseURL must NOT rewrite inline HTML bodies without explicit xml:base.
		if item.Content != `<p><a href="rel.html">link</a></p>` {
			t.Errorf("inline HTML should not be rewritten without xml:base, got %q", item.Content)
		}
	})

	t.Run("json feed normalizes version, does not fabricate feed dates from Items[0], preserves hubs", func(t *testing.T) {
		in := `{
			"version": "https://jsonfeed.org/version/1.1",
			"title": "Blog",
			"home_page_url": "https://example.org/",
			"feed_url": "https://example.org/feed.json",
			"hubs": [{"type": "WebSub", "url": "https://hub.example.org/"}],
			"authors": [{"name": "Jane", "url": "https://jane.example/", "avatar": "https://jane.example/a.png"}],
			"items": [{
				"id": "1",
				"url": "https://example.org/1",
				"date_published": "2026-03-04T05:06:07-05:00",
				"content_text": "Hello",
				"tags": ["go"]
			}]
		}`
		f, err := gofeed.Parse(strings.NewReader(in))
		if err != nil {
			t.Fatal(err)
		}
		if f.Version != "1.1" || !f.Published.IsZero() || !f.Updated.IsZero() {
			t.Errorf("version=%q pub=%v upd=%v", f.Version, f.Published, f.Updated)
		}
		if len(f.Authors) != 1 || f.Authors[0].Avatar != "https://jane.example/a.png" {
			t.Errorf("authors = %+v", f.Authors)
		}
		if len(f.Items[0].Authors) != 1 || f.Items[0].Authors[0].Name != "Jane" {
			t.Errorf("inherited item authors = %+v", f.Items[0].Authors)
		}
		_, off := f.Items[0].Published.Zone()
		if off != -5*3600 {
			t.Errorf("timezone offset = %d, want -18000", off)
		}
	})

	t.Run("omitzero omits empty value structs and nil slices, keeps items array", func(t *testing.T) {
		f, err := gofeed.Parse(strings.NewReader(`<rss version="2.0"><channel><title>Minimal</title></channel></rss>`))
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		for _, unwanted := range []string{`"image"`, `"updated"`, `"published"`, `"authors"`, `"categories"`, `"extensions"`} {
			if strings.Contains(s, unwanted) {
				t.Errorf("unexpected %s in JSON: %s", unwanted, s)
			}
		}
		if !strings.Contains(s, `"items":[]`) {
			t.Errorf("expected items:[] in JSON: %s", s)
		}
	})

	t.Run("on-demand itunes decoding from universal Feed.Extensions", func(t *testing.T) {
		in := `<rss version="2.0" xmlns:pod="http://www.itunes.com/dtds/podcast-1.0.dtd">
			<channel>
				<title>Show</title>
				<pod:author>Host</pod:author>
				<item><title>Ep</title><pod:duration>05:30</pod:duration></item>
			</channel>
		</rss>`
		f, err := gofeed.Parse(strings.NewReader(in))
		if err != nil {
			t.Fatal(err)
		}
		if it, ok := itunes.DecodeFeed(f.Extensions); !ok || it.Author != "Host" {
			t.Errorf("itunes feed = (%+v, %v)", it, ok)
		}
		if it, ok := itunes.DecodeItem(f.Items[0].Extensions); !ok || it.Duration != 5*time.Minute+30*time.Second {
			t.Errorf("itunes item = (%+v, %v)", it, ok)
		}
	})

	t.Run("JSON Feed skips HTML image scraping, honors image attachments, and filters empty tags", func(t *testing.T) {
		in := `{
			"version": "http://jsonfeed.org/version/1.1",
			"title": "J",
			"items": [
				{"id": "1", "content_html": "<p><img src=\" https://example.org/a.jpg \"></p>", "tags": ["go", "", "  "]},
				{"id": "2", "attachments": [{"url": "https://example.org/b.png", "mime_type": "IMAGE/PNG"}]}
			]
		}`
		f, err := gofeed.Parse(strings.NewReader(in))
		if err != nil {
			t.Fatal(err)
		}
		if f.Version != "1.1" || f.Items[0].Image.URL != "" || f.Items[1].Image.URL != "https://example.org/b.png" {
			t.Errorf("json feed image: ver=%q img0=%q img1=%q", f.Version, f.Items[0].Image.URL, f.Items[1].Image.URL)
		}
		if len(f.Items[0].Categories) != 1 || f.Items[0].Categories[0].Term != "go" {
			t.Errorf("empty tags not filtered: %+v", f.Items[0].Categories)
		}
	})

	t.Run("RSS prefers atom:updated over dc:date and skips empty dc:date", func(t *testing.T) {
		in := `<rss version="2.0" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:atom="http://www.w3.org/2005/Atom">
			<channel>
				<title>R</title>
				<item>
					<title>I1</title>
					<pubDate>Mon, 02 Jan 2006 15:04:05 GMT</pubDate>
					<dc:date>2006-01-02T15:04:05Z</dc:date>
					<atom:updated>2006-05-06T07:08:09Z</atom:updated>
				</item>
				<item>
					<title>I2</title>
					<dc:date></dc:date>
					<atom:published>2006-03-04T05:06:07Z</atom:published>
				</item>
			</channel>
		</rss>`
		f, err := gofeed.Parse(strings.NewReader(in))
		if err != nil {
			t.Fatal(err)
		}
		if f.Items[0].Updated.Month() != time.May {
			t.Errorf("atom:updated should beat dc:date, got %v", f.Items[0].Updated)
		}
		if f.Items[1].Published.Month() != time.March {
			t.Errorf("empty dc:date should fall through to atom:published, got %v", f.Items[1].Published)
		}
	})

	t.Run("RSS link deduplication merges richer atom:link metadata without collapsing distinct types", func(t *testing.T) {
		in := `<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom"><channel>
			<title>T</title>
			<link>https://example.org/</link>
			<atom:link rel="alternate" type="text/html" title="Web" href="https://example.org/"/>
			<atom:link rel="alternate" type="application/pdf" href="https://example.org/"/>
			<atom:link rel="self" type="application/rss+xml" href="https://example.org/feed.xml"/>
		</channel></rss>`
		f, err := gofeed.Parse(strings.NewReader(in))
		if err != nil {
			t.Fatal(err)
		}
		if len(f.Links) != 3 {
			t.Fatalf("len(Links) = %d, want 3: %+v", len(f.Links), f.Links)
		}
		if f.Links[0].Type != "text/html" || f.Links[0].Title != "Web" {
			t.Errorf("first link should merge atom:link metadata: %+v", f.Links[0])
		}
		if f.Links[1].Type != "application/pdf" || f.Links[2].Rel != "self" {
			t.Errorf("distinct type & self link = %+v", f.Links[1:])
		}
	})

	t.Run("RSS embedded atom:summary, Atom 0.3, atom:homepage, and label-only category", func(t *testing.T) {
		in := `<rss version="2.0" xmlns:atom="http://purl.org/atom/ns#" xml:base="https://example.org/feeds/">
			<channel>
				<title>R</title>
				<atom:link rel="self" href="rss.xml"/>
				<atom:link href="home"/>
				<atom:category label="Label Only" scheme="cats/"/>
				<item>
					<title>I</title>
					<atom:summary>Short summary</atom:summary>
					<atom:content>Full body</atom:content>
					<atom:author><atom:name>Jane</atom:name><atom:homepage>https://jane.example/</atom:homepage></atom:author>
				</item>
			</channel>
		</rss>`
		f, err := gofeed.Parse(strings.NewReader(in))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if f.FeedLink != "https://example.org/feeds/rss.xml" || f.Link != "https://example.org/feeds/home" {
			t.Errorf("links = %q / %q", f.Link, f.FeedLink)
		}
		if len(f.Categories) != 1 || f.Categories[0].Label != "Label Only" || f.Categories[0].Scheme != "cats/" {
			t.Errorf("categories = %+v", f.Categories)
		}
		it := f.Items[0]
		if it.Description != "Short summary" || it.Content != "Full body" {
			t.Errorf("item desc/content = %q / %q", it.Description, it.Content)
		}
		if len(it.Authors) != 1 || it.Authors[0].Name != "Jane" || it.Authors[0].URI != "https://jane.example/" {
			t.Errorf("item authors = %+v", it.Authors)
		}
	})

	t.Run("Item.ContentType across RSS, Atom, and JSON Feed", func(t *testing.T) {
		rssIn := `<rss version="2.0" xmlns:content="http://purl.org/rss/1.0/modules/content/" xmlns:atom="http://www.w3.org/2005/Atom"><channel><title>R</title>
			<item><title>1</title><content:encoded>&lt;p&gt;hi&lt;/p&gt;</content:encoded></item>
			<item><title>2</title><atom:content type="text">plain</atom:content></item>
			<item><title>3</title><description>desc only</description></item>
		</channel></rss>`
		rf, err := gofeed.Parse(strings.NewReader(rssIn))
		if err != nil {
			t.Fatal(err)
		}
		if rf.Items[0].ContentType != "text/html" || rf.Items[1].ContentType != "text/plain" || rf.Items[2].ContentType != "" {
			t.Errorf("RSS contentTypes = %q, %q, %q", rf.Items[0].ContentType, rf.Items[1].ContentType, rf.Items[2].ContentType)
		}

		atomIn := `<feed xmlns="http://www.w3.org/2005/Atom"><title>A</title>
			<entry><title>1</title><content type="text">plain</content></entry>
			<entry><title>2</title><content type="html">&lt;b&gt;hi&lt;/b&gt;</content></entry>
			<entry><title>3</title><content type="xhtml"><div xmlns="http://www.w3.org/1999/xhtml"><p>x</p></div></content></entry>
			<entry><title>4</title><content type="text/markdown; charset=utf-8"># hi</content></entry>
		</feed>`
		af, err := gofeed.Parse(strings.NewReader(atomIn))
		if err != nil {
			t.Fatal(err)
		}
		wantAtom := []string{"text/plain", "text/html", "application/xhtml+xml", "text/markdown"}
		for i, want := range wantAtom {
			if af.Items[i].ContentType != want {
				t.Errorf("Atom item %d ContentType = %q, want %q", i, af.Items[i].ContentType, want)
			}
		}

		jfIn := `{"version":"https://jsonfeed.org/version/1.1","title":"J","items":[
			{"id":"1","content_html":"<p>h</p>"},
			{"id":"2","content_text":"plain"}
		]}`
		jf, err := gofeed.Parse(strings.NewReader(jfIn))
		if err != nil {
			t.Fatal(err)
		}
		if jf.Items[0].ContentType != "text/html" || jf.Items[1].ContentType != "text/plain" {
			t.Errorf("JSON contentTypes = %q, %q", jf.Items[0].ContentType, jf.Items[1].ContentType)
		}
	})

	t.Run("Atom out-of-line content src, empty categories/authors omitzero, and iTunes feed image", func(t *testing.T) {
		in := `<feed xmlns="http://www.w3.org/2005/Atom" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd">
			<title>A</title>
			<itunes:image href="https://example.org/show.jpg"/>
			<author><name>Feed Author</name></author>
			<category scheme="https://example.org/empty-only"/>
			<entry>
				<title>Photo</title>
				<author/>
				<content type="image/jpeg" src="https://example.org/photo.jpg"/>
			</entry>
			<entry>
				<title>Article</title>
				<content type="text/html" src="https://example.org/article.html"/>
			</entry>
		</feed>`
		f, err := gofeed.ParseString(in)
		if err != nil {
			t.Fatal(err)
		}
		if f.Image.URL != "https://example.org/show.jpg" {
			t.Errorf("Atom feed iTunes image = %+v", f.Image)
		}
		if f.Categories != nil {
			t.Errorf("all-empty Atom categories should be nil for omitzero, got %#v", f.Categories)
		}
		e0 := f.Items[0]
		if len(e0.Enclosures) != 1 || e0.Enclosures[0].URL != "https://example.org/photo.jpg" || e0.Image.URL != "https://example.org/photo.jpg" {
			t.Errorf("out-of-line image content = enc:%+v img:%+v", e0.Enclosures, e0.Image)
		}
		if len(e0.Authors) != 1 || e0.Authors[0].Name != "Feed Author" {
			t.Errorf("empty <author/> blocked feed author inheritance: %+v", e0.Authors)
		}
		if f.Items[1].Link != "https://example.org/article.html" {
			t.Errorf("out-of-line HTML content link = %q", f.Items[1].Link)
		}
	})

	t.Run("RSS atom:id, atom:link enclosure, inline XHTML atom:content, hreflang links, case-insensitive atom:author, and Feed.ID no-fabrication", func(t *testing.T) {
		in := `<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom">
			<channel>
				<title>R</title>
				<atom:id>urn:feed:1</atom:id>
				<atom:link rel=" alternate " href="https://example.org/p" hreflang="en"/>
				<atom:link rel="alternate" href="https://example.org/p" hreflang="fr"/>
				<category domain="d1">go</category>
				<category domain="d2">go</category>
				<item>
					<title>I</title>
					<atom:link rel="enclosure" href="https://example.org/ep.mp3" type="audio/mpeg" length="1234"/>
					<atom:content type="xhtml"><div xmlns="http://www.w3.org/1999/xhtml"><p>Hello</p><p>World</p></div></atom:content>
					<atom:summary type="xhtml"><div xmlns="http://www.w3.org/1999/xhtml">Direct text</div></atom:summary>
					<atom:author><atom:Name>Jane</atom:Name><atom:URI>/jane</atom:URI></atom:author>
				</item>
			</channel>
		</rss>`
		f, err := gofeed.ParseString(in, gofeed.WithBaseURL("https://example.org/feeds/rss.xml"))
		if err != nil {
			t.Fatal(err)
		}
		if f.ID != "urn:feed:1" {
			t.Errorf("RSS Feed.ID = %q, want urn:feed:1", f.ID)
		}
		if len(f.Links) != 2 || f.Links[0].Hreflang != "en" || f.Links[1].Hreflang != "fr" {
			t.Errorf("distinct hreflang links collapsed: %+v", f.Links)
		}
		if len(f.Categories) != 2 {
			t.Errorf("distinct (Term, Scheme) categories collapsed: %+v", f.Categories)
		}
		it := f.Items[0]
		if len(it.Enclosures) != 1 || it.Enclosures[0].URL != "https://example.org/ep.mp3" || it.Enclosures[0].Length != 1234 {
			t.Errorf("RSS atom:link enclosure = %+v", it.Enclosures)
		}
		if it.Content != `<p>Hello</p><p>World</p>` || it.ContentType != "application/xhtml+xml" || it.Description != "Direct text" {
			t.Errorf("RSS inline XHTML atom:content/summary = %q (%q) / %q", it.Content, it.ContentType, it.Description)
		}
		if len(it.Authors) != 1 || it.Authors[0].Name != "Jane" || it.Authors[0].URI != "https://example.org/jane" {
			t.Errorf("RSS atom:author = %+v", it.Authors)
		}

		// JSON Feed: no Feed.ID fabrication, and empty author object falls back to feed authors.
		jf, err := gofeed.ParseString(`{"version":"https://jsonfeed.org/version/1.1","feed_url":"https://example.org/feed.json","authors":[{"name":"FeedAuthor"}],"items":[{"id":"1","authors":[{}]}]}`)
		if err != nil {
			t.Fatal(err)
		}
		if jf.ID != "" || jf.FeedLink != "https://example.org/feed.json" {
			t.Errorf("JSON Feed ID=%q FeedLink=%q", jf.ID, jf.FeedLink)
		}
		if len(jf.Items[0].Authors) != 1 || jf.Items[0].Authors[0].Name != "FeedAuthor" {
			t.Errorf("empty JSON author blocked inheritance: %+v", jf.Items[0].Authors)
		}
	})

	t.Run("RSS author name/address parsing edge cases", func(t *testing.T) {
		cases := []struct {
			raw, name, email string
		}{
			{`Jane Doe <jane@example.com>`, "Jane Doe", "jane@example.com"},
			{`"Jane \"J\" Doe" <jane@example.com>`, `Jane "J" Doe`, "jane@example.com"},
			{`<jane@example.com> (Jane Doe)`, "Jane Doe", "jane@example.com"},
			{`Jane Doe <jane@example.com> (Staff Writer)`, "Jane Doe", "jane@example.com"},
			{`Jane Doe (jane@example.com)`, "Jane Doe", "jane@example.com"},
			{`=?UTF-8?Q?Ren=C3=A9?= <rene@example.com>`, "René", "rene@example.com"},
			{`https://user@example.com/about`, "https://user@example.com/about", ""},
			{`Meet@5`, "Meet@5", ""},
		}
		for _, tc := range cases {
			doc := `<rss version="2.0"><channel><title>T</title><managingEditor><![CDATA[` + tc.raw + `]]></managingEditor></channel></rss>`
			f, err := gofeed.ParseString(doc)
			if err != nil {
				t.Fatalf("ParseString(%q): %v", tc.raw, err)
			}
			if len(f.Authors) != 1 || f.Authors[0].Name != tc.name || f.Authors[0].Email != tc.email {
				t.Errorf("author(%q) = %+v, want {%q %q}", tc.raw, f.Authors, tc.name, tc.email)
			}
		}
	})
}

type trackingCloser struct {
	io.Reader
	closed bool
}

func (tc *trackingCloser) Close() error {
	tc.closed = true
	return nil
}

func TestParseResponseAndParseURL(t *testing.T) {
	t.Run("ParseResponse does not close body, resolves charset and base URL, handles nil Request", func(t *testing.T) {
		body := &trackingCloser{Reader: strings.NewReader("<rss version=\"2.0\"><channel><title>Caf\xe9</title><link>/home</link></channel></rss>")}
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     http.Header{"Content-Type": {"application/rss+xml; charset=ISO-8859-1"}},
			Body:       body,
			Request:    nil, // synthetic cached response
		}
		f, err := gofeed.ParseResponse(resp, gofeed.WithBaseURL("https://example.org/feed.xml"))
		if err != nil {
			t.Fatalf("ParseResponse error: %v", err)
		}
		if body.closed {
			t.Error("ParseResponse must not close resp.Body")
		}
		if f.Title != "Café" || f.Link != "https://example.org/home" {
			t.Errorf("title=%q link=%q", f.Title, f.Link)
		}
	})

	t.Run("ParseResponse returns *HTTPError with headers on non-2xx", func(t *testing.T) {
		resp := &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Status:     "429 Too Many Requests",
			Header:     http.Header{"Retry-After": {"120"}},
			Body:       io.NopCloser(strings.NewReader("<html>429</html>")),
		}
		_, err := gofeed.ParseResponse(resp)
		var httpErr *gofeed.HTTPError
		if !errors.As(err, &httpErr) || httpErr.StatusCode != 429 || httpErr.Header.Get("Retry-After") != "120" {
			t.Fatalf("err = %v, want *HTTPError(429) with Retry-After=120", err)
		}
	})

	t.Run("ParseResponse respects WithContentType override over text/html header", func(t *testing.T) {
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"text/html"}},
			Body:       io.NopCloser(strings.NewReader("")),
		}
		_, err := gofeed.ParseResponse(resp, gofeed.WithContentType("application/rss+xml"))
		if !errors.Is(err, gofeed.ErrUnknownFormat) || errors.Is(err, gofeed.ErrHTMLDocument) {
			t.Errorf("err = %v, want plain ErrUnknownFormat (not ErrHTMLDocument)", err)
		}
	})

	t.Run("ParseResponse handles duplicate and comma-joined Content-Type headers", func(t *testing.T) {
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header: http.Header{
				"Content-Type": {
					"text/html",
					"application/rss+xml, text/xml; charset=ISO-8859-1",
				},
			},
			Body: io.NopCloser(bytes.NewReader([]byte("<rss version=\"2.0\"><channel><title>caf\xe9</title></channel></rss>"))),
		}
		f, err := gofeed.ParseResponse(resp)
		if err != nil {
			t.Fatalf("ParseResponse error: %v", err)
		}
		if f.Title != "café" {
			t.Errorf("Title = %q, want café", f.Title)
		}

		// Final Content-Type determines HTML annotation on non-feed empty body.
		respNonHTML := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"text/html", "application/rss+xml"}},
			Body:       io.NopCloser(strings.NewReader("")),
		}
		_, err = gofeed.ParseResponse(respNonHTML)
		if !errors.Is(err, gofeed.ErrUnknownFormat) || errors.Is(err, gofeed.ErrHTMLDocument) {
			t.Errorf("err = %v, want plain ErrUnknownFormat when final Content-Type is not HTML", err)
		}
	})

	t.Run("ParseURL sends Accept and User-Agent, handles HTML error and context timeout", func(t *testing.T) {
		var gotUA, gotAccept string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotUA = r.Header.Get("User-Agent")
			gotAccept = r.Header.Get("Accept")
			switch r.URL.Path {
			case "/feed":
				w.Header().Set("Content-Type", "application/rss+xml")
				io.WriteString(w, `<rss version="2.0"><channel><title>OK</title><link>/post</link></channel></rss>`)
			case "/html":
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				io.WriteString(w, `<!DOCTYPE html><html><body>Login</body></html>`)
			case "/empty-html":
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusAccepted)
			case "/slow":
				time.Sleep(time.Second)
			}
		}))
		defer srv.Close()

		f, err := gofeed.ParseURL(context.Background(), srv.URL+"/feed")
		if err != nil {
			t.Fatal(err)
		}
		if f.Title != "OK" || f.Link != srv.URL+"/post" {
			t.Errorf("title=%q link=%q", f.Title, f.Link)
		}
		if gotUA != "Gofeed/2" || !strings.Contains(gotAccept, "application/rss+xml") {
			t.Errorf("UA=%q Accept=%q", gotUA, gotAccept)
		}

		// HTML body & empty 202 text/html both match ErrHTMLDocument and ErrUnknownFormat.
		for _, path := range []string{"/html", "/empty-html"} {
			_, err := gofeed.ParseURL(context.Background(), srv.URL+path)
			if !errors.Is(err, gofeed.ErrHTMLDocument) || !errors.Is(err, gofeed.ErrUnknownFormat) {
				t.Errorf("%s: err = %v, want ErrHTMLDocument wrapping ErrUnknownFormat", path, err)
			}
		}

		// Context deadline respected.
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		if _, err := gofeed.ParseURL(ctx, srv.URL+"/slow"); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("slow err = %v, want DeadlineExceeded", err)
		}
	})
}

func TestParse_DetectionCharsetsAndErrors(t *testing.T) {
	t.Run("UTF-16 feed and UTF-16/XHTML HTML detection", func(t *testing.T) {
		// Large UTF-16LE feed (> 4 KB detection window).
		var sb strings.Builder
		sb.WriteString(`<?xml version="1.0" encoding="UTF-16"?><rss version="2.0"><channel><title>Big UTF-16</title>`)
		for i := 0; i < 250; i++ {
			fmt.Fprintf(&sb, `<item><title>Item %d café</title><guid>g-%d</guid></item>`, i, i)
		}
		sb.WriteString(`</channel></rss>`)
		raw, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes([]byte(sb.String()))
		if err != nil {
			t.Fatal(err)
		}
		f, err := gofeed.Parse(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("large UTF-16 parse failed: %v", err)
		}
		if len(f.Items) != 250 || f.Items[249].Title != "Item 249 café" {
			t.Errorf("items len=%d last=%q", len(f.Items), f.Items[len(f.Items)-1].Title)
		}

		htmlUTF16, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes(
			[]byte(`<!DOCTYPE html><html><body>Blocked</body></html>`),
		)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := gofeed.Parse(bytes.NewReader(htmlUTF16)); !errors.Is(err, gofeed.ErrHTMLDocument) {
			t.Errorf("UTF-16 HTML err = %v, want ErrHTMLDocument", err)
		}

		xhtml := `<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE html><html><body>Hi</body></html>`
		if _, err := gofeed.Parse(strings.NewReader(xhtml)); !errors.Is(err, gofeed.ErrHTMLDocument) {
			t.Errorf("XHTML err = %v, want ErrHTMLDocument", err)
		}
	})

	t.Run("detection window bounds, non-feed JSON, and *ParseError wrapping", func(t *testing.T) {
		badSyntaxJSON := `{"version":"https://jsonfeed.org/version/1.1","items":[{"id":"1","content_text":"` + strings.Repeat("x", 8192) + `", bad}]}`
		_, err := gofeed.Parse(strings.NewReader(badSyntaxJSON))
		var synErr *json.SyntaxError
		if !errors.As(err, &synErr) {
			t.Errorf("err = %v, want *json.SyntaxError", err)
		}

		truncJSON := `{"version":"https://jsonfeed.org/version/1.1","items":[{"id":"1","content_text":"` + strings.Repeat("x", 8192) + `"}`
		_, err = gofeed.Parse(strings.NewReader(truncJSON))
		var jpe *gofeed.ParseError
		if !errors.As(err, &jpe) || jpe.Format != gofeed.FormatJSON {
			t.Errorf("truncated JSON err = %v, want *ParseError{Format: json}", err)
		}

		if _, err := gofeed.Parse(strings.NewReader(`{"name":"pkg","version":"1.0.0"}`)); !errors.Is(err, gofeed.ErrUnknownFormat) {
			t.Errorf("package.json err = %v, want ErrUnknownFormat", err)
		}

		// JSON Feed whose "version" and "items" appear after >4 KB of other keys parses cleanly.
		lateJSON := `{"description":"` + strings.Repeat("a", 8192) + `","version":"https://jsonfeed.org/version/1.1","title":"Late","items":[{"id":"1"}]}`
		if jf, err := gofeed.Parse(strings.NewReader(lateJSON)); err != nil || jf.Title != "Late" || len(jf.Items) != 1 {
			t.Errorf("late JSON feed = (%+v, %v)", jf, err)
		}

		// XML feed with an 8 KB leading license comment parses cleanly.
		commentedRSS := "<!-- " + strings.Repeat("x", 8192) + " --><rss version=\"2.0\"><channel><title>Banner</title></channel></rss>"
		if rf, err := gofeed.Parse(strings.NewReader(commentedRSS)); err != nil || rf.Title != "Banner" {
			t.Errorf("8KB commented RSS = (%+v, %v)", rf, err)
		}

		// XML feed with root beyond 64 KB bounded sniff window fails cleanly.
		farRoot := "<!-- " + strings.Repeat("x", 70*1024) + " --><rss version=\"2.0\"><channel/></rss>"
		if _, err := gofeed.Parse(strings.NewReader(farRoot)); !errors.Is(err, gofeed.ErrUnknownFormat) {
			t.Errorf("far root err = %v, want ErrUnknownFormat", err)
		}

		// Truncated RSS returns *ParseError identifying FormatRSS.
		_, err = gofeed.Parse(strings.NewReader(`<rss version="2.0"><channel><title>truncated`))
		var pe *gofeed.ParseError
		if !errors.As(err, &pe) || pe.Format != gofeed.FormatRSS || !strings.Contains(err.Error(), "parse rss") {
			t.Fatalf("err = %v, want *ParseError{Format: rss}", err)
		}
	})
}

// --- Curated Real-World Sample Feeds ---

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
			if img, ok := m.FirstImage(); !ok || img.URL == "" || img.Width == 0 || img.Height == 0 {
				t.Errorf("youtube FirstImage = (%+v, %v)", img, ok)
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

func TestParse_RSSTypedUnnamespacedLinks(t *testing.T) {
	// CoinDesk-style RSS with unnamespaced <link rel="self"/> and <link rel="hub"/>
	// alongside <link>text</link> and <atom:link rel="self"/> (issue #192).
	coindesk := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom">
<channel>
	<title>CoinDesk</title>
	<link>https://www.coindesk.com</link>
	<link href="https://www.coindesk.com/rss/" rel="self" type="application/rss+xml"/>
	<link href="https://pubsubhubbub.appspot.com/" rel="hub"/>
	<atom:link href="https://www.coindesk.com/rss/" rel="self" type="application/rss+xml"/>
	<item>
		<title>Post</title>
		<link>https://www.coindesk.com/post/1</link>
		<link href="https://www.coindesk.com/rss/" rel="self" type="application/atom+xml"/>
		<link href="https://pubsubhubbub.appspot.com/" rel="hub"/>
	</item>
</channel>
</rss>`

	f, err := gofeed.ParseString(coindesk)
	if err != nil {
		t.Fatalf("ParseString: %v", err)
	}
	if f.Link != "https://www.coindesk.com" {
		t.Errorf("Feed.Link = %q, want https://www.coindesk.com", f.Link)
	}
	if f.FeedLink != "https://www.coindesk.com/rss/" {
		t.Errorf("Feed.FeedLink = %q, want https://www.coindesk.com/rss/", f.FeedLink)
	}
	wantFeedLinks := []gofeed.Link{
		{Href: "https://www.coindesk.com", Rel: "alternate"},
		{Href: "https://www.coindesk.com/rss/", Rel: "self", Type: "application/rss+xml"},
		{Href: "https://pubsubhubbub.appspot.com/", Rel: "hub"},
	}
	if !slices.Equal(f.Links, wantFeedLinks) {
		t.Errorf("Feed.Links = %+v, want %+v", f.Links, wantFeedLinks)
	}
	if len(f.Items) != 1 || f.Items[0].Link != "https://www.coindesk.com/post/1" {
		t.Fatalf("Items = %+v", f.Items)
	}
	wantItemLinks := []gofeed.Link{
		{Href: "https://www.coindesk.com/post/1", Rel: "alternate"},
		{Href: "https://www.coindesk.com/rss/", Rel: "self", Type: "application/atom+xml"},
		{Href: "https://pubsubhubbub.appspot.com/", Rel: "hub"},
	}
	if !slices.Equal(f.Items[0].Links, wantItemLinks) {
		t.Errorf("Item.Links = %+v, want %+v", f.Items[0].Links, wantItemLinks)
	}

	// A leading unnamespaced <link rel="self"/> (including uppercase rel / IANA URI)
	// must not hijack Feed.Link, and rel="enclosure" maps to Item.Enclosures.
	reordered := `<rss version="2.0"><channel>
		<title>Reordered</title>
		<link href="https://example.org/feed.xml" rel="HTTP://www.iana.org/assignments/relation/self"/>
		<link>https://example.org</link>
		<item>
			<title>Ep</title>
			<link href="https://example.org/ep.mp3" rel="ENCLOSURE" type="audio/mpeg" length="4096"/>
			<link>https://example.org/ep</link>
		</item>
	</channel></rss>`
	f2, err := gofeed.ParseString(reordered)
	if err != nil {
		t.Fatalf("ParseString reordered: %v", err)
	}
	if f2.Link != "https://example.org" || f2.FeedLink != "https://example.org/feed.xml" {
		t.Errorf("reordered Link=%q FeedLink=%q", f2.Link, f2.FeedLink)
	}
	if len(f2.Items) != 1 || f2.Items[0].Link != "https://example.org/ep" ||
		len(f2.Items[0].Enclosures) != 1 || f2.Items[0].Enclosures[0].URL != "https://example.org/ep.mp3" ||
		f2.Items[0].Enclosures[0].Length != 4096 {
		t.Errorf("reordered item = %+v", f2.Items)
	}

	// RSS 1.0 (RDF) typed <link rel="self"/> and <link rel="hub"/> translate cleanly too.
	rdf := `<?xml version="1.0"?>
<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns="http://purl.org/rss/1.0/">
<channel rdf:about="https://example.org/feed.rdf">
	<title>RDF</title>
	<link href="https://example.org/feed.rdf" rel="SELF"/>
	<link href="https://hub.example.org/" rel="hub"/>
	<link>https://example.org/</link>
</channel>
</rdf:RDF>`
	f3, err := gofeed.ParseString(rdf)
	if err != nil {
		t.Fatalf("ParseString rdf: %v", err)
	}
	if f3.Link != "https://example.org/" || f3.FeedLink != "https://example.org/feed.rdf" {
		t.Errorf("rdf Link=%q FeedLink=%q", f3.Link, f3.FeedLink)
	}
	wantRDFLinks := []gofeed.Link{
		{Href: "https://example.org/", Rel: "alternate"},
		{Href: "https://example.org/feed.rdf", Rel: "self"},
		{Href: "https://hub.example.org/", Rel: "hub"},
	}
	if !slices.Equal(f3.Links, wantRDFLinks) {
		t.Errorf("rdf Links = %+v, want %+v", f3.Links, wantRDFLinks)
	}
}

func TestParse_IllegalNumericCharRefs(t *testing.T) {
	// Illegal XML 1.0 numeric character references (issue #206) must be stripped
	// in both element text and attributes, while valid refs decode normally and
	// literal refs inside CDATA remain untouched.
	in := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel>
	<title>Hi&#x08; &#4;there&#x1C;&#0;&#xD800;&#xFFFF;&#x2019;s&#33;</title>
	<item>
		<title>Item&#x0B;One&#x1F600;</title>
		<category domain="ex&#x08;.org">cat</category>
		<description><![CDATA[literal &#x08; kept]]></description>
	</item>
</channel></rss>`
	f, err := gofeed.ParseString(in)
	if err != nil {
		t.Fatalf("ParseString: %v", err)
	}
	if f.Title != "Hi there’s!" {
		t.Errorf("Title = %q, want %q", f.Title, "Hi there’s!")
	}
	if len(f.Items) != 1 || f.Items[0].Title != "ItemOne😀" {
		t.Fatalf("Item[0].Title = %q, want %q", f.Items[0].Title, "ItemOne😀")
	}
	if len(f.Items[0].Categories) != 1 || f.Items[0].Categories[0].Scheme != "ex.org" {
		t.Errorf("Item[0].Categories = %+v", f.Items[0].Categories)
	}
	if f.Items[0].Description != "literal &#x08; kept" {
		t.Errorf("Item[0].Description = %q, want literal &#x08; kept", f.Items[0].Description)
	}
}

// --- Fuzz Tests ---

func FuzzParse(f *testing.F) {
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

	f.Add([]byte(`<?xml version="1.0"?><rss version="2.0"><channel><title>T</title><item><title>I</title></item></channel></rss>`))
	f.Add([]byte(`<feed xmlns="http://www.w3.org/2005/Atom" xml:base="https://example.org/"><title type="xhtml"><div xmlns="http://www.w3.org/1999/xhtml"><a href="x">hi</a></div></title></feed>`))
	f.Add([]byte(`{"version":"https://jsonfeed.org/version/1.1","title":"T","items":[{"id":"1"}]}`))
	f.Add([]byte(`<!DOCTYPE html><html><body>Not a feed</body></html>`))
	f.Add([]byte("\xff\xfe<\x00r\x00s\x00s\x00/\x00>\x00"))
	f.Add([]byte{})

	p := gofeed.NewParser(
		gofeed.WithMaxDocumentSize(1<<20),
		gofeed.WithMaxDepth(64),
	)

	f.Fuzz(func(t *testing.T, data []byte) {
		feed, err := p.Parse(bytes.NewReader(data), gofeed.WithBaseURL("https://example.org/feed"), gofeed.WithKeepSource())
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
			_, _ = m.FirstImage()
		}
		if len(feed.Items) > 0 {
			_, _ = itunes.DecodeItem(feed.Items[0].Extensions)
			_, _ = dc.Decode(feed.Items[0].Extensions)
			if m, ok := media.Decode(feed.Items[0].Extensions); ok {
				_, _ = m.FirstImage()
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

// --- Benchmarks ---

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

func TestSkipsEmptyURLEnclosures(t *testing.T) {
	cases := []struct {
		name string
		in   string
	}{
		{
			name: "rss",
			in: `<rss version="2.0"><channel><title>T</title><item>
				<title>I</title>
				<enclosure type="image/jpeg" length="100"/>
				<enclosure url="https://example.org/a.mp3" type="audio/mpeg" length="200"/>
			</item></channel></rss>`,
		},
		{
			name: "atom",
			in: `<feed xmlns="http://www.w3.org/2005/Atom"><title>T</title><entry>
				<title>I</title>
				<link rel="enclosure" type="image/jpeg"/>
				<link rel="enclosure" href="   " type="image/png"/>
				<link rel="enclosure" href="https://example.org/a.mp3" type="audio/mpeg" length="200"/>
			</entry></feed>`,
		},
		{
			name: "jsonfeed",
			in: `{
				"version": "https://jsonfeed.org/version/1.1",
				"title": "T",
				"items": [{
					"id": "1",
					"attachments": [
						{"mime_type": "image/jpeg"},
						{"url": "", "mime_type": "image/png"},
						{"url": "https://example.org/a.mp3", "mime_type": "audio/mpeg", "size_in_bytes": 200}
					]
				}]
			}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, err := gofeed.ParseString(tc.in)
			if err != nil {
				t.Fatalf("ParseString: %v", err)
			}
			if len(f.Items) != 1 {
				t.Fatalf("len(Items) = %d, want 1", len(f.Items))
			}
			if len(f.Items[0].Enclosures) != 1 || f.Items[0].Enclosures[0].URL != "https://example.org/a.mp3" {
				t.Errorf("Enclosures = %+v, want only https://example.org/a.mp3", f.Items[0].Enclosures)
			}
		})
	}
}

func TestMediaDescriptionFallback(t *testing.T) {
	ytAtom := `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns:yt="http://www.youtube.com/xml/schemas/2015"
      xmlns:media="http://search.yahoo.com/mrss/"
      xmlns="http://www.w3.org/2005/Atom">
  <title>Channel</title>
  <entry>
    <id>yt:video:abc123</id>
    <title>Demo Video</title>
    <media:group>
      <media:title>Demo Video</media:title>
      <media:thumbnail url="https://i.ytimg.com/vi/abc123/hqdefault.jpg" width="480" height="360"/>
      <media:description>Full video description here.</media:description>
    </media:group>
  </entry>
  <entry>
    <id>yt:video:def456</id>
    <title>Explicit Summary Wins</title>
    <summary>Atom summary</summary>
    <media:group>
      <media:description>Media description ignored</media:description>
    </media:group>
  </entry>
</feed>`

	f, err := gofeed.ParseString(ytAtom)
	if err != nil {
		t.Fatalf("ParseString atom: %v", err)
	}
	if len(f.Items) != 2 {
		t.Fatalf("len(Items) = %d, want 2", len(f.Items))
	}
	if f.Items[0].Description != "Full video description here." {
		t.Errorf("Items[0].Description = %q, want YouTube media:description", f.Items[0].Description)
	}
	if f.Items[0].Image != (gofeed.Image{URL: "https://i.ytimg.com/vi/abc123/hqdefault.jpg", Width: 480, Height: 360}) {
		t.Errorf("Items[0].Image = %+v", f.Items[0].Image)
	}
	if f.Items[1].Description != "Atom summary" {
		t.Errorf("Items[1].Description = %q, want Atom summary", f.Items[1].Description)
	}

	rssMedia := `<rss version="2.0" xmlns:media="http://search.yahoo.com/mrss/" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd">
		<channel>
			<title>Video RSS</title>
			<item>
				<title>Clip 1</title>
				<itunes:image href="https://example.org/cover.jpg"/>
				<media:thumbnail url="https://example.org/thumb.jpg"/>
				<media:content url="https://example.org/v.mp4" type="video/mp4">
					<media:description>Nested content description</media:description>
				</media:content>
			</item>
		</channel>
	</rss>`
	rf, err := gofeed.ParseString(rssMedia)
	if err != nil {
		t.Fatalf("ParseString rss: %v", err)
	}
	if len(rf.Items) != 1 || rf.Items[0].Description != "Nested content description" {
		t.Fatalf("unexpected RSS items: %+v", rf.Items)
	}
	if rf.Items[0].Image.URL != "https://example.org/cover.jpg" {
		t.Errorf("expected iTunes image to win over media thumbnail, got %+v", rf.Items[0].Image)
	}
}

// --- Runnable Examples ---

func ExampleParse() {
	feed, err := gofeed.Parse(strings.NewReader(`<rss version="2.0">
		<channel>
			<title>Example Feed</title>
			<item><title>Hello World</title></item>
		</channel>
	</rss>`))
	if err != nil {
		panic(err)
	}
	fmt.Printf("%s (%s): %s\n", feed.Title, feed.Format, feed.Items[0].Title)
	// Output: Example Feed (rss): Hello World
}

func ExampleNewParser() {
	p := gofeed.NewParser(
		gofeed.WithMaxDocumentSize(1 << 20),
	)
	feed, err := p.Parse(
		strings.NewReader(`<rss version="2.0"><channel><title>Blog</title><link>/blog</link></channel></rss>`),
		gofeed.WithBaseURL("https://example.org/feed.xml"),
		gofeed.WithKeepSource(),
	)
	if err != nil {
		panic(err)
	}
	rf, _ := feed.RSS()
	fmt.Println(feed.Title, feed.Link, rf.Version)
	// Output: Blog https://example.org/blog 2.0
}

func Example_extensions() {
	const raw = `<rss version="2.0"
		xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd"
		xmlns:media="http://search.yahoo.com/mrss/">
		<channel>
			<title>Podcast</title>
			<itunes:author>Host</itunes:author>
			<item>
				<title>Episode 1</title>
				<itunes:duration>01:30</itunes:duration>
				<media:thumbnail url="https://example.org/ep1.jpg" width="600" height="600"/>
			</item>
		</channel>
	</rss>`

	feed, err := gofeed.Parse(strings.NewReader(raw))
	if err != nil {
		panic(err)
	}
	show, _ := itunes.DecodeFeed(feed.Extensions)
	ep, _ := itunes.DecodeItem(feed.Items[0].Extensions)
	m, _ := media.Decode(feed.Items[0].Extensions)
	img, _ := m.FirstImage()
	fmt.Println(show.Author, ep.Duration, img.URL)
	// Output: Host 1m30s https://example.org/ep1.jpg
}

func TestRSSAtomAuthorNamespaces(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want gofeed.Person
	}{
		{
			"foreign namespace before Atom name",
			`<rss version="2.0" xmlns:a="http://www.w3.org/2005/Atom" xmlns:x="urn:example:org"><channel><title>T</title><a:author><x:name>Desk</x:name><a:name>Jane</a:name><x:email>desk@example.org</x:email><a:email>jane@example.org</a:email></a:author></channel></rss>`,
			gofeed.Person{Name: "Jane", Email: "jane@example.org"},
		},
		{
			"foreign email without Atom email",
			`<rss version="2.0" xmlns:a="http://www.w3.org/2005/Atom" xmlns:x="urn:example:org"><channel><title>T</title><a:author><a:name>Jane</a:name><x:email>desk@example.org</x:email></a:author></channel></rss>`,
			gofeed.Person{Name: "Jane"},
		},
		{
			"foreign default namespace",
			`<rss version="2.0" xmlns:a="http://www.w3.org/2005/Atom"><channel><title>T</title><a:author><name xmlns="urn:example:org">Desk</name><a:name>Jane</a:name></a:author></channel></rss>`,
			gofeed.Person{Name: "Jane"},
		},
		{
			"foreign uri before Atom uri",
			`<rss version="2.0" xmlns:a="http://www.w3.org/2005/Atom" xmlns:x="urn:example:org"><channel><title>T</title><a:author><a:name>Jane</a:name><x:uri>https://bad.example/</x:uri><a:uri>https://jane.example/</a:uri></a:author></channel></rss>`,
			gofeed.Person{Name: "Jane", URI: "https://jane.example/"},
		},
		{
			"undeclared atom10 prefix",
			`<rss version="2.0"><channel><title>T</title><atom10:author><atom10:name>Jane</atom10:name></atom10:author></channel></rss>`,
			gofeed.Person{Name: "Jane"},
		},
		{
			"undeclared atom prefix",
			`<rss version="2.0"><channel><title>T</title><atom:author><atom:name>Jane</atom:name><atom:email>jane@example.org</atom:email></atom:author></channel></rss>`,
			gofeed.Person{Name: "Jane", Email: "jane@example.org"},
		},
		{
			"unprefixed children",
			`<rss version="2.0" xmlns:a="http://www.w3.org/2005/Atom"><channel><title>T</title><a:author><name>Jane</name><email>jane@example.org</email></a:author></channel></rss>`,
			gofeed.Person{Name: "Jane", Email: "jane@example.org"},
		},
		{
			"RSS 1.0 default namespace",
			`<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns="http://purl.org/rss/1.0/" xmlns:a="http://www.w3.org/2005/Atom"><channel><title>T</title><a:author><name>Jane</name><email>jane@example.org</email></a:author></channel></rdf:RDF>`,
			gofeed.Person{Name: "Jane", Email: "jane@example.org"},
		},
		{
			"RSS 1.0 bare name before Atom name",
			`<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns="http://purl.org/rss/1.0/" xmlns:a="http://www.w3.org/2005/Atom"><channel><title>T</title><a:author><name>Desk</name><a:name>Jane</a:name></a:author></channel></rdf:RDF>`,
			gofeed.Person{Name: "Jane"},
		},
		{
			"bare name before Atom name",
			`<rss version="2.0" xmlns:a="http://www.w3.org/2005/Atom"><channel><title>T</title><a:author><name>Desk</name><a:name>Jane</a:name></a:author></channel></rss>`,
			gofeed.Person{Name: "Jane"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := gofeed.ParseString(tt.in)
			if err != nil {
				t.Fatal(err)
			}
			if len(f.Authors) != 1 || f.Authors[0] != tt.want {
				t.Errorf("feed authors = %+v, want %+v", f.Authors, tt.want)
			}
		})
	}
}

func TestRSSItemAtomAuthorForeignNamespace(t *testing.T) {
	in := `<rss version="2.0" xmlns:a="http://www.w3.org/2005/Atom" xmlns:x="urn:example:org"><channel><title>T</title>
    <item><title>Foreign first</title><a:author><x:name>Desk</x:name><a:name>Jane</a:name></a:author></item>
    <item><title>Atom first</title><a:author><a:name>Jane</a:name><x:name>Desk</x:name></a:author></item>
  </channel></rss>`
	f, err := gofeed.ParseString(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Items) != 2 {
		t.Fatalf("got %d items, want 2", len(f.Items))
	}
	for _, item := range f.Items {
		if len(item.Authors) != 1 || item.Authors[0].Name != "Jane" {
			t.Errorf("%s: item authors = %+v, want Jane", item.Title, item.Authors)
		}
	}
}

func TestRSSAtomMixedXHTML(t *testing.T) {
	cases := []struct {
		name        string
		content     string
		summary     string
		wantContent string
		wantDesc    string
	}{
		{
			name:        "div wrapper",
			content:     `<div xmlns="http://www.w3.org/1999/xhtml">Hello <b>big</b> world <i>and</i> more</div>`,
			summary:     `<div xmlns="http://www.w3.org/1999/xhtml"><p>One <a href="/x">two</a> three.</p></div>`,
			wantContent: `Hello <b>big</b> world <i>and</i> more`,
			wantDesc:    `<p>One <a href="/x">two</a> three.</p>`,
		},
		{
			name:        "no div wrapper",
			content:     `Hello <b>big</b> world`,
			summary:     `Lead <div>inside</div> tail`,
			wantContent: `Hello <b>big</b> world`,
			wantDesc:    `Lead <div>inside</div> tail`,
		},
		{
			name:        "inter-tag whitespace",
			content:     `<div xmlns="http://www.w3.org/1999/xhtml"><span>a</span> <span>b</span></div>`,
			wantContent: `<span>a</span> <span>b</span>`,
		},
		{
			name:        "leaf trailing whitespace",
			content:     `<div xmlns="http://www.w3.org/1999/xhtml"><b>Hello </b>world</div>`,
			wantContent: `<b>Hello </b>world`,
		},
		{
			name:        "leaf whitespace only",
			content:     `<div xmlns="http://www.w3.org/1999/xhtml">a<span> </span>b</div>`,
			wantContent: `a<span> </span>b`,
		},
		{
			name:        "pre indentation and trailing newline",
			content:     "<div xmlns=\"http://www.w3.org/1999/xhtml\"><pre>  code\n</pre></div>",
			wantContent: "<pre>  code\n</pre>",
		},
	}

	var rssItems, atomEntries strings.Builder
	for _, tc := range cases {
		fmt.Fprintf(&rssItems, "<item><title>%s</title><atom:content type=\"xhtml\">%s</atom:content>", tc.name, tc.content)
		if tc.summary != "" {
			fmt.Fprintf(&rssItems, "<atom:summary type=\"xhtml\">%s</atom:summary>", tc.summary)
		}
		rssItems.WriteString("</item>\n")

		fmt.Fprintf(&atomEntries, "<entry><title>%s</title><id>urn:test:%s</id><content type=\"xhtml\">%s</content>", tc.name, tc.name, tc.content)
		if tc.summary != "" {
			fmt.Fprintf(&atomEntries, "<summary type=\"xhtml\">%s</summary>", tc.summary)
		}
		atomEntries.WriteString("</entry>\n")
	}

	rssIn := `<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom"><channel><title>t</title>` + rssItems.String() + `</channel></rss>`
	atomIn := `<feed xmlns="http://www.w3.org/2005/Atom"><title>t</title>` + atomEntries.String() + `</feed>`

	rssFeed, err := gofeed.ParseString(rssIn)
	if err != nil {
		t.Fatalf("ParseString(rss): %v", err)
	}
	atomFeed, err := gofeed.ParseString(atomIn)
	if err != nil {
		t.Fatalf("ParseString(atom): %v", err)
	}
	if len(rssFeed.Items) != len(cases) || len(atomFeed.Items) != len(cases) {
		t.Fatalf("got rss=%d atom=%d items, want %d", len(rssFeed.Items), len(atomFeed.Items), len(cases))
	}
	for i, tc := range cases {
		r, a := rssFeed.Items[i], atomFeed.Items[i]
		if r.Content != tc.wantContent {
			t.Errorf("%s: RSS Content = %q, want %q", tc.name, r.Content, tc.wantContent)
		}
		if r.Content != a.Content {
			t.Errorf("%s: RSS Content = %q != Atom Content = %q", tc.name, r.Content, a.Content)
		}
		if r.Description != tc.wantDesc {
			t.Errorf("%s: RSS Description = %q, want %q", tc.name, r.Description, tc.wantDesc)
		}
		if r.Description != a.Description {
			t.Errorf("%s: RSS Description = %q != Atom Description = %q", tc.name, r.Description, a.Description)
		}
	}
}

func TestRSSAuthorElements(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []gofeed.Person
	}{
		{
			"name with other fields",
			`<author><name>Jane Doe</name><title>Editor, Example blog</title><department></department><company>Example</company></author>`,
			[]gofeed.Person{{Name: "Jane Doe"}},
		},
		{
			"name, email and uri",
			"<author>\n<name>Jane Doe</name>\n<email>jane@example.org</email>\n<uri>https://jane.example/</uri>\n</author>",
			[]gofeed.Person{{Name: "Jane Doe", Email: "jane@example.org", URI: "https://jane.example/"}},
		},
		{
			"several authors",
			`<author><name>Jane Doe</name></author><author><name>John Roe</name></author>`,
			[]gofeed.Person{{Name: "Jane Doe"}, {Name: "John Roe"}},
		},
		{
			"text author first",
			`<author>jane@example.org (Jane Doe)</author><author><name>John Roe</name></author>`,
			[]gofeed.Person{{Name: "John Roe"}},
		},
		{
			"text with markup",
			`<author>Jane <b>van <i>Doe</i></b> Jr.</author>`,
			[]gofeed.Person{{Name: "Jane van Doe Jr."}},
		},
		{
			"only markup",
			`<author><b>Jane</b></author>`,
			[]gofeed.Person{{Name: "Jane"}},
		},
		{
			"email in name",
			`<author><name>jane@example.org (Jane Doe)</name><title>Editor</title></author>`,
			[]gofeed.Person{{Name: "Jane Doe", Email: "jane@example.org"}},
		},
		{
			"markup in name",
			`<author><name>Jane <b>Doe</b></name><title>Editor</title></author>`,
			[]gofeed.Person{{Name: "Jane Doe"}},
		},
		{
			"markup with inner spaces",
			`<author>Jane<b> Doe</b></author>`,
			[]gofeed.Person{{Name: "Jane Doe"}},
		},
		{
			"text with an email element",
			`<author>Jane Doe <email>jane@example.org</email></author>`,
			[]gofeed.Person{{Name: "Jane Doe jane@example.org"}},
		},
		{
			"name in another namespace",
			`<author><foaf:name xmlns:foaf="http://xmlns.com/foaf/0.1/">Jane Doe</foaf:name></author>`,
			[]gofeed.Person{{Name: "Jane Doe"}},
		},
		{
			"name before dc:creator",
			`<author><name>Jane Doe</name></author><dc:creator xmlns:dc="http://purl.org/dc/elements/1.1/">Staff</dc:creator>`,
			[]gofeed.Person{{Name: "Jane Doe"}},
		},
		{
			"empty name",
			`<author><name></name></author>`,
			nil,
		},
		{
			"empty name with other fields",
			`<author><name></name><title>Editor</title><company>Example</company></author>`,
			nil,
		},
		{
			"empty name with email",
			`<author><name></name><email>jane@example.org</email></author>`,
			[]gofeed.Person{{Email: "jane@example.org"}},
		},
		{
			"url",
			`<author><name>Jane Doe</name><url>https://jane.example/</url></author>`,
			[]gofeed.Person{{Name: "Jane Doe", URI: "https://jane.example/"}},
		},
		{
			"homepage",
			`<author><name>Jane Doe</name><homepage>https://jane.example/</homepage></author>`,
			[]gofeed.Person{{Name: "Jane Doe", URI: "https://jane.example/"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := gofeed.ParseString(`<rss version="2.0"><channel><title>T</title><item><title>I</title>` + tt.in + `</item></channel></rss>`)
			if err != nil {
				t.Fatal(err)
			}
			if got := f.Items[0].Authors; !slices.Equal(got, tt.want) {
				t.Errorf("item authors = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestRSSAuthorElementsNamespaces(t *testing.T) {
	const authors = `<author><name>Jane Doe</name><title>Editor</title></author><author><name>John Roe</name><email>john@example.org</email></author>`
	tests := []struct {
		name string
		in   string
		want []gofeed.Person
	}{
		{
			"RSS 1.0",
			`<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns="http://purl.org/rss/1.0/"><channel><title>T</title></channel><item><title>I</title>` + authors + `</item></rdf:RDF>`,
			[]gofeed.Person{{Name: "Jane Doe"}, {Name: "John Roe", Email: "john@example.org"}},
		},
		{
			// Translation can't tell that this namespace is native, so it
			// falls back to rss.Item.Author.
			"custom default namespace",
			`<rss version="2.0" xmlns="http://backend.userland.com/rss2"><channel><title>T</title><item><title>I</title>` + authors + `</item></channel></rss>`,
			[]gofeed.Person{{Name: "John Roe"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := gofeed.ParseString(tt.in)
			if err != nil {
				t.Fatal(err)
			}
			if got := f.Items[0].Authors; !slices.Equal(got, tt.want) {
				t.Errorf("item authors = %+v, want %+v", got, tt.want)
			}
		})
	}
}
