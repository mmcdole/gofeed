// Package xmlfeed provides XML pull-parsing, charset transcoding, XML 1.0
// sanitization, and HTML URI resolution for RSS and Atom feed parsers.
package xmlfeed

import (
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/mmcdole/gofeed/v2/ext"
	"github.com/mmcdole/gofeed/v2/internal/feed"
	"github.com/mmcdole/gofeed/v2/internal/ns"
)

// EventType identifies the kind of XML event returned by Cursor.Next.
type EventType uint8

const (
	// StartTag indicates an XML opening element tag.
	StartTag EventType = iota + 1
	// EndTag indicates an XML closing element tag.
	EndTag
	// Text indicates XML character data (including CDATA sections).
	Text
	// EndDocument indicates the end of the XML stream.
	EndDocument
)

const (
	// Common feed XML namespaces.
	Atom10Namespace   = "http://www.w3.org/2005/Atom"
	Atom03Namespace   = "http://purl.org/atom/ns#"
	RDFNamespace      = "http://www.w3.org/1999/02/22-rdf-syntax-ns#"
	RSS10Namespace    = "http://purl.org/rss/1.0/"
	RSS09Namespace    = "http://channel.netscape.com/rdf/simple/0.9/"
	RSS09AltNamespace = "http://my.netscape.com/rdf/simple/0.9/"
	XHTMLNamespace    = "http://www.w3.org/1999/xhtml"
	XMLNamespace      = "http://www.w3.org/XML/1998/namespace"
)

const xmlWhitespace = " \t\r\n"

// extURIAttrs lists attribute local names on extension elements that hold URI
// references and should resolve against the active BaseURL when non-empty.
var extURIAttrs = map[string]bool{
	"href": true,
	"src":  true,
	"uri":  true,
	"url":  true,
}

// CursorConfig configures a Cursor.
type CursorConfig struct {
	ContentType string
	BaseURL     *url.URL // fallback document base URL (e.g. HTTP request URL)
	XMLBase     *url.URL // optional explicit initial xml:base (used for sub-cursors)
	MaxDepth    int      // 0 means unlimited
}

// Cursor is a thin pull-parser cursor directly over encoding/xml.Decoder that
// tracks XML namespaces (copy-on-write), xml:base (seeded with an optional
// document BaseURL), xml:lang, and element nesting depth.
type Cursor struct {
	dec         *xml.Decoder
	docBase     *url.URL
	initXMLBase *url.URL
	nsStk       []nsScope
	xmlBaseStk  []*url.URL // explicit xml:base stack (nil entry = no xml:base in scope yet)
	langStk     []string   // inherited xml:lang stack
	depth       int
	maxDepth    int

	// Current event state.
	name  string
	space string
	attrs []xml.Attr
	text  string
}

type nsScope struct {
	byPrefix map[string]string // prefix ("" = default) -> trimmed URI
	byURI    map[string]string // trimmed URI -> most-recently-declared prefix
}

// NewCursor constructs a Cursor over a decode-first, XML-1.0-sanitized stream.
func NewCursor(r io.Reader, cfg CursorConfig) *Cursor {
	return &Cursor{
		dec:         NewXMLDecoder(r, cfg.ContentType),
		docBase:     cfg.BaseURL,
		initXMLBase: cfg.XMLBase,
		maxDepth:    cfg.MaxDepth,
	}
}

// Next advances to the next significant XML event (StartTag, EndTag, Text, or
// EndDocument), skipping comments, directives, and processing instructions and
// updating the namespace, xml:base, xml:lang, and depth stacks.
func (c *Cursor) Next() (EventType, error) {
	for {
		tok, err := c.dec.Token()
		if err != nil {
			if err == io.EOF {
				c.name, c.space, c.attrs, c.text = "", "", nil, ""
				return EndDocument, nil
			}
			return 0, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if c.maxDepth > 0 && c.depth+1 > c.maxDepth {
				return StartTag, feed.ErrMaxDepthExceeded
			}
			c.name = t.Name.Local
			c.space = t.Name.Space
			c.attrs = t.Attr
			c.text = ""
			c.depth++
			c.pushNamespaces(t.Attr)
			c.pushScope()
			return StartTag, nil
		case xml.EndElement:
			c.name = t.Name.Local
			c.space = t.Name.Space
			c.attrs = nil
			c.text = ""
			c.popScope()
			c.popNamespaces()
			if c.depth > 0 {
				c.depth--
			}
			return EndTag, nil
		case xml.CharData:
			c.name = ""
			c.space = ""
			c.attrs = nil
			c.text = string(t)
			return Text, nil
		}
	}
}

