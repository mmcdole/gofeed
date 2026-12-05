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

var (
	// ErrDocumentTooLarge is returned when input exceeds the configured maximum
	// document size.
	ErrDocumentTooLarge = xmlutil.ErrDocumentTooLarge

	// ErrMaxDepthExceeded is returned when XML nesting exceeds the configured
	// maximum element depth.
	ErrMaxDepthExceeded = xmlutil.ErrMaxDepthExceeded
)

var nativeNamespaces = []string{
	"",
	xmlutil.Atom10Namespace,
	xmlutil.Atom10AltNS,
	"https://www.w3.org/2005/Atom",
	xmlutil.Atom03Namespace,
}

// Parser parses Atom 0.3 and 1.0 feeds. A Parser is immutable after
// construction and safe for concurrent use across goroutines. The zero value
// is ready to use with default limits.
type Parser struct {
	maxBytes    int64
	maxBytesSet bool
	maxDepth    int
	maxDepthSet bool
	dateParser  func(string) (time.Time, error)
}

var defaultParser = NewParser()

// NewParser returns a configured immutable Atom parser.
func NewParser(opts ...Option) *Parser {
	p := &Parser{}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	return p
}

// Parse parses an Atom XML stream into a *Feed using the default Parser.
func Parse(r io.Reader, opts ...ParseOption) (*Feed, error) {
	return defaultParser.Parse(r, opts...)
}

// Parse parses an Atom XML stream into a *Feed.
func (p *Parser) Parse(r io.Reader, opts ...ParseOption) (*Feed, error) {
	var cfg parseConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	var lr *xmlutil.LimitedReader
	if lim := p.maxDocumentSize(); lim > 0 {
		lr = xmlutil.NewLimitedReader(r, lim)
		r = lr
	}

	c := xmlutil.NewCursor(r, xmlutil.CursorConfig{
		ContentType: cfg.contentType,
		BaseURL:     cfg.baseURL,
		MaxDepth:    p.maxElementDepth(),
	})

	if err := c.FindRoot(); err != nil {
		if lr != nil && lr.Err() == ErrDocumentTooLarge {
			return nil, ErrDocumentTooLarge
		}
		return nil, err
	}

	feed, err := p.parseRoot(c)
	if lr != nil && lr.Err() == ErrDocumentTooLarge {
		return nil, ErrDocumentTooLarge
	}
	if err != nil {
		return nil, err
	}
	return feed, nil
}

// Option configures an atom.Parser constructed via NewParser.
type Option func(*Parser)

// WithMaxDocumentSize sets the maximum input size in bytes. Pass 0 to disable.
func WithMaxDocumentSize(n int64) Option {
	return func(p *Parser) {
		if n < 0 {
			n = 0
		}
		p.maxBytes = n
		p.maxBytesSet = true
	}
}

// WithMaxDepth sets the maximum XML element nesting depth. Pass 0 to disable.
func WithMaxDepth(n int) Option {
	return func(p *Parser) {
		if n < 0 {
			n = 0
		}
		p.maxDepth = n
		p.maxDepthSet = true
	}
}

// WithDateParser overrides the function used to parse Atom dates. A non-nil
// error leaves the parsed time.Time zero while preserving the *Raw field.
func WithDateParser(fn func(string) (time.Time, error)) Option {
	return func(p *Parser) {
		p.dateParser = fn
	}
}

// ParseOption provides per-document metadata to Parser.Parse.
type ParseOption func(*parseConfig)

type parseConfig struct {
	baseURL     *url.URL
	contentType string
}

// WithBaseURL sets a fallback base URL used to resolve relative URLs.
func WithBaseURL(rawURL string) ParseOption {
	return func(c *parseConfig) {
		c.baseURL = xmlutil.ParseBaseURL(rawURL)
	}
}

