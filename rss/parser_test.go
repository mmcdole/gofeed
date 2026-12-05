package rss_test

import (
	"bytes"
	"strings"
	"testing"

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

	p := rss.NewParser()
	f, err := p.Parse(strings.NewReader(in), rss.WithBaseURL("https://example.org/feed.xml"))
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
	if got := f.Extensions.CustomValue("channelCustom"); got != "val" {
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
	if els := it.Extensions.Custom("customTag"); len(els) != 1 || els[0].Value != "hello" || els[0].AttrValue("attr") != "x" {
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
