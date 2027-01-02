// Package xmlfeed provides XML pull-parsing, charset transcoding, XML 1.0
// sanitization, and HTML/XHTML markup handling for RSS and Atom feed parsers.
package xmlfeed

import (
	"encoding/xml"
	"fmt"
	"io"
	"iter"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/mmcdole/gofeed/v2/ext"
	"github.com/mmcdole/gofeed/v2/internal/feed"
	"github.com/mmcdole/gofeed/v2/internal/ns"
)

// Cursor is a thin pull-parser cursor directly over encoding/xml.Decoder that
// tracks XML namespaces (copy-on-write), xml:base (seeded with an optional
// document BaseURL), xml:lang, xml:space, and element nesting depth.
type Cursor struct {
	dec      *xml.Decoder
	docBase  *url.URL
	nsStk    []nsScope
	scopes   []xmlScope
	depth    int
	maxDepth int

	// Current event state.
	name  string
	space string
	attrs []xml.Attr
	text  []byte // valid only until the next call to next
}

// XML attributes inherited together when entering a child element.
type xmlScope struct {
	base          *url.URL
	lang          string
	preserveSpace bool
}

// CursorConfig configures a Cursor.
type CursorConfig struct {
	ContentType string
	BaseURL     *url.URL // fallback document base URL (e.g. HTTP request URL)
	MaxDepth    int      // 0 means unlimited
}

// eventType identifies the kind of XML event returned by Cursor.next.
type eventType uint8

const (
	evStartTag eventType = iota + 1
	evEndTag
	evText
	evEndDocument
)

type nsScope struct {
	byPrefix map[string]string // prefix ("" = default) -> trimmed URI
	byURI    map[string]string // trimmed URI -> most-recently-declared prefix
}

const xmlWhitespace = " \t\r\n"

// extURIAttrs lists attribute local names on extension elements that hold URI
// references and should resolve against the active BaseURL when non-empty.
var extURIAttrs = map[string]bool{
	"href": true,
	"src":  true,
	"uri":  true,
	"url":  true,
}

// NewCursor constructs a Cursor over a decode-first, XML-1.0-sanitized stream.
func NewCursor(r io.Reader, cfg CursorConfig) *Cursor {
	return &Cursor{
		dec:      NewXMLDecoder(r, cfg.ContentType),
		docBase:  cfg.BaseURL,
		maxDepth: cfg.MaxDepth,
	}
}

// next advances to the next significant XML event (evStartTag, evEndTag,
// evText, or evEndDocument), skipping comments, directives, and processing
// instructions and updating the namespace, inherited XML attribute, and depth stacks.
func (c *Cursor) next() (eventType, error) {
	for {
		tok, err := c.dec.Token()
		if err != nil {
			if err == io.EOF {
				c.name, c.space, c.attrs, c.text = "", "", nil, nil
				return evEndDocument, nil
			}
			return 0, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if c.maxDepth > 0 && c.depth+1 > c.maxDepth {
				return evStartTag, feed.ErrMaxDepthExceeded
			}
			c.name = t.Name.Local
			c.space = t.Name.Space
			c.attrs = t.Attr
			c.text = nil
			c.depth++
			c.pushNamespaces(t.Attr)
			c.pushScope()
			return evStartTag, nil
		case xml.EndElement:
			c.name = t.Name.Local
			c.space = t.Name.Space
			c.attrs = nil
			c.text = nil
			c.popScope()
			c.popNamespaces()
			if c.depth > 0 {
				c.depth--
			}
			return evEndTag, nil
		case xml.CharData:
			c.name = ""
			c.space = ""
			c.attrs = nil
			c.text = t
			return evText, nil
		}
	}
}

// FindRoot advances to the document's root start tag.
func (c *Cursor) FindRoot() error {
	for {
		ev, err := c.next()
		if err != nil {
			return err
		}
		if ev == evStartTag {
			return nil
		}
		if ev == evEndDocument {
			return fmt.Errorf("failed to find root element before end of document")
		}
	}
}

// Name returns the current element's local name.
func (c *Cursor) Name() string { return c.name }

// RawSpace returns the trimmed namespace string reported by encoding/xml.
func (c *Cursor) RawSpace() string { return strings.TrimSpace(c.space) }

// SpaceAndPrefix returns the resolved namespace URI and declared XML prefix of
// the current element. Undeclared prefixes (e.g. <dc:creator> without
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

func (c *Cursor) namespaces() map[string]string {
	if len(c.nsStk) == 0 {
		return nil
	}
	return c.nsStk[len(c.nsStk)-1].byPrefix
}

// NamespaceURIs iterates over all XML namespace URIs currently in scope.
func (c *Cursor) NamespaceURIs() iter.Seq[string] {
	return func(yield func(string) bool) {
		for _, uri := range c.namespaces() {
			if !yield(uri) {
				return
			}
		}
	}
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
	return c.scope().base
}