// FindRoot advances to the document's root StartTag.
func (c *Cursor) FindRoot() error {
	for {
		ev, err := c.Next()
		if err != nil {
			return err
		}
		if ev == StartTag {
			return nil
		}
		if ev == EndDocument {
			return fmt.Errorf("failed to find root element before end of document")
		}
	}
}

// Depth returns the current element nesting depth (1 at the root element).
func (c *Cursor) Depth() int { return c.depth }

// ExpectEOF reports whether no further markup or non-whitespace text remains
// before the end of the XML document.
func (c *Cursor) ExpectEOF() bool {
	for {
		ev, err := c.Next()
		if err != nil {
			return false
		}
		switch ev {
		case EndDocument:
			return true
		case Text:
			if strings.TrimSpace(c.Text()) != "" {
				return false
			}
		default:
			return false
		}
	}
}

// Name returns the current element's local name.
func (c *Cursor) Name() string { return c.name }

// Text returns the current Text event's character data.
func (c *Cursor) Text() string { return c.text }

// RawSpace returns the trimmed namespace string reported by encoding/xml.
func (c *Cursor) RawSpace() string { return strings.TrimSpace(c.space) }

// SpaceAndPrefix returns the resolved namespace URI and declared XML prefix of
// the current StartTag. Undeclared prefixes (e.g. <dc:creator> without
// xmlns:dc) are normalized to Space == "", Prefix == rawPrefix.
func (c *Cursor) SpaceAndPrefix() (space, prefix string) {
	raw := strings.TrimSpace(c.space)
	if raw == "" {
		return "", ""
	}
	if pfx, ok := c.prefixForURI(raw); ok {
		return raw, pfx
	}
	return "", raw
}

// DefaultNamespace returns the trimmed default xmlns="..." URI currently in
// scope, or "" if none is declared.
func (c *Cursor) DefaultNamespace() string {
	if len(c.nsStk) == 0 {
		return ""
	}
	return c.nsStk[len(c.nsStk)-1].byPrefix[""]
}

// Namespaces returns a map of all XML namespace prefix bindings currently in
// scope (with "" mapped to the default namespace). Callers must not mutate the
// returned map.
func (c *Cursor) Namespaces() map[string]string {
	if len(c.nsStk) == 0 {
		return nil
	}
	return c.nsStk[len(c.nsStk)-1].byPrefix
}

// InNamespace reports whether the current element's namespace matches any of
// the given namespaces, ignoring http/https scheme, case, and trailing slashes.
func (c *Cursor) InNamespace(namespaces ...string) bool {
	raw := c.RawSpace()
	if raw == "" {
		return slices.Contains(namespaces, "")
	}
	norm := ns.NormalizeURI(raw)
	for _, want := range namespaces {
		if want == "" {
			continue
		}
		if raw == want || norm == ns.NormalizeURI(want) {
			return true
		}
	}
	return false
}

// BaseURL returns the effective base URL for structured URI fields: the active
// xml:base if one is in scope, otherwise the document's fallback BaseURL.
func (c *Cursor) BaseURL() *url.URL {
	if b := c.XMLBase(); b != nil {
		return b
	}
	return c.docBase
}

// XMLBase returns the active explicit xml:base URL, or nil if no xml:base
// attribute is in scope. Used to gate inline HTML attribute rewriting.
func (c *Cursor) XMLBase() *url.URL {
	if len(c.xmlBaseStk) == 0 {
		return nil
	}
	return c.xmlBaseStk[len(c.xmlBaseStk)-1]
}

// Lang returns the current inherited xml:lang value.
func (c *Cursor) Lang() string {
	if len(c.langStk) == 0 {
		return ""
	}
	return c.langStk[len(c.langStk)-1]
}

// Attr returns the value of the first attribute matching local name
// (case-insensitive), preferring unprefixed attributes.
func (c *Cursor) Attr(name string) (string, bool) {
	var fallback string
	var found bool
	for _, a := range c.attrs {
		if isXMLNSAttr(a) {
			continue
		}
		if strings.EqualFold(a.Name.Local, name) {
			if a.Name.Space == "" {
				return a.Value, true
			}
			if !found {
				fallback = a.Value
				found = true
			}
		}
	}
	return fallback, found
}

