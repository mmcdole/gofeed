package rss

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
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

const (
	rdfNamespace      = "http://www.w3.org/1999/02/22-rdf-syntax-ns#"
	rss10Namespace    = "http://purl.org/rss/1.0/"
	rss09Namespace    = "http://channel.netscape.com/rdf/simple/0.9/"
	rss09AltNamespace = "http://my.netscape.com/rdf/simple/0.9/"
)

var nativeNamespaces = []string{
	"",
	"rss",
	"rdf",
	rdfNamespace,
	rss10Namespace,
	rss09Namespace,
	rss09AltNamespace,
}

// Parser parses RSS 0.9, 1.0 (RDF), and 2.0 feeds. A Parser is immutable after
// construction and safe for concurrent use across goroutines. The zero value
// is ready to use with default limits.
type Parser struct {
	cfg feed.ParserConfig
}

var defaultParser = &Parser{}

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

// ParseString parses an RSS XML string into a *Feed.
func (p *Parser) ParseString(s string, opts ...ParseOption) (*Feed, error) {
	return p.Parse(strings.NewReader(s), opts...)
}

// Option configures an rss.Parser constructed via NewParser.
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

// WithDateParser overrides the function used to parse RSS dates. A non-nil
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
		for uri := range c.NamespaceURIs() {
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
	case ns.NormalizeURI(rss10Namespace):
		return "1.0"
	case ns.NormalizeURI(rss09Namespace), ns.NormalizeURI(rss09AltNamespace):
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
			if err == nil && v != "" {
				f.Title = v
			}
		case "description":
			var v string
			v, err = c.ReadHTML()
			if err == nil && v != "" {
				f.Description = v
			}
		case "link":
			if isTypedAttrLink(c) {
				el, eerr := c.ReadExtension()
				if eerr != nil {
					return eerr
				}
				f.Extensions = append(f.Extensions, el)
				return nil
			}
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
			if err == nil && v != "" {
				f.Copyright = v
			}
		case "managingeditor":
			var v string
			v, err = c.ReadText()
			if err == nil && v != "" {
				f.ManagingEditor = v
			}
		case "webmaster":
			var v string
			v, err = c.ReadText()
			if err == nil && v != "" {
				f.WebMaster = v
			}
		case "pubdate":
			var v string
			v, err = c.ReadText()
			if err == nil && v != "" {
				f.PubDateRaw = v
				f.PubDate = p.parseDate(v)
			}
		case "lastbuilddate":
			var v string
			v, err = c.ReadText()
			if err == nil && v != "" {
				f.LastBuildDateRaw = v
				f.LastBuildDate = p.parseDate(v)
			}
		case "generator":
			var v string
			v, err = c.ReadText()
			if err == nil && v != "" {
				f.Generator = v
			}
		case "docs":
			var v string
			v, err = c.ReadTextURL()
			if err == nil && v != "" {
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
			if err == nil && v != "" {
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
			if err == nil && img != (Image{}) {
				f.Image = img
			}
		case "textinput":
			var ti TextInput
			ti, err = parseTextInput(c, native)
			if err == nil && ti != (TextInput{}) {
				f.TextInput = ti
			}
		case "cloud":
			var cl Cloud
			cl, err = parseCloud(c)
			if err == nil && cl != (Cloud{}) {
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
	if about, ok := c.AttrNS(rdfNamespace, "about"); ok {
		rdfAbout = feed.ResolveIRI(c.BaseURL(), about)
	} else if about, ok := c.AttrNS("rdf", "about"); ok {
		rdfAbout = feed.ResolveIRI(c.BaseURL(), about)
	}

	err := c.ForEachChild(func(name string) error {
		if !c.InNamespace(native...) {
			space, prefix := c.SpaceAndPrefix()
			if name == "encoded" && isContentNamespace(space, prefix) {
				content, cerr := c.ReadHTML()
				if cerr != nil {
					return cerr
				}
				if content != "" {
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
			if err == nil && v != "" {
				it.Title = v
			}
		case "description":
			var v string
			v, err = c.ReadHTML()
			if err == nil && v != "" {
				it.Description = v
			}
		case "link":
			if isTypedAttrLink(c) {
				el, eerr := c.ReadExtension()
				if eerr != nil {
					return eerr
				}
				it.Extensions = append(it.Extensions, el)
				return nil
			}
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
			el, eerr := c.ReadExtension()
			if eerr != nil {
				return eerr
			}
			if isPerson(el) {
				it.Extensions = append(it.Extensions, el)
				return nil
			}
			if v := strings.TrimSpace(elementText(el)); v != "" {
				it.Author = v
			}
		case "comments":
			var v string
			v, err = c.ReadTextURL()
			if err == nil && v != "" {
				it.Comments = v
			}
		case "pubdate":
			var v string
			v, err = c.ReadText()
			if err == nil && v != "" {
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
			if src != (Source{}) {
				it.Source = src
			}
		case "enclosure":
			enc, eerr := parseEnclosure(c)
			if eerr != nil {
				return eerr
			}
			if enc.URL != "" {
				it.Enclosures = append(it.Enclosures, enc)
			}
		case "guid":
			var g GUID
			g, err = parseGUID(c)
			if err == nil && g != (GUID{}) {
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
	domain := c.AttrValue("domain")
	val, err := c.ReadText()
	if err != nil {
		return Category{}, err
	}
	return Category{Domain: domain, Value: val}, nil
}

func parseEnclosure(c *xmlfeed.Cursor) (Enclosure, error) {
	u := c.AttrURL("url")
	typ := c.AttrValue("type")
	length, err := strconv.ParseInt(c.AttrValue("length"), 10, 64)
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
			if err == nil && v != "" {
				img.URL = v
			}
		case "title":
			var v string
			v, err = c.ReadText()
			if err == nil && v != "" {
				img.Title = v
			}
		case "link":
			var v string
			v, err = c.ReadTextURL()
			if err == nil && v != "" {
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
			if err == nil && v != "" {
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
	port, err := strconv.Atoi(c.AttrValue("port"))
	if err != nil || port <= 0 || port > 65535 {
		port = 0
	}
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

const ianaRelationPrefix = "http://www.iana.org/assignments/relation/"

// isTypedAttrLink reports whether a native RSS <link> carries an Atom-style
// href with an explicit non-alternate rel (such as rel="self" or rel="hub") in
// a namespace recognized by RSS link translation. Preserving it in Extensions
// prevents non-alternate links from hijacking Feed.Link / Item.Link while
// letting translation map its rel.
func isTypedAttrLink(c *xmlfeed.Cursor) bool {
	if c.AttrValue("href") == "" {
		return false
	}
	if !c.InNamespace(nativeNamespaces...) {
		return false
	}
	rel := c.AttrValue("rel")
	if len(rel) >= len(ianaRelationPrefix) && strings.EqualFold(rel[:len(ianaRelationPrefix)], ianaRelationPrefix) {
		rel = rel[len(ianaRelationPrefix):]
	}
	if !strings.ContainsAny(rel, ":/") {
		rel = strings.ToLower(rel)
	}
	return rel != "" && rel != "alternate"
}

// isPerson reports whether a native RSS <author> holds an Atom-style person
// (<name>, <email>) instead of text. Preserving it in Extensions lets
// translation read its fields.
func isPerson(el ext.Element) bool {
	return slices.ContainsFunc(el.Children, func(child ext.Element) bool {
		return strings.EqualFold(child.Name, "name") || strings.EqualFold(child.Name, "email")
	})
}

// elementText returns the concatenated character data of el and its descendants.
func elementText(el ext.Element) string {
	if len(el.Children) == 0 {
		return el.Value
	}
	var buf strings.Builder
	for i, child := range el.Children {
		if el.Text != nil {
			buf.WriteString(el.Text[i])
		}
		buf.WriteString(elementText(child))
	}
	if el.Text != nil {
		buf.WriteString(el.Text[len(el.Children)])
	}
	return buf.String()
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
