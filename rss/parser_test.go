package rss_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mmcdole/gofeed/v2/ext/dc"
	"github.com/mmcdole/gofeed/v2/ext/itunes"
	"github.com/mmcdole/gofeed/v2/rss"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/unicode"
)

func TestParser_RSS20AndExtensions(t *testing.T) {
	in := `<rss version="2.0"
		xmlns:content="http://purl.org/rss/1.0/modules/content/"
		xmlns:dc="http://purl.org/dc/elements/1.1/"
		xmlns:pod="http://www.itunes.com/dtds/podcast-1.0.dtd">
		<channel>
			<title>My Blog<!-- v2 --></title>
			<link>/blog/</link>
			<description>News</description>
			<ttl>60</ttl>
			<image>
				<url>/logo.png</url>
				<title>Logo</title>
				<link>/</link>
				<width>120</width>
				<height>40</height>
			</image>
			<pod:author>Host</pod:author>
			<channelCustom>val</channelCustom>
			<item>
				<title>Post 1</title>
				<link>/posts/1</link>
				<link>/posts/1-alt</link>
				<pubDate>Mon, 02 Jan 2006 15:04:05 -0500</pubDate>
				<guid isPermaLink="false">id-1</guid>
				<enclosure url="/ep1.mp3" length="4096" type="audio/mpeg"/>
				<content:encoded><![CDATA[<p>Body</p>]]></content:encoded>
				<dc:creator>Alice</dc:creator>
				<dc:creator>Bob</dc:creator>
				<customTag attr="x">hello</customTag>
			</item>
		</channel>
	</rss>`

	f, err := rss.Parse(strings.NewReader(in), rss.WithBaseURL("https://example.org/feed.xml"))
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	if f.Version != "2.0" || f.Title != "My Blog" || f.TTL != 60 {
		t.Errorf("feed header = %+v", f)
	}
	if f.Link != "https://example.org/blog/" {
		t.Errorf("Link = %q", f.Link)
	}
	if f.Image.URL != "https://example.org/logo.png" || f.Image.Width != 120 || f.Image.Height != 40 {
		t.Errorf("Image = %+v", f.Image)
	}
	if got := f.Extensions.Value("", "channelCustom"); got != "val" {
		t.Errorf("channelCustom = %q", got)
	}
	if it, ok := itunes.DecodeFeed(f.Extensions); !ok || it.Author != "Host" {
		t.Errorf("itunes feed = (%+v, %v)", it, ok)
	}

	if len(f.Items) != 1 {
		t.Fatalf("len(Items) = %d", len(f.Items))
	}
	it := f.Items[0]
	// First-wins for Link; all links preserved in Links.
	if it.Link != "https://example.org/posts/1" || len(it.Links) != 2 {
		t.Errorf("item links = %q / %v", it.Link, it.Links)
	}
	// Preserves original timezone offset (-0500).
	_, offset := it.PubDate.Zone()
	if offset != -5*3600 {
		t.Errorf("PubDate zone offset = %d, want -18000", offset)
	}
	if it.GUID.Value != "id-1" || it.GUID.IsPermaLink {
		t.Errorf("GUID = %+v", it.GUID)
	}
	if len(it.Enclosures) != 1 || it.Enclosures[0].URL != "https://example.org/ep1.mp3" || it.Enclosures[0].Length != 4096 {
		t.Errorf("Enclosures = %+v", it.Enclosures)
	}
	if it.Content != "<p>Body</p>" {
		t.Errorf("Content = %q", it.Content)
	}
	if d, ok := dc.Decode(it.Extensions); !ok || len(d.Creator) != 2 || d.Creator[0] != "Alice" || d.Creator[1] != "Bob" {
		t.Errorf("dc = (%+v, %v)", d, ok)
	}
	if els := it.Extensions.Find("", "customTag"); len(els) != 1 || els[0].Value != "hello" || els[0].AttrValue("attr") != "x" {
		t.Errorf("customTag = %+v", els)
	}
}

