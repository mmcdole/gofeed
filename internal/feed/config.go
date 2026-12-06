// Package feed provides format-agnostic, pure-stdlib primitives shared by the
// RSS, Atom, JSON Feed, and universal gofeed parsers: parser configuration,
// document size/depth limits, date parsing, strict decimal parsing, and
// RFC 3986 URL resolution.
package feed

import (
	"io"
	"time"
)

// ParserConfig holds shared, immutable-after-setup limit and date-parser
// configuration embedded by gofeed, rss, atom, and jsonfeed parsers.
//
// Zero values use safe defaults (DefaultMaxDocumentSize, DefaultMaxDepth,
// ParseDate). Negative limit values disable the corresponding limit.
type ParserConfig struct {
	maxBytes   int64
	maxDepth   int
	dateParser func(string) (time.Time, error)
}

// SetMaxDocumentSize configures the byte limit. 0 uses the default; negative
// values disable the limit.
func (c *ParserConfig) SetMaxDocumentSize(n int64) {
	c.maxBytes = n
}

// MaxDocumentSize returns the effective byte limit, or 0 when unlimited.
func (c *ParserConfig) MaxDocumentSize() int64 {
	if c.maxBytes < 0 {
		return 0
	}
	if c.maxBytes == 0 {
		return DefaultMaxDocumentSize
	}
	return c.maxBytes
}

// SetMaxDepth configures the XML element nesting depth limit. 0 uses the
// default; negative values disable the limit.
func (c *ParserConfig) SetMaxDepth(n int) {
	c.maxDepth = n
}

// MaxDepth returns the effective XML nesting depth limit, or 0 when unlimited.
func (c *ParserConfig) MaxDepth() int {
	if c.maxDepth < 0 {
		return 0
	}
	if c.maxDepth == 0 {
		return DefaultMaxDepth
	}
	return c.maxDepth
}

// RawMaxDepth returns the un-normalized depth setting (0 = default, <0 =
// unlimited, >0 = explicit limit) for forwarding between parent and child
// parsers.
func (c *ParserConfig) RawMaxDepth() int {
	return c.maxDepth
}

// SetDateParser configures an optional custom date parser.
func (c *ParserConfig) SetDateParser(fn func(string) (time.Time, error)) {
	c.dateParser = fn
}

// DateParser returns the configured custom date parser, or nil for the default.
func (c *ParserConfig) DateParser() func(string) (time.Time, error) {
	return c.dateParser
}

// WrapReader wraps r in a LimitedReader when a positive document size limit is
// active; otherwise returns (r, nil).
func (c *ParserConfig) WrapReader(r io.Reader) (io.Reader, *LimitedReader) {
	if lim := c.MaxDocumentSize(); lim > 0 {
		lr := NewLimitedReader(r, lim)
		return lr, lr
	}
	return r, nil
}

// ParseDate parses raw using the configured date parser (or feed.ParseDate by
// default), returning the zero time on empty input or parse error.
func (c *ParserConfig) ParseDate(raw string) time.Time {
	if raw == "" {
		return time.Time{}
	}
	fn := c.dateParser
	if fn == nil {
		fn = ParseDate
	}
	t, err := fn(raw)
	if err != nil {
		return time.Time{}
	}
	return t
}
