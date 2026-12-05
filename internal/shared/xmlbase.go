package shared

import (
	"bytes"
	"fmt"
	"net/url"
	"strings"

	xpp "github.com/mmcdole/goxpp/v2"
	"golang.org/x/net/html"
	htmlatom "golang.org/x/net/html/atom"
)

var (
	// HTML attributes which contain URIs
	// https://pythonhosted.org/feedparser/resolving-relative-links.html
	// To catch every possible URI attribute is non-trivial:
	// https://stackoverflow.com/questions/2725156/complete-list-of-html-tag-attributes-which-have-a-url-value
	htmlURIAttrs = map[string]bool{
		"action":     true,
		"background": true,
		"cite":       true,
		"codebase":   true,
		"data":       true,
		"href":       true,
		"poster":     true,
		"profile":    true,
		"scheme":     true,
		"src":        true,
		"uri":        true,
		"usemap":     true,
	}

	// XML attributes whose values are URI references, resolved relative to
	// xml:base: href, scheme, src and uri from Atom (RFC 4287), and url from
	// RSS <enclosure> and <source> and from Media RSS.
	uriAttrs = map[string]bool{
		"href":   true,
		"scheme": true,
		"src":    true,
		"uri":    true,
		"url":    true,
	}
)

// xmlWhitespace is the XML 1.0 whitespace set (the S production).
const xmlWhitespace = " \t\r\n"

// XMLBase.NextTag iterates through the tokens until it reaches a StartTag or
// EndTag. It resolves urls in tag attributes relative to the current xml:base.
//
// NextTag is similar to goxpp's NextTag method except it wont throw an error
// if the next immediate token isnt a Start/EndTag.  Instead, it will continue
// to consume tokens until it hits a Start/EndTag or EndDocument.
func NextTag(p *xpp.Parser) (event xpp.EventType, err error) {
	for {
		event, err = p.Next()
		if err != nil {
			return event, err
		}

		if event == xpp.EndTag {
			break
		}

		if event == xpp.StartTag {
			if err != nil {
				return
			}

			err = resolveAttrs(p)
			if err != nil {
				return
			}

			break
		}

		if event == xpp.EndDocument {
			return event, fmt.Errorf("failed to find NextTag before reaching the end of the document")
		}

	}
	return
}

// resolveAttrs trims surrounding XML whitespace from URI attributes and, when
// an xml:base is in scope, resolves them against it. Without a base the
// trimmed value is kept as written, never normalized by url.Parse.
func resolveAttrs(p *xpp.Parser) error {
	base := p.BaseURL()
	attrs := p.Attrs()
	for i, attr := range attrs {
		local := strings.ToLower(attr.Name.Local)
		if !uriAttrs[local] {
			continue
		}
		v := strings.Trim(attr.Value, xmlWhitespace)
		if base != nil {
			if local == "scheme" {
				// RFC 4287 §4.2.2.2: scheme is an IRI, not a relative reference;
				// keep empty values empty and absolute IRIs character-for-character.
				v = ResolveIRIIfBase(base, v)
			} else {
				// An empty reference resolves to the base itself (RFC 3986 5.2).
				// A value url.Parse rejects is kept unresolved.
				if abs, err := XmlBaseResolveUrl(base, v); err == nil {
					v = abs.String()
				}
			}
		}
		attrs[i].Value = v
	}
	return nil
}

// resolve u relative to b
func XmlBaseResolveUrl(b *url.URL, u string) (*url.URL, error) {
	relURL, err := url.Parse(strings.Trim(u, xmlWhitespace))
	if err != nil {
		return nil, err
	}

	if b == nil {
		return relURL, nil
	}

	return b.ResolveReference(relURL), nil
}

// ResolveURLIfBase resolves s against base when an xml:base is in scope,
// returning s unchanged when base is nil or resolution fails. Element-content
// URLs (e.g. an RSS <link>) don't pass through resolveAttrs, so this lets them
// be resolved the same way attribute URLs already are. Resolving only when a
// base is present means URLs in feeds without xml:base are never round-tripped
// through url.Parse and so are never normalized.
func ResolveURLIfBase(base *url.URL, s string) string {
	if base == nil || s == "" {
		return s
	}
	if abs, err := XmlBaseResolveUrl(base, s); err == nil && abs != nil {
		return abs.String()
	}
	return s
}

// ResolveIRIIfBase is ResolveURLIfBase for elements and attributes that hold
// absolute IRIs (such as atom:id and atom:category/@scheme per RFC 4287):
// values that already carry a scheme are returned verbatim without
// percent-encoding or dot-segment normalization, while malformed relative
// references still resolve against base as a permissive fallback.
func ResolveIRIIfBase(base *url.URL, s string) string {
	if base == nil || s == "" || hasURIScheme(s) {
		return s
	}
	return ResolveURLIfBase(base, s)
}

// hasURIScheme reports whether s starts with an RFC 3986 scheme ("scheme:").
func hasURIScheme(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == ':':
			return i > 0
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
		case i > 0 && ((c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.'):
		default:
			return false
		}
	}
	return false
}

// ResolveHTMLAttr resolves val against base when name is a known HTML URI
// attribute and base is non-nil; otherwise val is returned unchanged.
func ResolveHTMLAttr(base *url.URL, name, val string) string {
	if base == nil || !htmlURIAttrs[strings.ToLower(name)] {
		return val
	}
	if abs, err := XmlBaseResolveUrl(base, val); err == nil && abs != nil {
		return abs.String()
	}
	return val
}

// ResolveHTML resolves relative URIs in HTML attributes against base.
// If an error occurs during parsing or serialization, the original string
// is returned along with the error.
func ResolveHTML(base *url.URL, relHTML string) (string, error) {
	if base == nil {
		return relHTML, nil
	}

	body := &html.Node{
		Type:     html.ElementNode,
		DataAtom: htmlatom.Body,
		Data:     "body",
	}
	nodes, err := html.ParseFragment(strings.NewReader(relHTML), body)
	if err != nil {
		return relHTML, err
	}

	var visit func(*html.Node)

	// recursively traverse HTML resolving any relative URIs in attributes
	visit = func(n *html.Node) {
		if n.Type == html.ElementNode {
			for i, a := range n.Attr {
				if htmlURIAttrs[a.Key] {
					absVal, err := XmlBaseResolveUrl(base, a.Val)
					if absVal != nil && err == nil {
						n.Attr[i].Val = absVal.String()
					}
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
			return relHTML, err
		}
	}

	return w.String(), nil
}