func TestParser_RDFAndCharsets(t *testing.T) {
	rdf := `<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
		<channel xmlns="http://purl.org/rss/1.0/" rdf:about="https://example.org/feed.rdf">
			<title>RDF Feed</title>
		</channel>
		<item xmlns="http://purl.org/rss/1.0/" rdf:about="https://example.org/item/1">
			<title>RDF Item</title>
		</item>
	</rdf:RDF>`
	f, err := (&rss.Parser{}).Parse(strings.NewReader(rdf))
	if err != nil {
		t.Fatalf("RDF Parse error: %v", err)
	}
	if f.Version != "1.0" || len(f.Items) != 1 || f.Items[0].GUID.Value != "https://example.org/item/1" {
		t.Errorf("RDF feed = %+v", f)
	}

	utf16Raw, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes(
		[]byte(`<?xml version="1.0" encoding="UTF-16"?><rss version="2.0"><channel><title>Café 🚀</title></channel></rss>`),
	)
	if err != nil {
		t.Fatal(err)
	}
	f2, err := (&rss.Parser{}).Parse(bytes.NewReader(utf16Raw))
	if err != nil || f2.Title != "Café 🚀" {
		t.Errorf("UTF-16 parse = (%+v, %v)", f2, err)
	}

	jpRaw, err := japanese.ISO2022JP.NewEncoder().Bytes(
		[]byte(`<?xml version="1.0" encoding="ISO-2022-JP"?><rss version="2.0"><channel><title>日本語</title></channel></rss>`),
	)
	if err != nil {
		t.Fatal(err)
	}
	f3, err := (&rss.Parser{}).Parse(bytes.NewReader(jpRaw))
	if err != nil || f3.Title != "日本語" {
		t.Errorf("ISO-2022-JP parse = (%+v, %v)", f3, err)
	}
}

