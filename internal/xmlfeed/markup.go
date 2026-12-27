package xmlfeed

import (
	"encoding/xml"
	"io"
	"net/url"
	"strings"

	"github.com/mmcdole/gofeed/v2/internal/ns"
)

// ReadHTML reads markup from the current element and resolves relative HTML
// URI attributes against any active xml:base captured before the element closes.
func (c *Cursor) ReadHTML() (string, error) {
	xmlBase := c.XMLBase()
	raw, err := c.ReadMarkup()
	if err != nil {
		return "", err
	}
	if xmlBase != nil {
		raw = ResolveHTML(xmlBase, raw)
	}
	return raw, nil
}

// ReadMarkup consumes the current element and returns its text/markup content.
//
// Fast path: when the element contains only character data (escaped HTML or
// CDATA, the 99.9% case), text is accumulated directly into a strings.Builder.
// When broken feeds embed raw unescaped HTML tags directly as child elements,
// those tags are streamed directly into HTML without building a DOM tree.
func (c *Cursor) ReadMarkup() (string, error) {
	return c.readMarkup(false)
}

// ReadTextMedia reads inline text media, honoring xml:space for character
// data while retaining ReadMarkup's fallback for unexpected child elements.
func (c *Cursor) ReadTextMedia() (string, error) {
	return c.readMarkup(c.scope().preserveSpace)
}

func (c *Cursor) readMarkup(preserveSpace bool) (string, error) {
	var textBuf strings.Builder
	for {
		ev, err := c.next()
		if err != nil {
			return "", err
		}
		switch ev {
		case evEndTag:
			if preserveSpace {
				return textBuf.String(), nil
			}
			return strings.TrimSpace(textBuf.String()), nil
		case evEndDocument:
			return "", io.ErrUnexpectedEOF
		case evText:
			textBuf.WriteString(c.text)
		case evStartTag:
			var out strings.Builder
			if textBuf.Len() > 0 {
				writeEscapedHTMLText(&out, textBuf.String())
			}
			if err := c.writeHTMLElement(&out, false); err != nil {
				return "", err
			}
			if err := c.writeHTMLChildren(&out, false); err != nil {
				return "", err
			}
			return strings.TrimSpace(out.String()), nil
		}
	}
}

