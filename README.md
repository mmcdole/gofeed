# gofeed v2

[![CI](https://github.com/mmcdole/gofeed/actions/workflows/ci.yml/badge.svg)](https://github.com/mmcdole/gofeed/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/mmcdole/gofeed/v2.svg)](https://pkg.go.dev/github.com/mmcdole/gofeed/v2)

`gofeed/v2` parses **RSS** (0.9, 1.0/RDF, 2.0), **Atom** (0.3, 1.0), and **JSON Feed** (1.0, 1.1) documents into a single universal `gofeed.Feed` representation — accurate on valid feeds, resilient on messy real-world feeds, with minimal dependencies.

> **Branch note:** `v2` is active development for `github.com/mmcdole/gofeed/v2`. For the stable `v1` release, see the `master` branch.

## Install

```sh
go get github.com/mmcdole/gofeed/v2
```

## Quick Start

```go
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/mmcdole/gofeed/v2"
)

func main() {
	feed, err := gofeed.ParseURL(context.Background(), "https://example.org/feed.xml")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(feed.Title, feed.Format, len(feed.Items))
}
```

### Using Your Own `net/http` Client (`ParseResponse`)

For production crawlers and aggregators that manage their own `ETag`/`If-Modified-Since`, redirects, retries, or SSRF guards, pass `*http.Response` directly to `ParseResponse`:

```go
resp, err := myClient.Do(req)
if err != nil {
	return err
}
defer resp.Body.Close()

feed, err := gofeed.ParseResponse(resp)
```

`ParseResponse` reads from `resp.Body` (without closing it), returns `*gofeed.HTTPError` for non-2xx statuses, and automatically picks up `Content-Type` (charset) and `resp.Request.URL` (fallback base URL).

### Configuring an Immutable, Concurrency-Safe `Parser`

```go
p := gofeed.NewParser(
	gofeed.WithMaxDocumentSize(16<<20), // 0 = default (32 MiB), <0 = unlimited
	gofeed.WithMaxDepth(128),           // 0 = default (128), <0 = unlimited
)

// Safe to share across goroutines; pass per-document options via ParseOption:
feed, err := p.Parse(r,
	gofeed.WithBaseURL("https://example.org/feed.xml"),
	gofeed.WithContentType("application/rss+xml; charset=ISO-8859-1"),
	gofeed.WithKeepSource(),
)
```

### Extensions & On-Demand Typed Decoders

All non-schema XML elements (both namespaced extensions and unknown plain elements) are preserved in document order in `Feed.Extensions` and `Item.Extensions`. For JSON Feed `_`-prefixed extensions, pass `WithKeepSource()` and read them from `feed.JSONFeed()`. Decode popular XML namespaces on demand:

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
	fmt.Println(ep.Duration, ep.Season, ep.Episode)
}
if m, ok := media.Decode(item.Extensions); ok {
	if img, ok := m.FirstImage(); ok {
		fmt.Println(img.URL, img.Width, img.Height)
	}
}
if d, ok := dc.Decode(item.Extensions); ok {
	fmt.Println(d.Creator)
}

// Or query any namespace URI, canonical prefix, declared prefix, or plain tag (""):
custom := item.Extensions.Value("", "myTag")
```

### Packages

- `github.com/mmcdole/gofeed/v2` — universal `Feed`/`Item` model, `Parser`, `Parse*`, `ParseDate`
- `github.com/mmcdole/gofeed/v2/rss` — standalone RSS 0.9 / 1.0 (RDF) / 2.0 parser
- `github.com/mmcdole/gofeed/v2/atom` — standalone Atom 0.3 / 1.0 parser
- `github.com/mmcdole/gofeed/v2/jsonfeed` — standalone JSON Feed 1.0 / 1.1 parser
- `github.com/mmcdole/gofeed/v2/ext` (+ `ext/itunes`, `ext/dc`, `ext/media`) — ordered extension tree & on-demand decoders