func TestParser_ElementsEdgeCasesAndLimits(t *testing.T) {
	in := `<rss version="2.0" xml:lang="de" xmlns:content="https://purl.org/rss/1.0/modules/content/">
		<channel>
			<title>Full</title>
			<language></language>
			<copyright>© 2026</copyright>
			<managingEditor>ed@example.org</managingEditor>
			<webMaster>wm@example.org</webMaster>
			<generator>Gen</generator>
			<docs>https://example.org/docs</docs>
			<rating>PICS</rating>
			<pubDate>Mon, 02 Jan 2006 15:04:05 GMT</pubDate>
			<lastBuildDate>Tue, 03 Jan 2006 15:04:05 GMT</lastBuildDate>
			<category domain="https://example.org/cat">Tech</category>
			<skipHours><hour>1</hour><hour>2</hour></skipHours>
			<skipDays><day>Saturday</day></skipDays>
			<cloud domain="rpc.example.org" port="80" path="/rpc" registerProcedure="notify" protocol="xml-rpc"/>
			<textInput><title>Search</title><description>Find</description><name>q</name><link>/search</link></textInput>
			<item>
				<title>I</title>
				<author>Jane Doe &lt;jane@example.org&gt;</author>
				<comments>https://example.org/c</comments>
				<source url="">Origin</source>
				<enclosure url="" length="10" type="audio/mpeg"/>
				<guid>https://example.org/1</guid>
				<category domain="d">c1</category>
				<content:encoded>&lt;p&gt;HTTPS content&lt;/p&gt;</content:encoded>
			</item>
		</channel>
	</rss>`

	p := rss.NewParser()
	f, err := p.Parse(strings.NewReader(in), rss.WithBaseURL("https://example.org/feed.xml"))
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	// Empty <language/> must not clobber inherited xml:lang.
	if f.Language != "de" {
		t.Errorf("Language = %q, want de", f.Language)
	}
	if f.Cloud.Port != 80 || f.Cloud.Domain != "rpc.example.org" || f.TextInput.Link != "https://example.org/search" {
		t.Errorf("cloud/textInput = %+v / %+v", f.Cloud, f.TextInput)
	}
	if len(f.SkipHours) != 2 || f.SkipHours[0] != 1 || f.SkipHours[1] != 2 || len(f.SkipDays) != 1 || len(f.Categories) != 1 {
		t.Errorf("skip/cats = %v / %v / %+v", f.SkipHours, f.SkipDays, f.Categories)
	}
	it := f.Items[0]
	// Empty source URL must stay empty (never resolve to BaseURL), and an
	// enclosure with an empty URL must be skipped rather than resolving to BaseURL.
	if it.Source.URL != "" || len(it.Enclosures) != 0 {
		t.Errorf("empty URLs resolved or retained unexpectedly: source=%q encs=%+v", it.Source.URL, it.Enclosures)
	}
	if !it.GUID.IsPermaLink || it.Content != "<p>HTTPS content</p>" || it.Author != "Jane Doe <jane@example.org>" {
		t.Errorf("item = %+v", it)
	}

	// Bogus default root namespace tolerated; canonical foreign root namespace kept foreign.
	bogusNS := `<rss version="2.0" xmlns="http://bogus.example/"><channel><title>OK</title></channel></rss>`
	if fb, err := p.Parse(strings.NewReader(bogusNS)); err != nil || fb.Title != "OK" {
		t.Errorf("bogus root ns = (%+v, %v)", fb, err)
	}
	knownForeign := `<rss version="2.0" xmlns="http://www.w3.org/2005/Atom"><channel><title>x</title></channel></rss>`
	if fk, err := p.Parse(strings.NewReader(knownForeign)); err != nil || fk.Title != "" {
		t.Errorf("known foreign root ns should skip channel: %+v, %v", fk, err)
	}

	// Unknown root element fails.
	if _, err := p.Parse(strings.NewReader(`<notfeed/>`)); err == nil {
		t.Error("expected error on unknown root")
	}

	// ErrDocumentTooLarge must fire even when </rss> lands inside the overflowing chunk!
	smallDoc := `<rss version="2.0"><channel><title>1234567890</title></channel></rss>`
	pLim := rss.NewParser(rss.WithMaxDocumentSize(int64(len(smallDoc) - 1)))
	if _, err := pLim.Parse(strings.NewReader(smallDoc)); err != rss.ErrDocumentTooLarge {
		t.Errorf("oversized doc err = %v, want rss.ErrDocumentTooLarge", err)
	}

	// WithContentType decodes unlabeled ISO-8859-1 standalone.
	latin := "<rss version=\"2.0\"><channel><title>Caf\xe9</title></channel></rss>"
	fl, err := p.Parse(strings.NewReader(latin), rss.WithContentType("application/rss+xml; charset=ISO-8859-1"))
	if err != nil || fl.Title != "Café" {
		t.Errorf("WithContentType = (%+v, %v)", fl, err)
	}
}

