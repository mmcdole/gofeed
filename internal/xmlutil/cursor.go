package xmlutil

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"

	"github.com/mmcdole/gofeed/v2/ext"
	xpp "github.com/mmcdole/goxpp/v2"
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

// extURIAttrs lists attribute local names on extension elements that hold URI
// references and should resolve against the active BaseURL.
var extURIAttrs = map[string]bool{
	"href": true,
	"src":  true,
	"uri":  true,
	"url":  true,
}

// CursorConfig configures a Cursor.
type CursorConfig struct {
	ContentType string
	BaseURL     *url.URL
	MaxDepth    int // 0 means unlimited
}

// Cursor is a thin pull-parser cursor over goxpp/v2 that tracks xml:base
// (seeded with an optional document BaseURL), xml:lang, and element nesting
// depth without mutating goxpp's internal attribute slices.
type Cursor struct {
	p          *xpp.Parser
	docBase    *url.URL
	xmlBaseStk []*url.URL // explicit xml:base stack (nil entry = no xml:base in scope yet)
	langStk    []string   // inherited xml:lang stack
	depth      int
	maxDepth   int
}

// NewCursor constructs a Cursor over a decode-first, XML-1.0-sanitized stream.
func NewCursor(r io.Reader, cfg CursorConfig) *Cursor {
	return &Cursor{
		p:        xpp.New(NewXMLDecoder(r, cfg.ContentType)),
		docBase:  cfg.BaseURL,
		maxDepth: cfg.MaxDepth,
	}
}

// Next advances to the next significant XML event (StartTag, EndTag, Text, or
// EndDocument), updating the xml:base, xml:lang, and depth stacks.
func (c *Cursor) Next() (xpp.EventType, error) {
	ev, err := c.p.Next()
	if err != nil {
		return ev, err
	}
	switch ev {
	case xpp.StartTag:
		c.depth++
		if c.maxDepth > 0 && c.depth > c.maxDepth {
			return ev, ErrMaxDepthExceeded
		}
		c.pushScope()
	case xpp.EndTag:
		c.popScope()
		if c.depth > 0 {
			c.depth--
		}
	}
	return ev, nil
}

