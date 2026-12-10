package feed

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestURLResolution(t *testing.T) {
	base := ParseBaseURL("https://example.org/a/b/feed.xml")
	if base == nil {
		t.Fatal("ParseBaseURL returned nil")
	}
	if ParseBaseURL("") != nil || ParseBaseURL("://bad") != nil || ParseBaseURL("relative/path") != nil {
		t.Error("expected nil for empty, invalid, or relative base URL")
	}

	// ResolveRef resolves "" to base (RFC 3986 §4.4); ResolveURL keeps "" empty.
	if got := ResolveRef(base, ""); got != "https://example.org/a/b/feed.xml" {
		t.Errorf("ResolveRef empty = %q", got)
	}
	if got := ResolveURL(base, ""); got != "" {
		t.Errorf("ResolveURL empty = %q, want empty", got)
	}
	if got := ResolveURL(base, "post.html"); got != "https://example.org/a/b/post.html" {
		t.Errorf("ResolveURL rel = %q", got)
	}
	if got := ResolveURL(nil, " post.html "); got != "post.html" {
		t.Errorf("ResolveURL nil base = %q", got)
	}

	// ResolveIRI preserves absolute IRIs verbatim (no percent-encoding or dot collapse).
	if got := ResolveIRI(base, "https://example.org/café/../x"); got != "https://example.org/café/../x" {
		t.Errorf("ResolveIRI abs = %q", got)
	}
	if got := ResolveIRI(base, "rel/id"); got != "https://example.org/a/b/rel/id" {
		t.Errorf("ResolveIRI rel = %q", got)
	}
}

func TestLimitedReaderBoundaries(t *testing.T) {
	payload := strings.Repeat("a", 100)

	// Exact fit succeeds.
	lr := newLimitedReader(strings.NewReader(payload), 100)
	got, err := io.ReadAll(lr)
	if err != nil || len(got) != 100 || lr.Err() != io.EOF {
		t.Fatalf("exact fit: len=%d err=%v lr.Err=%v", len(got), err, lr.Err())
	}

	// 1 byte over returns ErrDocumentTooLarge.
	lr2 := newLimitedReader(strings.NewReader(payload), 99)
	_, err = io.ReadAll(lr2)
	if !errors.Is(err, ErrDocumentTooLarge) || !errors.Is(lr2.Err(), ErrDocumentTooLarge) {
		t.Fatalf("overflow: err=%v lr.Err=%v", err, lr2.Err())
	}

	// Negative maxBytes clamps to 0 without panicking or looping.
	lr3 := newLimitedReader(strings.NewReader("x"), -5)
	_, err = io.ReadAll(lr3)
	if !errors.Is(err, ErrDocumentTooLarge) {
		t.Fatalf("negative limit err = %v, want ErrDocumentTooLarge", err)
	}

	// Zero-length read is a no-op.
	n, err := lr2.Read(nil)
	if n != 0 || err != nil {
		t.Fatalf("zero read: n=%d err=%v", n, err)
	}
}