func TestParser_HistoricalRegressionsAndOptions(t *testing.T) {
	t.Run("RSS 0.90/0.91/0.92 and RDF channel/item rdf:about", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			xml     string
			wantVer string
		}{
			{"0.90", `<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns="http://my.netscape.com/rdf/simple/0.9/"><channel><title>T</title></channel></rdf:RDF>`, "0.9"},
			{"0.91", `<rss version="0.91"><channel><title>T</title></channel></rss>`, "0.91"},
			{"0.92", `<rss version="0.92"><channel><title>T</title></channel></rss>`, "0.92"},
			{"1.0", `<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns="http://purl.org/rss/1.0/"><channel rdf:about="https://example.org/feed"><title>T</title></channel><item rdf:about="https://example.org/i/1"><title>I1</title></item><item about="not-rdf"><title>I2</title></item></rdf:RDF>`, "1.0"},
		} {
			f, err := rss.NewParser().Parse(strings.NewReader(tc.xml))
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if f.Version != tc.wantVer {
				t.Errorf("%s: Version = %q, want %q", tc.name, f.Version, tc.wantVer)
			}
			if tc.name == "1.0" {
				if len(f.Items) != 2 || f.Items[0].GUID.Value != "https://example.org/i/1" || f.Items[1].GUID.Value != "" {
					t.Errorf("issue #373 rdf:about items = %+v", f.Items)
				}
			}
		}
	})

	t.Run("issue regressions: enclosure/cloud children, bare amp, legacy entity, fragmented ext, xml:base attrs, two-digit year", func(t *testing.T) {
		in := `<rss version="2.0" xmlns:media="http://search.yahoo.com/mrss/" xmlns:dc="http://purl.org/dc/elements/1.1/">
			<channel>
				<title>Caf&eacute; &amp; Bar &copy=2; A & B</title>
				<cloud domain="rpc.example.org" port="80" path="/rpc" registerProcedure="ping" protocol="xml-rpc"><extra>ignored</extra></cloud>
				<image><url>https://example.org/i.png</url><unknown>skip</unknown></image>
				<textInput><title>S</title><unknown>skip</unknown></textInput>
				<skipHours><hour>1</hour><bad>skip</bad></skipHours>
				<skipDays><day>Monday</day><bad>skip</bad></skipDays>
				<item xml:base="https://example.org/podcast/feed.xml">
					<title>Ep</title>
					<pubDate>Mon, 02 Aug 50 12:00:00 -0000</pubDate>
					<encoded>not-content-encoded</encoded>
					<enclosure url="ep1.mp3" type="audio/mpeg"><media:title><![CDATA[<p>Nested</p>]]></media:title></enclosure>
					<source url="src.xml">Src</source>
					<dc:creator>Part 1 <!-- comment --><![CDATA[ & Part 2]]></dc:creator>
					<media:content url="cover.jpg" type="image/jpeg"/>
				</item>
			</channel>
		</rss>`

		f, err := rss.NewParser().Parse(strings.NewReader(in))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if f.Title != "Café & Bar &copy=2; A & B" {
			t.Errorf("entities/bare amp Title = %q", f.Title)
		}
		if f.Cloud.Domain != "rpc.example.org" || f.Cloud.Port != 80 {
			t.Errorf("issue #304 cloud with children = %+v", f.Cloud)
		}
		if len(f.Items) != 1 {
			t.Fatalf("len(Items) = %d", len(f.Items))
		}
		it := f.Items[0]
		// Issue #387: 50..68 -> 1950..1968
		if it.PubDate.Year() != 1950 {
			t.Errorf("issue #387 two-digit year = %d, want 1950", it.PubDate.Year())
		}
		// Issue #303: unnamespaced <encoded> stays in plain extensions, not Content.
		if it.Content != "" || it.Extensions.Value("", "encoded") != "not-content-encoded" {
			t.Errorf("issue #303 unnamespaced encoded: Content=%q custom=%q", it.Content, it.Extensions.Value("", "encoded"))
		}
		// Issue #217 & #372: enclosure with children + xml:base resolution.
		if len(it.Enclosures) != 1 || it.Enclosures[0].URL != "https://example.org/podcast/ep1.mp3" {
			t.Errorf("enclosure = %+v", it.Enclosures)
		}
		if it.Source.URL != "https://example.org/podcast/src.xml" {
			t.Errorf("source = %+v", it.Source)
		}
		// Issue #356: fragmented extension text (text + comment + CDATA).
		if got := it.Extensions.Value("dc", "creator"); got != "Part 1  & Part 2" {
			t.Errorf("fragmented dc:creator = %q", got)
		}
		// Issue #372: media:content url resolved against xml:base.
		if mc, ok := it.Extensions.First("media", "content"); !ok || mc.AttrValue("url") != "https://example.org/podcast/cover.jpg" {
			t.Errorf("media:content url = %+v", mc)
		}
	})

	t.Run("WithMaxDepth, WithDateParser, and unparseable dates", func(t *testing.T) {
		wantTime := time.Date(2026, 4, 5, 6, 7, 8, 0, time.UTC)
		p := rss.NewParser(
			rss.WithMaxDepth(12),
			rss.WithDateParser(func(s string) (time.Time, error) {
				if s == "CUSTOM" {
					return wantTime, nil
				}
				return time.Time{}, errors.New("bad date")
			}),
		)
		in := `<rss version="2.0"><channel><title>T</title><pubDate>CUSTOM</pubDate><lastBuildDate>NOPE</lastBuildDate></channel></rss>`
		f, err := p.Parse(strings.NewReader(in))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if !f.PubDate.Equal(wantTime) || f.PubDateRaw != "CUSTOM" {
			t.Errorf("PubDate = %v / %q", f.PubDate, f.PubDateRaw)
		}
		if !f.LastBuildDate.IsZero() || f.LastBuildDateRaw != "NOPE" {
			t.Errorf("unparseable LastBuildDate = %v / %q", f.LastBuildDate, f.LastBuildDateRaw)
		}

		deep := `<rss version="2.0"><channel><item>` + strings.Repeat("<a>", 20) + "x" + strings.Repeat("</a>", 20) + `</item></channel></rss>`
		if _, err := p.Parse(strings.NewReader(deep)); !errors.Is(err, rss.ErrMaxDepthExceeded) {
			t.Errorf("deep err = %v, want rss.ErrMaxDepthExceeded", err)
		}
	})

	t.Run("audit regressions: content ns without slash, link href, docs/comments xml:base, prefixed RDF version", func(t *testing.T) {
		in := `<rss version="2.0" xmlns:content="http://purl.org/rss/1.0/modules/content" xml:base="https://example.org/feeds/">
			<channel>
				<title>T</title>
				<link>https://example.org/home</link>
				<link href="alt"/>
				<docs>help</docs>
				<item>
					<title>I</title>
					<link href="post/1"/>
					<comments>post/1/comments</comments>
					<content:encoded><p>Body</p></content:encoded>
				</item>
			</channel>
		</rss>`
		f, err := rss.NewParser().Parse(strings.NewReader(in))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if f.Docs != "https://example.org/feeds/help" {
			t.Errorf("Docs = %q, want resolved URL", f.Docs)
		}
		if len(f.Links) != 2 || f.Links[1] != "https://example.org/feeds/alt" {
			t.Errorf("channel Links = %v", f.Links)
		}
		it := f.Items[0]
		if it.Link != "https://example.org/feeds/post/1" || it.Comments != "https://example.org/feeds/post/1/comments" || it.Content != "<p>Body</p>" {
			t.Errorf("item = %+v", it)
		}

		// Issue #406: prefixed RSS namespace on <rdf:RDF> with no <channel>.
		rdf := `<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns:rss="http://purl.org/rss/1.0/"><rss:item><rss:title>I</rss:title></rss:item></rdf:RDF>`
		rf, err := rss.NewParser().Parse(strings.NewReader(rdf))
		if err != nil || rf.Version != "1.0" {
			t.Errorf("prefixed RDF = (%+v, %v), want Version 1.0", rf, err)
		}

		// HTTPS RSS 1.0 default namespace on <rdf:RDF>, uppercase undeclared CONTENT:encoded, and xml:lang AttrNS.
		rdfHTTPS := `<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns="https://purl.org/rss/1.0">
			<channel><title>News</title><ex:note xmlns:ex="https://example.org/ex" xml:lang="en">hi</ex:note></channel>
			<item><title>Post</title><CONTENT:encoded><![CDATA[<p>Hi</p>]]></CONTENT:encoded></item>
		</rdf:RDF>`
		rh, err := rss.Parse(strings.NewReader(rdfHTTPS))
		if err != nil {
			t.Fatalf("HTTPS RDF Parse: %v", err)
		}
		if rh.Version != "1.0" || rh.Title != "News" || len(rh.Items) != 1 || rh.Items[0].Content != "<p>Hi</p>" {
			t.Errorf("HTTPS RDF = %+v", rh)
		}
		note, ok := rh.Extensions.First("ex", "note")
		if !ok {
			t.Fatalf("missing ex:note in %+v", rh.Extensions)
		}
		if lang, ok := note.AttrNS("http://www.w3.org/XML/1998/namespace", "lang"); !ok || lang != "en" {
			t.Errorf("ex:note AttrNS(XMLNamespace, lang) = (%q, %v)", lang, ok)
		}
	})
}

