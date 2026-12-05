package gofeed_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return b
}

func TestDetect(t *testing.T) {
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

	tests := []struct {
		name string
		data []byte
		want gofeed.Format
	}{
		{"rss", []byte(`<rss version="2.0"><channel/></rss>`), gofeed.FormatRSS},
		{"rdf", []byte(`<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"/>`), gofeed.FormatRSS},
		{"atom", []byte(`<feed xmlns="http://www.w3.org/2005/Atom"/>`), gofeed.FormatAtom},
		{"json feed", []byte(`{"version":"https://jsonfeed.org/version/1.1","items":[]}`), gofeed.FormatJSON},
		{"json feed truncated prefix", []byte(`{"version":"https://jsonfeed.org/version/1.1","items":[{"id":"1"`), gofeed.FormatJSON},
		{"json feed bom", append([]byte{0xEF, 0xBB, 0xBF}, []byte(`{"version":"https://jsonfeed.org/version/1.1","items":[]}`)...), gofeed.FormatJSON},
		{"utf16le bom rss", mustEncode(t, unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes, rssDoc), gofeed.FormatRSS},
		{"utf16be bom atom", mustEncode(t, unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewEncoder().Bytes, atomDoc), gofeed.FormatAtom},
		{"utf16le no bom rss", mustEncode(t, unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM).NewEncoder().Bytes, rssDoc), gofeed.FormatRSS},
		{"iso-2022-jp rss", mustEncode(t, japanese.ISO2022JP.NewEncoder().Bytes, `<?xml version="1.0" encoding="ISO-2022-JP"?><rss version="2.0"><channel><title>日本語</title></channel></rss>`), gofeed.FormatRSS},
		{"arbitrary json error object", []byte(`{"error":"rate limited"}`), gofeed.FormatUnknown},
		{"package.json rejected", []byte(`{"name":"foo","version":"1.0.0"}`), gofeed.FormatUnknown},
		{"non-object items array rejected", []byte(`{"items":[1,2,3]}`), gofeed.FormatUnknown},
		{"empty json object", []byte(`{}`), gofeed.FormatUnknown},
		{"leading prose before rss", []byte(`hello <rss version="2.0"/>`), gofeed.FormatUnknown},
		{"html", []byte(`<!DOCTYPE html><html></html>`), gofeed.FormatUnknown},
		{"empty", nil, gofeed.FormatUnknown},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := gofeed.Detect(tc.data); got != tc.want {
				t.Errorf("Detect = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParse_UniversalFixtures(t *testing.T) {
	fixtures := []struct {
		file   string
		format gofeed.Format
		title  string
	}{
		{"atom03_feed.xml", gofeed.FormatAtom, "Feed Title"},
		{"atom10_feed.xml", gofeed.FormatAtom, "Feed Title"},
		{"rss_feed.xml", gofeed.FormatRSS, "Feed Title"},
		{"rss_feed_bom.xml", gofeed.FormatRSS, "Feed Title"},
		{"rss_feed_leading_spaces.xml", gofeed.FormatRSS, "Feed Title"},
		{"rdf_feed.xml", gofeed.FormatRSS, "Feed Title"},
		{"json10_feed.json", gofeed.FormatJSON, "title"},
		{"json11_feed.json", gofeed.FormatJSON, "title"},
		{"sample.json", gofeed.FormatJSON, "title"},
		{"issue_368_html_entities.xml", gofeed.FormatRSS, "Café"},
	}

	p := gofeed.NewParser()
	for _, tc := range fixtures {
		t.Run(tc.file, func(t *testing.T) {
			data := mustReadFile(t, "testdata/parser/universal/"+tc.file)
			f, err := p.Parse(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("Parse(%s): %v", tc.file, err)
			}
			if f.Format != tc.format || f.Title != tc.title {
				t.Errorf("got format=%q title=%q, want %q / %q", f.Format, f.Title, tc.format, tc.title)
			}
		})
	}

	for _, bad := range []string{"empty_feed.xml", "unknown_feed.xml", "invalid.json"} {
		t.Run(bad, func(t *testing.T) {
			data := mustReadFile(t, "testdata/parser/universal/"+bad)
			if _, err := p.Parse(bytes.NewReader(data)); err == nil {
				t.Errorf("Parse(%s): expected error, got nil", bad)
			}
		})
	}
}

func TestParse_KeepSourceAndConcurrency(t *testing.T) {
	p := gofeed.NewParser(gofeed.WithKeepSource(true))
	const rssXML = `<rss version="2.0"><channel><title>RSS</title><item><title>I</title><guid isPermaLink="false">g1</guid></item></channel></rss>`
	const atomXML = `<feed xmlns="http://www.w3.org/2005/Atom"><title>Atom</title><id>urn:uuid:1</id><updated>2026-01-01T00:00:00Z</updated></feed>`
	const jsonDoc = `{"version":"https://jsonfeed.org/version/1.1","title":"JSON","items":[]}`

	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(3)
		go func() {
			defer wg.Done()
			f, err := p.ParseString(rssXML)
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
			f, err := p.ParseString(atomXML)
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
			f, err := p.ParseString(jsonDoc)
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
	t.Run("content image scan is OFF by default and opt-in", func(t *testing.T) {
		in := `<rss version="2.0"><channel><title>T</title><item><title>I</title><description>&lt;p&gt;&lt;img src="https://example.org/pixel.gif"&gt;&lt;/p&gt;</description></item></channel></rss>`
		f, err := gofeed.ParseString(in)
		if err != nil {
			t.Fatal(err)
		}
		if f.Items[0].Image.URL != "" {
			t.Errorf("expected no scraped image by default, got %q", f.Items[0].Image.URL)
		}

		p := gofeed.NewParser(gofeed.WithContentImageScan(true))
		f2, err := p.ParseString(in)
		if err != nil {
			t.Fatal(err)
		}
		if f2.Items[0].Image.URL != "https://example.org/pixel.gif" {
			t.Errorf("opt-in image scan = %q", f2.Items[0].Image.URL)
		}
	})

	t.Run("max document size and opt-out", func(t *testing.T) {
		big := `<rss version="2.0"><channel><title>` + strings.Repeat("x", 2000) + `</title></channel></rss>`
		pSmall := gofeed.NewParser(gofeed.WithMaxDocumentSize(500))
		if _, err := pSmall.ParseString(big); !errors.Is(err, gofeed.ErrDocumentTooLarge) {
			t.Fatalf("err = %v, want ErrDocumentTooLarge", err)
		}
		pUnlimited := gofeed.NewParser(gofeed.WithMaxDocumentSize(0))
		if _, err := pUnlimited.ParseString(big); err != nil {
			t.Fatalf("unlimited parse failed: %v", err)
		}
	})

	t.Run("max depth limit", func(t *testing.T) {
		deep := `<rss version="2.0"><channel><title>t</title><item><x:a xmlns:x="urn:x">` +
			strings.Repeat("<x:a>", 40) + strings.Repeat("</x:a>", 40) +
			`</x:a></item></channel></rss>`
		p := gofeed.NewParser(gofeed.WithMaxDepth(20))
		if _, err := p.ParseString(deep); !errors.Is(err, gofeed.ErrMaxDepthExceeded) {
			t.Fatalf("err = %v, want ErrMaxDepthExceeded", err)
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
		f, err := p.ParseString(in)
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

		f, err := gofeed.ParseString(in, gofeed.WithBaseURL("https://example.org/feeds/atom.xml"))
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
		f, err := gofeed.ParseString(in)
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
		f, err := gofeed.ParseString(`<rss version="2.0"><channel><title>Minimal</title></channel></rss>`)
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
		f, err := gofeed.ParseString(in)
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

	t.Run("ParseResponse returns *HTTPError on non-2xx", func(t *testing.T) {
		resp := &http.Response{
			StatusCode: http.StatusNotFound,
			Status:     "404 Not Found",
			Body:       io.NopCloser(strings.NewReader("<html>404</html>")),
		}
		_, err := gofeed.ParseResponse(resp)
		var httpErr *gofeed.HTTPError
		if !errors.As(err, &httpErr) || httpErr.StatusCode != 404 {
			t.Fatalf("err = %v, want *HTTPError(404)", err)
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

		// Empty User-Agent option omits header.
		pNoUA := gofeed.NewParser(gofeed.WithUserAgent(""))
		if _, err := pNoUA.ParseURL(context.Background(), srv.URL+"/feed"); err != nil {
			t.Fatal(err)
		}
		if gotUA != "" {
			t.Errorf("expected empty UA, got %q", gotUA)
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

func TestParse_UTF16AndHTMLDetection(t *testing.T) {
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

	// UTF-16 HTML page reports ErrHTMLDocument.
	htmlUTF16, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes(
		[]byte(`<!DOCTYPE html><html><body>Blocked</body></html>`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gofeed.Parse(bytes.NewReader(htmlUTF16)); !errors.Is(err, gofeed.ErrHTMLDocument) {
		t.Errorf("UTF-16 HTML err = %v, want ErrHTMLDocument", err)
	}
}

// TestCorpusSmoke parses every valid RSS, Atom, and JSON Feed fixture in
// testdata/ to guard against regressions across the full historical corpus.
func TestCorpusSmoke(t *testing.T) {
	patterns := []string{
		"testdata/parser/rss/*.xml",
		"testdata/parser/atom/*.xml",
		"testdata/parser/json/*.json",
		"testdata/translator/rss/*.xml",
		"testdata/translator/atom/*.xml",
		"testdata/translator/json/*.json",
		"testdata/extensions/dublincore/*.xml",
		"testdata/extensions/itunes/*.xml",
		"testdata/extensions/media/*.xml",
	}
	p := gofeed.NewParser()
	count := 0
	for _, pat := range patterns {
		files, err := filepath.Glob(pat)
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range files {
			count++
			data := mustReadFile(t, path)
			if _, err := p.Parse(bytes.NewReader(data)); err != nil {
				t.Errorf("Parse(%s): %v", path, err)
			}
		}
	}
	if count < 500 {
		t.Fatalf("expected full corpus (>500 feeds), only parsed %d", count)
	}
}

func TestAuditRegressionsAndEdgeCases(t *testing.T) {
	t.Run("XHTML with XML prolog reports ErrHTMLDocument", func(t *testing.T) {
		doc := `<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE html><html><body>Hi</body></html>`
		if _, err := gofeed.ParseString(doc); !errors.Is(err, gofeed.ErrHTMLDocument) {
			t.Errorf("err = %v, want ErrHTMLDocument", err)
		}
	})

	t.Run("ParseResponse respects WithContentType override over broken text/html header", func(t *testing.T) {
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

	t.Run("JSON Feed honors WithContentImageScan and image attachments and filters empty tags", func(t *testing.T) {
		in := `{
			"version": "http://jsonfeed.org/version/1.1",
			"title": "J",
			"items": [
				{"id": "1", "content_html": "<p><img src=\" https://example.org/a.jpg \"></p>", "tags": ["go", "", "  "]},
				{"id": "2", "attachments": [{"url": "https://example.org/b.png", "mime_type": "IMAGE/PNG"}]}
			]
		}`
		fOff, err := gofeed.ParseString(in)
		if err != nil {
			t.Fatal(err)
		}
		if fOff.Version != "1.1" || fOff.Items[0].Image.URL != "" || fOff.Items[1].Image.URL != "https://example.org/b.png" {
			t.Errorf("default scan off: ver=%q img0=%q img1=%q", fOff.Version, fOff.Items[0].Image.URL, fOff.Items[1].Image.URL)
		}
		if len(fOff.Items[0].Categories) != 1 || fOff.Items[0].Categories[0].Term != "go" {
			t.Errorf("empty tags not filtered: %+v", fOff.Items[0].Categories)
		}

		fOn, err := gofeed.NewParser(gofeed.WithContentImageScan(true)).ParseString(in)
		if err != nil {
			t.Fatal(err)
		}
		if fOn.Items[0].Image.URL != "https://example.org/a.jpg" {
			t.Errorf("scan on img0 = %q", fOn.Items[0].Image.URL)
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
		f, err := gofeed.ParseString(in)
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

	t.Run("large malformed JSON returns *json.SyntaxError, >4KB comment and late-version JSON parse, >64KB comment fails", func(t *testing.T) {
		badJSON := `{"version":"https://jsonfeed.org/version/1.1","items":[{"id":"1","content_text":"` + strings.Repeat("x", 8192) + `"}`
		_, err := gofeed.ParseString(badJSON)
		var synErr *json.SyntaxError
		if !errors.As(err, &synErr) {
			t.Errorf("err = %v, want *json.SyntaxError", err)
		}

		// Non-feed JSON object still maps to ErrUnknownFormat.
		if _, err := gofeed.ParseString(`{"name":"pkg","version":"1.0.0"}`); !errors.Is(err, gofeed.ErrUnknownFormat) {
			t.Errorf("package.json err = %v, want ErrUnknownFormat", err)
		}

		// JSON Feed whose "version" and "items" appear after >4 KB of other keys parses cleanly.
		lateJSON := `{"description":"` + strings.Repeat("a", 8192) + `","version":"https://jsonfeed.org/version/1.1","title":"Late","items":[{"id":"1"}]}`
		if jf, err := gofeed.ParseString(lateJSON); err != nil || jf.Title != "Late" || len(jf.Items) != 1 {
			t.Errorf("late JSON feed = (%+v, %v)", jf, err)
		}

		// XML feed with an 8 KB leading license comment parses cleanly.
		commentedRSS := "<!-- " + strings.Repeat("x", 8192) + " --><rss version=\"2.0\"><channel><title>Banner</title></channel></rss>"
		if rf, err := gofeed.ParseString(commentedRSS); err != nil || rf.Title != "Banner" {
			t.Errorf("8KB commented RSS = (%+v, %v)", rf, err)
		}

		// XML feed with root beyond 64 KB bounded sniff window fails cleanly.
		farRoot := "<!-- " + strings.Repeat("x", 70*1024) + " --><rss version=\"2.0\"><channel/></rss>"
		if _, err := gofeed.ParseString(farRoot); !errors.Is(err, gofeed.ErrUnknownFormat) {
			t.Errorf("far root err = %v, want ErrUnknownFormat", err)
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
		f, err := gofeed.ParseString(in)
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

	t.Run("RSS embedded atom:summary, Atom 0.3, atom:homepage, label-only category, and channel image scan", func(t *testing.T) {
		in := `<rss version="2.0" xmlns:atom="http://purl.org/atom/ns#" xml:base="https://example.org/feeds/">
			<channel>
				<title>R</title>
				<description>&lt;p&gt;&lt;img src="https://example.org/banner.png"&gt;&lt;/p&gt;</description>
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
		f, err := gofeed.NewParser(gofeed.WithContentImageScan(true)).ParseString(in)
		if err != nil {
			t.Fatalf("ParseString: %v", err)
		}
		if f.FeedLink != "https://example.org/feeds/rss.xml" || f.Link != "https://example.org/feeds/home" {
			t.Errorf("links = %q / %q", f.Link, f.FeedLink)
		}
		if f.Image.URL != "https://example.org/banner.png" {
			t.Errorf("channel scanned image = %+v", f.Image)
		}
		if len(f.Categories) != 1 || f.Categories[0].Label != "Label Only" || f.Categories[0].Scheme != "https://example.org/feeds/cats/" {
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
		rf, err := gofeed.ParseString(rssIn)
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
		af, err := gofeed.ParseString(atomIn)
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
		jf, err := gofeed.ParseString(jfIn)
		if err != nil {
			t.Fatal(err)
		}
		if jf.Items[0].ContentType != "text/html" || jf.Items[1].ContentType != "text/plain" {
			t.Errorf("JSON contentTypes = %q, %q", jf.Items[0].ContentType, jf.Items[1].ContentType)
		}
	})

	t.Run("ParseError wraps format parse failures and HTTPError preserves Header", func(t *testing.T) {
		_, err := gofeed.ParseString(`<rss version="2.0"><channel><title>truncated`)
		var pe *gofeed.ParseError
		if !errors.As(err, &pe) || pe.Format != gofeed.FormatRSS || !strings.Contains(err.Error(), "parse rss") {
			t.Fatalf("err = %v, want *ParseError{Format: rss}", err)
		}

		resp := &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Status:     "429 Too Many Requests",
			Header:     http.Header{"Retry-After": {"120"}},
			Body:       io.NopCloser(strings.NewReader("")),
		}
		_, err = gofeed.ParseResponse(resp)
		var he *gofeed.HTTPError
		if !errors.As(err, &he) || he.Header.Get("Retry-After") != "120" {
			t.Fatalf("err = %v, want *HTTPError with Retry-After=120", err)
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

// --- Runnable Examples ---

func ExampleParseString() {
	feed, err := gofeed.ParseString(`<rss version="2.0">
		<channel>
			<title>Example Feed</title>
			<item><title>Hello World</title></item>
		</channel>
	</rss>`)
	if err != nil {
		panic(err)
	}
	fmt.Printf("%s (%s): %s\n", feed.Title, feed.Format, feed.Items[0].Title)
	// Output: Example Feed (rss): Hello World
}

func ExampleDetect() {
	format := gofeed.Detect([]byte(`<feed xmlns="http://www.w3.org/2005/Atom"><title>News</title></feed>`))
	fmt.Println(format)
	// Output: atom
}

func ExampleNewParser() {
	p := gofeed.NewParser(
		gofeed.WithMaxDocumentSize(1<<20),
		gofeed.WithKeepSource(true),
	)
	feed, err := p.Parse(
		strings.NewReader(`<rss version="2.0"><channel><title>Blog</title><link>/blog</link></channel></rss>`),
		gofeed.WithBaseURL("https://example.org/feed.xml"),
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

	feed, err := gofeed.ParseString(raw)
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
