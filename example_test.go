package gofeed_test

import (
	"fmt"
	"strings"

	"github.com/mmcdole/gofeed/v2"
	"github.com/mmcdole/gofeed/v2/ext/itunes"
	"github.com/mmcdole/gofeed/v2/ext/media"
)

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
	imgURL, _, _ := m.FirstImage()
	fmt.Println(show.Author, ep.Duration, imgURL)
	// Output: Host 1m30s https://example.org/ep1.jpg
}
