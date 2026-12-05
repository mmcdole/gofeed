package shared

import (
	"errors"
	"strings"

	"github.com/mmcdole/gofeed/extensions"
	xpp "github.com/mmcdole/goxpp/v2"
)

// MaxXMLDepth caps recursive descent in extension and Atom XHTML element trees
// to prevent stack overflow on maliciously nested XML.
const MaxXMLDepth = 512

// ErrMaxXMLDepth is returned when XML nesting exceeds MaxXMLDepth.
var ErrMaxXMLDepth = errors.New("gofeed: XML nesting exceeds maximum depth")

const (
	Atom10Namespace   = "http://www.w3.org/2005/Atom"
	Atom03Namespace   = "http://purl.org/atom/ns#"
	RDFNamespace      = "http://www.w3.org/1999/02/22-rdf-syntax-ns#"
	RSS10Namespace    = "http://purl.org/rss/1.0/"
	RSS09Namespace    = "http://channel.netscape.com/rdf/simple/0.9/"
	RSS09AltNamespace = "http://my.netscape.com/rdf/simple/0.9/"
)

// InNamespace reports whether the current element's resolved namespace is
// one of namespaces.
func InNamespace(p *xpp.Parser, namespaces ...string) bool {
	space := strings.TrimSpace(p.Space())
	for _, namespace := range namespaces {
		if space == namespace {
			return true
		}
	}
	return false
}

// IsExtension reports whether the current element is outside the native
// namespaces supplied by the format parser.
func IsExtension(p *xpp.Parser, nativeNamespaces ...string) bool {
	return !InNamespace(p, nativeNamespaces...)
}

// IsCanonicalNamespace reports whether space is a recognized extension
// namespace (one with a canonical prefix).
func IsCanonicalNamespace(space string) bool {
	_, ok := canonicalNamespaces[strings.TrimSpace(space)]
	return ok
}

// ParseExtension parses the current element of the
// XMLPullParser as an extension element and updates
// the extension map
func ParseExtension(fe ext.Extensions, p *xpp.Parser) (ext.Extensions, error) {
	prefix := PrefixForNamespace(p.Space(), p)

	result, err := parseExtensionElement(p, 1)
	if err != nil {
		return nil, err
	}

	// Ensure the extension prefix map exists
	if _, ok := fe[prefix]; !ok {
		fe[prefix] = map[string][]ext.Extension{}
	}
	// Ensure the extension element slice exists
	if _, ok := fe[prefix][p.Name()]; !ok {
		fe[prefix][p.Name()] = []ext.Extension{}
	}

	fe[prefix][p.Name()] = append(fe[prefix][p.Name()], result)
	return fe, nil
}

func parseExtensionElement(p *xpp.Parser, depth int) (e ext.Extension, err error) {
	if depth > MaxXMLDepth {
		return e, ErrMaxXMLDepth
	}
	if err = p.Expect(xpp.StartTag, "*"); err != nil {
		return e, err
	}

	e.Name = p.Name()
	e.Children = map[string][]ext.Extension{}
	e.Attrs = map[string]string{}

	for _, attr := range p.Attrs() {
		// Skip namespace declarations (xmlns="..." and xmlns:prefix="...") so
		// they never leak into extension attributes or overwrite real
		// attributes sharing the same local name.
		if attr.Name.Space == "xmlns" || (attr.Name.Space == "" && attr.Name.Local == "xmlns") {
			continue
		}
		// TODO: Alright that we are stripping
		// namespace information from attributes ?
		e.Attrs[attr.Name.Local] = attr.Value
	}

	var value strings.Builder
	for {
		tok, err := p.Next()
		if err != nil {
			return e, err
		}

		if tok == xpp.EndTag {
			break
		}

		if tok == xpp.StartTag {
			if err := resolveAttrs(p); err != nil {
				return e, err
			}
			child, err := parseExtensionElement(p, depth+1)
			if err != nil {
				return e, err
			}

			if _, ok := e.Children[child.Name]; !ok {
				e.Children[child.Name] = []ext.Extension{}
			}

			e.Children[child.Name] = append(e.Children[child.Name], child)
		} else if tok == xpp.Text {
			value.WriteString(p.Text())
		}
	}

	e.Value = strings.TrimSpace(value.String())

	if err = p.Expect(xpp.EndTag, e.Name); err != nil {
		return e, err
	}

	return e, nil
}

func PrefixForNamespace(space string, p *xpp.Parser) string {
	// Namespace URI comparisons ignore surrounding whitespace in declarations.
	space = strings.TrimSpace(space)

	// First we check if the global namespace map
	// contains an entry for this namespace/prefix.
	// This way we can use the canonical prefix for this
	// ns instead of the one defined in the feed.
	if prefix, ok := canonicalNamespaces[space]; ok {
		return prefix
	}

	// Next we check if the feed itself declared a prefix for this
	// namespace and return it if we have a result.
	if prefix, ok := p.PrefixForURI(space); ok && prefix != "" {
		return prefix
	}

	// Fall back to the value itself: a namespace bound only as the default
	// yields its URI (a non-empty, collision-free key), and an undeclared
	// prefix arrives in Space as the raw prefix and maps to itself.
	return space
}

// Namespaces taken from github.com/kurtmckee/feedparser
// These are used for determining canonical name space prefixes
// for many of the popular RSS/Atom extensions.
//
// These canonical prefixes override any prefixes used in the feed itself.
var canonicalNamespaces = map[string]string{
	Atom10Namespace: "atom",
	Atom03Namespace: "atom03",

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
	"http://purl.org/rss/1.0/modules/content/":                       "content",
	"http://my.theinfo.org/changed/1.0/rss/":                         "cp",
	"http://purl.org/dc/elements/1.1/":                               "dc",
	"http://purl.org/dc/terms/":                                      "dcterms",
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
	"http://www.itunes.com/dtds/podcast-1.0.dtd":                     "itunes",
	"http://example.com/DTDs/PodCast-1.0.dtd":                        "itunes",
	"http://purl.org/rss/1.0/modules/link/":                          "l",
	"http://search.yahoo.com/mrss":                                   "media",
	"http://search.yahoo.com/mrss/":                                  "media",
	"http://madskills.com/public/xml/rss/module/pingback/":           "pingback",
	"http://prismstandard.org/namespaces/1.2/basic/":                 "prism",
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
	"http://purl.org/rss/1.0/modules/threading/":                     "thr",
	"http://purl.org/rss/1.0/modules/textinput/":                     "ti",
	"http://madskills.com/public/xml/rss/module/trackback/":          "trackback",
	"http://wellformedweb.org/commentAPI/":                           "wfw",
	"http://purl.org/rss/1.0/modules/wiki/":                          "wiki",
	"http://www.w3.org/1999/xhtml":                                   "xhtml",
	"http://www.w3.org/1999/xlink":                                   "xlink",
	"http://www.w3.org/XML/1998/namespace":                           "xml",
	"http://podlove.org/simple-chapters":                             "psc",
}