func (c *Cursor) pushScope() {
	var curXMLBase *url.URL
	if len(c.xmlBaseStk) > 0 {
		curXMLBase = c.xmlBaseStk[len(c.xmlBaseStk)-1]
	}
	var curLang string
	if len(c.langStk) > 0 {
		curLang = c.langStk[len(c.langStk)-1]
	}

	for _, a := range c.p.Attrs() {
		if a.Name.Space != XMLNamespace && a.Name.Space != "xml" {
			continue
		}
		switch a.Name.Local {
		case "base":
			raw := strings.Trim(a.Value, xmlWhitespace)
			if rel, err := url.Parse(raw); err == nil {
				parent := curXMLBase
				if parent == nil {
					parent = c.docBase
				}
				if parent != nil {
					curXMLBase = parent.ResolveReference(rel)
				} else {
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

// FindRoot advances to the document's root StartTag.
func (c *Cursor) FindRoot() error {
	for {
		ev, err := c.Next()
		if err != nil {
			return err
		}
		if ev == xpp.StartTag {
			return nil
		}
		if ev == xpp.EndDocument {
			return fmt.Errorf("gofeed: failed to find root element before end of document")
		}
	}
}

// Event returns the current event type.
func (c *Cursor) Event() xpp.EventType { return c.p.Event() }

// Name returns the current element's local name.
func (c *Cursor) Name() string { return c.p.Name() }

// Text returns the current Text event's character data.
func (c *Cursor) Text() string { return c.p.Text() }

// RawSpace returns the trimmed namespace string reported by encoding/xml.
func (c *Cursor) RawSpace() string { return strings.TrimSpace(c.p.Space()) }

// SpaceAndPrefix returns the resolved namespace URI and declared XML prefix of
// the current StartTag. Undeclared prefixes (e.g. <dc:creator> without
// xmlns:dc) are normalized to Space == "", Prefix == rawPrefix.
func (c *Cursor) SpaceAndPrefix() (space, prefix string) {
	raw := strings.TrimSpace(c.p.Space())
	if raw == "" {
		return "", ""
	}
	if pfx, ok := c.p.PrefixForURI(raw); ok {
		return raw, pfx
	}
	for pfx, uri := range c.p.Namespaces() {
		if strings.TrimSpace(uri) == raw {
			return raw, pfx
		}
	}
	return "", raw
}

// DefaultNamespace returns the trimmed default xmlns="..." URI currently in
// scope, or "" if none is declared.
func (c *Cursor) DefaultNamespace() string {
	return strings.TrimSpace(c.p.Namespaces()[""])
}

// InNamespace reports whether the current element's raw namespace matches any
// of the given namespaces.
func (c *Cursor) InNamespace(namespaces ...string) bool {
	return slices.Contains(namespaces, c.RawSpace())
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
	for _, a := range c.p.Attrs() {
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

// AttrNS returns the value of the first attribute matching namespace URI and
// local name.
func (c *Cursor) AttrNS(space, name string) (string, bool) {
	for _, a := range c.p.Attrs() {
		if strings.TrimSpace(a.Name.Space) == space && strings.EqualFold(a.Name.Local, name) {
			return a.Value, true
		}
	}
	return "", false
}

// AttrURI returns the named URI attribute trimmed and resolved against BaseURL.
func (c *Cursor) AttrURI(name string) string {
	v, ok := c.Attr(name)
	if !ok {
		return ""
	}
	return ResolveRef(c.BaseURL(), v)
}

// AttrIRI returns the named IRI attribute trimmed and resolved via ResolveIRI
// (preserving absolute IRIs character-for-character and keeping empty empty).
func (c *Cursor) AttrIRI(name string) string {
	v, ok := c.Attr(name)
	if !ok {
		return ""
	}
	return ResolveIRI(c.BaseURL(), v)
}

// ForEachChild iterates over direct child StartTags of the current element,
// calling fn with the lowercased local name. It returns after consuming the
// container's matching EndTag.
func (c *Cursor) ForEachChild(fn func(name string) error) error {
	for {
		ev, err := c.Next()
		if err != nil {
			return err
		}
		switch ev {
		case xpp.EndTag:
			return nil
		case xpp.EndDocument:
			return io.ErrUnexpectedEOF
		case xpp.StartTag:
			if err := fn(strings.ToLower(c.Name())); err != nil {
				return err
			}
		}
	}
}

// Skip consumes the current StartTag element and all of its descendants,
// stopping after its matching EndTag.
func (c *Cursor) Skip() error {
	targetDepth := c.depth - 1
	for c.depth > targetDepth {
		ev, err := c.Next()
		if err != nil {
			return err
		}
		if ev == xpp.EndDocument {
			return io.ErrUnexpectedEOF
		}
	}
	return nil
}

// ReadText consumes the current element and returns its concatenated, trimmed
// character data using encoding/xml's native token stream (handling comments,
// PIs, CDATA, and entities without innerxml re-parsing).
func (c *Cursor) ReadText() (string, error) {
	var buf strings.Builder
	targetDepth := c.depth - 1
	for c.depth > targetDepth {
		ev, err := c.Next()
		if err != nil {
			return "", err
		}
		switch ev {
		case xpp.Text:
			buf.WriteString(c.Text())
		case xpp.EndDocument:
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
	return ResolveURL(base, s), nil
}

// ReadTextIRI reads text from the current element and resolves it via
// ResolveIRI (preserving absolute IRIs verbatim).
func (c *Cursor) ReadTextIRI() (string, error) {
	base := c.BaseURL()
	s, err := c.ReadText()
	if err != nil {
		return "", err
	}
	return ResolveIRI(base, s), nil
}

// ReadMarkup consumes the current element and returns its text/markup content.
//
// When the element contains only character data (escaped HTML or CDATA, the
// 99.9% case), it returns the decoded character data directly with no string
// re-parsing. When broken feeds embed raw unescaped HTML/XML tags directly as
// child elements (e.g. <description><p>Hello <b>world</b></p></description>),
// those child tags are cleanly serialized into HTML.
func (c *Cursor) ReadMarkup() (string, error) {
	nodes, hasElem, err := c.readMarkupNodes(nil)
	if err != nil {
		return "", err
	}
	var buf strings.Builder
	if !hasElem {
		for _, n := range nodes {
			buf.WriteString(n.text)
		}
		return strings.TrimSpace(buf.String()), nil
	}
	for _, n := range nodes {
		renderMarkupNode(&buf, n)
	}
	return strings.TrimSpace(buf.String()), nil
}

// ReadXMLMarkup consumes the current element and serializes its child XML
// markup, always escaping special characters in character-data nodes so XML
// media types (RFC 4287 §4.1.3.3 rule 4) keep entities intact even when no
// child elements are present.
func (c *Cursor) ReadXMLMarkup() (string, error) {
	nodes, _, err := c.readMarkupNodes(nil)
	if err != nil {
		return "", err
	}
	var buf strings.Builder
	for _, n := range nodes {
		renderMarkupNode(&buf, n)
	}
	return strings.TrimSpace(buf.String()), nil
}

// ReadXHTML consumes an Atom XHTML element per RFC 4287 §3.1.1.3: walks child
// tokens, unwraps a single XHTML <div> wrapper (regardless of namespace
// prefix), resolves relative HTML URI attributes against any active xml:base,
// preserves CDATA/entity escaping, and renders empty non-void elements as
// explicit open+close tags.
func (c *Cursor) ReadXHTML() (string, error) {
	nodes, _, err := c.readMarkupNodes(c.XMLBase)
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
		if div == nil && strings.EqualFold(n.name, "div") && (n.space == XHTMLNamespace || n.space == "") {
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
		renderMarkupNode(&buf, n)
	}
	return strings.TrimSpace(buf.String()), nil
}

type markupNode struct {
	name     string // empty for text nodes
	space    string
	attrs    []xml.Attr
	text     string
	children []*markupNode
}

func (c *Cursor) readMarkupNodes(baseFn func() *url.URL) ([]*markupNode, bool, error) {
	var nodes []*markupNode
	hasElem := false
	for {
		ev, err := c.Next()
		if err != nil {
			return nil, false, err
		}
		switch ev {
		case xpp.EndTag:
			return nodes, hasElem, nil
		case xpp.EndDocument:
			return nil, false, io.ErrUnexpectedEOF
		case xpp.Text:
			nodes = append(nodes, &markupNode{text: c.Text()})
		case xpp.StartTag:
			hasElem = true
			var base *url.URL
			if baseFn != nil {
				base = baseFn()
			}
			elem := &markupNode{
				name:  c.Name(),
				space: c.RawSpace(),
			}
			for _, a := range c.p.Attrs() {
				if isXMLNSAttr(a) {
					continue
				}
				if (a.Name.Space == XMLNamespace || a.Name.Space == "xml") && a.Name.Local == "base" {
					continue
				}
				if base != nil && a.Name.Space == "" {
					a.Value = ResolveHTMLAttr(base, a.Name.Local, a.Value)
				}
				elem.attrs = append(elem.attrs, a)
			}
			children, _, err := c.readMarkupNodes(baseFn)
			if err != nil {
				return nil, false, err
			}
			elem.children = children
			nodes = append(nodes, elem)
		}
	}
}

var htmlVoidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr": true, "img": true, "input": true, "link": true, "meta": true,
	"param": true, "source": true, "track": true, "wbr": true,
}

func renderMarkupNode(buf *strings.Builder, n *markupNode) {
	if n.name == "" {
		writeEscapedHTMLText(buf, n.text)
		return
	}
	buf.WriteByte('<')
	buf.WriteString(n.name)
	for _, a := range n.attrs {
		buf.WriteByte(' ')
		buf.WriteString(a.Name.Local)
		buf.WriteString(`="`)
		writeEscapedHTMLAttr(buf, a.Value)
		buf.WriteByte('"')
	}
	buf.WriteByte('>')
	if len(n.children) == 0 && htmlVoidElements[strings.ToLower(n.name)] {
		return
	}
	for _, ch := range n.children {
		renderMarkupNode(buf, ch)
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
	for _, a := range c.p.Attrs() {
		if isXMLNSAttr(a) {
			continue
		}
		val := a.Value
		if extURIAttrs[strings.ToLower(a.Name.Local)] {
			val = ResolveRef(base, val)
		}
		el.Attrs = append(el.Attrs, ext.Attr{
			Space: strings.TrimSpace(a.Name.Space),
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
		case xpp.EndTag:
			el.Value = strings.TrimSpace(value.String())
			return el, nil
		case xpp.EndDocument:
			return ext.Element{}, io.ErrUnexpectedEOF
		case xpp.Text:
			value.WriteString(c.Text())
		case xpp.StartTag:
			child, err := c.ReadExtension()
			if err != nil {
				return ext.Element{}, err
			}
			el.Children = append(el.Children, child)
		}
	}
}

func isXMLNSAttr(a xml.Attr) bool {
	return a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns")
}
