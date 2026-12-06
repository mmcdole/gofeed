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

	"github.com/mmcdole/gofeed/v2/ext"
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

var nativeNamespaces = []string{
	"",
	"atom",
	xmlfeed.Atom10Namespace,
	xmlfeed.Atom03Namespace,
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

	var lr *feed.LimitedReader
	if lim := p.maxDocumentSize(); lim > 0 {
		lr = feed.NewLimitedReader(r, lim)
		r = lr
	}

	c := xmlfeed.NewCursor(r, xmlfeed.CursorConfig{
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

	f, err := p.parseRoot(c)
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

// WithMaxDocumentSize sets the maximum input size in bytes. Pass 0 to disable;
// negative values use the default (32 MiB).
func WithMaxDocumentSize(n int64) Option {
	return func(p *Parser) {
		if n < 0 {
			p.maxBytes = 0
			p.maxBytesSet = false
			return
		}
		p.maxBytes = n
		p.maxBytesSet = true
	}
}

// WithMaxDepth sets the maximum XML element nesting depth. Pass 0 to disable;
// negative values use the default (128).
func WithMaxDepth(n int) Option {
	return func(p *Parser) {
		if n < 0 {
			p.maxDepth = 0
			p.maxDepthSet = false
			return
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
		c.baseURL = feed.ParseBaseURL(rawURL)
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
	return feed.DefaultMaxDocumentSize
}

func (p *Parser) maxElementDepth() int {
	if p.maxDepthSet {
		return p.maxDepth
	}
	return feed.DefaultMaxDepth
}

func (p *Parser) parseDate(raw string) time.Time {
	if raw == "" {
		return time.Time{}
	}
	fn := p.dateParser
	if fn == nil {
		fn = feed.ParseDate
	}
	t, err := fn(raw)
	if err != nil {
		return time.Time{}
	}
	return t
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

	f := &Feed{
		Entries:  []Entry{},
		Version:  parseVersion(c),
		Language: c.Lang(),
	}
	mt := feedMetaTarget(f)

	err := c.ForEachChild(func(name string) error {
		if !c.InNamespace(native...) {
			el, err := c.ReadExtension()
			if err != nil {
				return err
			}
			f.Extensions = append(f.Extensions, el)
			return nil
		}
		if name == "entry" {
			e, err := p.parseEntry(c, native)
			if err != nil {
				return err
			}
			f.Entries = append(f.Entries, e)
			return nil
		}
		return p.parseMetaChild(c, native, name, &mt)
	})
	if err != nil {
		return nil, err
	}
	return f, nil
}

func (p *Parser) parseEntry(c *xmlfeed.Cursor, native []string) (Entry, error) {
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
			v, err = p.parseTextConstruct(c, false)
			if err == nil && (e.Title == "" || v != "") {
				e.Title = v
			}
		case "id":
			var v string
			v, err = c.ReadText()
			if err == nil && (e.ID == "" || v != "") {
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
			v, err = p.parseTextConstruct(c, false)
			if err == nil && (e.Summary == "" || v != "") {
				e.Summary = v
			}
		case "rights", "copyright":
			rank := elementRank(name, "rights")
			var v string
			v, err = p.parseTextConstruct(c, false)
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
			content, err = p.parseContent(c)
			if err == nil && (e.Content == (Content{}) || content != (Content{})) {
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
	_, hasOwnLang := c.AttrNS(xmlfeed.XMLNamespace, "lang")
	s := &Source{}
	mt := sourceMetaTarget(s)
	err := c.ForEachChild(func(name string) error {
		if !c.InNamespace(native...) {
			el, err := c.ReadExtension()
			if err != nil {
				return err
			}
			s.Extensions = append(s.Extensions, el)
			return nil
		}
		return p.parseMetaChild(c, native, name, &mt)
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

type metaTarget struct {
	title        *string
	id           *string
	updated      *time.Time
	updatedRaw   *string
	subtitle     *string
	rights       *string
	icon         *string
	logo         *string
	generator    *Generator
	links        *[]Link
	authors      *[]Person
	contributors *[]Person
	categories   *[]Category
	extensions   *ext.Extensions

	updatedRank  int
	subtitleRank int
	rightsRank   int
}

func feedMetaTarget(f *Feed) metaTarget {
	return metaTarget{
		title:        &f.Title,
		id:           &f.ID,
		updated:      &f.Updated,
		updatedRaw:   &f.UpdatedRaw,
		subtitle:     &f.Subtitle,
		rights:       &f.Rights,
		icon:         &f.Icon,
		logo:         &f.Logo,
		generator:    &f.Generator,
		links:        &f.Links,
		authors:      &f.Authors,
		contributors: &f.Contributors,
		categories:   &f.Categories,
		extensions:   &f.Extensions,
	}
}

func sourceMetaTarget(s *Source) metaTarget {
	return metaTarget{
		title:        &s.Title,
		id:           &s.ID,
		updated:      &s.Updated,
		updatedRaw:   &s.UpdatedRaw,
		subtitle:     &s.Subtitle,
		rights:       &s.Rights,
		icon:         &s.Icon,
		logo:         &s.Logo,
		generator:    &s.Generator,
		links:        &s.Links,
		authors:      &s.Authors,
		contributors: &s.Contributors,
		categories:   &s.Categories,
		extensions:   &s.Extensions,
	}
}

func (p *Parser) parseMetaChild(c *xmlfeed.Cursor, native []string, name string, mt *metaTarget) error {
	var err error
	switch name {
	case "title":
		var v string
		v, err = p.parseTextConstruct(c, false)
		if err == nil && (*mt.title == "" || v != "") {
			*mt.title = v
		}
	case "id":
		var v string
		v, err = c.ReadText()
		if err == nil && (*mt.id == "" || v != "") {
			*mt.id = v
		}
	case "updated", "modified":
		rank := elementRank(name, "updated")
		var v string
		v, err = c.ReadText()
		if err == nil && shouldAssignRanked(*mt.updatedRaw, mt.updatedRank, v, rank) {
			*mt.updatedRaw = v
			*mt.updated = p.parseDate(v)
			mt.updatedRank = rank
		}
	case "subtitle", "tagline":
		rank := elementRank(name, "subtitle")
		var v string
		v, err = p.parseTextConstruct(c, false)
		if err == nil && shouldAssignRanked(*mt.subtitle, mt.subtitleRank, v, rank) {
			*mt.subtitle = v
			mt.subtitleRank = rank
		}
	case "rights", "copyright":
		rank := elementRank(name, "rights")
		var v string
		v, err = p.parseTextConstruct(c, false)
		if err == nil && shouldAssignRanked(*mt.rights, mt.rightsRank, v, rank) {
			*mt.rights = v
			mt.rightsRank = rank
		}
	case "icon":
		var v string
		v, err = c.ReadTextURL()
		if err == nil && (*mt.icon == "" || v != "") {
			*mt.icon = v
		}
	case "logo":
		var v string
		v, err = c.ReadTextURL()
		if err == nil && (*mt.logo == "" || v != "") {
			*mt.logo = v
		}
	case "generator":
		var g Generator
		g, err = parseGenerator(c)
		if err == nil && (*mt.generator == (Generator{}) || g != (Generator{})) {
			*mt.generator = g
		}
	case "link":
		l, lerr := parseLink(c)
		if lerr != nil {
			return lerr
		}
		*mt.links = append(*mt.links, l)
	case "author":
		person, perr := parsePerson(c, native)
		if perr != nil {
			return perr
		}
		*mt.authors = append(*mt.authors, person)
	case "contributor":
		person, perr := parsePerson(c, native)
		if perr != nil {
			return perr
		}
		*mt.contributors = append(*mt.contributors, person)
	case "category":
		cat, cerr := parseCategory(c)
		if cerr != nil {
			return cerr
		}
		*mt.categories = append(*mt.categories, cat)
	default:
		el, eerr := c.ReadExtension()
		if eerr != nil {
			return eerr
		}
		*mt.extensions = append(*mt.extensions, el)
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
	if ns.NormalizeURI(c.RawSpace()) == ns.NormalizeURI(xmlfeed.Atom03Namespace) {
		return "0.3"
	}
	return "1.0"
}

func parseLink(c *xmlfeed.Cursor) (Link, error) {
	length, err := strconv.ParseInt(strings.TrimSpace(c.AttrValue("length")), 10, 64)
	if err != nil || length < 0 {
		length = 0
	}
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
			if err == nil && (person.Name == "" || v != "") {
				person.Name = v
			}
		case "email":
			var v string
			v, err = c.ReadText()
			if err == nil && (person.Email == "" || v != "") {
				person.Email = v
			}
		case "uri", "url", "homepage":
			var v string
			v, err = c.ReadTextURL()
			if err == nil && (person.URI == "" || v != "") {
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
		Term:   strings.TrimSpace(c.AttrValue("term")),
		Scheme: strings.TrimSpace(c.AttrValue("scheme")),
		Label:  strings.TrimSpace(c.AttrValue("label")),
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
	version := strings.TrimSpace(c.AttrValue("version"))
	val, err := c.ReadText()
	if err != nil {
		return Generator{}, err
	}
	return Generator{Value: val, URI: uri, Version: version}, nil
}

func (p *Parser) parseContent(c *xmlfeed.Cursor) (Content, error) {
	src := c.AttrURL("src")
	typ := strings.TrimSpace(c.AttrValue("type"))
	val, err := p.parseTextConstruct(c, true)
	if err != nil {
		return Content{}, err
	}
	return Content{Src: src, Type: typ, Value: val}, nil
}

func (p *Parser) parseTextConstruct(c *xmlfeed.Cursor, isContent bool) (string, error) {
	lowerType := normalizeMediaType(c.AttrValue("type"))
	lowerMode := strings.ToLower(strings.TrimSpace(c.AttrValue("mode")))
	xmlBase := c.XMLBase()
	remDepth := p.remainingDepth(c.Depth())

	// Atom 0.3 mode="base64" takes precedence over type.
	if lowerMode == "base64" {
		raw, err := c.ReadText()
		if err != nil {
			return "", err
		}
		decoded, ok := decodeBase64Lenient(raw)
		if !ok {
			return raw, nil
		}
		switch {
		case isXHTMLMediaType(lowerType):
			return p.parseEscapedXHTML(decoded, xmlBase, remDepth)
		case lowerType == "html" || lowerType == "text/html":
			if xmlBase != nil {
				return xmlfeed.ResolveHTML(xmlBase, decoded), nil
			}
		}
		return decoded, nil
	}

	// RFC 4287 §3.1.1.3: inline XHTML (unless Atom 0.3 mode="escaped").
	if isXHTMLMediaType(lowerType) && lowerMode != "escaped" {
		return c.ReadXHTML()
	}

	// Escaped XHTML (Atom 0.3 mode="escaped"): unescape, unwrap single XHTML
	// <div>, and resolve HTML URI attributes against xmlBase once.
	if isXHTMLMediaType(lowerType) {
		raw, err := c.ReadText()
		if err != nil {
			return "", err
		}
		return p.parseEscapedXHTML(raw, xmlBase, remDepth)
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
			raw = xmlfeed.ResolveHTML(xmlBase, raw)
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

func (p *Parser) remainingDepth(curDepth int) int {
	maxDepth := p.maxElementDepth()
	if maxDepth <= 0 {
		return 0
	}
	// +1 accounts for the synthetic <_> wrapper element on the sub-cursor.
	rem := maxDepth - curDepth + 1
	if rem < 1 {
		return 1
	}
	return rem
}

func (p *Parser) parseEscapedXHTML(raw string, xmlBase *url.URL, remDepth int) (string, error) {
	sub := xmlfeed.NewCursor(strings.NewReader("<_>"+raw+"</_>"), xmlfeed.CursorConfig{
		XMLBase:  xmlBase,
		MaxDepth: remDepth,
	})
	if err := sub.FindRoot(); err == nil {
		unwrapped, uerr := sub.ReadXHTML()
		if uerr == nil {
			// Verify the sub-cursor reached EOF so a literal "</_>" inside the
			// payload cannot silently truncate the remaining content.
			if sub.ExpectEOF() {
				return unwrapped, nil
			}
		} else if errors.Is(uerr, ErrMaxDepthExceeded) {
			return "", ErrMaxDepthExceeded
		}
	}
	if xmlBase != nil {
		raw = xmlfeed.ResolveHTML(xmlBase, raw)
	}
	return raw, nil
}

func isXHTMLMediaType(t string) bool {
	return t == "xhtml" || t == "application/xhtml+xml"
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
