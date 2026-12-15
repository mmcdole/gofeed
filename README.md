# gofeed

[![CI](https://github.com/mmcdole/gofeed/actions/workflows/ci.yml/badge.svg?branch=master)](https://github.com/mmcdole/gofeed/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/mmcdole/gofeed/v2.svg)](https://pkg.go.dev/github.com/mmcdole/gofeed/v2)
[![License](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

`gofeed` is a robust RSS, Atom, and JSON Feed parser for Go. It detects the feed format automatically, handles the quirks of real-world feeds, and returns a single universal `Feed` struct.

## Supported Formats

- **RSS** 0.9, 1.0 (RDF), and 2.0
- **Atom** 0.3 and 1.0
- **JSON Feed** 1.0 and 1.1

## Built for Real-World Feeds

`gofeed` handles the messy edge cases common in real-world feeds:

- **Non-standard markup & types:** handles unescaped HTML tags, HTML entities, illegal XML 1.0 control characters, undeclared namespace prefixes, and loose JSON Feed field types (like numeric IDs or stringified byte sizes).
- **Messy encodings:** detects and transcodes BOMs, UTF-16/UTF-32, XML prolog charsets, and HTTP `Content-Type` encodings (ISO-8859-1, Windows-1252, Shift-JIS, etc.) to UTF-8.
- **Inconsistent dates:** parses RFC 3339, RFC 5322, W3CDTF, and common CMS/human date formats, preserving the raw date string when a feed invents something new.
- **Relative URLs & `xml:base`:** resolves relative links, enclosures, images, and inline HTML/XHTML attributes against `xml:base` and the feed URL.
- **Safe defaults:** limits documents to 32 MiB and nesting to 128 levels across RSS, Atom, and JSON Feed.

## Install

```sh
go get github.com/mmcdole/gofeed/v2
```

## Usage

### From a URL

```go
feed, err := gofeed.ParseURL(ctx, "https://example.org/feed.xml")
if err != nil {
	log.Fatal(err)
}
fmt.Println(feed.Title)
```

### From an `http.Response`

If you want to bring your own `http.Client` (custom timeouts, headers, caching, retries, or redirect rules), fetch the feed yourself and pass the response to `ParseResponse`:

```go
resp, err := client.Do(req)
if err != nil {
	return err
}
defer resp.Body.Close()

feed, err := gofeed.ParseResponse(resp)
```

### From an `io.Reader` or String

```go
feed, err := gofeed.Parse(file)
feed, err := gofeed.ParseString(feedData)
```

### Parser Options

Create a `Parser` when you need custom size limits, nesting depth limits, or date parsing. A `Parser` is safe to share across goroutines.

```go
p := gofeed.NewParser(
	gofeed.WithMaxDocumentSize(16<<20),
	gofeed.WithMaxDepth(128),
)

feed, err := p.Parse(r,
	gofeed.WithBaseURL("https://example.org/feed.xml"),
	gofeed.WithContentType("application/rss+xml; charset=ISO-8859-1"),
	gofeed.WithKeepSource(),
)
```

`WithMaxDepth` counts the root as one level. Each XML element, JSON object, or JSON array adds a level, including those inside extensions. Zero selects the default of 128. Negative values disable the configured limit. JSON retains a safety ceiling of 10,000 levels.

Pass `WithKeepSource()` when you also want access to the underlying `*rss.Feed`, `*atom.Feed`, or `*jsonfeed.Feed` via `feed.RSS()`, `feed.Atom()`, or `feed.JSONFeed()`.

## Extensions

All namespaced XML elements and unrecognized plain tags are preserved in document order on `Feed.Extensions` and `Item.Extensions`, along with their attributes and nested children.

### Built-In Decoders

Typed decoders are included for common extensions (`ext/itunes`, `ext/media`, and `ext/dc`):

```go
import (
	"github.com/mmcdole/gofeed/v2/ext/dc"
	"github.com/mmcdole/gofeed/v2/ext/itunes"
	"github.com/mmcdole/gofeed/v2/ext/media"
)

if show, ok := itunes.DecodeFeed(feed.Extensions); ok {
	fmt.Println(show.Author, show.Image)
}
if ep, ok := itunes.DecodeItem(item.Extensions); ok {
	fmt.Println(ep.Duration, ep.Episode)
}
if m, ok := media.Decode(item.Extensions); ok {
	if img, ok := m.FirstImage(); ok {
		fmt.Println(img.URL)
	}
}
if d, ok := dc.Decode(item.Extensions); ok {
	fmt.Println(d.Creator)
}
```

### Arbitrary & Custom Extensions

For any other namespace or custom tag, query `Extensions` directly by canonical prefix, declared prefix, full namespace URI, or `""` for plain unnamespaced tags:

```go
// Single text value (e.g. <yt:videoId>...</yt:videoId>)
videoID := item.Extensions.Value("yt", "videoId")

// Elements with attributes or nested children (e.g. Podcasting 2.0)
for _, tr := range item.Extensions.Find("podcast", "transcript") {
	fmt.Println(tr.AttrValue("url"), tr.AttrValue("type"))
}

// Match by full namespace URI or plain unnamespaced tag ("")
license := feed.Extensions.Value("http://creativecommons.org/ns#", "license")
custom := item.Extensions.Value("", "myTag")
```

For JSON Feed `_`-prefixed extensions, pass `WithKeepSource()` and read them from `feed.JSONFeed()`.

## Format-Specific Parsers

If you only need one format, you can import `rss`, `atom`, or `jsonfeed` directly:

```go
rssFeed, err := rss.Parse(r)
atomFeed, err := atom.Parse(r)
jsonFeed, err := jsonfeed.Parse(r)
```

`jsonfeed` and `ext/*` depend only on the Go standard library.

## Upgrading from v1

See [MIGRATING.md](MIGRATING.md) for v1-to-v2 changes. The v1 release line is preserved on the [`v1`](https://github.com/mmcdole/gofeed/tree/v1) branch.

## Dependencies

- [golang.org/x/net](https://pkg.go.dev/golang.org/x/net) for charset detection and HTML attribute resolution
- [golang.org/x/text](https://pkg.go.dev/golang.org/x/text) for character encoding conversion

## License

This project is licensed under the [MIT License](LICENSE).

## Credits

- [cristoper](https://github.com/cristoper) for `xml:base` relative URI handling.
- [Mark Pilgrim](https://en.wikipedia.org/wiki/Mark_Pilgrim) and [Kurt McKee](http://kurtmckee.org) for Python's [Universal Feed Parser](https://github.com/kurtmckee/feedparser), which inspired `gofeed`.
- [Dan MacTough](http://blog.mact.me) for [node-feedparser](https://github.com/danmactough/node-feedparser).
- [Matt Jibson](https://mattjibson.com/) for the original date parsing inspiration from [goread](https://github.com/mjibson/goread).
- [Jim Teeuwen](https://github.com/jteeuwen) for the extension tree idea from [go-pkg-rss](https://github.com/jteeuwen/go-pkg-rss).
- [Sudhanshu Raheja](https://revolt.ist) for the original JSON Feed parser contribution.