// ReadXHTML consumes an Atom XHTML element per RFC 4287 §3.1.1.3: streams child
// tokens directly into HTML, unwraps a single XHTML <div> wrapper (regardless
// of namespace prefix), resolves relative HTML URI attributes against any
// active xml:base, preserves CDATA/entity escaping, and renders empty non-void
// elements as explicit open+close tags.
func (c *Cursor) ReadXHTML() (string, error) {
	var out strings.Builder
	var divOpen, divClose string
	var divInner strings.Builder
	var trailingWS strings.Builder
	hasPendingDiv := false
	hasOther := false

	flushPendingDiv := func() {
		if !hasPendingDiv {
			return
		}
		out.WriteString(divOpen)
		out.WriteString(divInner.String())
		out.WriteString(divClose)
		if trailingWS.Len() > 0 {
			writeEscapedHTMLText(&out, trailingWS.String())
			trailingWS.Reset()
		}
		hasPendingDiv = false
	}

	for {
		ev, err := c.next()
		if err != nil {
			return "", err
		}
		switch ev {
		case evEndTag:
			if hasPendingDiv {
				return strings.TrimSpace(divInner.String()), nil
			}
			return strings.TrimSpace(out.String()), nil
		case evEndDocument:
			return "", io.ErrUnexpectedEOF
		case evText:
			txt := c.text
			if !hasOther && strings.TrimSpace(txt) == "" {
				if hasPendingDiv {
					trailingWS.WriteString(txt)
				}
				continue
			}
			flushPendingDiv()
			hasOther = true
			writeEscapedHTMLText(&out, txt)
		case evStartTag:
			if !hasOther && !hasPendingDiv && isXHTMLDiv(c.Name(), c.RawSpace()) {
				var openBuf strings.Builder
				c.writeHTMLOpenTag(&openBuf, true)
				divOpen = openBuf.String()
				divClose = "</" + c.Name() + ">"
				if err := c.writeHTMLChildren(&divInner, true); err != nil {
					return "", err
				}
				hasPendingDiv = true
				continue
			}
			flushPendingDiv()
			hasOther = true
			if err := c.writeHTMLElement(&out, true); err != nil {
				return "", err
			}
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

func isXHTMLDiv(name, space string) bool {
	return strings.EqualFold(name, "div") && (space == "" || ns.CanonicalPrefix(space) == "xhtml")
}

func (c *Cursor) writeHTMLOpenTag(buf *strings.Builder, resolveBase bool) {
	var base *url.URL
	if resolveBase {
		base = c.XMLBase()
	}
	name := c.Name()
	buf.WriteByte('<')
	buf.WriteString(name)
	for _, a := range c.attrs {
		if isXMLNSAttr(a) {
			continue
		}
		if (a.Name.Space == ns.XMLNamespace || a.Name.Space == "xml") && a.Name.Local == "base" {
			continue
		}
		qname, _, aPfx := c.formatXMLAttr(a.Name)
		val := a.Value
		if base != nil && (a.Name.Space == "" || strings.EqualFold(aPfx, "xlink")) {
			val = resolveHTMLAttr(base, name, a.Name.Local, val)
		}
		buf.WriteByte(' ')
		buf.WriteString(qname)
		buf.WriteString(`="`)
		writeEscapedHTMLAttr(buf, val)
		buf.WriteByte('"')
	}
	buf.WriteByte('>')
}

func (c *Cursor) writeHTMLElement(buf *strings.Builder, resolveBase bool) error {
	name := c.Name()
	c.writeHTMLOpenTag(buf, resolveBase)

	ev, err := c.next()
	if err != nil {
		return err
	}
	if ev == evEndTag {
		if !htmlVoidElements[strings.ToLower(name)] {
			buf.WriteString("</")
			buf.WriteString(name)
			buf.WriteByte('>')
		}
		return nil
	}

	childRaw := isHTMLRawTextElement(name)
	for {
		switch ev {
		case evEndTag:
			buf.WriteString("</")
			buf.WriteString(name)
			buf.WriteByte('>')
			return nil
		case evEndDocument:
			return io.ErrUnexpectedEOF
		case evText:
			if childRaw {
				buf.WriteString(c.text)
			} else {
				writeEscapedHTMLText(buf, c.text)
			}
		case evStartTag:
			if err := c.writeHTMLElement(buf, resolveBase); err != nil {
				return err
			}
		}
		ev, err = c.next()
		if err != nil {
			return err
		}
	}
}

func (c *Cursor) writeHTMLChildren(buf *strings.Builder, resolveBase bool) error {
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
		case evText:
			writeEscapedHTMLText(buf, c.text)
		case evStartTag:
			if err := c.writeHTMLElement(buf, resolveBase); err != nil {
				return err
			}
		}
	}
}

func (c *Cursor) writeXMLChildren(buf *strings.Builder, emitted map[string]string) error {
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
		case evText:
			writeEscapedHTMLText(buf, c.text)
		case evStartTag:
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
	ev, err := c.next()
	if err != nil {
		return err
	}
	if ev == evEndTag {
		buf.WriteString("/>")
		return nil
	}
	buf.WriteByte('>')
	for {
		switch ev {
		case evEndTag:
			buf.WriteString("</")
			buf.WriteString(qname)
			buf.WriteByte('>')
			return nil
		case evEndDocument:
			return io.ErrUnexpectedEOF
		case evText:
			writeEscapedHTMLText(buf, c.text)
		case evStartTag:
			if err := c.writeXMLElement(buf, emitted); err != nil {
				return err
			}
		}
		ev, err = c.next()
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
	if s == ns.XMLNamespace || s == "xml" {
		return "xml:" + name.Local, ns.XMLNamespace, "xml"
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
	for pfx, uri := range c.namespaces() {
		if pfx == "" || uri != space {
			continue
		}
		if best == "" || pfx < best {
			best = pfx
		}
	}
	return best, best != ""
}
