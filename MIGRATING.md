# Migrating from gofeed v1 to v2

`gofeed` v2 is a clean-sheet major release with a smaller API, value-based models, real-world encoding and XML resilience, and fewer dependencies (only `golang.org/x/net` and `golang.org/x/text`).

## Requirements & Module Path

- **Go version:** requires Go 1.26 or later.
- **Module path:** update imports from `github.com/mmcdole/gofeed` to `github.com/mmcdole/gofeed/v2`.
- **Subpackages:**
  - `github.com/mmcdole/gofeed/json` is now `github.com/mmcdole/gofeed/v2/jsonfeed`.
  - `github.com/mmcdole/gofeed/extensions` is replaced by `github.com/mmcdole/gofeed/v2/ext` plus on-demand decoders in `ext/dc`, `ext/itunes`, and `ext/media`.

## Parsing & HTTP Fetching

Package-level functions (`Parse`, `ParseString`, `ParseResponse`, and `ParseURL`) use a shared default parser, so you only need `NewParser` when customizing limits or date parsing.

`Parser` no longer embeds HTTP client knobs (`Client`, `UserAgent`, `AuthConfig`). `ParseURL` is a quick-start helper that always takes a `context.Context` (replacing `ParseURLWithContext`). For custom timeouts, headers, caching, retries, auth, or SSRF controls, fetch with `net/http` and pass the response to `ParseResponse`:

```go
// v1
fp := gofeed.NewParser()
fp.Client = myClient
fp.UserAgent = "MyReader/1.0"
feed, err := fp.ParseURLWithContext(url, ctx)

// v2
req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
if err != nil {
	return err
}
req.Header.Set("User-Agent", "MyReader/1.0")
resp, err := myClient.Do(req)
if err != nil {
	return err
}
defer resp.Body.Close()

feed, err := gofeed.ParseResponse(resp)
```

## Parser Options

`Parser` is immutable and safe for concurrent use. Configure it with functional options instead of mutating fields:

| v1 | v2 |
| --- | --- |
| `fp.MaxByteSize = n` (0 = unlimited) | `gofeed.NewParser(gofeed.WithMaxDocumentSize(n))` (0 = 32 MiB default, <0 = unlimited) |
| (none) | `gofeed.NewParser(gofeed.WithMaxDepth(n))` (0 = 128 default, <0 disables the configurable limit, JSON capped at 10,000) |
| (none) | `gofeed.NewParser(gofeed.WithDateParser(fn))` |
| `fp.KeepOriginalFeed = true` + `feed.OriginalFeed()` | `gofeed.Parse(r, gofeed.WithKeepSource())` + `feed.RSS()`, `feed.Atom()`, `feed.JSONFeed()` |
| (none) | `gofeed.WithBaseURL(u)`, `gofeed.WithContentType(ct)` |

`CustomTranslator` / `AtomTranslator` / `RSSTranslator` / `JSONTranslator` were removed. Use `WithKeepSource()` with `feed.RSS()`, `feed.Atom()`, or `feed.JSONFeed()`, or import the `rss`, `atom`, or `jsonfeed` packages directly.

## Universal `Feed` & `Item` Changes

Most pointer fields and pointer slices are now plain values so you do not need nil checks everywhere:

| v1 | v2 |
| --- | --- |
| `Feed.Items []*Item` | `Feed.Items []Item` |
| `Feed.Authors []*Person`, `Feed.Author *Person` | `Feed.Authors []Person` (single `Author` removed) |
| `Feed.Image *Image`, `Item.Image *Image` | `Feed.Image Image`, `Item.Image Image` (check `Image.URL != ""`) |
| `Item.Enclosures []*Enclosure` (`Length string`) | `Item.Enclosures []Enclosure` (`Length int64`) |
| `Published string`, `PublishedParsed *time.Time` | `Published time.Time`, `PublishedRaw string` |
| `Updated string`, `UpdatedParsed *time.Time` | `Updated time.Time`, `UpdatedRaw string` |
| `Item.GUID string` | `Item.ID string` (and `Feed.ID string` added) |
| `Feed.FeedType`, `Feed.FeedVersion` | `Feed.Format` (`FormatRSS`, `FormatAtom`, `FormatJSON`), `Feed.Version` |
| `Links []string` | `Links []Link` (`Href`, `Rel`, `Type`, `Title`, `Hreflang`) |
| `Categories []string` | `Categories []Category` (`Term`, `Label`, `Scheme`) |
| `Person.URL` | `Person.URI` (plus `Person.Avatar` for JSON Feed) |
| (none) | `Item.ContentType` (`"text/html"`, `"text/plain"`, `"application/xhtml+xml"`, etc.) |
| `Feed.String()`, `sort.Interface` (`Len`/`Less`/`Swap`) | Removed (`json.MarshalIndent` or `slices.SortFunc`) |

## Extensions & Custom Tags

`ITunesExt`, `DublinCoreExt`, and `Custom` maps were replaced by a single ordered `Extensions` slice (`ext.Extensions`) that preserves all namespaced elements and unrecognized plain tags with their attributes and nested children.

Decode common extensions on demand, or query any namespace/tag directly:

```go
// v1
author := feed.ITunesExt.Author
creator := item.DublinCoreExt.Creator[0]
videoID := item.Extensions["yt"]["videoId"][0].Value
custom := item.Custom["myTag"]

// v2
if show, ok := itunes.DecodeFeed(feed.Extensions); ok {
	author = show.Author
}
if d, ok := dc.Decode(item.Extensions); ok && len(d.Creator) > 0 {
	creator = d.Creator[0]
}
videoID := item.Extensions.Value("yt", "videoId")
custom := item.Extensions.Value("", "myTag")
```

## Errors

| v1 | v2 |
| --- | --- |
| `ErrFeedTypeNotDetected` | `ErrUnknownFormat` (and `ErrHTMLDocument`, which wraps `ErrUnknownFormat`) |
| `ErrResponseTooLarge` | `ErrDocumentTooLarge` (plus `ErrMaxDepthExceeded`) |
| `HTTPError` (value) | `*HTTPError` (pointer, with `URL` and `Header` fields) |
| raw parse errors | `*ParseError` (wraps underlying error and carries `Format`) |
