// Package ns maps well-known syndication XML namespace URIs to their canonical
// short prefixes.
package ns

import "strings"

// CanonicalPrefix returns the well-known canonical prefix for a namespace URI
// (e.g. "http://search.yahoo.com/mrss/" -> "media"), or "" if unknown.
func CanonicalPrefix(space string) string {
	return canonicalNamespaces[strings.TrimSpace(space)]
}

// IsCanonicalNamespace reports whether space is a recognized extension
// namespace URI.
func IsCanonicalNamespace(space string) bool {
	return CanonicalPrefix(space) != ""
}

// IsCanonicalPrefix reports whether prefix is a known canonical short prefix
// in the namespace registry.
func IsCanonicalPrefix(prefix string) bool {
	return canonicalPrefixes[prefix]
}

var canonicalPrefixes = func() map[string]bool {
	m := make(map[string]bool, len(canonicalNamespaces))
	for _, p := range canonicalNamespaces {
		m[p] = true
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
