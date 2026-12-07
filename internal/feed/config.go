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
	MaxBytes   int64
	MaxDepth   int
	DateParser func(string) (time.Time, error)
}

func (c *ParserConfig) maxDocumentSize() int64 {
	if c.MaxBytes < 0 {
		return 0
	}
	if c.MaxBytes == 0 {
		return DefaultMaxDocumentSize
	}
	return c.MaxBytes
}

// DepthLimit returns the effective XML nesting depth limit, or 0 when unlimited.
func (c *ParserConfig) DepthLimit() int {
	if c.MaxDepth < 0 {
		return 0
	}
	if c.MaxDepth == 0 {
		return DefaultMaxDepth
	}
	return c.MaxDepth
}

// WrapReader wraps r in a LimitedReader when a positive document size limit is
// active; otherwise returns (r, nil).
func (c *ParserConfig) WrapReader(r io.Reader) (io.Reader, *LimitedReader) {
	if lim := c.maxDocumentSize(); lim > 0 {
		lr := newLimitedReader(r, lim)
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
	fn := c.DateParser
	if fn == nil {
		fn = ParseDate
	}
	t, err := fn(raw)
	if err != nil {
		return time.Time{}
	}
	return t
}
