package xmlfeed

import (
	"bytes"
	"net/url"
	"strings"

	"github.com/mmcdole/gofeed/v2/ext"
	"github.com/mmcdole/gofeed/v2/internal/feed"
	"golang.org/x/net/html"
	htmlatom "golang.org/x/net/html/atom"
)

// ResolveHTML resolves relative URIs in HTML attributes against base using an
// HTML5 fragment parser. When base is nil or relative, relHTML is returned
// unchanged.
func ResolveHTML(base *url.URL, relHTML string) string {
	if base == nil || base.Scheme == "" {
		return relHTML
	}

	body := &html.Node{
		Type:     html.ElementNode,
		DataAtom: htmlatom.Body,
		Data:     "body",
	}
	nodes, err := html.ParseFragment(strings.NewReader(relHTML), body)
	if err != nil {
		return relHTML
	}

	var visit func(*html.Node)
	visit = func(n *html.Node) {
		if n.Type == html.ElementNode {
			for i, a := range n.Attr {
				if a.Namespace == "" || strings.EqualFold(a.Namespace, "xlink") {
					n.Attr[i].Val = resolveHTMLAttr(base, n.Data, a.Key, a.Val)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}

	var w bytes.Buffer
	for _, n := range nodes {
		visit(n)
		if err := html.Render(&w, n); err != nil {
			return relHTML
		}
	}
	return w.String()
}

// RenderExtXHTML returns el.Value when el has no child elements, or serializes
// inline XHTML children in document order (unwrapping a single <div> wrapper
// when el has no direct text) for embedded Atom extensions such as
// <atom:content type="xhtml"> or <atom:summary type="xhtml"> in RSS.
func RenderExtXHTML(el ext.Element) string {
	if len(el.Children) == 0 {
		return el.Value
	}
	target := el
	if len(el.Children) == 1 && strings.EqualFold(el.Children[0].Name, "div") && el.Value == "" {
		target = el.Children[0]
	}
	var buf strings.Builder
	renderExtChildren(&buf, target)
	return strings.TrimSpace(buf.String())
}

type htmlURIAttrMode uint8

const (
	uriAttrNone     htmlURIAttrMode = iota
	uriAttrResource                 // keep empty "" empty (ResolveURL)
	uriAttrNav                      // resolve empty "" to base per RFC 3986 §4.4 (ResolveRef)
)

// resolveHTMLAttr resolves val against base when attr is a URI attribute on
// element tag and base is an absolute URL; otherwise val is returned unchanged.
func resolveHTMLAttr(base *url.URL, tag, attr, val string) string {
	if base == nil || base.Scheme == "" {
		return val
	}
	switch htmlURIAttrModeFor(tag, attr) {
	case uriAttrResource:
		return feed.ResolveURL(base, val)
	case uriAttrNav:
		return feed.ResolveRef(base, val)
	default:
		return val
	}
}

// htmlURIAttrModeFor reports whether attr on HTML element tag holds a URI
// reference and how empty values should be handled per HTML5.
func htmlURIAttrModeFor(tag, attr string) htmlURIAttrMode {
	switch strings.ToLower(attr) {
	case "href":
		return uriAttrNav
	case "src":
		switch strings.ToLower(tag) {
		case "audio", "embed", "frame", "iframe", "img", "input", "script", "source", "track", "video":
			return uriAttrResource
		}
	case "action":
		if strings.EqualFold(tag, "form") {
			return uriAttrNav
		}
	case "formaction":
		switch strings.ToLower(tag) {
		case "button", "input":
			return uriAttrNav
		}
	case "poster":
		if strings.EqualFold(tag, "video") {
			return uriAttrResource
		}
	case "cite":
		switch strings.ToLower(tag) {
		case "blockquote", "del", "ins", "q":
			return uriAttrNav
		}
	case "data":
		if strings.EqualFold(tag, "object") {
			return uriAttrResource
		}
	case "codebase":
		switch strings.ToLower(tag) {
		case "object", "applet":
			return uriAttrResource
		}
	case "background":
		switch strings.ToLower(tag) {
		case "body", "table", "tbody", "td", "tfoot", "th", "thead", "tr":
			return uriAttrResource
		}
	case "profile":
		if strings.EqualFold(tag, "head") {
			return uriAttrResource
		}
	}
	return uriAttrNone
}

var htmlVoidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr": true, "img": true, "input": true, "link": true, "meta": true,
	"param": true, "source": true, "track": true, "wbr": true,
}

func isHTMLRawTextElement(name string) bool {
	return strings.EqualFold(name, "script") || strings.EqualFold(name, "style")
}

func renderExtHTML(buf *strings.Builder, el ext.Element) {
	buf.WriteByte('<')
	buf.WriteString(el.Name)
	for _, a := range el.Attrs {
		buf.WriteByte(' ')
		buf.WriteString(a.Name)
		buf.WriteString(`="`)
		writeEscapedHTMLAttr(buf, a.Value)
		buf.WriteByte('"')
	}
	buf.WriteByte('>')
	if len(el.Children) == 0 && el.Value == "" && htmlVoidElements[strings.ToLower(el.Name)] {
		return
	}
	renderExtChildren(buf, el)
	buf.WriteString("</")
	buf.WriteString(el.Name)
	buf.WriteByte('>')
}

func renderExtChildren(buf *strings.Builder, el ext.Element) {
	if len(el.Text) == len(el.Children)+1 {
		for i, ch := range el.Children {
			if el.Text[i] != "" {
				writeEscapedHTMLText(buf, el.Text[i])
			}
			renderExtHTML(buf, ch)
		}
		if last := el.Text[len(el.Children)]; last != "" {
			writeEscapedHTMLText(buf, last)
		}
		return
	}
	if el.Value != "" {
		writeEscapedHTMLText(buf, el.Value)
	}
	for _, ch := range el.Children {
		renderExtHTML(buf, ch)
	}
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
