package rss

import (
	"errors"
	"fmt"
	"io"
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
	"rss",
	"rdf",
	xmlfeed.RDFNamespace,
	xmlfeed.RSS10Namespace,
	xmlfeed.RSS09Namespace,
	xmlfeed.RSS09AltNamespace,
}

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

// ParseString parses an RSS XML string into a *Feed using the default Parser.
func ParseString(s string, opts ...ParseOption) (*Feed, error) {
	return defaultParser.ParseString(s, opts...)
}

// Parse parses an RSS XML stream into a *Feed.
func (p *Parser) Parse(r io.Reader, opts ...ParseOption) (*Feed, error) {
	if r == nil {
		return nil, errors.New("rss: nil reader")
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

// ParseString parses an RSS XML string into a *Feed.
func (p *Parser) ParseString(s string, opts ...ParseOption) (*Feed, error) {
	return p.Parse(strings.NewReader(s), opts...)
}

// Option configures an rss.Parser constructed via NewParser.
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
	rootName := strings.ToLower(c.Name())
	if rootName != "rss" && rootName != "rdf" {
		return nil, fmt.Errorf("rss: expected <rss> or <rdf> root element, got <%s>", c.Name())
	}

	isRDF := rootName == "rdf"
	ver := parseVersion(c, isRDF)
	rootLang := c.Lang()

	// Tolerate a bogus default namespace stamped on <rss> or <rdf:RDF> unless
	// it is a recognized extension namespace.
	native := nativeNamespaces
	if space := c.RawSpace(); space != "" && !c.InNamespace(nativeNamespaces...) && !ns.IsCanonicalNamespace(space) {
		native = append([]string{space}, nativeNamespaces...)
	}
	if isRDF {
		if def := c.DefaultNamespace(); def != "" && !ns.IsCanonicalNamespace(def) {
			native = append([]string{def}, native...)
		}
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
		if isRDF && ver == "" {
			if name == "channel" || name == "item" || name == "image" || name == "textinput" {
				ver = rssVersionForNamespace(c.RawSpace())
			}
		}
		switch name {
		case "channel":
			ch, err := p.parseChannel(c, native)
			if err != nil {
				return err
			}
			if channel == nil {
				channel = ch
			}
		case "item":
			it, err := p.parseItem(c, native)
			if err != nil {
				return err
			}
			rootItems = append(rootItems, it)
		case "image":
			img, err := parseImage(c, native)
			if err != nil {
				return err
			}
			if rootImage == (Image{}) && img != (Image{}) {
				rootImage = img
			}
		case "textinput":
			ti, err := parseTextInput(c, native)
			if err != nil {
				return err
			}
			if rootTextInput == (TextInput{}) && ti != (TextInput{}) {
				rootTextInput = ti
			}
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
		channel = &Feed{Items: []Item{}, Language: rootLang}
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

func parseVersion(c *xmlfeed.Cursor, isRDF bool) string {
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
	if v, ok := c.AttrNS("", "version"); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func rssVersionForNamespace(space string) string {
	switch ns.NormalizeURI(space) {
	case ns.NormalizeURI(xmlfeed.RSS10Namespace):
		return "1.0"
	case ns.NormalizeURI(xmlfeed.RSS09Namespace), ns.NormalizeURI(xmlfeed.RSS09AltNamespace):
		return "0.9"
	default:
		return ""
	}
}

func (p *Parser) parseChannel(c *xmlfeed.Cursor, native []string) (*Feed, error) {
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
			var v string
			v, err = c.ReadMarkup()
			if err == nil && (f.Title == "" || v != "") {
				f.Title = v
			}
		case "description":
			xmlBase := c.XMLBase()
			var v string
			v, err = c.ReadMarkup()
			if err == nil && xmlBase != nil {
				v = xmlfeed.ResolveHTML(xmlBase, v)
			}
			if err == nil && (f.Description == "" || v != "") {
				f.Description = v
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
			var v string
			v, err = c.ReadText()
			if err == nil && (f.Copyright == "" || v != "") {
				f.Copyright = v
			}
		case "managingeditor":
			var v string
			v, err = c.ReadText()
			if err == nil && (f.ManagingEditor == "" || v != "") {
				f.ManagingEditor = v
			}
		case "webmaster":
			var v string
			v, err = c.ReadText()
			if err == nil && (f.WebMaster == "" || v != "") {
				f.WebMaster = v
			}
		case "pubdate":
			var v string
			v, err = c.ReadText()
			if err == nil && (f.PubDateRaw == "" || v != "") {
				f.PubDateRaw = v
				f.PubDate = p.parseDate(v)
			}
		case "lastbuilddate":
			var v string
			v, err = c.ReadText()
			if err == nil && (f.LastBuildDateRaw == "" || v != "") {
				f.LastBuildDateRaw = v
				f.LastBuildDate = p.parseDate(v)
			}
		case "generator":
			var v string
			v, err = c.ReadText()
			if err == nil && (f.Generator == "" || v != "") {
				f.Generator = v
			}
		case "docs":
			var v string
			v, err = c.ReadTextURL()
			if err == nil && (f.Docs == "" || v != "") {
				f.Docs = v
			}
		case "ttl":
			raw, terr := c.ReadText()
			if terr != nil {
				return terr
			}
			if n, perr := strconv.Atoi(strings.TrimSpace(raw)); perr == nil && n >= 0 {
				f.TTL = n
			}
		case "rating":
			var v string
			v, err = c.ReadText()
			if err == nil && (f.Rating == "" || v != "") {
				f.Rating = v
			}
		case "skiphours":
			var hours []int
			hours, err = parseSkipHours(c, native)
			if err == nil && len(hours) > 0 {
				f.SkipHours = hours
			}
		case "skipdays":
			var days []string
			days, err = parseSkipDays(c, native)
			if err == nil && len(days) > 0 {
				f.SkipDays = days
			}
		case "category":
			cat, cerr := parseCategory(c)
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
		case "items":
			// RSS 1.0 (RDF) channel <items><rdf:Seq> index; core structural
			// element rather than an extension.
			err = c.Skip()
		case "image":
			var img Image
			img, err = parseImage(c, native)
			if err == nil && (f.Image == (Image{}) || img != (Image{})) {
				f.Image = img
			}
		case "textinput":
			var ti TextInput
			ti, err = parseTextInput(c, native)
			if err == nil && (f.TextInput == (TextInput{}) || ti != (TextInput{})) {
				f.TextInput = ti
			}
		case "cloud":
			var cl Cloud
			cl, err = parseCloud(c)
			if err == nil && (f.Cloud == (Cloud{}) || cl != (Cloud{})) {
				f.Cloud = cl
			}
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

func (p *Parser) parseItem(c *xmlfeed.Cursor, native []string) (Item, error) {
	var it Item
	var rdfAbout string
	if about, ok := c.AttrNS(xmlfeed.RDFNamespace, "about"); ok {
		rdfAbout = feed.ResolveIRI(c.BaseURL(), about)
	} else if about, ok := c.AttrNS("rdf", "about"); ok {
		rdfAbout = feed.ResolveIRI(c.BaseURL(), about)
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
					content = xmlfeed.ResolveHTML(xmlBase, content)
				}
				if it.Content == "" || content != "" {
					it.Content = content
				}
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
			var v string
			v, err = c.ReadMarkup()
			if err == nil && (it.Title == "" || v != "") {
				it.Title = v
			}
		case "description":
			xmlBase := c.XMLBase()
			var v string
			v, err = c.ReadMarkup()
			if err == nil && xmlBase != nil {
				v = xmlfeed.ResolveHTML(xmlBase, v)
			}
			if err == nil && (it.Description == "" || v != "") {
				it.Description = v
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
			var v string
			v, err = c.ReadText()
			if err == nil && (it.Author == "" || v != "") {
				it.Author = v
			}
		case "comments":
			var v string
			v, err = c.ReadTextURL()
			if err == nil && (it.Comments == "" || v != "") {
				it.Comments = v
			}
		case "pubdate":
			var v string
			v, err = c.ReadText()
			if err == nil && (it.PubDateRaw == "" || v != "") {
				it.PubDateRaw = v
				it.PubDate = p.parseDate(v)
			}
		case "source":
			srcURL := c.AttrURL("url")
			title, serr := c.ReadText()
			if serr != nil {
				return serr
			}
			src := Source{Title: title, URL: srcURL}
			if it.Source == (Source{}) || src != (Source{}) {
				it.Source = src
			}
		case "enclosure":
			enc, eerr := parseEnclosure(c)
			if eerr != nil {
				return eerr
			}
			it.Enclosures = append(it.Enclosures, enc)
		case "guid":
			var g GUID
			g, err = parseGUID(c)
			if err == nil && (it.GUID == (GUID{}) || g != (GUID{})) {
				it.GUID = g
			}
		case "category":
			cat, cerr := parseCategory(c)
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

func parseCategory(c *xmlfeed.Cursor) (Category, error) {
	domain := strings.TrimSpace(c.AttrValue("domain"))
	val, err := c.ReadText()
	if err != nil {
		return Category{}, err
	}
	return Category{Domain: domain, Value: val}, nil
}

func parseEnclosure(c *xmlfeed.Cursor) (Enclosure, error) {
	u := c.AttrURL("url")
	typ := strings.TrimSpace(c.AttrValue("type"))
	length, err := strconv.ParseInt(strings.TrimSpace(c.AttrValue("length")), 10, 64)
	if err != nil || length < 0 {
		length = 0
	}
	if err := c.Skip(); err != nil {
		return Enclosure{}, err
	}
	return Enclosure{URL: u, Type: typ, Length: length}, nil
}

func parseGUID(c *xmlfeed.Cursor) (GUID, error) {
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

func parseImage(c *xmlfeed.Cursor, native []string) (Image, error) {
	var img Image
	err := c.ForEachChild(func(name string) error {
		if !c.InNamespace(native...) {
			return c.Skip()
		}
		var err error
		switch name {
		case "url":
			var v string
			v, err = c.ReadTextURL()
			if err == nil && (img.URL == "" || v != "") {
				img.URL = v
			}
		case "title":
			var v string
			v, err = c.ReadText()
			if err == nil && (img.Title == "" || v != "") {
				img.Title = v
			}
		case "link":
			var v string
			v, err = c.ReadTextURL()
			if err == nil && (img.Link == "" || v != "") {
				img.Link = v
			}
		case "width":
			raw, werr := c.ReadText()
			if werr != nil {
				return werr
			}
			if n, perr := strconv.Atoi(strings.TrimSpace(raw)); perr == nil && n >= 0 {
				img.Width = n
			}
		case "height":
			raw, herr := c.ReadText()
			if herr != nil {
				return herr
			}
			if n, perr := strconv.Atoi(strings.TrimSpace(raw)); perr == nil && n >= 0 {
				img.Height = n
			}
		case "description":
			var v string
			v, err = c.ReadText()
			if err == nil && (img.Description == "" || v != "") {
				img.Description = v
			}
		default:
			err = c.Skip()
		}
		return err
	})
	return img, err
}

func parseTextInput(c *xmlfeed.Cursor, native []string) (TextInput, error) {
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

func parseCloud(c *xmlfeed.Cursor) (Cloud, error) {
	port, err := strconv.Atoi(strings.TrimSpace(c.AttrValue("port")))
	if err != nil || port <= 0 || port > 65535 {
		port = 0
	}
	cl := Cloud{
		Domain:            strings.TrimSpace(c.AttrValue("domain")),
		Port:              port,
		Path:              strings.TrimSpace(c.AttrValue("path")),
		RegisterProcedure: strings.TrimSpace(c.AttrValue("registerProcedure")),
		Protocol:          strings.TrimSpace(c.AttrValue("protocol")),
	}
	if err := c.Skip(); err != nil {
		return Cloud{}, err
	}
	return cl, nil
}

func parseSkipHours(c *xmlfeed.Cursor, native []string) ([]int, error) {
	var out []int
	err := c.ForEachChild(func(name string) error {
		if !c.InNamespace(native...) || name != "hour" {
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

func parseSkipDays(c *xmlfeed.Cursor, native []string) ([]string, error) {
	var out []string
	err := c.ForEachChild(func(name string) error {
		if !c.InNamespace(native...) || name != "day" {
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

func parseLink(c *xmlfeed.Cursor) (string, error) {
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
		return strings.EqualFold(prefix, "content")
	}
	return ns.CanonicalPrefix(space) == "content"
}
