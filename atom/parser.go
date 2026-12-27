package atom

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mmcdole/gofeed/v2/internal/feed"
	"github.com/mmcdole/gofeed/v2/internal/ns"
	"github.com/mmcdole/gofeed/v2/internal/xmlfeed"
)

var (
	// ErrDocumentTooLarge is returned when input exceeds the configured maximum
	// document size.
	ErrDocumentTooLarge = feed.ErrDocumentTooLarge

	// ErrMaxDepthExceeded is returned when XML nesting exceeds the configured
	// maximum element depth.
	ErrMaxDepthExceeded = feed.ErrMaxDepthExceeded
)

const (
	atom10Namespace = "http://www.w3.org/2005/Atom"
	atom03Namespace = "http://purl.org/atom/ns#"
)

var nativeNamespaces = []string{
	"",
	"atom",
	atom10Namespace,
	atom03Namespace,
}

// Parser parses Atom 0.3 and 1.0 feeds. A Parser is immutable after
// construction and safe for concurrent use across goroutines. The zero value
// is ready to use with default limits.
type Parser struct {
	cfg feed.ParserConfig
}

var defaultParser = &Parser{}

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

// ParseString parses an Atom XML string into a *Feed using the default Parser.
func ParseString(s string, opts ...ParseOption) (*Feed, error) {
	return defaultParser.ParseString(s, opts...)
}

// Parse parses an Atom XML stream into a *Feed.
func (p *Parser) Parse(r io.Reader, opts ...ParseOption) (*Feed, error) {
	if r == nil {
		return nil, errors.New("atom: nil reader")
	}
	var cfg parseConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	r, lr := p.cfg.WrapReader(r)

	c := xmlfeed.NewCursor(r, xmlfeed.CursorConfig{
		ContentType: cfg.contentType,
		BaseURL:     cfg.baseURL,
		MaxDepth:    p.cfg.DepthLimit(),
	})

	var f *Feed
	err := c.FindRoot()
	if err == nil {
		f, err = p.parseRoot(c)
	}
	if lr != nil && lr.Err() == ErrDocumentTooLarge {
		return nil, ErrDocumentTooLarge
	}
	if err != nil {
		return nil, err
	}
	return f, nil
}

// ParseString parses an Atom XML string into a *Feed.
func (p *Parser) ParseString(s string, opts ...ParseOption) (*Feed, error) {
	return p.Parse(strings.NewReader(s), opts...)
}

// Option configures an atom.Parser constructed via NewParser.
type Option func(*Parser)

// WithMaxDocumentSize sets the maximum input size in bytes. 0 uses the
// default (32 MiB); negative values disable the limit.
func WithMaxDocumentSize(n int64) Option {
	return func(p *Parser) {
		p.cfg.MaxBytes = n
	}
}

// WithMaxDepth sets the maximum XML element nesting depth. 0 uses the default
// (128); negative values disable the limit.
func WithMaxDepth(n int) Option {
	return func(p *Parser) {
		p.cfg.MaxDepth = n
	}
}

// WithDateParser overrides the function used to parse Atom dates. A non-nil
// error leaves the parsed time.Time zero while preserving the *Raw field.
func WithDateParser(fn func(string) (time.Time, error)) Option {
	return func(p *Parser) {
		p.cfg.DateParser = fn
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
		c.baseURL = feed.ParseBaseURL(rawURL)
	}
}

// WithContentType supplies an HTTP Content-Type charset hint.
func WithContentType(ct string) ParseOption {
	return func(c *parseConfig) {
		c.contentType = ct
	}
}

func (p *Parser) parseDate(raw string) time.Time {
	return p.cfg.ParseDate(raw)
}

func (p *Parser) parseRoot(c *xmlfeed.Cursor) (*Feed, error) {
	if !strings.EqualFold(c.Name(), "feed") {
		return nil, fmt.Errorf("atom: expected <feed> root element, got <%s>", c.Name())
	}

	// Tolerate a bogus default namespace stamped on <feed> unless it is a
	// recognized extension namespace.
	native := nativeNamespaces
	if space := c.RawSpace(); space != "" && !c.InNamespace(nativeNamespaces...) && !ns.IsCanonicalNamespace(space) {
		native = append([]string{space}, nativeNamespaces...)
	}

	var meta Source
	var ranks metaRanks
	entries := []Entry{}
	ver := parseVersion(c)
	lang := c.Lang()

	err := c.ForEachChild(func(name string) error {
		if !c.InNamespace(native...) {
			el, err := c.ReadExtension()
			if err != nil {
				return err
			}
			meta.Extensions = append(meta.Extensions, el)
			return nil
		}
		if name == "entry" {
			e, err := p.parseEntry(c, native, ver)
			if err != nil {
				return err
			}
			entries = append(entries, e)
			return nil
		}
		return p.parseMetaChild(c, native, name, &meta, &ranks)
	})
	if err != nil {
		return nil, err
	}
	return &Feed{
		Title:        meta.Title,
		ID:           meta.ID,
		Updated:      meta.Updated,
		UpdatedRaw:   meta.UpdatedRaw,
		Subtitle:     meta.Subtitle,
		Links:        meta.Links,
		Language:     lang,
		Generator:    meta.Generator,
		Icon:         meta.Icon,
		Logo:         meta.Logo,
		Rights:       meta.Rights,
		Contributors: meta.Contributors,
		Authors:      meta.Authors,
		Categories:   meta.Categories,
		Entries:      entries,
		Version:      ver,
		Extensions:   meta.Extensions,
	}, nil
}