// AttrValue returns the value of the named attribute, or "" if absent.
func (c *Cursor) AttrValue(name string) string {
	v, _ := c.Attr(name)
	return v
}

// AttrNS returns the value of the first attribute matching namespace URI (or
// undeclared prefix; "" for unprefixed) and local name.
func (c *Cursor) AttrNS(space, name string) (string, bool) {
	want := normalizeAttrSpace(space)
	wantNorm := ns.NormalizeURI(want)
	for _, a := range c.attrs {
		if !strings.EqualFold(a.Name.Local, name) {
			continue
		}
		got := normalizeAttrSpace(a.Name.Space)
		if want == "" {
			if got == "" {
				return a.Value, true
			}
			continue
		}
		if got == want || (got != "" && ns.NormalizeURI(got) == wantNorm) {
			return a.Value, true
		}
	}
	return "", false
}

func normalizeAttrSpace(space string) string {
	s := strings.TrimSpace(space)
	if strings.EqualFold(s, "xml") {
		return XMLNamespace
	}
	return s
}

// AttrURL returns the named URL attribute trimmed and resolved against BaseURL
// only when non-empty (keeping empty attributes empty).
func (c *Cursor) AttrURL(name string) string {
	v, ok := c.Attr(name)
	if !ok {
		return ""
	}
	return feed.ResolveURL(c.BaseURL(), v)
}

// AttrURI returns the named URI reference attribute trimmed and resolved
// against BaseURL, including resolving an empty reference "" to BaseURL per
// RFC 3986 §4.4 (used for Atom <link href=""/>).
func (c *Cursor) AttrURI(name string) string {
	v, ok := c.Attr(name)
	if !ok {
		return ""
	}
	return feed.ResolveRef(c.BaseURL(), v)
}

// ForEachChild iterates over direct child StartTags of the current element,
// calling fn with the lowercased local name. If fn returns nil without
// consuming the child element, ForEachChild skips it automatically so sibling
// iteration never desynchronizes. It returns after consuming the container's
// matching EndTag.
func (c *Cursor) ForEachChild(fn func(name string) error) error {
	for {
		ev, err := c.Next()
		if err != nil {
			return err
		}
		switch ev {
		case EndTag:
			return nil
		case EndDocument:
			return io.ErrUnexpectedEOF
		case StartTag:
			childDepth := c.depth
			if err := fn(strings.ToLower(c.Name())); err != nil {
				return err
			}
			if c.depth == childDepth {
				if err := c.Skip(); err != nil {
					return err
				}
			}
		}
	}
}

// Skip consumes the current StartTag element and all of its descendants,
// stopping after its matching EndTag.
func (c *Cursor) Skip() error {
	if c.depth == 0 {
		return nil
	}
	targetDepth := c.depth - 1
	for c.depth > targetDepth {
		ev, err := c.Next()
		if err != nil {
			return err
		}
		if ev == EndDocument {
			return io.ErrUnexpectedEOF
		}
	}
	return nil
}

// ReadText consumes the current element and returns its concatenated, trimmed
// character data using encoding/xml's native token stream.
func (c *Cursor) ReadText() (string, error) {
	if c.depth == 0 {
		return "", nil
	}
	var buf strings.Builder
	targetDepth := c.depth - 1
	for c.depth > targetDepth {
		ev, err := c.Next()
		if err != nil {
			return "", err
		}
		switch ev {
		case Text:
			buf.WriteString(c.Text())
		case EndDocument:
			return "", io.ErrUnexpectedEOF
		}
	}
	return strings.TrimSpace(buf.String()), nil
}

// ReadTextURL reads text from the current element and resolves it against
// BaseURL when non-empty.
func (c *Cursor) ReadTextURL() (string, error) {
	base := c.BaseURL()
	s, err := c.ReadText()
	if err != nil {
		return "", err
	}
	return feed.ResolveURL(base, s), nil
}

