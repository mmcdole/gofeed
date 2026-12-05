// Package gofeed parses RSS (0.9, 1.0/RDF, 2.0), Atom (0.3, 1.0), and JSON
// Feed (1.0, 1.1) documents into a single universal Feed representation.
//
// For most callers, the package-level functions [Parse], [ParseString],
// [ParseResponse], and [ParseURL] are sufficient:
//
//	feed, err := gofeed.ParseURL(ctx, "https://example.org/feed.xml")
//
// Applications that manage their own HTTP transport (conditional GET with
// ETag/If-Modified-Since, custom headers, retries, redirect handling, or SSRF
// controls) should fetch with net/http and pass the response to [ParseResponse]:
//
//	resp, err := client.Do(req)
//	if err != nil {
//		return err
//	}
//	defer resp.Body.Close()
//	feed, err := gofeed.ParseResponse(resp)
//
// To customize parsing limits or behavior, construct a reusable, concurrency-safe
// [Parser] via [NewParser] with [Option] values, and pass per-document metadata
// ([WithBaseURL], [WithContentType]) via [ParseOption] on each call.
//
// Non-schema XML elements (both namespaced extensions and unknown plain tags)
// are preserved in document order in Feed.Extensions and Item.Extensions.
// Typed on-demand decoders live in subpackages under ext/ (ext/itunes, ext/dc,
// ext/media). Standalone format-specific parsers live in packages rss, atom,
// and jsonfeed.
package gofeed
