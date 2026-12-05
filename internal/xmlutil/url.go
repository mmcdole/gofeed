package xmlutil

import (
	"bytes"
	"net/url"
	"strings"

	"golang.org/x/net/html"
	htmlatom "golang.org/x/net/html/atom"
)

const xmlWhitespace = " \t\r\n"

var htmlURIAttrs = map[string]bool{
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

// ParseBaseURL parses a base URL string, returning nil if empty or invalid.
func ParseBaseURL(raw string) *url.URL {
	raw = strings.Trim(raw, xmlWhitespace)
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil
	}
	return u
}

// ResolveRef resolves raw relative to base. When base is nil, raw is trimmed
// and returned without normalizing through url.Parse.
func ResolveRef(base *url.URL, raw string) string {
	s := strings.Trim(raw, xmlWhitespace)
	if base == nil {
		return s
	}
	rel, err := url.Parse(s)
	if err != nil {
		return s
	}
	return base.ResolveReference(rel).String()
}

// ResolveURL resolves non-empty raw against base, keeping empty strings empty
// and leaving raw unchanged when base is nil or url.Parse rejects raw.
func ResolveURL(base *url.URL, raw string) string {
	s := strings.Trim(raw, xmlWhitespace)
	if base == nil || s == "" {
		return s
	}
	rel, err := url.Parse(s)
	if err != nil {
		return s
	}
	return base.ResolveReference(rel).String()
}

// ResolveIRI resolves raw against base only when raw does not already carry an
// RFC 3986 URI scheme, preserving absolute IRIs character-for-character (as
// required for atom:id and atom:category/@scheme per RFC 4287).
func ResolveIRI(base *url.URL, raw string) string {
	s := strings.Trim(raw, xmlWhitespace)
	if base == nil || s == "" || hasURIScheme(s) {
		return s
	}
	return ResolveURL(base, s)
}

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
	return ResolveRef(base, val)
}

// ResolveHTML resolves relative URIs in HTML attributes against base using an
// HTML5 fragment parser. When base is nil, relHTML is returned unchanged.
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
	visit = func(n *html.Node) {
		if n.Type == html.ElementNode {
			for i, a := range n.Attr {
				if htmlURIAttrs[a.Key] {
					n.Attr[i].Val = ResolveRef(base, a.Val)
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

// ParseNameAddress splits a free-form author string into a name and email
// address. Recognizes "email (Name)", "Name (email)", "Name <email>",
// "<email>", and a bare email; anything else is returned whole as the name.
func ParseNameAddress(text string) (name, address string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", ""
	}

	switch text[len(text)-1] {
	case '>':
		if i := strings.LastIndexByte(text, '<'); i >= 0 {
			if addr := strings.TrimSpace(text[i+1 : len(text)-1]); isEmailAddress(addr) {
				return unquoteName(strings.TrimSpace(text[:i])), addr
			}
		}
	case ')':
		if i := strings.IndexByte(text, '('); i > 0 {
			if addr := strings.TrimSpace(text[:i]); isEmailAddress(addr) {
				return strings.TrimSpace(text[i+1 : len(text)-1]), addr
			}
		}
		if i := strings.LastIndexByte(text, '('); i > 0 {
			if addr := strings.TrimSpace(text[i+1 : len(text)-1]); isEmailAddress(addr) {
				return strings.TrimSpace(text[:i]), addr
			}
		}
	}

	if isEmailAddress(text) {
		return "", text
	}
	return text, ""
}

func isEmailAddress(s string) bool {
	at := strings.IndexByte(s, '@')
	if at <= 0 || at == len(s)-1 || strings.IndexByte(s[at+1:], '@') >= 0 {
		return false
	}
	return !strings.ContainsAny(s, " \t\r\n<>()\",")
}

func unquoteName(name string) string {
	if len(name) >= 2 && name[0] == '"' && name[len(name)-1] == '"' {
		return strings.TrimSpace(name[1 : len(name)-1])
	}
	return name
}
