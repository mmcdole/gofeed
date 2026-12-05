package atom

import (
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mmcdole/gofeed/v2/internal/xmlutil"
)

var nativeNamespaces = []string{
	"",
	xmlutil.Atom10Namespace,
	xmlutil.Atom03Namespace,
}

// Option configures an atom.Parser.
type Option func(*Parser)

// WithMaxDocumentSize sets the maximum input size in bytes. Zero disables the limit.
func WithMaxDocumentSize(n int64) Option {
	return func(p *Parser) {
		p.maxBytes = n
		p.maxBytesSet = true
	}
}

// WithMaxDepth sets the maximum XML element nesting depth. Zero disables the limit.
func WithMaxDepth(n int) Option {
	return func(p *Parser) {
		p.maxDepth = n
		p.maxDepthSet = true
	}
}

// WithBaseURL sets a fallback base URL used to resolve relative URLs.
func WithBaseURL(rawURL string) Option {
	return func(p *Parser) {
		p.baseURL = xmlutil.ParseBaseURL(rawURL)
	}
}

// WithContentType supplies an HTTP Content-Type charset hint.
func WithContentType(ct string) Option {
	return func(p *Parser) {
		p.contentType = ct
	}
}

// WithDateParser overrides the function used to parse Atom dates.
func WithDateParser(fn func(string) (time.Time, error)) Option {
	return func(p *Parser) {
		p.dateParser = fn
	}
}

// Parser parses Atom 0.3 and 1.0 feeds. The zero value is ready to use with
// default limits and is safe for concurrent use.
type Parser struct {
	maxBytes    int64
	maxBytesSet bool
	maxDepth    int
	maxDepthSet bool
	baseURL     *url.URL
	contentType string
	dateParser  func(string) (time.Time, error)
}

// NewParser returns a configured Atom parser.
func NewParser(opts ...Option) *Parser {
	p := &Parser{}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	return p
}

func (p *Parser) maxDocumentSize() int64 {
	if p.maxBytesSet {
		return p.maxBytes
	}
	return xmlutil.DefaultMaxDocumentSize
}

func (p *Parser) maxElementDepth() int {
	if p.maxDepthSet {
		return p.maxDepth
	}
	return xmlutil.DefaultMaxDepth
}

func (p *Parser) parseDate(raw string) time.Time {
	if raw == "" {
		return time.Time{}
	}
	fn := p.dateParser
	if fn == nil {
		fn = xmlutil.ParseDate
	}
	t, err := fn(raw)
	if err != nil {
		return time.Time{}
	}
	return t
}

// Parse parses an Atom XML stream into a *Feed.
func (p *Parser) Parse(r io.Reader) (*Feed, error) {
	var lr *xmlutil.LimitedReader
	if lim := p.maxDocumentSize(); lim > 0 {
		lr = xmlutil.NewLimitedReader(r, lim)
		r = lr
	}

	c := xmlutil.NewCursor(r, xmlutil.CursorConfig{
		ContentType: p.contentType,
		BaseURL:     p.baseURL,
		MaxDepth:    p.maxElementDepth(),
	})

	if err := c.FindRoot(); err != nil {
		if lr != nil && lr.Err() == xmlutil.ErrDocumentTooLarge {
			return nil, xmlutil.ErrDocumentTooLarge
		}
		return nil, err
	}

	feed, err := p.parseRoot(c)
	if err != nil {
		if lr != nil && lr.Err() == xmlutil.ErrDocumentTooLarge {
			return nil, xmlutil.ErrDocumentTooLarge
		}
		return nil, err
	}
	return feed, nil
}

