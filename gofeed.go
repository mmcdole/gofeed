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

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/mmcdole/gofeed/v2/atom"
	"github.com/mmcdole/gofeed/v2/ext"
	"github.com/mmcdole/gofeed/v2/internal/xmlutil"
	"github.com/mmcdole/gofeed/v2/jsonfeed"
	"github.com/mmcdole/gofeed/v2/rss"
)

// Format identifies a feed's wire format.
type Format string

const (
	FormatUnknown Format = ""
	FormatRSS     Format = "rss"
	FormatAtom    Format = "atom"
	FormatJSON    Format = "json"
)

var (
	// ErrUnknownFormat is returned when input is not a recognized RSS, Atom,
	// or JSON Feed document.
	ErrUnknownFormat = errors.New("gofeed: unknown feed format")

	// ErrHTMLDocument is returned when input appears to be an HTML document
	// rather than a feed. It wraps ErrUnknownFormat so errors.Is(err,
	// ErrUnknownFormat) is also true.
	ErrHTMLDocument = fmt.Errorf("%w: got HTML document, not a feed", ErrUnknownFormat)

	// ErrDocumentTooLarge is returned when input exceeds the configured maximum
	// document size.
	ErrDocumentTooLarge = xmlutil.ErrDocumentTooLarge

	// ErrMaxDepthExceeded is returned when XML nesting exceeds the configured
	// maximum element depth.
	ErrMaxDepthExceeded = xmlutil.ErrMaxDepthExceeded
)

// HTTPError is returned by ParseResponse and ParseURL when an HTTP server
// responds with a non-2xx status code. Header contains a clone of the HTTP
// response headers (for example to inspect Retry-After on 429/503 responses).
type HTTPError struct {
	StatusCode int
	Status     string
	URL        string
	Header     http.Header
}

func (e *HTTPError) Error() string {
	if e.Status != "" {
		return fmt.Sprintf("gofeed: http error: %s", e.Status)
	}
	return fmt.Sprintf("gofeed: http error: status %d", e.StatusCode)
}

// ParseError is returned when a stream is recognized as a specific feed format
// (RSS, Atom, or JSON Feed) but fails to parse (for example due to malformed
// XML or JSON, or a truncated document).
type ParseError struct {
	Format Format
	Err    error
}

func (e *ParseError) Error() string {
	if e.Format != FormatUnknown {
		return fmt.Sprintf("gofeed: parse %s: %v", e.Format, e.Err)
	}
	return fmt.Sprintf("gofeed: parse: %v", e.Err)
}

func (e *ParseError) Unwrap() error {
	return e.Err
}

// ParseDate parses a feed date string using gofeed's built-in date parser
// (RFC 5322, RFC 3339, W3CDTF, and common feed layouts), preserving the parsed
// timezone offset. Exported so callers using WithDateParser can compose with
// the built-in parser.
func ParseDate(s string) (time.Time, error) {
	return xmlutil.ParseDate(s)
}

// Feed is the universal representation of an RSS, Atom, or JSON Feed.
//
// Text fields (Title, Description, Copyright) hold the feed's lossless decoded
// payload without HTML-escaping or stripping markup. Because syndication feeds
// are untrusted input and formats like RSS 2.0 do not declare whether fields
// contain plain text or HTML, callers rendering feed fields as HTML must
// sanitize them first.
type Feed struct {
	// ID holds the feed's identifier (Atom <id>, or JSON Feed feed_url when
	// present). Empty for RSS feeds without an explicit identifier.
	ID           string     `json:"id,omitzero"`
	Title        string     `json:"title,omitzero"`
	Description  string     `json:"description,omitzero"`
	Link         string     `json:"link,omitzero"`
	FeedLink     string     `json:"feedLink,omitzero"`
	Links        []Link     `json:"links,omitzero"`
	Updated      time.Time  `json:"updated,omitzero"`
	UpdatedRaw   string     `json:"updatedRaw,omitzero"`
	Published    time.Time  `json:"published,omitzero"`
	PublishedRaw string     `json:"publishedRaw,omitzero"`
	Authors      []Person   `json:"authors,omitzero"`
	Language     string     `json:"language,omitzero"`
	Image        Image      `json:"image,omitzero"`
	Copyright    string     `json:"copyright,omitzero"`
	Generator    string     `json:"generator,omitzero"`
	Categories   []Category `json:"categories,omitzero"`
	// Extensions holds non-schema XML elements (namespaced and plain) in
	// document order. Always nil for JSON Feeds; access JSON Feed "_"
	// extensions via WithKeepSource(true) and Feed.JSONFeed().
	Extensions ext.Extensions `json:"extensions,omitzero"`
	Items      []Item         `json:"items"`
	Format     Format         `json:"format"`
	Version    string         `json:"version,omitzero"`

	source any
}

