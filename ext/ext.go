// Package ext provides the structured, ordered XML extension tree used across
// gofeed/v2 to preserve non-schema namespaced elements and unknown plain
// elements without losing document order, attributes, or nesting.
package ext

import (
	"strings"

	"github.com/mmcdole/gofeed/v2/internal/ns"
)

// Attr represents a single XML attribute on an Element.
type Attr struct {
	Space string `json:"space,omitzero"` // namespace URI; empty for unprefixed attributes
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Element represents a single non-schema XML element, preserving document
// order for attributes and children as well as the resolved namespace URI and
// declared XML prefix. Plain unknown elements have both Space and Prefix empty.
//
// For elements containing mixed content (interleaved text and child elements),
// direct character data segments are joined into Value and nested tags are
// stored as Children.
type Element struct {
	Space    string    `json:"space,omitzero"`
	Prefix   string    `json:"prefix,omitzero"`
	Name     string    `json:"name"`
	Attrs    []Attr    `json:"attrs,omitzero"`
	Value    string    `json:"value,omitzero"`
	Children []Element `json:"children,omitzero"`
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
		if a.Space == space || (a.Space != "" && ns.CanonicalPrefix(a.Space) == space) {
			return a.Value, true
		}
	}
	return "", false
}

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
		if !MatchNamespace(el, space) {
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
// (case-insensitive).
func (e Extensions) First(space, name string) (Element, bool) {
	for _, el := range e {
		if !MatchNamespace(el, space) {
			continue
		}
		if name != "" && name != "*" && !strings.EqualFold(el.Name, name) {
			continue
		}
		return el, true
	}
	return Element{}, false
}

// Value returns the trimmed text value of the first element matching namespace
// space and local name (case-insensitive), or "" if none match.
func (e Extensions) Value(space, name string) string {
	if el, ok := e.First(space, name); ok {
		return el.Value
	}
	return ""
}

// Values returns the text values of all elements matching namespace space and
// local name (case-insensitive).
func (e Extensions) Values(space, name string) []string {
	var out []string
	for _, el := range e {
		if !MatchNamespace(el, space) {
			continue
		}
		if name != "" && name != "*" && !strings.EqualFold(el.Name, name) {
			continue
		}
		out = append(out, el.Value)
	}
	return out
}

// Custom returns all plain unnamespaced elements with the given name
// (case-insensitive). It is shorthand for Find("", name).
func (e Extensions) Custom(name string) []Element {
	return e.Find("", name)
}

// CustomValue returns the text value of the first plain unnamespaced element
// with the given name (case-insensitive), or "" if absent.
func (e Extensions) CustomValue(name string) string {
	return e.Value("", name)
}

// MatchNamespace reports whether el belongs to namespace space, matching exact
// URI, canonical prefix, or declared prefix.
//
// When space == "", it matches only plain unnamespaced elements (both Space and
// Prefix empty). When space is a known canonical prefix (e.g. "media", "dc",
// "itunes") and el carries an explicit namespace URI (el.Space != ""), el only
// matches if its URI maps to that canonical prefix — preventing unrelated
// third-party namespaces that reuse a popular prefix from colliding with
// canonical decoders.
func MatchNamespace(el Element, space string) bool {
	if space == "" {
		return el.Space == "" && el.Prefix == ""
	}
	if el.Space == space {
		return true
	}
	if el.Space != "" {
		if ns.CanonicalPrefix(el.Space) == space {
			return true
		}
		if ns.IsCanonicalPrefix(space) {
			return false
		}
	}
	return el.Prefix != "" && strings.EqualFold(el.Prefix, space)
}
