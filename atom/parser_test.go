package atom_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/mmcdole/gofeed/atom"
	"github.com/mmcdole/gofeed/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/encoding/unicode"
)

func TestParser_Parse(t *testing.T) {
	testutil.RunFixtures(t, "../testdata/parser/atom/*.xml", (&atom.Parser{}).Parse)
}

// Per RFC 4287 §4.2.6.1 and §4.2.2.2, valid absolute IRIs in atom:id and
// atom:category/@scheme must be preserved character-for-character when an
// xml:base is in scope, and an empty scheme must stay empty (issue #403).
func TestParser_Parse_AtomIDAndSchemePreserveAbsoluteIRIs(t *testing.T) {
	in := `<feed xmlns="http://www.w3.org/2005/Atom" xml:base="https://example.org/blog/">
		<title>Café</title>
		<id>https://example.org/café/feed</id>
		<updated>2026-01-01T00:00:00Z</updated>
		<category term="tech" scheme="https://example.org/café/tags"/>
		<category term="empty" scheme=""/>
		<entry>
			<title>Post</title>
			<id>https://example.org/a/../b</id>
			<updated>2026-01-01T00:00:00Z</updated>
		</entry>
	</feed>`

	f, err := (&atom.Parser{}).Parse(strings.NewReader(in))
	require.NoError(t, err)
	assert.Equal(t, "https://example.org/café/feed", f.ID)
	require.Len(t, f.Categories, 2)
	assert.Equal(t, "https://example.org/café/tags", f.Categories[0].Scheme)
	assert.Equal(t, "", f.Categories[1].Scheme)
	require.Len(t, f.Entries, 1)
	assert.Equal(t, "https://example.org/a/../b", f.Entries[0].ID)
}

// RFC 4287 §4.1.3.3 MIME media-type rules: text/xml stays inline XML,
// non-text/non-XML MIME types decode Base64, and MIME parameters are handled
// (issue #396).
func TestParser_Parse_AtomContentMIMETypes(t *testing.T) {
	in := `<feed xmlns="http://www.w3.org/2005/Atom" xml:base="https://example.org/">
		<title>Test</title><id>urn:uuid:1</id><updated>2026-01-01T00:00:00Z</updated>
		<entry>
			<title>1</title><id>urn:uuid:2</id><updated>2026-01-01T00:00:00Z</updated>
			<content type="text/xml"><doc>a &lt; b &amp; c</doc></content>
		</entry>
		<entry>
			<title>2</title><id>urn:uuid:3</id><updated>2026-01-01T00:00:00Z</updated>
			<content type="application/json">eyJrZXkiOiJ2YWx1ZSJ9</content>
		</entry>
		<entry>
			<title>3</title><id>urn:uuid:4</id><updated>2026-01-01T00:00:00Z</updated>
			<content type="text/html; charset=utf-8">&lt;a href="p"&gt;x&lt;/a&gt;</content>
		</entry>
		<entry>
			<title>4</title><id>urn:uuid:5</id><updated>2026-01-01T00:00:00Z</updated>
			<content type="application/pdf; name=doc.pdf">JVBERi0xLjQK</content>
		</entry>
	</feed>`

	f, err := (&atom.Parser{}).Parse(strings.NewReader(in))
	require.NoError(t, err)
	require.Len(t, f.Entries, 4)
	assert.Equal(t, "<doc>a &lt; b &amp; c</doc>", f.Entries[0].Content.Value)
	assert.Equal(t, `{"key":"value"}`, f.Entries[1].Content.Value)
	assert.Equal(t, `<a href="https://example.org/p">x</a>`, f.Entries[2].Content.Value)
	assert.Equal(t, "%PDF-1.4\n", f.Entries[3].Content.Value)
}

// RFC 4287 §3.1.1.3 XHTML constructs must unwrap prefixed <xh:div>, honor
// xml:base on <div> and descendants, keep CDATA/entity escaping intact, and
// preserve XML self-closing non-void elements (issue #397).
func TestParser_Parse_AtomXHTMLConformance(t *testing.T) {
	in := `<feed xmlns="http://www.w3.org/2005/Atom" xmlns:xh="http://www.w3.org/1999/xhtml">
		<title type="xhtml"><xh:div>Less: <xh:em>&lt;</xh:em></xh:div></title>
		<id>urn:uuid:1</id><updated>2026-01-01T00:00:00Z</updated>
		<entry>
			<title>1</title><id>urn:uuid:2</id><updated>2026-01-01T00:00:00Z</updated>
			<content type="xhtml">
				<div xmlns="http://www.w3.org/1999/xhtml" xml:base="https://example.org/blog/">
					<p><a href="post.html">Read</a></p>
				</div>
			</content>
		</entry>
		<entry>
			<title>2</title><id>urn:uuid:3</id><updated>2026-01-01T00:00:00Z</updated>
			<content type="xhtml">
				<div xmlns="http://www.w3.org/1999/xhtml"><p>5 &lt; 10 and <![CDATA[a < b]]></p></div>
			</content>
		</entry>
		<entry>
			<title>3</title><id>urn:uuid:4</id><updated>2026-01-01T00:00:00Z</updated>
			<content type="xhtml">
				<div xmlns="http://www.w3.org/1999/xhtml"><a id="top"/><p>Hello</p></div>
			</content>
		</entry>
	</feed>`

	f, err := (&atom.Parser{}).Parse(strings.NewReader(in))
	require.NoError(t, err)
	assert.Equal(t, "Less: <em>&lt;</em>", f.Title)
	require.Len(t, f.Entries, 3)
	assert.Equal(t, `<p><a href="https://example.org/blog/post.html">Read</a></p>`, f.Entries[0].Content.Value)
	assert.Equal(t, `<p>5 &lt; 10 and a &lt; b</p>`, f.Entries[1].Content.Value)
	assert.Equal(t, `<a id="top"></a><p>Hello</p>`, f.Entries[2].Content.Value)
}

// Standalone atom.Parser.Parse must handle UTF-16 feeds directly without going
// through gofeed.Parser (issue #285).
func TestParser_Parse_UTF16(t *testing.T) {
	raw, err := unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewEncoder().Bytes(
		[]byte(`<?xml version="1.0" encoding="UTF-16"?><feed xmlns="http://www.w3.org/2005/Atom"><title>日本語 🚀</title><id>urn:uuid:1</id><updated>2026-01-01T00:00:00Z</updated></feed>`),
	)
	require.NoError(t, err)
	f, err := (&atom.Parser{}).Parse(bytes.NewReader(raw))
	require.NoError(t, err)
	assert.Equal(t, "日本語 🚀", f.Title)
}

// Deeply nested XHTML inside atom:content must return an error rather than
// overflowing the stack (issue #417).
func TestParser_Parse_XHTMLMaxDepth(t *testing.T) {
	depth := 600
	in := `<feed xmlns="http://www.w3.org/2005/Atom">
		<title>t</title><id>urn:uuid:1</id><updated>2026-01-01T00:00:00Z</updated>
		<entry>
			<title>e</title><id>urn:uuid:2</id><updated>2026-01-01T00:00:00Z</updated>
			<content type="xhtml"><div xmlns="http://www.w3.org/1999/xhtml">` +
		strings.Repeat("<div>", depth) + "x" + strings.Repeat("</div>", depth) +
		`</div></content>
		</entry>
	</feed>`

	_, err := (&atom.Parser{}).Parse(strings.NewReader(in))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "maximum depth")
}