func (p *Parser) parseRoot(c *xmlutil.Cursor) (*Feed, error) {
	if !strings.EqualFold(c.Name(), "feed") {
		return nil, fmt.Errorf("gofeed: expected <feed> root element, got <%s>", c.Name())
	}

	f := &Feed{
		Entries:  []Entry{},
		Version:  parseVersion(c),
		Language: c.Lang(),
	}

	err := c.ForEachChild(func(name string) error {
		if !c.InNamespace(nativeNamespaces...) {
			el, err := c.ReadExtension()
			if err != nil {
				return err
			}
			f.Extensions = append(f.Extensions, el)
			return nil
		}
		var err error
		switch name {
		case "title":
			f.Title, err = parseTextConstruct(c, false)
		case "id":
			f.ID, err = c.ReadTextIRI()
		case "updated", "modified":
			f.UpdatedRaw, err = c.ReadText()
			if err == nil {
				f.Updated = p.parseDate(f.UpdatedRaw)
			}
		case "subtitle", "tagline":
			f.Subtitle, err = parseTextConstruct(c, false)
		case "rights", "copyright":
			f.Rights, err = parseTextConstruct(c, false)
		case "icon":
			f.Icon, err = c.ReadTextURL()
		case "logo":
			f.Logo, err = c.ReadTextURL()
		case "generator":
			f.Generator, err = parseGenerator(c)
		case "link":
			l, lerr := parseLink(c)
			if lerr != nil {
				return lerr
			}
			f.Links = append(f.Links, l)
		case "author":
			person, perr := parsePerson(c)
			if perr != nil {
				return perr
			}
			f.Authors = append(f.Authors, person)
		case "contributor":
			person, perr := parsePerson(c)
			if perr != nil {
				return perr
			}
			f.Contributors = append(f.Contributors, person)
		case "category":
			cat, cerr := parseCategory(c)
			if cerr != nil {
				return cerr
			}
			f.Categories = append(f.Categories, cat)
		case "entry":
			e, eerr := p.parseEntry(c)
			if eerr != nil {
				return eerr
			}
			f.Entries = append(f.Entries, e)
		default:
			el, eerr := c.ReadExtension()
			if eerr != nil {
				return eerr
			}
			f.Extensions = append(f.Extensions, el)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return f, nil
}

func (p *Parser) parseEntry(c *xmlutil.Cursor) (Entry, error) {
	e := Entry{Language: c.Lang()}

	err := c.ForEachChild(func(name string) error {
		if !c.InNamespace(nativeNamespaces...) {
			el, err := c.ReadExtension()
			if err != nil {
				return err
			}
			e.Extensions = append(e.Extensions, el)
			return nil
		}
		var err error
		switch name {
		case "title":
			e.Title, err = parseTextConstruct(c, false)
		case "id":
			e.ID, err = c.ReadTextIRI()
		case "updated", "modified":
			e.UpdatedRaw, err = c.ReadText()
			if err == nil {
				e.Updated = p.parseDate(e.UpdatedRaw)
			}
		case "published", "issued", "created":
			if e.PublishedRaw == "" || name == "published" || name == "issued" {
				e.PublishedRaw, err = c.ReadText()
				if err == nil {
					e.Published = p.parseDate(e.PublishedRaw)
				}
			} else {
				err = c.Skip()
			}
		case "summary":
			e.Summary, err = parseTextConstruct(c, false)
		case "rights", "copyright":
			e.Rights, err = parseTextConstruct(c, false)
		case "link":
			l, lerr := parseLink(c)
			if lerr != nil {
				return lerr
			}
			e.Links = append(e.Links, l)
		case "author":
			person, perr := parsePerson(c)
			if perr != nil {
				return perr
			}
			e.Authors = append(e.Authors, person)
		case "contributor":
			person, perr := parsePerson(c)
			if perr != nil {
				return perr
			}
			e.Contributors = append(e.Contributors, person)
		case "category":
			cat, cerr := parseCategory(c)
			if cerr != nil {
				return cerr
			}
			e.Categories = append(e.Categories, cat)
		case "content":
			e.Content, err = parseContent(c)
		case "source":
			src, serr := p.parseSource(c)
			if serr != nil {
				return serr
			}
			e.Source = src
		default:
			el, eerr := c.ReadExtension()
			if eerr != nil {
				return eerr
			}
			e.Extensions = append(e.Extensions, el)
		}
		return err
	})
	return e, err
}

func (p *Parser) parseSource(c *xmlutil.Cursor) (*Source, error) {
	s := &Source{}
	err := c.ForEachChild(func(name string) error {
		if !c.InNamespace(nativeNamespaces...) {
			el, err := c.ReadExtension()
			if err != nil {
				return err
			}
			s.Extensions = append(s.Extensions, el)
			return nil
		}
		var err error
		switch name {
		case "title":
			s.Title, err = parseTextConstruct(c, false)
		case "id":
			s.ID, err = c.ReadTextIRI()
		case "updated", "modified":
			s.UpdatedRaw, err = c.ReadText()
			if err == nil {
				s.Updated = p.parseDate(s.UpdatedRaw)
			}
		case "subtitle", "tagline":
			s.Subtitle, err = parseTextConstruct(c, false)
		case "rights", "copyright":
			s.Rights, err = parseTextConstruct(c, false)
		case "icon":
			s.Icon, err = c.ReadTextURL()
		case "logo":
			s.Logo, err = c.ReadTextURL()
		case "generator":
			s.Generator, err = parseGenerator(c)
		case "link":
			l, lerr := parseLink(c)
			if lerr != nil {
				return lerr
			}
			s.Links = append(s.Links, l)
		case "author":
			person, perr := parsePerson(c)
			if perr != nil {
				return perr
			}
			s.Authors = append(s.Authors, person)
		case "contributor":
			person, perr := parsePerson(c)
			if perr != nil {
				return perr
			}
			s.Contributors = append(s.Contributors, person)
		case "category":
			cat, cerr := parseCategory(c)
			if cerr != nil {
				return cerr
			}
			s.Categories = append(s.Categories, cat)
		default:
			el, eerr := c.ReadExtension()
			if eerr != nil {
				return eerr
			}
			s.Extensions = append(s.Extensions, el)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

func parseVersion(c *xmlutil.Cursor) string {
	if v := strings.TrimSpace(c.AttrValue("version")); v != "" {
		return v
	}
	switch c.RawSpace() {
	case xmlutil.Atom10Namespace:
		return "1.0"
	case xmlutil.Atom03Namespace:
		return "0.3"
	default:
		return "1.0"
	}
}

func parseLink(c *xmlutil.Cursor) (Link, error) {
	length, _ := strconv.ParseInt(strings.TrimSpace(c.AttrValue("length")), 10, 64)
	l := Link{
		Href:     c.AttrURI("href"),
		Hreflang: strings.TrimSpace(c.AttrValue("hreflang")),
		Rel:      strings.TrimSpace(c.AttrValue("rel")),
		Type:     strings.TrimSpace(c.AttrValue("type")),
		Title:    strings.TrimSpace(c.AttrValue("title")),
		Length:   length,
	}
	if err := c.Skip(); err != nil {
		return Link{}, err
	}
	return l, nil
}

func parsePerson(c *xmlutil.Cursor) (Person, error) {
	var person Person
	err := c.ForEachChild(func(name string) error {
		var err error
		switch name {
		case "name":
			person.Name, err = c.ReadText()
		case "email":
			person.Email, err = c.ReadText()
		case "uri", "url":
			person.URI, err = c.ReadTextURL()
		default:
			err = c.Skip()
		}
		return err
	})
	return person, err
}

func parseCategory(c *xmlutil.Cursor) (Category, error) {
	cat := Category{
		Term:   strings.TrimSpace(c.AttrValue("term")),
		Scheme: c.AttrIRI("scheme"),
		Label:  strings.TrimSpace(c.AttrValue("label")),
	}
	if err := c.Skip(); err != nil {
		return Category{}, err
	}
	return cat, nil
}

func parseGenerator(c *xmlutil.Cursor) (Generator, error) {
	uri := c.AttrURI("uri")
	if uri == "" {
		uri = c.AttrURI("url") // Atom 0.3
	}
	version := strings.TrimSpace(c.AttrValue("version"))
	val, err := c.ReadText()
	if err != nil {
		return Generator{}, err
	}
	return Generator{Value: val, URI: uri, Version: version}, nil
}

func parseContent(c *xmlutil.Cursor) (Content, error) {
	src := c.AttrURI("src")
	typ := strings.TrimSpace(c.AttrValue("type"))
	val, err := parseTextConstruct(c, true)
	if err != nil {
		return Content{}, err
	}
	return Content{Src: src, Type: typ, Value: val}, nil
}

func parseTextConstruct(c *xmlutil.Cursor, isContent bool) (string, error) {
	lowerType := normalizeMediaType(c.AttrValue("type"))
	lowerMode := strings.ToLower(strings.TrimSpace(c.AttrValue("mode")))
	xmlBase := c.XMLBase()

	// Atom 0.3 mode="base64" takes precedence over type.
	if lowerMode == "base64" {
		raw, err := c.ReadText()
		if err != nil {
			return "", err
		}
		if decoded, derr := base64.StdEncoding.DecodeString(raw); derr == nil {
			return string(decoded), nil
		}
		return raw, nil
	}

	// RFC 4287 §3.1.1.3: inline XHTML (unless Atom 0.3 mode="escaped").
	if strings.Contains(lowerType, "xhtml") && lowerMode != "escaped" {
		return c.ReadXHTML()
	}

	// Escaped XHTML (Atom 0.3 mode="escaped"): unescape, then unwrap a single
	// XHTML <div> and resolve relative HTML URI attributes against xml:base.
	if strings.Contains(lowerType, "xhtml") {
		raw, err := c.ReadText()
		if err != nil {
			return "", err
		}
		sub := xmlutil.NewCursor(strings.NewReader("<_>"+raw+"</_>"), xmlutil.CursorConfig{
			BaseURL:  xmlBase,
			MaxDepth: xmlutil.DefaultMaxDepth,
		})
		if err := sub.FindRoot(); err == nil {
			if unwrapped, uerr := sub.ReadXHTML(); uerr == nil {
				raw = unwrapped
			}
		}
		if xmlBase != nil {
			raw, _ = xmlutil.ResolveHTML(xmlBase, raw)
		}
		return raw, nil
	}

	// XML media types (RFC 4287 §4.1.3.3 rule 4, including text/xml).
	if isXMLMediaType(lowerType) {
		if lowerMode == "escaped" {
			return c.ReadText()
		}
		return c.ReadXMLMarkup()
	}

	// HTML (Atom 1.0 type="html" or Atom 0.3 type="text/html").
	if lowerType == "html" || lowerType == "text/html" {
		raw, err := c.ReadMarkup()
		if err != nil {
			return "", err
		}
		if xmlBase != nil {
			raw, _ = xmlutil.ResolveHTML(xmlBase, raw)
		}
		return raw, nil
	}

	// Plain text or text/* media types (preserves naked child markup if present,
	// e.g. Atom 0.3 default mode="xml").
	if lowerType == "" || lowerType == "text" || strings.HasPrefix(lowerType, "text/") || lowerMode == "escaped" {
		if lowerMode == "escaped" {
			return c.ReadText()
		}
		return c.ReadMarkup()
	}

	// RFC 4287 §4.1.3.3 rule 6: non-text, non-XML MIME types on atom:content are Base64.
	if (isContent && isBase64MediaType(lowerType)) || isBinaryMediaType(lowerType) {
		raw, err := c.ReadText()
		if err != nil {
			return "", err
		}
		if decoded, derr := base64.StdEncoding.DecodeString(raw); derr == nil {
			return string(decoded), nil
		}
		return raw, nil
	}

	return c.ReadMarkup()
}

func normalizeMediaType(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || !strings.Contains(s, ";") {
		return s
	}
	if mediaType, _, err := mime.ParseMediaType(s); err == nil {
		return mediaType
	}
	if semi := strings.IndexByte(s, ';'); semi >= 0 {
		return strings.TrimSpace(s[:semi])
	}
	return s
}

func isXMLMediaType(t string) bool {
	return strings.HasSuffix(t, "+xml") || strings.HasSuffix(t, "/xml")
}

func isBase64MediaType(t string) bool {
	slash := strings.IndexByte(t, '/')
	if slash <= 0 || slash == len(t)-1 {
		return false
	}
	return !strings.HasPrefix(t, "text/") && !isXMLMediaType(t)
}

func isBinaryMediaType(t string) bool {
	return strings.HasPrefix(t, "application/octet-stream") ||
		strings.HasPrefix(t, "image/") ||
		strings.HasPrefix(t, "audio/") ||
		strings.HasPrefix(t, "video/")
}