// ReadMarkup consumes the current element and returns its text/markup content.
//
// Fast path: when the element contains only character data (escaped HTML or
// CDATA, the 99.9% case), text is accumulated directly into a strings.Builder
// with zero intermediate node allocations. When broken feeds embed raw
// unescaped HTML tags directly as child elements, those tags are serialized
// cleanly into HTML.
func (c *Cursor) ReadMarkup() (string, error) {
	var textBuf strings.Builder
	for {
		ev, err := c.Next()
		if err != nil {
			return "", err
		}
		switch ev {
		case EndTag:
			return strings.TrimSpace(textBuf.String()), nil
		case EndDocument:
			return "", io.ErrUnexpectedEOF
		case Text:
			textBuf.WriteString(c.Text())
		case StartTag:
			// Slow path: child element encountered; serialize as HTML markup.
			var out strings.Builder
			if textBuf.Len() > 0 {
				writeEscapedHTMLText(&out, textBuf.String())
			}
			first, err := c.readMarkupElement(nil)
			if err != nil {
				return "", err
			}
			renderMarkupNode(&out, first, false)
			rest, err := c.readMarkupNodes(nil)
			if err != nil {
				return "", err
			}
			for _, n := range rest {
				renderMarkupNode(&out, n, false)
			}
			return strings.TrimSpace(out.String()), nil
		}
	}
}

// ReadXMLMarkup consumes the current element and streams its child content as
// self-contained well-formed XML (preserving xmlns declarations, emitting any
// inherited in-scope bindings referenced by the fragment, preserving element
// and attribute prefixes, xml:base, character-data escaping, and self-closing
// empty tags) per RFC 4287 §4.1.3.3 rule 4.
func (c *Cursor) ReadXMLMarkup() (string, error) {
	var buf strings.Builder
	emitted := map[string]string{}
	if err := c.writeXMLChildren(&buf, emitted); err != nil {
		return "", err
	}
	return strings.TrimSpace(buf.String()), nil
}

// ReadXHTML consumes an Atom XHTML element per RFC 4287 §3.1.1.3: walks child
// tokens, unwraps a single XHTML <div> wrapper (regardless of namespace
// prefix), resolves relative HTML URI attributes against any active xml:base,
// preserves CDATA/entity escaping, and renders empty non-void elements as
// explicit open+close tags.
func (c *Cursor) ReadXHTML() (string, error) {
	nodes, err := c.readMarkupNodes(c.XMLBase)
	if err != nil {
		return "", err
	}

	var div *markupNode
	onlyDiv := true
	for _, n := range nodes {
		if n.name == "" {
			if strings.TrimSpace(n.text) != "" {
				onlyDiv = false
				break
			}
			continue
		}
		if div == nil && strings.EqualFold(n.name, "div") && (n.space == "" || ns.CanonicalPrefix(n.space) == "xhtml") {
			div = n
		} else {
			onlyDiv = false
			break
		}
	}
	if onlyDiv && div != nil {
		nodes = div.children
	}

	var buf strings.Builder
	for _, n := range nodes {
		renderMarkupNode(&buf, n, false)
	}
	return strings.TrimSpace(buf.String()), nil
}

// ReadExtension consumes the current StartTag and returns an ordered
// ext.Element preserving namespace URI, declared prefix, attributes, trimmed
// value, and child elements.
func (c *Cursor) ReadExtension() (ext.Element, error) {
	space, prefix := c.SpaceAndPrefix()
	el := ext.Element{
		Space:  space,
		Prefix: prefix,
		Name:   c.Name(),
	}

	base := c.BaseURL()
	for _, a := range c.attrs {
		if isXMLNSAttr(a) {
			continue
		}
		val := a.Value
		if extURIAttrs[strings.ToLower(a.Name.Local)] {
			val = feed.ResolveURL(base, val)
		}
		el.Attrs = append(el.Attrs, ext.Attr{
			Space: normalizeAttrSpace(a.Name.Space),
			Name:  a.Name.Local,
			Value: val,
		})
	}

	var value strings.Builder
	for {
		ev, err := c.Next()
		if err != nil {
			return ext.Element{}, err
		}
		switch ev {
		case EndTag:
			el.Value = strings.TrimSpace(value.String())
			return el, nil
		case EndDocument:
			return ext.Element{}, io.ErrUnexpectedEOF
		case Text:
			value.WriteString(c.Text())
		case StartTag:
			child, err := c.ReadExtension()
			if err != nil {
				return ext.Element{}, err
			}
			el.Children = append(el.Children, child)
		}
	}
}

