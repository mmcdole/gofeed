// Package ext provides the structured, ordered XML extension tree used across
// gofeed/v2 to preserve non-schema namespaced elements and unknown plain
// elements without losing document order, attributes, or nesting.
package ext

import "strings"

// Attr represents a single XML attribute on an Element.
type Attr struct {
	Space string `json:"space,omitzero"` // namespace URI; empty for unprefixed attributes
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Element represents a single non-schema XML element, preserving document
// order for attributes and children as well as the resolved namespace URI and
// declared XML prefix. Plain unknown elements have both Space and Prefix empty.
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

// AttrValue returns the value of the first attribute with the given local name,
// or "" if absent.
func (e Element) AttrValue(name string) string {
	v, _ := e.Attr(name)
	return v
}

// AttrNS returns the value of the first attribute matching namespace ns
// (canonical prefix or full URI; "" for unprefixed) and local name.
func (e Element) AttrNS(ns, name string) (string, bool) {
	for _, a := range e.Attrs {
		if !strings.EqualFold(a.Name, name) {
			continue
		}
		if ns == "" {
			if a.Space == "" {
				return a.Value, true
			}
			continue
		}
		if a.Space == ns || (a.Space != "" && CanonicalPrefix(a.Space) == ns) {
			return a.Value, true
		}
	}
	return "", false
}

// Extensions is an ordered list of non-schema XML elements.
type Extensions []Element

// Find returns all elements matching namespace ns and local name.
//
// Namespace matching checks canonical prefix (e.g. "itunes", "media", "dc"),
// declared XML prefix, or full namespace URI. Pass ns == "" to match plain
// unnamespaced elements (Space == "" && Prefix == ""). Pass name == "" or "*"
// to match any element name within ns.
func (e Extensions) Find(ns, name string) []Element {
	var out []Element
	for _, el := range e {
		if !MatchNamespace(el, ns) {
			continue
		}
		if name != "" && name != "*" && el.Name != name {
			continue
		}
		out = append(out, el)
	}
	return out
}

// First returns the first element matching namespace ns and local name.
func (e Extensions) First(ns, name string) (Element, bool) {
	for _, el := range e {
		if !MatchNamespace(el, ns) {
			continue
		}
		if name != "" && name != "*" && el.Name != name {
			continue
		}
		return el, true
	}
	return Element{}, false
}

// Value returns the trimmed text value of the first element matching namespace
// ns and local name, or "" if none match.
func (e Extensions) Value(ns, name string) string {
	if el, ok := e.First(ns, name); ok {
		return el.Value
	}
	return ""
}

// Values returns the text values of all elements matching namespace ns and
// local name.
func (e Extensions) Values(ns, name string) []string {
	var out []string
	for _, el := range e {
		if !MatchNamespace(el, ns) {
			continue
		}
		if name != "" && name != "*" && el.Name != name {
			continue
		}
		out = append(out, el.Value)
	}
	return out
}

// Custom returns all plain unnamespaced elements with the given name.
// It is shorthand for Find("", name).
func (e Extensions) Custom(name string) []Element {
	return e.Find("", name)
}

// CustomValue returns the text value of the first plain unnamespaced element
// with the given name, or "" if absent.
func (e Extensions) CustomValue(name string) string {
	return e.Value("", name)
}

// MatchNamespace reports whether el belongs to namespace ns, matching exact
// URI, canonical prefix, or declared prefix.
//
// When ns == "", it matches only plain unnamespaced elements (both Space and
// Prefix empty). When ns is a known canonical prefix (e.g. "media", "dc",
// "itunes") and el carries an explicit namespace URI (el.Space != ""), el only
// matches if its URI maps to that canonical prefix — preventing unrelated
// third-party namespaces that reuse a popular prefix from colliding with
// canonical decoders.
func MatchNamespace(el Element, ns string) bool {
	if ns == "" {
		return el.Space == "" && el.Prefix == ""
	}
	if el.Space == ns {
		return true
	}
	if el.Space != "" {
		if CanonicalPrefix(el.Space) == ns {
			return true
		}
		if isCanonicalPrefix[ns] {
			return false
		}
	}
	return el.Prefix != "" && el.Prefix == ns
}

// CanonicalPrefix returns the well-known canonical prefix for a namespace URI
// (e.g. "itunes", "media", "dc", "atom", "podcast"), or "" if unrecognized.
func CanonicalPrefix(space string) string {
	return canonicalNamespaces[strings.TrimSpace(space)]
}

// IsCanonicalNamespace reports whether space is a recognized extension
// namespace URI.
func IsCanonicalNamespace(space string) bool {
	_, ok := canonicalNamespaces[strings.TrimSpace(space)]
	return ok
}

var isCanonicalPrefix = func() map[string]bool {
	m := make(map[string]bool, len(canonicalNamespaces))
	for _, pfx := range canonicalNamespaces {
		m[pfx] = true
	}
	return m
}()

// Common namespace URIs shared across parsers and extension decoders,
// including https:// variants seen in wild feeds.
var canonicalNamespaces = map[string]string{
	"http://www.w3.org/2005/Atom":  "atom",
	"https://www.w3.org/2005/Atom": "atom",
	"http://www.w3.org/2005/Atom/": "atom",
	"http://purl.org/atom/ns#":     "atom03",

	"http://webns.net/mvcb/":                                         "admin",
	"http://purl.org/rss/1.0/modules/aggregation/":                   "ag",
	"http://purl.org/rss/1.0/modules/annotate/":                      "annotate",
	"http://media.tangent.org/rss/1.0/":                              "audio",
	"http://backend.userland.com/blogChannelModule":                  "blogChannel",
	"http://creativecommons.org/ns#license":                          "cc",
	"http://web.resource.org/cc/":                                    "cc",
	"http://cyber.law.harvard.edu/rss/creativeCommonsRssModule.html": "creativeCommons",
	"http://backend.userland.com/creativeCommonsRssModule":           "creativeCommons",
	"http://purl.org/rss/1.0/modules/company":                        "co",
	"http://purl.org/rss/1.0/modules/content":                        "content",
	"http://purl.org/rss/1.0/modules/content/":                       "content",
	"https://purl.org/rss/1.0/modules/content":                       "content",
	"https://purl.org/rss/1.0/modules/content/":                      "content",
	"http://my.theinfo.org/changed/1.0/rss/":                         "cp",
	"http://purl.org/dc/elements/1.1/":                               "dc",
	"https://purl.org/dc/elements/1.1/":                              "dc",
	"http://purl.org/dc/terms/":                                      "dcterms",
	"https://purl.org/dc/terms/":                                     "dcterms",
	"http://purl.org/rss/1.0/modules/email/":                         "email",
	"http://purl.org/rss/1.0/modules/event/":                         "ev",
	"http://rssnamespace.org/feedburner/ext/1.0":                     "feedburner",
	"http://freshmeat.net/rss/fm/":                                   "fm",
	"http://xmlns.com/foaf/0.1/":                                     "foaf",
	"http://www.w3.org/2003/01/geo/wgs84_pos#":                       "geo",
	"http://www.georss.org/georss":                                   "georss",
	"http://www.opengis.net/gml":                                     "gml",
	"http://postneo.com/icbm/":                                       "icbm",
	"http://purl.org/rss/1.0/modules/image/":                         "image",
	"http://www.itunes.com/DTDs/PodCast-1.0.dtd":                     "itunes",
	"https://www.itunes.com/DTDs/PodCast-1.0.dtd":                    "itunes",
	"http://www.itunes.com/dtds/podcast-1.0.dtd":                     "itunes",
	"https://www.itunes.com/dtds/podcast-1.0.dtd":                    "itunes",
	"http://example.com/DTDs/PodCast-1.0.dtd":                        "itunes",
	"http://purl.org/rss/1.0/modules/link/":                          "l",
	"http://search.yahoo.com/mrss":                                   "media",
	"http://search.yahoo.com/mrss/":                                  "media",
	"https://search.yahoo.com/mrss":                                  "media",
	"https://search.yahoo.com/mrss/":                                 "media",
	"http://madskills.com/public/xml/rss/module/pingback/":           "pingback",
	"https://podcastindex.org/namespace/1.0":                         "podcast",
	"http://prismstandard.org/namespaces/1.2/basic/":                 "prism",
	"http://podlove.org/simple-chapters":                             "psc",
	"http://www.w3.org/1999/02/22-rdf-syntax-ns#":                    "rdf",
	"http://www.w3.org/2000/01/rdf-schema#":                          "rdfs",
	"http://purl.org/rss/1.0/modules/reference/":                     "ref",
	"http://purl.org/rss/1.0/modules/richequiv/":                     "reqv",
	"http://purl.org/rss/1.0/modules/search/":                        "search",
	"http://purl.org/rss/1.0/modules/slash/":                         "slash",
	"http://schemas.xmlsoap.org/soap/envelope/":                      "soap",
	"http://purl.org/rss/1.0/modules/servicestatus/":                 "ss",
	"http://hacks.benhammersley.com/rss/streaming/":                  "str",
	"http://purl.org/rss/1.0/modules/subscription/":                  "sub",
	"http://purl.org/rss/1.0/modules/syndication/":                   "sy",
	"http://schemas.pocketsoap.com/rss/myDescModule/":                "szf",
	"http://purl.org/rss/1.0/modules/taxonomy/":                      "taxo",
	"http://purl.org/syndication/thread/1.0":                         "thr",
	"http://purl.org/rss/1.0/modules/textinput/":                     "ti",
	"http://madskills.com/public/xml/rss/module/trackback/":          "trackback",
	"http://wellformedweb.org/commentAPI/":                           "wfw",
	"http://purl.org/rss/1.0/modules/wiki/":                          "wiki",
	"http://www.w3.org/1999/xhtml":                                   "xhtml",
	"http://www.w3.org/1999/xlink":                                   "xlink",
	"http://www.w3.org/XML/1998/namespace":                           "xml",
	"http://www.youtube.com/xml/schemas/2015":                        "yt",
}