// RSS returns the underlying *rss.Feed if this Feed was parsed from RSS with
// WithKeepSource(true).
func (f *Feed) RSS() (*rss.Feed, bool) {
	if f == nil {
		return nil, false
	}
	rf, ok := f.source.(*rss.Feed)
	return rf, ok
}

// Atom returns the underlying *atom.Feed if this Feed was parsed from Atom
// with WithKeepSource(true).
func (f *Feed) Atom() (*atom.Feed, bool) {
	if f == nil {
		return nil, false
	}
	af, ok := f.source.(*atom.Feed)
	return af, ok
}

// JSONFeed returns the underlying *jsonfeed.Feed if this Feed was parsed from
// JSON Feed with WithKeepSource(true).
func (f *Feed) JSONFeed() (*jsonfeed.Feed, bool) {
	if f == nil {
		return nil, false
	}
	jf, ok := f.source.(*jsonfeed.Feed)
	return jf, ok
}

// Item is a single entry in a Feed.
//
// ID holds the entry's explicit identifier (<guid>, rdf:about, Atom <id>, or
// JSON Feed id) and may be empty if the feed omits one. Title, Description,
// and Content hold the feed's lossless decoded payload; sanitize before
// rendering as HTML. When Content is non-empty, ContentType reports its MIME
// type as declared by the format ("text/html", "text/plain",
// "application/xhtml+xml", or an explicit Atom MIME type).
type Item struct {
	ID           string      `json:"id,omitzero"`
	Title        string      `json:"title,omitzero"`
	Description  string      `json:"description,omitzero"`
	Content      string      `json:"content,omitzero"`
	ContentType  string      `json:"contentType,omitzero"`
	Link         string      `json:"link,omitzero"`
	Links        []Link      `json:"links,omitzero"`
	Updated      time.Time   `json:"updated,omitzero"`
	UpdatedRaw   string      `json:"updatedRaw,omitzero"`
	Published    time.Time   `json:"published,omitzero"`
	PublishedRaw string      `json:"publishedRaw,omitzero"`
	Authors      []Person    `json:"authors,omitzero"`
	Image        Image       `json:"image,omitzero"`
	Categories   []Category  `json:"categories,omitzero"`
	Enclosures   []Enclosure `json:"enclosures,omitzero"`
	// Extensions holds non-schema XML elements (namespaced and plain) in
	// document order. Always nil for JSON Feeds; access JSON Feed "_"
	// extensions via WithKeepSource(true) and Feed.JSONFeed().
	Extensions ext.Extensions `json:"extensions,omitzero"`
}

// Person represents an author or contributor on a Feed or Item.
type Person struct {
	Name   string `json:"name,omitzero"`
	Email  string `json:"email,omitzero"`
	URI    string `json:"uri,omitzero"`
	Avatar string `json:"avatar,omitzero"`
}

// Image represents artwork associated with a Feed or Item.
type Image struct {
	URL    string `json:"url,omitzero"`
	Title  string `json:"title,omitzero"`
	Width  int    `json:"width,omitzero"`
	Height int    `json:"height,omitzero"`
}

// Link represents a web link associated with a Feed or Item.
type Link struct {
	Href     string `json:"href,omitzero"`
	Rel      string `json:"rel,omitzero"`
	Type     string `json:"type,omitzero"`
	Title    string `json:"title,omitzero"`
	Hreflang string `json:"hreflang,omitzero"`
}

// Category represents a category or tag on a Feed or Item.
type Category struct {
	Term   string `json:"term,omitzero"`
	Label  string `json:"label,omitzero"`
	Scheme string `json:"scheme,omitzero"` // Atom scheme or RSS domain
}

// Enclosure represents a media attachment on an Item.
type Enclosure struct {
	URL    string `json:"url,omitzero"`
	Type   string `json:"type,omitzero"`
	Length int64  `json:"length,omitzero"`
}