// WithContentType supplies an HTTP Content-Type charset hint.
func WithContentType(ct string) ParseOption {
	return func(c *parseConfig) {
		c.contentType = ct
	}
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

func (p *Parser) parseRoot(c *xmlutil.Cursor) (*Feed, error) {
	if !strings.EqualFold(c.Name(), "feed") {
		return nil, fmt.Errorf("atom: expected <feed> root element, got <%s>", c.Name())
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
			f.Title, err = p.parseTextConstruct(c, false)
		case "id":
			f.ID, err = c.ReadTextIRI()
		case "updated", "modified":
			f.UpdatedRaw, err = c.ReadText()
			if err == nil {
				f.Updated = p.parseDate(f.UpdatedRaw)
			}
		case "subtitle", "tagline":
			f.Subtitle, err = p.parseTextConstruct(c, false)
		case "rights", "copyright":
			f.Rights, err = p.parseTextConstruct(c, false)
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
			e.Title, err = p.parseTextConstruct(c, false)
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
			e.Summary, err = p.parseTextConstruct(c, false)
		case "rights", "copyright":
			e.Rights, err = p.parseTextConstruct(c, false)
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
			e.Content, err = p.parseContent(c)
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
			s.Title, err = p.parseTextConstruct(c, false)
		case "id":
			s.ID, err = c.ReadTextIRI()
		case "updated", "modified":
			s.UpdatedRaw, err = c.ReadText()
			if err == nil {
				s.Updated = p.parseDate(s.UpdatedRaw)
			}
		case "subtitle", "tagline":
			s.Subtitle, err = p.parseTextConstruct(c, false)
		case "rights", "copyright":
			s.Rights, err = p.parseTextConstruct(c, false)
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
	case xmlutil.Atom03Namespace:
		return "0.3"
	default:
		return "1.0"
	}
}

func parseLink(c *xmlutil.Cursor) (Link, error) {
	length, _ := strconv.ParseInt(strings.TrimSpace(c.AttrValue("length")), 10, 64)
	rel := strings.TrimSpace(c.AttrValue("rel"))
	if rel == "" {
		rel = "alternate"
	}
	l := Link{
		Href:     c.AttrURI("href"),
		Hreflang: strings.TrimSpace(c.AttrValue("hreflang")),
		Rel:      rel,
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
		if !c.InNamespace(nativeNamespaces...) {
			return c.Skip()
		}
		var err error
		switch name {
		case "name":
			person.Name, err = c.ReadText()
		case "email":
			person.Email, err = c.ReadText()
		case "uri", "url", "homepage":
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
	uri := c.AttrURL("uri")
	if uri == "" {
		uri = c.AttrURL("url") // Atom 0.3
	}
	version := strings.TrimSpace(c.AttrValue("version"))
	val, err := c.ReadText()
	if err != nil {
		return Generator{}, err
	}
	return Generator{Value: val, URI: uri, Version: version}, nil
}

func (p *Parser) parseContent(c *xmlutil.Cursor) (Content, error) {
	src := c.AttrURL("src")
	typ := strings.TrimSpace(c.AttrValue("type"))
	val, err := p.parseTextConstruct(c, true)
	if err != nil {
		return Content{}, err
	}
	return Content{Src: src, Type: typ, Value: val}, nil
}

func (p *Parser) parseTextConstruct(c *xmlutil.Cursor, isContent bool) (string, error) {
	lowerType := normalizeMediaType(c.AttrValue("type"))
	lowerMode := strings.ToLower(strings.TrimSpace(c.AttrValue("mode")))
	xmlBase := c.XMLBase()

	// Atom 0.3 mode="base64" takes precedence over type.
	if lowerMode == "base64" {
		raw, err := c.ReadText()
		if err != nil {
			return "", err
		}
		if decoded, ok := decodeBase64Lenient(raw); ok {
			return decoded, nil
		}
		return raw, nil
	}

	// RFC 4287 §3.1.1.3: inline XHTML (unless Atom 0.3 mode="escaped").
	if strings.Contains(lowerType, "xhtml") && lowerMode != "escaped" {
		return c.ReadXHTML()
	}

	// Escaped XHTML (Atom 0.3 mode="escaped"): unescape, unwrap single XHTML
	// <div>, and resolve HTML URI attributes against xmlBase once.
	if strings.Contains(lowerType, "xhtml") {
		raw, err := c.ReadText()
		if err != nil {
			return "", err
		}
		sub := xmlutil.NewCursor(strings.NewReader("<_>"+raw+"</_>"), xmlutil.CursorConfig{
			BaseURL:  xmlBase,
			MaxDepth: p.maxElementDepth(),
		})
		if err := sub.FindRoot(); err == nil {
			if unwrapped, uerr := sub.ReadXHTML(); uerr == nil {
				// sub.ReadXHTML resolves inner xml:base attrs; resolve outer
				// xmlBase if sub had no inner xml:base attribute on <_>.
				if xmlBase != nil {
					unwrapped, _ = xmlutil.ResolveHTML(xmlBase, unwrapped)
				}
				return unwrapped, nil
			} else if uerr == ErrMaxDepthExceeded {
				return "", ErrMaxDepthExceeded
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
		if decoded, ok := decodeBase64Lenient(raw); ok {
			return decoded, nil
		}
		return raw, nil
	}

	return c.ReadMarkup()
}

func decodeBase64Lenient(raw string) (string, bool) {
	cleaned := strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, raw)
	decoded, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil {
		return "", false
	}
	return string(decoded), true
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
	if strings.HasSuffix(t, "+xml") || strings.HasSuffix(t, "/xml") {
		return true
	}
	switch t {
	case "text/xml-external-parsed-entity",
		"application/xml-external-parsed-entity",
		"application/xml-dtd":
		return true
	}
	return false
}

func isBase64MediaType(t string) bool {
	slash := strings.IndexByte(t, '/')
	if slash <= 0 || slash == len(t)-1 {
		return false
	}
	return !strings.HasPrefix(t, "text/") && !isXMLMediaType(t)
}

func isBinaryMediaType(t string) bool {
	if strings.HasPrefix(t, "image/") ||
		strings.HasPrefix(t, "audio/") ||
		strings.HasPrefix(t, "video/") {
		return true
	}
	switch t {
	case "application/octet-stream",
		"application/pdf",
		"application/zip",
		"application/gzip",
		"application/x-gzip",
		"application/ogg":
		return true
	}
	return false
}