func (c *Cursor) pushScope() {
	var curXMLBase *url.URL
	if len(c.xmlBaseStk) > 0 {
		curXMLBase = c.xmlBaseStk[len(c.xmlBaseStk)-1]
	} else if c.initXMLBase != nil {
		curXMLBase = c.initXMLBase
	}
	var curLang string
	if len(c.langStk) > 0 {
		curLang = c.langStk[len(c.langStk)-1]
	}

	for _, a := range c.attrs {
		if a.Name.Space != XMLNamespace && a.Name.Space != "xml" {
			continue
		}
		switch a.Name.Local {
		case "base":
			raw := strings.Trim(a.Value, xmlWhitespace)
			parent := curXMLBase
			if parent == nil {
				parent = c.docBase
			}
			if raw == "" {
				// Empty xml:base="" refers to the parent base (if any); with no
				// parent base, leave curXMLBase nil to avoid needless HTML rewrites.
				if parent != nil {
					curXMLBase = parent
				}
				continue
			}
			if rel, err := url.Parse(raw); err == nil {
				if parent != nil && parent.Scheme != "" {
					curXMLBase = parent.ResolveReference(rel)
				} else if rel.Scheme != "" {
					// Per RFC 3986 §5.1, only an absolute URI establishes a
					// base when no parent base is in scope.
					curXMLBase = rel
				}
			}
		case "lang":
			curLang = strings.TrimSpace(a.Value)
		}
	}

	c.xmlBaseStk = append(c.xmlBaseStk, curXMLBase)
	c.langStk = append(c.langStk, curLang)
}

func (c *Cursor) popScope() {
	if len(c.xmlBaseStk) > 0 {
		c.xmlBaseStk = c.xmlBaseStk[:len(c.xmlBaseStk)-1]
	}
	if len(c.langStk) > 0 {
		c.langStk = c.langStk[:len(c.langStk)-1]
	}
}

func (c *Cursor) writeXMLChildren(buf *strings.Builder, emitted map[string]string) error {
	for {
		ev, err := c.Next()
		if err != nil {
			return err
		}
		switch ev {
		case EndTag:
			return nil
		case EndDocument:
			return io.ErrUnexpectedEOF
		case Text:
			writeEscapedHTMLText(buf, c.Text())
		case StartTag:
			if err := c.writeXMLElement(buf, emitted); err != nil {
				return err
			}
		}
	}
}

type nsDelta struct {
	pfx     string
	prev    string
	hadPrev bool
}

func (c *Cursor) writeXMLElement(buf *strings.Builder, emitted map[string]string) error {
	space, pfx := c.SpaceAndPrefix()
	qname := c.Name()
	if pfx != "" {
		qname = pfx + ":" + qname
	}
	buf.WriteByte('<')
	buf.WriteString(qname)

	var deltas []nsDelta
	record := func(p, uri string) {
		prev, had := emitted[p]
		deltas = append(deltas, nsDelta{pfx: p, prev: prev, hadPrev: had})
		emitted[p] = uri
	}
	defer func() {
		for i := len(deltas) - 1; i >= 0; i-- {
			d := deltas[i]
			if d.hadPrev {
				emitted[d.pfx] = d.prev
			} else {
				delete(emitted, d.pfx)
			}
		}
	}()

	attrs := c.attrs
	// First record any explicit xmlns declarations already present on this
	// element so we don't synthesize duplicates.
	for _, a := range attrs {
		if a.Name.Space == "xmlns" {
			record(a.Name.Local, strings.TrimSpace(a.Value))
		} else if a.Name.Space == "" && a.Name.Local == "xmlns" {
			record("", strings.TrimSpace(a.Value))
		}
	}

	// Synthesize inherited xmlns declaration for this element's own namespace
	// if it isn't already bound in the output fragment.
	if space != "" && emitted[pfx] != space {
		writeXMLNSAttr(buf, pfx, space)
		record(pfx, space)
	} else if space == "" && pfx == "" && emitted[""] != "" {
		writeXMLNSAttr(buf, "", "")
		record("", "")
	}

	// Emit attributes, synthesizing any inherited xmlns:pfx declarations
	// required by namespaced attributes.
	for _, a := range attrs {
		attrName, aSpace, aPfx := c.formatXMLAttr(a.Name)
		if aSpace != "" && aPfx != "" && aPfx != "xml" && emitted[aPfx] != aSpace {
			writeXMLNSAttr(buf, aPfx, aSpace)
			record(aPfx, aSpace)
		}
		buf.WriteByte(' ')
		buf.WriteString(attrName)
		buf.WriteString(`="`)
		writeEscapedHTMLAttr(buf, a.Value)
		buf.WriteByte('"')
	}

	// Stream children directly into buf without intermediate builders (O(N)).
	ev, err := c.Next()
	if err != nil {
		return err
	}
	if ev == EndTag {
		buf.WriteString("/>")
		return nil
	}
	buf.WriteByte('>')
	for {
		switch ev {
		case EndTag:
			buf.WriteString("</")
			buf.WriteString(qname)
			buf.WriteByte('>')
			return nil
		case EndDocument:
			return io.ErrUnexpectedEOF
		case Text:
			writeEscapedHTMLText(buf, c.Text())
		case StartTag:
			if err := c.writeXMLElement(buf, emitted); err != nil {
				return err
			}
		}
		ev, err = c.Next()
		if err != nil {
			return err
		}
	}
}

