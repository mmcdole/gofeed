package rss

import (
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mmcdole/gofeed/v2/ext"
	"github.com/mmcdole/gofeed/v2/internal/ns"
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
	"rss",
	"rdf",
	xmlutil.RDFNamespace,
	xmlutil.RSS10Namespace,
	xmlutil.RSS09Namespace,
	xmlutil.RSS09AltNamespace,
}

const (
	contentNamespace      = "http://purl.org/rss/1.0/modules/content"
	contentNamespaceHTTPS = "https://purl.org/rss/1.0/modules/content"
)

// Parser parses RSS 0.9, 1.0 (RDF), and 2.0 feeds. A Parser is immutable after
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

// NewParser returns a configured immutable RSS parser.
func NewParser(opts ...Option) *Parser {
	p := &Parser{}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	return p
}

// Parse parses an RSS XML stream into a *Feed using the default Parser.
func Parse(r io.Reader, opts ...ParseOption) (*Feed, error) {
	return defaultParser.Parse(r, opts...)
}

// Parse parses an RSS XML stream into a *Feed.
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

// Option configures an rss.Parser constructed via NewParser.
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

// WithDateParser overrides the function used to parse RSS dates. A non-nil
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
	rootName := strings.ToLower(c.Name())
	if rootName != "rss" && rootName != "rdf" {
		return nil, fmt.Errorf("rss: expected <rss> or <rdf> root element, got <%s>", c.Name())
	}

	isRDF := rootName == "rdf"
	ver := p.parseVersion(c, isRDF)

	// Tolerate a bogus default namespace stamped on <rss> unless it is a
	// recognized extension namespace.
	native := nativeNamespaces
	if space := c.RawSpace(); space != "" && !ns.IsCanonicalNamespace(space) {
		native = append([]string{space}, nativeNamespaces...)
	}

	var channel *Feed
	var rootImage Image
	var rootTextInput TextInput
	var rootItems []Item
	var rootExts ext.Extensions

	err := c.ForEachChild(func(name string) error {
		if !c.InNamespace(native...) {
			el, err := c.ReadExtension()
			if err != nil {
				return err
			}
			rootExts = append(rootExts, el)
			return nil
		}
		switch name {
		case "channel":
			if isRDF && ver == "" {
				ver = rssVersionForNamespace(c.RawSpace())
			}
			ch, err := p.parseChannel(c, native)
			if err != nil {
				return err
			}
			channel = ch
		case "item":
			it, err := p.parseItem(c, native)
			if err != nil {
				return err
			}
			rootItems = append(rootItems, it)
		case "image":
			img, err := p.parseImage(c, native)
			if err != nil {
				return err
			}
			rootImage = img
		case "textinput":
			ti, err := p.parseTextInput(c, native)
			if err != nil {
				return err
			}
			rootTextInput = ti
		default:
			el, err := c.ReadExtension()
			if err != nil {
				return err
			}
			rootExts = append(rootExts, el)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	if channel == nil {
		channel = &Feed{Items: []Item{}}
	}
	if len(rootItems) > 0 {
		channel.Items = append(channel.Items, rootItems...)
	}
	if channel.Items == nil {
		channel.Items = []Item{}
	}
	if channel.Image == (Image{}) && rootImage != (Image{}) {
		channel.Image = rootImage
	}
	if channel.TextInput == (TextInput{}) && rootTextInput != (TextInput{}) {
		channel.TextInput = rootTextInput
	}
	if len(rootExts) > 0 {
		channel.Extensions = append(channel.Extensions, rootExts...)
	}
	channel.Version = ver
	return channel, nil
}

func (p *Parser) parseVersion(c *xmlutil.Cursor, isRDF bool) string {
	if isRDF {
		if ver := rssVersionForNamespace(c.DefaultNamespace()); ver != "" {
			return ver
		}
		if ver := rssVersionForNamespace(c.RawSpace()); ver != "" {
			return ver
		}
		var fallback string
		for _, uri := range c.Namespaces() {
			switch rssVersionForNamespace(strings.TrimSpace(uri)) {
			case "1.0":
				return "1.0"
			case "0.9":
				fallback = "0.9"
			}
		}
		return fallback
	}
	return strings.TrimSpace(c.AttrValue("version"))
}

func rssVersionForNamespace(space string) string {
	switch space {
	case xmlutil.RSS10Namespace:
		return "1.0"
	case xmlutil.RSS09Namespace, xmlutil.RSS09AltNamespace:
		return "0.9"
	default:
		return ""
	}
}

func (p *Parser) parseChannel(c *xmlutil.Cursor, native []string) (*Feed, error) {
	f := &Feed{
		Items:    []Item{},
		Language: c.Lang(),
	}

	err := c.ForEachChild(func(name string) error {
		if !c.InNamespace(native...) {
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
			f.Title, err = c.ReadMarkup()
		case "description":
			xmlBase := c.XMLBase()
			f.Description, err = c.ReadMarkup()
			if err == nil && xmlBase != nil {
				f.Description, _ = xmlutil.ResolveHTML(xmlBase, f.Description)
			}
		case "link":
			link, lerr := parseLink(c)
			if lerr != nil {
				return lerr
			}
			if link != "" {
				if f.Link == "" {
					f.Link = link
				}
				f.Links = append(f.Links, link)
			}
		case "language":
			lang, lerr := c.ReadText()
			if lerr != nil {
				return lerr
			}
			if lang != "" {
				f.Language = lang
			}
		case "copyright":
			f.Copyright, err = c.ReadText()
		case "managingeditor":
			f.ManagingEditor, err = c.ReadText()
		case "webmaster":
			f.WebMaster, err = c.ReadText()
		case "pubdate":
			f.PubDateRaw, err = c.ReadText()
			if err == nil {
				f.PubDate = p.parseDate(f.PubDateRaw)
			}
		case "lastbuilddate":
			f.LastBuildDateRaw, err = c.ReadText()
			if err == nil {
				f.LastBuildDate = p.parseDate(f.LastBuildDateRaw)
			}
		case "generator":
			f.Generator, err = c.ReadText()
		case "docs":
			f.Docs, err = c.ReadTextURL()
		case "ttl":
			raw, terr := c.ReadText()
			if terr != nil {
				return terr
			}
			f.TTL, _ = strconv.Atoi(strings.TrimSpace(raw))
		case "rating":
			f.Rating, err = c.ReadText()
		case "skiphours":
			f.SkipHours, err = p.parseSkipHours(c)
		case "skipdays":
			f.SkipDays, err = p.parseSkipDays(c)
		case "category":
			cat, cerr := p.parseCategory(c)
			if cerr != nil {
				return cerr
			}
			f.Categories = append(f.Categories, cat)
		case "item":
			it, ierr := p.parseItem(c, native)
			if ierr != nil {
				return ierr
			}
			f.Items = append(f.Items, it)
		case "image":
			f.Image, err = p.parseImage(c, native)
		case "textinput":
			f.TextInput, err = p.parseTextInput(c, native)
		case "cloud":
			f.Cloud, err = p.parseCloud(c)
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

func (p *Parser) parseItem(c *xmlutil.Cursor, native []string) (Item, error) {
	var it Item
	var rdfAbout string
	if about, ok := c.AttrNS(xmlutil.RDFNamespace, "about"); ok {
		rdfAbout = xmlutil.ResolveURL(c.BaseURL(), about)
	} else if about, ok := c.AttrNS("rdf", "about"); ok {
		rdfAbout = xmlutil.ResolveURL(c.BaseURL(), about)
	}

	err := c.ForEachChild(func(name string) error {
		if !c.InNamespace(native...) {
			space, prefix := c.SpaceAndPrefix()
			if name == "encoded" && isContentNamespace(space, prefix) {
				xmlBase := c.XMLBase()
				content, cerr := c.ReadMarkup()
				if cerr != nil {
					return cerr
				}
				if xmlBase != nil {
					content, _ = xmlutil.ResolveHTML(xmlBase, content)
				}
				it.Content = content
				return nil
			}
			el, eerr := c.ReadExtension()
			if eerr != nil {
				return eerr
			}
			it.Extensions = append(it.Extensions, el)
			return nil
		}

		var err error
		switch name {
		case "title":
			it.Title, err = c.ReadMarkup()
		case "description":
			xmlBase := c.XMLBase()
			it.Description, err = c.ReadMarkup()
			if err == nil && xmlBase != nil {
				it.Description, _ = xmlutil.ResolveHTML(xmlBase, it.Description)
			}
		case "link":
			link, lerr := parseLink(c)
			if lerr != nil {
				return lerr
			}
			if link != "" {
				if it.Link == "" {
					it.Link = link
				}
				it.Links = append(it.Links, link)
			}
		case "author":
			it.Author, err = c.ReadText()
		case "comments":
			it.Comments, err = c.ReadTextURL()
		case "pubdate":
			it.PubDateRaw, err = c.ReadText()
			if err == nil {
				it.PubDate = p.parseDate(it.PubDateRaw)
			}
		case "source":
			srcURL := c.AttrURL("url")
			title, serr := c.ReadText()
			if serr != nil {
				return serr
			}
			it.Source = Source{Title: title, URL: srcURL}
		case "enclosure":
			enc, eerr := p.parseEnclosure(c)
			if eerr != nil {
				return eerr
			}
			it.Enclosures = append(it.Enclosures, enc)
		case "guid":
			it.GUID, err = p.parseGUID(c)
		case "category":
			cat, cerr := p.parseCategory(c)
			if cerr != nil {
				return cerr
			}
			it.Categories = append(it.Categories, cat)
		default:
			el, eerr := c.ReadExtension()
			if eerr != nil {
				return eerr
			}
			it.Extensions = append(it.Extensions, el)
		}
		return err
	})
	if err != nil {
		return Item{}, err
	}

	if it.GUID.Value == "" && rdfAbout != "" {
		it.GUID = GUID{Value: rdfAbout}
	}
	return it, nil
}

func (p *Parser) parseCategory(c *xmlutil.Cursor) (Category, error) {
	domain := strings.TrimSpace(c.AttrValue("domain"))
	val, err := c.ReadText()
	if err != nil {
		return Category{}, err
	}
	return Category{Domain: domain, Value: val}, nil
}

func (p *Parser) parseEnclosure(c *xmlutil.Cursor) (Enclosure, error) {
	u := c.AttrURL("url")
	typ := strings.TrimSpace(c.AttrValue("type"))
	length, _ := strconv.ParseInt(strings.TrimSpace(c.AttrValue("length")), 10, 64)
	if err := c.Skip(); err != nil {
		return Enclosure{}, err
	}
	return Enclosure{URL: u, Type: typ, Length: length}, nil
}

func (p *Parser) parseGUID(c *xmlutil.Cursor) (GUID, error) {
	permaAttr, hasPerma := c.Attr("isPermaLink")
	val, err := c.ReadText()
	if err != nil {
		return GUID{}, err
	}
	if val == "" {
		return GUID{}, nil
	}
	isPerma := true
	if hasPerma {
		isPerma = !strings.EqualFold(strings.TrimSpace(permaAttr), "false")
	}
	return GUID{Value: val, IsPermaLink: isPerma}, nil
}

func (p *Parser) parseImage(c *xmlutil.Cursor, native []string) (Image, error) {
	var img Image
	err := c.ForEachChild(func(name string) error {
		if !c.InNamespace(native...) {
			return c.Skip()
		}
		var err error
		switch name {
		case "url":
			img.URL, err = c.ReadTextURL()
		case "title":
			img.Title, err = c.ReadText()
		case "link":
			img.Link, err = c.ReadTextURL()
		case "width":
			raw, werr := c.ReadText()
			if werr != nil {
				return werr
			}
			img.Width, _ = strconv.Atoi(strings.TrimSpace(raw))
		case "height":
			raw, herr := c.ReadText()
			if herr != nil {
				return herr
			}
			img.Height, _ = strconv.Atoi(strings.TrimSpace(raw))
		case "description":
			img.Description, err = c.ReadText()
		default:
			err = c.Skip()
		}
		return err
	})
	return img, err
}

func (p *Parser) parseTextInput(c *xmlutil.Cursor, native []string) (TextInput, error) {
	var ti TextInput
	err := c.ForEachChild(func(name string) error {
		if !c.InNamespace(native...) {
			return c.Skip()
		}
		var err error
		switch name {
		case "title":
			ti.Title, err = c.ReadText()
		case "description":
			ti.Description, err = c.ReadText()
		case "name":
			ti.Name, err = c.ReadText()
		case "link":
			ti.Link, err = c.ReadTextURL()
		default:
			err = c.Skip()
		}
		return err
	})
	return ti, err
}

func (p *Parser) parseCloud(c *xmlutil.Cursor) (Cloud, error) {
	port, _ := strconv.Atoi(strings.TrimSpace(c.AttrValue("port")))
	cl := Cloud{
		Domain:            c.AttrValue("domain"),
		Port:              port,
		Path:              c.AttrValue("path"),
		RegisterProcedure: c.AttrValue("registerProcedure"),
		Protocol:          c.AttrValue("protocol"),
	}
	if err := c.Skip(); err != nil {
		return Cloud{}, err
	}
	return cl, nil
}

func (p *Parser) parseSkipHours(c *xmlutil.Cursor) ([]int, error) {
	var out []int
	err := c.ForEachChild(func(name string) error {
		if name != "hour" {
			return c.Skip()
		}
		v, err := c.ReadText()
		if err != nil {
			return err
		}
		if h, perr := strconv.Atoi(strings.TrimSpace(v)); perr == nil && h >= 0 && h <= 23 {
			out = append(out, h)
		}
		return nil
	})
	return out, err
}

func (p *Parser) parseSkipDays(c *xmlutil.Cursor) ([]string, error) {
	var out []string
	err := c.ForEachChild(func(name string) error {
		if name != "day" {
			return c.Skip()
		}
		v, err := c.ReadText()
		if err != nil {
			return err
		}
		if v != "" {
			out = append(out, v)
		}
		return nil
	})
	return out, err
}

func parseLink(c *xmlutil.Cursor) (string, error) {
	href := c.AttrURL("href")
	text, err := c.ReadTextURL()
	if err != nil {
		return "", err
	}
	if text != "" {
		return text, nil
	}
	return href, nil
}

func isContentNamespace(space, prefix string) bool {
	if space == "" {
		return prefix == "content"
	}
	trimmed := strings.TrimRight(space, "/")
	return trimmed == contentNamespace || trimmed == contentNamespaceHTTPS
}