func TestParse_AuditHardening(t *testing.T) {
	// Parse(nil) returns an error instead of panicking.
	if _, err := rss.Parse(nil); err == nil || !strings.Contains(err.Error(), "rss:") {
		t.Errorf("Parse(nil) err = %v, want rss: error", err)
	}

	// Negative numbers rejected; invalid/empty duplicates don't clobber valid values;
	// trailing empty <channel/> doesn't wipe the first channel; namespaced version attr ignored;
	// Cloud attrs trimmed; skipHours/skipDays respect native namespace.
	in := `<rss xmlns:ext="urn:ext" ext:version="9" version="2.0" xml:base="https://example.org/blog/">
		<channel>
			<title>Good</title>
			<title></title>
			<description>&lt;a href="post.html"&gt;Hi&lt;/a&gt;</description>
			<ttl>60</ttl>
			<ttl>invalid</ttl>
			<ttl>-5</ttl>
			<cloud domain=" rpc.example.org " port="80" path=" /rpc " registerProcedure=" ping " protocol=" xml-rpc "/>
			<skipHours><hour>1</hour><ext:hour>2</ext:hour></skipHours>
			<skipDays><day>Sunday</day><ext:day>Monday</ext:day></skipDays>
			<image><url>logo.png</url><width>100</width><width>-10</width><height>50</height><height>bad</height></image>
			<item>
				<title>Item 1</title>
				<title></title>
				<guid>g1</guid>
				<guid></guid>
				<enclosure url="a.mp3" type="audio/mpeg" length="-100"/>
				<content:encoded xmlns:content="http://purl.org/rss/1.0/modules/content/">&lt;img src="pic.jpg"/&gt;</content:encoded>
			</item>
		</channel>
		<channel/>
	</rss>`
	f, err := rss.Parse(strings.NewReader(in))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if f.Version != "2.0" || f.Title != "Good" || f.TTL != 60 {
		t.Errorf("feed header = %+v", f)
	}
	if f.Description != `<a href="https://example.org/blog/post.html">Hi</a>` {
		t.Errorf("description xml:base = %q", f.Description)
	}
	if f.Cloud != (rss.Cloud{Domain: "rpc.example.org", Port: 80, Path: "/rpc", RegisterProcedure: "ping", Protocol: "xml-rpc"}) {
		t.Errorf("cloud = %+v", f.Cloud)
	}
	if len(f.SkipHours) != 1 || f.SkipHours[0] != 1 || len(f.SkipDays) != 1 || f.SkipDays[0] != "Sunday" {
		t.Errorf("skipHours/skipDays = %v / %v", f.SkipHours, f.SkipDays)
	}
	if f.Image.Width != 100 || f.Image.Height != 50 {
		t.Errorf("image = %+v", f.Image)
	}
	if len(f.Items) != 1 {
		t.Fatalf("len(Items) = %d, want 1", len(f.Items))
	}
	it := f.Items[0]
	if it.Title != "Item 1" || it.GUID.Value != "g1" || it.Enclosures[0].Length != 0 {
		t.Errorf("item = %+v", it)
	}
	if it.Content != `<img src="https://example.org/blog/pic.jpg"/>` {
		t.Errorf("item content xml:base = %q", it.Content)
	}

	// RSS 1.0: <channel><items><rdf:Seq> skipped (not dumped into Extensions),
	// non-ASCII rdf:about preserved verbatim via ResolveIRI even with BaseURL,
	// and channel-less RDF inherits root xml:lang and detects version from <item>.
	rdf := `<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns="http://purl.org/rss/1.0/">
		<channel>
			<title>RDF</title>
			<items><rdf:Seq><rdf:li rdf:resource="https://example.org/café/1"/></rdf:Seq></items>
		</channel>
		<item rdf:about="https://example.org/café/1"><title>Café</title></item>
	</rdf:RDF>`
	rf, err := rss.Parse(strings.NewReader(rdf), rss.WithBaseURL("https://example.org/feed.rdf"))
	if err != nil {
		t.Fatalf("RDF Parse: %v", err)
	}
	if len(rf.Extensions) != 0 {
		t.Errorf("RSS 1.0 <items> leaked into Extensions: %+v", rf.Extensions)
	}
	if rf.Items[0].GUID.Value != "https://example.org/café/1" {
		t.Errorf("rdf:about IRI mutated: %q", rf.Items[0].GUID.Value)
	}

	noChan := `<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xml:lang="de"><item xmlns="http://purl.org/rss/1.0/"><title>Hallo</title></item></rdf:RDF>`
	nf, err := rss.Parse(strings.NewReader(noChan))
	if err != nil {
		t.Fatalf("channel-less RDF Parse: %v", err)
	}
	if nf.Version != "1.0" || nf.Language != "de" || len(nf.Items) != 1 {
		t.Errorf("channel-less RDF = %+v", nf)
	}
}