// Lang returns the current inherited xml:lang value.
func (c *Cursor) Lang() string {
	return c.scope().lang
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

// AttrValue returns the trimmed value of the named attribute, or "" if absent.
// Use Attr when raw untrimmed whitespace or presence detection is needed.
func (c *Cursor) AttrValue(name string) string {
	v, _ := c.Attr(name)
	return strings.TrimSpace(v)
}

// AttrNS returns the value of the first attribute matching namespace URI (or
// undeclared prefix; "" for unprefixed) and local name.
func (c *Cursor) AttrNS(space, name string) (string, bool) {
	want := ns.NormalizeXMLSpace(space)
	wantNorm := ns.NormalizeURI(want)
	for _, a := range c.attrs {
		if !strings.EqualFold(a.Name.Local, name) {
			continue
		}
		got := ns.NormalizeXMLSpace(a.Name.Space)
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

// ForEachChild iterates over direct child start tags of the current element,
// calling fn with the lowercased local name. If fn returns nil without
// consuming the child element, ForEachChild skips it automatically so sibling
// iteration never desynchronizes. It returns after consuming the container's
// matching end tag.
func (c *Cursor) ForEachChild(fn func(name string) error) error {
	for {
		ev, err := c.next()
		if err != nil {
			return err
		}
		switch ev {
		case evEndTag:
			return nil
		case evEndDocument:
			return io.ErrUnexpectedEOF
		case evStartTag:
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

// Skip consumes the current start tag element and all of its descendants,
// stopping after its matching end tag.
func (c *Cursor) Skip() error {
	if c.depth == 0 {
		return nil
	}
	targetDepth := c.depth - 1
	for c.depth > targetDepth {
		ev, err := c.next()
		if err != nil {
			return err
		}
		if ev == evEndDocument {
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
		ev, err := c.next()
		if err != nil {
			return "", err
		}
		switch ev {
		case evText:
			buf.Write(c.text)
		case evEndDocument:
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

// ReadExtension consumes the current element and returns an ordered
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
			Space: ns.NormalizeXMLSpace(a.Name.Space),
			Name:  a.Name.Local,
			Value: val,
		})
	}

	var value strings.Builder
	var childOffsets []int
	for {
		ev, err := c.next()
		if err != nil {
			return ext.Element{}, err
		}
		switch ev {
		case evEndTag:
			raw := value.String()
			el.Value = strings.TrimSpace(raw)
			if raw != el.Value || (len(el.Children) > 0 && raw != "") {
				segments := make([]string, len(el.Children)+1)
				prev := 0
				for i, off := range childOffsets {
					segments[i] = raw[prev:off]
					prev = off
				}
				segments[len(el.Children)] = raw[prev:]
				el.Text = segments
			}
			return el, nil
		case evEndDocument:
			return ext.Element{}, io.ErrUnexpectedEOF
		case evText:
			value.Write(c.text)
		case evStartTag:
			off := value.Len()
			child, err := c.ReadExtension()
			if err != nil {
				return ext.Element{}, err
			}
			childOffsets = append(childOffsets, off)
			el.Children = append(el.Children, child)
		}
	}
}

// ExtText returns the trimmed character data of el and its descendants, as
// ReadText does.
func ExtText(el ext.Element) string {
	if len(el.Children) == 0 {
		return strings.TrimSpace(el.Value)
	}
	var buf strings.Builder
	writeExtText(&buf, el)
	return strings.TrimSpace(buf.String())
}

func writeExtText(buf *strings.Builder, el ext.Element) {
	if len(el.Text) != len(el.Children)+1 {
		buf.WriteString(el.Value)
		for _, child := range el.Children {
			writeExtText(buf, child)
		}
		return
	}
	for i, child := range el.Children {
		buf.WriteString(el.Text[i])
		writeExtText(buf, child)
	}
	buf.WriteString(el.Text[len(el.Children)])
}

func (c *Cursor) scope() xmlScope {
	if len(c.scopes) == 0 {
		return xmlScope{}
	}
	return c.scopes[len(c.scopes)-1]
}

func (c *Cursor) pushScope() {
	scope := c.scope()
	for _, a := range c.attrs {
		if a.Name.Space != ns.XMLNamespace && a.Name.Space != "xml" {
			continue
		}
		switch a.Name.Local {
		case "base":
			raw := strings.Trim(a.Value, xmlWhitespace)
			parent := scope.base
			if parent == nil {
				parent = c.docBase
			}
			if raw == "" {
				// Empty xml:base="" refers to the parent base (if any); with no
				// parent base, leave scope.base nil to avoid needless HTML rewrites.
				if parent != nil {
					scope.base = parent
				}
				continue
			}
			if rel, err := url.Parse(raw); err == nil {
				if parent != nil && parent.Scheme != "" {
					scope.base = parent.ResolveReference(rel)
				} else if rel.Scheme != "" {
					// Per RFC 3986 §5.1, only an absolute URI establishes a
					// base when no parent base is in scope.
					scope.base = rel
				}
			}
		case "lang":
			scope.lang = strings.TrimSpace(a.Value)
		case "space":
			switch a.Value {
			case "preserve":
				scope.preserveSpace = true
			case "default":
				scope.preserveSpace = false
			}
		}
	}

	c.scopes = append(c.scopes, scope)
}

func (c *Cursor) popScope() {
	if len(c.scopes) > 0 {
		c.scopes = c.scopes[:len(c.scopes)-1]
	}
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

func isXMLNSAttr(a xml.Attr) bool {
	return a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns")
}
