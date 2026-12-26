// Package ext provides the structured, ordered XML extension tree used across
// gofeed/v2 to preserve non-schema namespaced elements and unknown plain
// elements without losing document order, attributes, or nesting.
//
// Namespace queries ([Extensions.Find], [Extensions.First], [Extensions.Value],
// [Extensions.Values], [Element.InNamespace], and [Element.AttrNS]) recognize the
// following canonical short prefixes (matched by normalized namespace URI, and
// protected against collisions with unrelated URIs reusing the same prefix):
//
//	atom, atom03, cc, content, creativecommons, dc, dcterms, feedburner,
//	foaf, geo, georss, gml, itunes, media, opensearch, podcast, prism,
//	psc, rdf, rdfs, slash, sy, thr, wfw, xhtml, xlink, xml, yt
//
// Any other short prefix matches the element's declared XML prefix directly,
// and full namespace URIs match ignoring http/https scheme, case, and trailing
// slashes.
package ext

import (
	"slices"
	"strings"

	"github.com/mmcdole/gofeed/v2/internal/ns"
)

// Extensions is an ordered list of non-schema XML elements.
type Extensions []Element

// Find returns all elements matching namespace space and local name
// (case-insensitive).
//
// Namespace matching checks canonical prefix (e.g. "itunes", "media", "dc"),
// declared XML prefix, or full namespace URI. Pass space == "" to match plain
// unnamespaced elements (Space == "" && Prefix == ""). Pass name == "" or "*"
// to match any element name within space.
func (e Extensions) Find(space, name string) []Element {
	var out []Element
	for _, el := range e {
		if !el.InNamespace(space) {
			continue
		}
		if name != "" && name != "*" && !strings.EqualFold(el.Name, name) {
			continue
		}
		out = append(out, el)
	}
	return out
}

// First returns the first element matching namespace space and local name
// (case-insensitive). Pass name == "" or "*" to match any element name.
func (e Extensions) First(space, name string) (Element, bool) {
	for _, el := range e {
		if !el.InNamespace(space) {
			continue
		}
		if name != "" && name != "*" && !strings.EqualFold(el.Name, name) {
			continue
		}
		return el, true
	}
	return Element{}, false
}

// Value returns the Value of the first element matching namespace space and
// local name (case-insensitive; "" or "*" matches any name), or "" if none
// match.
func (e Extensions) Value(space, name string) string {
	if el, ok := e.First(space, name); ok {
		return el.Value
	}
	return ""
}

// Values returns the Value of all elements matching namespace space and local
// name (case-insensitive; "" or "*" matches any name).
func (e Extensions) Values(space, name string) []string {
	var out []string
	for _, el := range e {
		if !el.InNamespace(space) {
			continue
		}
		if name != "" && name != "*" && !strings.EqualFold(el.Name, name) {
			continue
		}
		out = append(out, el.Value)
	}
	return out
}

// Element represents a single non-schema XML element, preserving document
// order for attributes and children as well as the resolved namespace URI and
// declared XML prefix. Plain unknown elements have both Space and Prefix empty.
//
// For elements containing mixed content (interleaved text and child elements),
// direct character data segments are joined into Value and nested tags are
// stored as Children.
type Element struct {
	Space     string     `json:"space,omitzero"`
	Prefix    string     `json:"prefix,omitzero"`
	Name      string     `json:"name"`
	Attrs     []Attr     `json:"attrs,omitzero"`
	Value     string     `json:"value,omitzero"`
	Children  Extensions `json:"children,omitzero"`
	mixedText []string
}

// SetMixedText records the raw character-data segments surrounding e.Children
// so mixed content can be reconstructed in document order. segments must have
// length len(e.Children)+1; otherwise the recorded segments are cleared.
func (e *Element) SetMixedText(segments []string) {
	if len(segments) != len(e.Children)+1 {
		e.mixedText = nil
		return
	}
	e.mixedText = slices.Clone(segments)
}

// MixedText returns the character-data segments surrounding e.Children in
// document order (length len(e.Children)+1), or nil if none were recorded.
func (e Element) MixedText() []string {
	if len(e.mixedText) != len(e.Children)+1 {
		return nil
	}
	return slices.Clone(e.mixedText)
}

// InNamespace reports whether e belongs to namespace space, matching
// normalized URI, canonical prefix, or declared prefix.
//
// When space == "", it matches only plain unnamespaced elements (both Space and
// Prefix empty). When space is a known canonical prefix (e.g. "media", "dc",
// "itunes") and e carries an explicit namespace URI (e.Space != ""), e only
// matches if its URI maps to that canonical prefix, preventing unrelated
// third-party namespaces that reuse a popular prefix from colliding with
// canonical decoders.
func (e Element) InNamespace(space string) bool {
	if space == "" {
		return e.Space == "" && e.Prefix == ""
	}
	if e.Space == space {
		return true
	}
	if e.Space != "" {
		if isURI(space) {
			return ns.NormalizeURI(e.Space) == ns.NormalizeURI(space)
		}
		if canon := ns.CanonicalPrefix(e.Space); canon != "" && strings.EqualFold(canon, space) {
			return true
		}
		if ns.IsCanonicalPrefix(space) {
			return false
		}
		return e.Prefix != "" && strings.EqualFold(e.Prefix, space)
	}
	if e.Prefix == "" {
		return false
	}
	if strings.EqualFold(e.Prefix, space) {
		return true
	}
	if canon := ns.CanonicalPrefix(space); canon != "" {
		return strings.EqualFold(e.Prefix, canon)
	}
	return false
}

// Attr returns the value of the first attribute with the given local name
// (case-insensitive). Unprefixed attributes are preferred when both an
// unprefixed and a namespaced attribute share the same local name.
func (e Element) Attr(name string) (string, bool) {
	var fallback string
	var found bool
	for _, a := range e.Attrs {
		if !strings.EqualFold(a.Name, name) {
			continue
		}
		if a.Space == "" {
			return a.Value, true
		}
		if !found {
			fallback = a.Value
			found = true
		}
	}
	return fallback, found
}

// AttrValue returns the value of the first attribute with the given local name
// (case-insensitive), or "" if absent.
func (e Element) AttrValue(name string) string {
	v, _ := e.Attr(name)
	return v
}

// AttrNS returns the value of the first attribute matching namespace space
// (canonical prefix or full URI; "" for unprefixed) and local name
// (case-insensitive).
func (e Element) AttrNS(space, name string) (string, bool) {
	for _, a := range e.Attrs {
		if !strings.EqualFold(a.Name, name) {
			continue
		}
		if space == "" {
			if a.Space == "" {
				return a.Value, true
			}
			continue
		}
		if a.Space == "" {
			continue
		}
		if a.Space == space {
			return a.Value, true
		}
		aSpace := ns.NormalizeXMLSpace(a.Space)
		qSpace := ns.NormalizeXMLSpace(space)
		if aSpace == qSpace {
			return a.Value, true
		}
		if isURI(qSpace) {
			if ns.NormalizeURI(aSpace) == ns.NormalizeURI(qSpace) {
				return a.Value, true
			}
			continue
		}
		if canon := ns.CanonicalPrefix(aSpace); canon != "" && strings.EqualFold(canon, qSpace) {
			return a.Value, true
		}
	}
	return "", false
}

// Attr represents a single XML attribute on an Element.
type Attr struct {
	Space string `json:"space,omitzero"` // namespace URI; empty for unprefixed attributes
	Name  string `json:"name"`
	Value string `json:"value"`
}

func isURI(s string) bool {
	return strings.ContainsAny(s, ":/")
}