func TestParseTypedAttrLinks(t *testing.T) {
	in := `<rss version="2.0" xml:base="https://example.org/blog/"><channel>
		<link rel="self" href="feed.xml"/>
		<link rel="self">https://example.org/text-fallback</link>
		<link rel="alternate" href="alt.html"/>
		<link rel="http://www.iana.org/assignments/relation/hub" href="/hub"/>
	</channel></rss>`

	f, err := rss.ParseString(in)
	if err != nil {
		t.Fatalf("ParseString: %v", err)
	}
	if f.Link != "https://example.org/text-fallback" {
		t.Errorf("Link = %q, want https://example.org/text-fallback", f.Link)
	}
	if len(f.Links) != 2 || f.Links[0] != "https://example.org/text-fallback" || f.Links[1] != "https://example.org/blog/alt.html" {
		t.Errorf("Links = %v", f.Links)
	}
	links := f.Extensions.Find("", "link")
	if len(links) != 2 {
		t.Fatalf("typed links in Extensions = %+v, want 2", links)
	}
	if links[0].AttrValue("rel") != "self" || links[0].AttrValue("href") != "https://example.org/blog/feed.xml" {
		t.Errorf("self ext link = %+v", links[0])
	}
	if links[1].AttrValue("href") != "https://example.org/hub" {
		t.Errorf("hub ext link = %+v", links[1])
	}
}

