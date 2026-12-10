// Package ns maps well-known syndication XML namespace URIs to their canonical
// short prefixes and normalizes namespace URIs for tolerant matching.
package ns

import "strings"

// XMLNamespace is the W3C XML 1.0 reserved namespace URI (xml:*).
const XMLNamespace = "http://www.w3.org/XML/1998/namespace"

// NormalizeXMLSpace maps "xml" (case- and whitespace-insensitive, as emitted
// by encoding/xml for xml:* attributes) to XMLNamespace, trimming other values.
func NormalizeXMLSpace(space string) string {
	s := strings.TrimSpace(space)
	if strings.EqualFold(s, "xml") {
		return XMLNamespace
	}
	return s
}

// NormalizeURI canonicalizes a namespace URI for tolerant comparison: trims
// whitespace, lowercases, strips a leading http:// or https:// scheme, and
// trims trailing slashes.
func NormalizeURI(space string) string {
	s := strings.TrimSpace(space)
	if s == "" {
		return ""
	}
	s = strings.ToLower(s)
	if strings.HasPrefix(s, "http://") {
		s = s[len("http://"):]
	} else if strings.HasPrefix(s, "https://") {
		s = s[len("https://"):]
	}
	return strings.TrimRight(s, "/")
}

// CanonicalPrefix returns the well-known canonical prefix for a namespace URI
// (e.g. "http://search.yahoo.com/mrss/" -> "media"), or "" if unknown.
// Comparison ignores http/https scheme, case, and trailing slashes.
func CanonicalPrefix(space string) string {
	return canonicalNamespaces[NormalizeURI(space)]
}

// IsCanonicalNamespace reports whether space is a recognized syndication
// namespace URI.
func IsCanonicalNamespace(space string) bool {
	return CanonicalPrefix(space) != ""
}

// IsCanonicalPrefix reports whether prefix is a known canonical short prefix
// in the namespace registry (case-insensitive).
func IsCanonicalPrefix(prefix string) bool {
	return canonicalPrefixes[strings.ToLower(strings.TrimSpace(prefix))]
}

var canonicalPrefixes = func() map[string]bool {
	m := make(map[string]bool, len(canonicalNamespaces))
	for _, p := range canonicalNamespaces {
		m[p] = true
	}
	return m
}()

// Well-known syndication namespace URIs in normalized form (lowercased,
// scheme-stripped, no trailing slash).
var canonicalNamespaces = map[string]string{
	"www.w3.org/2005/atom":                                  "atom",
	"purl.org/atom/ns#":                                     "atom03",
	"creativecommons.org/ns#":                               "cc",
	"web.resource.org/cc":                                   "cc",
	"cyber.law.harvard.edu/rss/creativecommonsrssmodule.html": "creativecommons",
	"backend.userland.com/creativecommonsrssmodule":         "creativecommons",
	"purl.org/rss/1.0/modules/content":                      "content",
	"purl.org/dc/elements/1.1":                              "dc",
	"purl.org/dc/terms":                                     "dcterms",
	"rssnamespace.org/feedburner/ext/1.0":                   "feedburner",
	"xmlns.com/foaf/0.1":                                    "foaf",
	"www.w3.org/2003/01/geo/wgs84_pos#":                     "geo",
	"www.georss.org/georss":                                 "georss",
	"www.opengis.net/gml":                                   "gml",
	"www.itunes.com/dtds/podcast-1.0.dtd":                   "itunes",
	"search.yahoo.com/mrss":                                 "media",
	"a9.com/-/spec/opensearch/1.1":                          "opensearch",
	"a9.com/-/spec/opensearchrss/1.0":                       "opensearch",
	"podcastindex.org/namespace/1.0":                        "podcast",
	"prismstandard.org/namespaces/1.2/basic":                "prism",
	"podlove.org/simple-chapters":                           "psc",
	"www.w3.org/1999/02/22-rdf-syntax-ns#":                  "rdf",
	"www.w3.org/2000/01/rdf-schema#":                        "rdfs",
	"purl.org/rss/1.0/modules/slash":                        "slash",
	"purl.org/rss/1.0/modules/syndication":                  "sy",
	"purl.org/syndication/thread/1.0":                       "thr",
	"wellformedweb.org/commentapi":                          "wfw",
	"www.w3.org/1999/xhtml":                                 "xhtml",
	"www.w3.org/1999/xlink":                                 "xlink",
	"www.w3.org/xml/1998/namespace":                         "xml",
	"www.youtube.com/xml/schemas/2015":                      "yt",
}
