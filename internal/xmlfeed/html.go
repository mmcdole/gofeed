package xmlfeed

import (
	"bytes"
	"net/url"
	"strings"

	"github.com/mmcdole/gofeed/v2/internal/feed"
	"golang.org/x/net/html"
	htmlatom "golang.org/x/net/html/atom"
)

type htmlURIAttrMode uint8

const (
	uriAttrNone     htmlURIAttrMode = iota
	uriAttrResource                 // keep empty "" empty (ResolveURL)
	uriAttrNav                      // resolve empty "" to base per RFC 3986 §4.4 (ResolveRef)
)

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

// ResolveHTMLAttr resolves val against base when attr is a URI attribute on
// element tag and base is an absolute URL; otherwise val is returned unchanged.
func ResolveHTMLAttr(base *url.URL, tag, attr, val string) string {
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
					n.Attr[i].Val = ResolveHTMLAttr(base, n.Data, a.Key, a.Val)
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