func TestParser_SkipsEmptyURLEnclosure(t *testing.T) {
	in := `<rss version="2.0"><channel><title>T</title><item>
		<title>Ep</title>
		<enclosure type="audio/mpeg" length="1234"/>
		<enclosure url="   " type="image/jpeg"/>
		<enclosure url="https://example.org/a.mp3" type="audio/mpeg" length="42"/>
	</item></channel></rss>`

	f, err := rss.ParseString(in)
	if err != nil {
		t.Fatalf("ParseString: %v", err)
	}
	if len(f.Items) != 1 || len(f.Items[0].Enclosures) != 1 {
		t.Fatalf("Enclosures = %+v, want 1", f.Items[0].Enclosures)
	}
	if f.Items[0].Enclosures[0].URL != "https://example.org/a.mp3" {
		t.Errorf("URL = %q", f.Items[0].Enclosures[0].URL)
	}
}

func TestParser_ItemAuthorElements(t *testing.T) {
	in := `<rss version="2.0"><channel><title>T</title>
		<item><author><name>Jane Doe</name><title>Editor</title></author></item>
		<item><author>Jane <b>Doe</b></author></item>
	</channel></rss>`

	f, err := rss.ParseString(in)
	if err != nil {
		t.Fatalf("ParseString: %v", err)
	}
	for i, it := range f.Items {
		if it.Author != "Jane Doe" {
			t.Errorf("item %d Author = %q, want %q", i, it.Author, "Jane Doe")
		}
	}
	author, ok := f.Items[0].Extensions.First("", "author")
	if !ok || author.Children.Value("", "title") != "Editor" {
		t.Errorf("item 0 Extensions = %+v, want the author with its title", f.Items[0].Extensions)
	}
	if len(f.Items[1].Extensions) != 0 {
		t.Errorf("item 1 Extensions = %+v, want none", f.Items[1].Extensions)
	}
}
