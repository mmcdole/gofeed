package xmlutil

import (
	"bytes"
	"errors"
	"io"
	"net/url"
	"strings"
	"testing"
)

func TestURLResolution(t *testing.T) {
	base := ParseBaseURL("https://example.org/a/b/feed.xml")
	if base == nil {
		t.Fatal("ParseBaseURL returned nil")
	}
	if ParseBaseURL("") != nil || ParseBaseURL("://bad") != nil {
		t.Error("expected nil for empty/invalid base URL")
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

func TestResolveHTML(t *testing.T) {
	base, _ := url.Parse("https://example.org/blog/post/")

	if got, err := ResolveHTML(nil, `<a href="x.html">x</a>`); err != nil || got != `<a href="x.html">x</a>` {
		t.Errorf("nil base = (%q, %v)", got, err)
	}

	// Preserves leading comments and <style>, resolves all HTML URI attrs, leaves malformed URIs.
	in := `<!-- note --><style>.a{}</style><p><a href="page.html">A</a><video poster="p.jpg" src="http://%zz"></video></p>`
	got, err := ResolveHTML(base, in)
	if err != nil {
		t.Fatal(err)
	}
	want := `<!-- note --><style>.a{}</style><p><a href="https://example.org/blog/post/page.html">A</a><video poster="https://example.org/blog/post/p.jpg" src="http://%zz"></video></p>`
	if got != want {
		t.Errorf("ResolveHTML:\ngot:  %s\nwant: %s", got, want)
	}

	// ResolveHTMLAttr only resolves known HTML URI attributes.
	if v := ResolveHTMLAttr(base, "href", "x"); v != "https://example.org/blog/post/x" {
		t.Errorf("ResolveHTMLAttr href = %q", v)
	}
	if v := ResolveHTMLAttr(base, "class", "x"); v != "x" {
		t.Errorf("ResolveHTMLAttr class = %q", v)
	}
}

func TestLimitedReaderBoundaries(t *testing.T) {
	payload := strings.Repeat("a", 100)

	// Exact fit succeeds.
	lr := NewLimitedReader(strings.NewReader(payload), 100)
	got, err := io.ReadAll(lr)
	if err != nil || len(got) != 100 || lr.Err() != io.EOF {
		t.Fatalf("exact fit: len=%d err=%v lr.Err=%v", len(got), err, lr.Err())
	}

	// 1 byte over returns ErrDocumentTooLarge.
	lr2 := NewLimitedReader(strings.NewReader(payload), 99)
	_, err = io.ReadAll(lr2)
	if !errors.Is(err, ErrDocumentTooLarge) || !errors.Is(lr2.Err(), ErrDocumentTooLarge) {
		t.Fatalf("overflow: err=%v lr.Err=%v", err, lr2.Err())
	}

	// Zero-length read is a no-op.
	n, err := lr2.Read(nil)
	if n != 0 || err != nil {
		t.Fatalf("zero read: n=%d err=%v", n, err)
	}
}

func TestCursor_ReadXMLMarkupAndEmptyURIs(t *testing.T) {
	// Well-formed XML preservation: xmlns, prefixes, xml:base, self-closing void tags.
	in := `<content xmlns:svg="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink">` +
		`<svg:svg xmlns:svg="http://www.w3.org/2000/svg"><svg:rect xlink:href="https://example.org"/><link href="x"/></svg:svg>` +
		`</content>`
	c := NewCursor(strings.NewReader(in), CursorConfig{MaxDepth: DefaultMaxDepth})
	if err := c.FindRoot(); err != nil {
		t.Fatal(err)
	}
	got, err := c.ReadXMLMarkup()
	if err != nil {
		t.Fatal(err)
	}
	want := `<svg:svg xmlns:svg="http://www.w3.org/2000/svg"><svg:rect xlink:href="https://example.org"/><link href="x"/></svg:svg>`
	if got != want {
		t.Errorf("ReadXMLMarkup:\ngot:  %s\nwant: %s", got, want)
	}

	// Empty url="" on extension must stay "" (not resolve to BaseURL), and empty xml:base="" without docBase must keep XMLBase nil.
	extDoc := `<root xml:base=""><media:thumbnail xmlns:media="http://search.yahoo.com/mrss/" url=""/></root>`
	c2 := NewCursor(bytes.NewReader([]byte(extDoc)), CursorConfig{BaseURL: ParseBaseURL("https://example.org/feed.xml")})
	if err := c2.FindRoot(); err != nil {
		t.Fatal(err)
	}
	err = c2.ForEachChild(func(name string) error {
		el, err := c2.ReadExtension()
		if err != nil {
			return err
		}
		if el.AttrValue("url") != "" {
			t.Errorf("empty ext url resolved to %q, want empty", el.AttrValue("url"))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	c3 := NewCursor(strings.NewReader(`<root xml:base=""/>`), CursorConfig{})
	if err := c3.FindRoot(); err != nil {
		t.Fatal(err)
	}
	if c3.XMLBase() != nil {
		t.Errorf("empty xml:base with nil docBase should keep XMLBase nil, got %v", c3.XMLBase())
	}
}