func writeXMLNSAttr(buf *strings.Builder, pfx, uri string) {
	if pfx == "" {
		buf.WriteString(` xmlns="`)
	} else {
		buf.WriteString(" xmlns:")
		buf.WriteString(pfx)
		buf.WriteString(`="`)
	}
	writeEscapedHTMLAttr(buf, uri)
	buf.WriteByte('"')
}

// formatXMLAttr returns the qualified attribute name along with its resolved
// namespace URI and prefix (if it requires an xmlns binding).
func (c *Cursor) formatXMLAttr(name xml.Name) (qname, space, pfx string) {
	s := strings.TrimSpace(name.Space)
	if s == "" {
		return name.Local, "", ""
	}
	if s == "xmlns" {
		return "xmlns:" + name.Local, "", ""
	}
	if s == XMLNamespace || s == "xml" {
		return "xml:" + name.Local, XMLNamespace, "xml"
	}
	if p, ok := c.attrPrefixForURI(s); ok {
		return p + ":" + name.Local, s, p
	}
	if !strings.ContainsAny(s, ":/") {
		// Undeclared prefix on attribute (e.g. foo:bar="1").
		return s + ":" + name.Local, "", ""
	}
	return name.Local, "", ""
}

// attrPrefixForURI finds a non-empty prefix currently bound to URI space,
// avoiding the default "" binding (which does not apply to XML attributes).
func (c *Cursor) attrPrefixForURI(space string) (string, bool) {
	if pfx, ok := c.prefixForURI(space); ok && pfx != "" {
		return pfx, true
	}
	var best string
	for pfx, uri := range c.Namespaces() {
		if pfx == "" || uri != space {
			continue
		}
		if best == "" || pfx < best {
			best = pfx
		}
	}
	return best, best != ""
}

func (c *Cursor) prefixForURI(uri string) (string, bool) {
	if len(c.nsStk) == 0 {
		return "", false
	}
	pfx, ok := c.nsStk[len(c.nsStk)-1].byURI[uri]
	return pfx, ok
}

func (c *Cursor) pushNamespaces(attrs []xml.Attr) {
	var cur nsScope
	if len(c.nsStk) > 0 {
		cur = c.nsStk[len(c.nsStk)-1]
	}

	hasDecl := false
	for _, a := range attrs {
		if isXMLNSAttr(a) {
			hasDecl = true
			break
		}
	}
	if !hasDecl {
		c.nsStk = append(c.nsStk, cur)
		return
	}

	byPrefix := maps.Clone(cur.byPrefix)
	byURI := maps.Clone(cur.byURI)
	if byPrefix == nil {
		byPrefix = make(map[string]string, 4)
		byURI = make(map[string]string, 4)
	}

	for _, a := range attrs {
		var pfx string
		switch {
		case a.Name.Space == "xmlns":
			pfx = a.Name.Local
		case a.Name.Space == "" && a.Name.Local == "xmlns":
			pfx = ""
		default:
			continue
		}
		uri := strings.TrimSpace(a.Value)
		if oldURI, had := byPrefix[pfx]; had && oldURI != uri {
			delete(byPrefix, pfx)
			if byURI[oldURI] == pfx {
				delete(byURI, oldURI)
				for p, u := range byPrefix {
					if u == oldURI {
						byURI[oldURI] = p
						break
					}
				}
			}
		}
		if uri == "" {
			delete(byPrefix, pfx)
		} else {
			byPrefix[pfx] = uri
			byURI[uri] = pfx
		}
	}

	c.nsStk = append(c.nsStk, nsScope{byPrefix: byPrefix, byURI: byURI})
}