func (p *Parser) parseEntry(c *xmlfeed.Cursor, native []string, version string) (Entry, error) {
	e := Entry{Language: c.Lang()}
	var updatedRank, publishedRank, rightsRank int

	err := c.ForEachChild(func(name string) error {
		if !c.InNamespace(native...) {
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
			var v string
			v, err = p.parseTextConstruct(c, textConstruct)
			if err == nil && v != "" {
				e.Title = v
			}
		case "id":
			var v string
			v, err = c.ReadText()
			if err == nil && v != "" {
				e.ID = v
			}
		case "updated", "modified":
			rank := elementRank(name, "updated")
			var v string
			v, err = c.ReadText()
			if err == nil && shouldAssignRanked(e.UpdatedRaw, updatedRank, v, rank) {
				e.UpdatedRaw = v
				e.Updated = p.parseDate(v)
				updatedRank = rank
			}
		case "published", "issued", "created":
			rank := publishedElementRank(name)
			var v string
			v, err = c.ReadText()
			if err == nil && shouldAssignRanked(e.PublishedRaw, publishedRank, v, rank) {
				e.PublishedRaw = v
				e.Published = p.parseDate(v)
				publishedRank = rank
			}
		case "summary":
			var v string
			v, err = p.parseTextConstruct(c, textConstruct)
			if err == nil && v != "" {
				e.Summary = v
			}
		case "rights", "copyright":
			rank := elementRank(name, "rights")
			var v string
			v, err = p.parseTextConstruct(c, textConstruct)
			if err == nil && shouldAssignRanked(e.Rights, rightsRank, v, rank) {
				e.Rights = v
				rightsRank = rank
			}
		case "link":
			l, lerr := parseLink(c)
			if lerr != nil {
				return lerr
			}
			e.Links = append(e.Links, l)
		case "author":
			person, perr := parsePerson(c, native)
			if perr != nil {
				return perr
			}
			e.Authors = append(e.Authors, person)
		case "contributor":
			person, perr := parsePerson(c, native)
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
			var content Content
			content, err = p.parseContent(c, version)
			if err == nil && content != (Content{}) {
				e.Content = content
			}
		case "source":
			src, serr := p.parseSource(c, native)
			if serr != nil {
				return serr
			}
			if src != nil {
				e.Source = src
			}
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

func (p *Parser) parseSource(c *xmlfeed.Cursor, native []string) (*Source, error) {
	inheritedLang := c.Lang()
	_, hasOwnLang := c.AttrNS(ns.XMLNamespace, "lang")
	s := &Source{}
	var ranks metaRanks
	err := c.ForEachChild(func(name string) error {
		if !c.InNamespace(native...) {
			el, err := c.ReadExtension()
			if err != nil {
				return err
			}
			s.Extensions = append(s.Extensions, el)
			return nil
		}
		return p.parseMetaChild(c, native, name, s, &ranks)
	})
	if err != nil {
		return nil, err
	}
	if s.isEmpty() && !hasOwnLang {
		return nil, nil
	}
	s.Language = inheritedLang
	return s, nil
}

type metaRanks struct {
	updated  int
	subtitle int
	rights   int
}

func (p *Parser) parseMetaChild(c *xmlfeed.Cursor, native []string, name string, dst *Source, ranks *metaRanks) error {
	var err error
	switch name {
	case "title":
		var v string
		v, err = p.parseTextConstruct(c, textConstruct)
		if err == nil && v != "" {
			dst.Title = v
		}
	case "id":
		var v string
		v, err = c.ReadText()
		if err == nil && v != "" {
			dst.ID = v
		}
	case "updated", "modified":
		rank := elementRank(name, "updated")
		var v string
		v, err = c.ReadText()
		if err == nil && shouldAssignRanked(dst.UpdatedRaw, ranks.updated, v, rank) {
			dst.UpdatedRaw = v
			dst.Updated = p.parseDate(v)
			ranks.updated = rank
		}
	case "subtitle", "tagline":
		rank := elementRank(name, "subtitle")
		var v string
		v, err = p.parseTextConstruct(c, textConstruct)
		if err == nil && shouldAssignRanked(dst.Subtitle, ranks.subtitle, v, rank) {
			dst.Subtitle = v
			ranks.subtitle = rank
		}
	case "rights", "copyright":
		rank := elementRank(name, "rights")
		var v string
		v, err = p.parseTextConstruct(c, textConstruct)
		if err == nil && shouldAssignRanked(dst.Rights, ranks.rights, v, rank) {
			dst.Rights = v
			ranks.rights = rank
		}
	case "icon":
		var v string
		v, err = c.ReadTextURL()
		if err == nil && v != "" {
			dst.Icon = v
		}
	case "logo":
		var v string
		v, err = c.ReadTextURL()
		if err == nil && v != "" {
			dst.Logo = v
		}
	case "generator":
		var g Generator
		g, err = parseGenerator(c)
		if err == nil && g != (Generator{}) {
			dst.Generator = g
		}
	case "link":
		l, lerr := parseLink(c)
		if lerr != nil {
			return lerr
		}
		dst.Links = append(dst.Links, l)
	case "author":
		person, perr := parsePerson(c, native)
		if perr != nil {
			return perr
		}
		dst.Authors = append(dst.Authors, person)
	case "contributor":
		person, perr := parsePerson(c, native)
		if perr != nil {
			return perr
		}
		dst.Contributors = append(dst.Contributors, person)
	case "category":
		cat, cerr := parseCategory(c)
		if cerr != nil {
			return cerr
		}
		dst.Categories = append(dst.Categories, cat)
	default:
		el, eerr := c.ReadExtension()
		if eerr != nil {
			return eerr
		}
		dst.Extensions = append(dst.Extensions, el)
	}
	return err
}

func (s *Source) isEmpty() bool {
	return s.Title == "" &&
		s.ID == "" &&
		s.Updated.IsZero() &&
		s.UpdatedRaw == "" &&
		s.Subtitle == "" &&
		len(s.Links) == 0 &&
		s.Language == "" &&
		s.Generator == (Generator{}) &&
		s.Icon == "" &&
		s.Logo == "" &&
		s.Rights == "" &&
		len(s.Contributors) == 0 &&
		len(s.Authors) == 0 &&
		len(s.Categories) == 0 &&
		len(s.Extensions) == 0
}

func elementRank(name, primary string) int {
	if name == primary {
		return 2
	}
	return 1
}

func publishedElementRank(name string) int {
	switch name {
	case "published":
		return 3
	case "issued":
		return 2
	default:
		return 1
	}
}

// shouldAssignRanked reports whether incoming value val with precedence rank
// should replace cur (with curRank). Empty incoming values never clobber a
// non-empty current value, and lower-precedence Atom 0.3 aliases never
// overwrite a higher-precedence Atom 1.0 element.
func shouldAssignRanked(cur string, curRank int, val string, rank int) bool {
	if val == "" {
		return false
	}
	return cur == "" || rank >= curRank
}

func parseVersion(c *xmlfeed.Cursor) string {
	if v, ok := c.AttrNS("", "version"); ok {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	if ns.NormalizeURI(c.RawSpace()) == ns.NormalizeURI(atom03Namespace) {
		return "0.3"
	}
	return "1.0"
}

func parseLink(c *xmlfeed.Cursor) (Link, error) {
	length, err := strconv.ParseInt(c.AttrValue("length"), 10, 64)
	if err != nil || length < 0 {
		length = 0
	}
	rel := c.AttrValue("rel")
	if rel == "" {
		rel = "alternate"
	}
	l := Link{
		Href:     c.AttrURI("href"),
		Hreflang: c.AttrValue("hreflang"),
		Rel:      rel,
		Type:     c.AttrValue("type"),
		Title:    c.AttrValue("title"),
		Length:   length,
	}
	if err := c.Skip(); err != nil {
		return Link{}, err
	}
	return l, nil
}

func parsePerson(c *xmlfeed.Cursor, native []string) (Person, error) {
	var person Person
	err := c.ForEachChild(func(name string) error {
		if !c.InNamespace(native...) {
			return c.Skip()
		}
		var err error
		switch name {
		case "name":
			var v string
			v, err = c.ReadText()
			if err == nil && v != "" {
				person.Name = v
			}
		case "email":
			var v string
			v, err = c.ReadText()
			if err == nil && v != "" {
				person.Email = v
			}
		case "uri", "url", "homepage":
			var v string
			v, err = c.ReadTextURL()
			if err == nil && v != "" {
				person.URI = v
			}
		default:
			err = c.Skip()
		}
		return err
	})
	return person, err
}

func parseCategory(c *xmlfeed.Cursor) (Category, error) {
	cat := Category{
		Term:   c.AttrValue("term"),
		Scheme: c.AttrValue("scheme"),
		Label:  c.AttrValue("label"),
	}
	if err := c.Skip(); err != nil {
		return Category{}, err
	}
	return cat, nil
}

func parseGenerator(c *xmlfeed.Cursor) (Generator, error) {
	uri := c.AttrURL("uri")
	if uri == "" {
		uri = c.AttrURL("url") // Atom 0.3
	}
	version := c.AttrValue("version")
	val, err := c.ReadText()
	if err != nil {
		return Generator{}, err
	}
	return Generator{Value: val, URI: uri, Version: version}, nil
}

func (p *Parser) parseContent(c *xmlfeed.Cursor, version string) (Content, error) {
	src := c.AttrURL("src")
	typ := c.AttrValue("type")
	kind := contentConstruct
	if version == "1.0" && src == "" {
		kind = inlineContent
	}
	val, err := p.parseTextConstruct(c, kind)
	if err != nil {
		return Content{}, err
	}
	return Content{Src: src, Type: typ, Value: val}, nil
}

type constructKind uint8

const (
	textConstruct constructKind = iota
	contentConstruct
	inlineContent // Atom 1.0 content without src
)

func (p *Parser) parseTextConstruct(c *xmlfeed.Cursor, kind constructKind) (string, error) {
	lowerType := normalizeMediaType(c.AttrValue("type"))
	lowerMode := strings.ToLower(c.AttrValue("mode"))
	xmlBase := c.XMLBase()

	// Atom 0.3 mode="base64" takes precedence over type.
	if lowerMode == "base64" {
		raw, err := c.ReadText()
		if err != nil {
			return "", err
		}
		decoded, ok := decodeBase64UTF8(raw)
		if !ok {
			return raw, nil
		}
		if xmlBase != nil && (isXHTMLMediaType(lowerType) || lowerType == "html" || lowerType == "text/html") {
			return xmlfeed.ResolveHTML(xmlBase, decoded), nil
		}
		return decoded, nil
	}

	// RFC 4287 §3.1.1.3: inline XHTML (unless Atom 0.3 mode="escaped").
	if isXHTMLMediaType(lowerType) && lowerMode != "escaped" {
		return c.ReadXHTML()
	}

	// Escaped XHTML (Atom 0.3 mode="escaped"): decode text and resolve relative
	// HTML URI attributes against xmlBase when active.
	if isXHTMLMediaType(lowerType) {
		raw, err := c.ReadText()
		if err != nil {
			return "", err
		}
		if xmlBase != nil {
			raw = xmlfeed.ResolveHTML(xmlBase, raw)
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
		return c.ReadHTML()
	}

	// Plain text or text/* media types (preserves naked child markup if present,
	// e.g. Atom 0.3 default mode="xml").
	isTextMedia := strings.HasPrefix(lowerType, "text/")
	if lowerType == "" || lowerType == "text" || isTextMedia || lowerMode == "escaped" {
		if lowerMode == "escaped" {
			return c.ReadText()
		}
		// RFC 4287 §4.1.3.3 rule 5: spaces in a text/* payload such
		// as CSV can be part of the first or last field.
		if kind == inlineContent && isTextMedia {
			return c.ReadTextMedia()
		}
		return c.ReadMarkup()
	}

	// RFC 4287 §4.1.3.3 rule 6: non-text, non-XML MIME types on atom:content are
	// Base64. Only decode into a Go string when the payload is valid UTF-8 so
	// binary payloads (e.g. PNG/PDF) stay intact and JSON-safe.
	if (kind != textConstruct && isBase64MediaType(lowerType)) || isBinaryMediaType(lowerType) {
		raw, err := c.ReadText()
		if err != nil {
			return "", err
		}
		if decoded, ok := decodeBase64UTF8(raw); ok {
			return decoded, nil
		}
		return raw, nil
	}

	return c.ReadMarkup()
}

func isXHTMLMediaType(t string) bool {
	return t == "xhtml" || t == "application/xhtml+xml"
}

func decodeBase64UTF8(raw string) (string, bool) {
	cleaned := strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, raw)
	decoded, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil || !utf8.Valid(decoded) {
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
	semi := strings.IndexByte(s, ';')
	return strings.TrimSpace(s[:semi])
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