func (c *Cursor) popNamespaces() {
	if len(c.nsStk) > 0 {
		c.nsStk = c.nsStk[:len(c.nsStk)-1]
	}
}

type markupAttr struct {
	name  string
	value string
}

type markupNode struct {
	name     string // empty for text nodes
	space    string
	attrs    []markupAttr
	text     string
	children []*markupNode
}

func (c *Cursor) readMarkupElement(baseFn func() *url.URL) (*markupNode, error) {
	var base *url.URL
	if baseFn != nil {
		base = baseFn()
	}
	elem := &markupNode{
		name:  c.Name(),
		space: c.RawSpace(),
	}
	for _, a := range c.attrs {
		if isXMLNSAttr(a) {
			continue
		}
		if (a.Name.Space == XMLNamespace || a.Name.Space == "xml") && a.Name.Local == "base" {
			continue
		}
		qname, _, aPfx := c.formatXMLAttr(a.Name)
		val := a.Value
		if base != nil && (a.Name.Space == "" || strings.EqualFold(aPfx, "xlink")) {
			val = ResolveHTMLAttr(base, elem.name, a.Name.Local, val)
		}
		elem.attrs = append(elem.attrs, markupAttr{
			name:  qname,
			value: val,
		})
	}
	children, err := c.readMarkupNodes(baseFn)
	if err != nil {
		return nil, err
	}
	elem.children = children
	return elem, nil
}

func (c *Cursor) readMarkupNodes(baseFn func() *url.URL) ([]*markupNode, error) {
	var nodes []*markupNode
	for {
		ev, err := c.Next()
		if err != nil {
			return nil, err
		}
		switch ev {
		case EndTag:
			return nodes, nil
		case EndDocument:
			return nil, io.ErrUnexpectedEOF
		case Text:
			nodes = append(nodes, &markupNode{text: c.Text()})
		case StartTag:
			elem, err := c.readMarkupElement(baseFn)
			if err != nil {
				return nil, err
			}
			nodes = append(nodes, elem)
		}
	}
}

var htmlVoidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr": true, "img": true, "input": true, "link": true, "meta": true,
	"param": true, "source": true, "track": true, "wbr": true,
}

func isHTMLRawTextElement(name string) bool {
	return strings.EqualFold(name, "script") || strings.EqualFold(name, "style")
}

func renderMarkupNode(buf *strings.Builder, n *markupNode, rawText bool) {
	if n.name == "" {
		if rawText {
			buf.WriteString(n.text)
		} else {
			writeEscapedHTMLText(buf, n.text)
		}
		return
	}
	buf.WriteByte('<')
	buf.WriteString(n.name)
	for _, a := range n.attrs {
		buf.WriteByte(' ')
		buf.WriteString(a.name)
		buf.WriteString(`="`)
		writeEscapedHTMLAttr(buf, a.value)
		buf.WriteByte('"')
	}
	buf.WriteByte('>')
	if len(n.children) == 0 && htmlVoidElements[strings.ToLower(n.name)] {
		return
	}
	childRaw := isHTMLRawTextElement(n.name)
	for _, ch := range n.children {
		renderMarkupNode(buf, ch, childRaw)
	}
	buf.WriteString("</")
	buf.WriteString(n.name)
	buf.WriteByte('>')
}

func writeEscapedHTMLText(buf *strings.Builder, s string) {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '&':
			buf.WriteString("&amp;")
		case '<':
			buf.WriteString("&lt;")
		case '>':
			buf.WriteString("&gt;")
		default:
			buf.WriteByte(s[i])
		}
	}
}

func writeEscapedHTMLAttr(buf *strings.Builder, s string) {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '&':
			buf.WriteString("&amp;")
		case '<':
			buf.WriteString("&lt;")
		case '>':
			buf.WriteString("&gt;")
		case '"':
			buf.WriteString("&quot;")
		default:
			buf.WriteByte(s[i])
		}
	}
}

func isXMLNSAttr(a xml.Attr) bool {
	return a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns")
}
