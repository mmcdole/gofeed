package gofeed

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/mmcdole/gofeed/v2/atom"
	"github.com/mmcdole/gofeed/v2/internal/xmlutil"
	"github.com/mmcdole/gofeed/v2/jsonfeed"
	"github.com/mmcdole/gofeed/v2/rss"
	xpp "github.com/mmcdole/goxpp/v2"
)

const (
	detectionPeekSize   = 4096
	defaultUserAgent    = "Gofeed/2.0"
	defaultAcceptHeader = "application/rss+xml, application/atom+xml, application/feed+json, application/xml, text/xml;q=0.9, */*;q=0.8"
)

// Option configures a Parser constructed via NewParser.
type Option func(*Parser)

// WithMaxDocumentSize sets the maximum number of bytes read per feed.
// Defaults to 32 MiB. Pass 0 to disable the limit.
func WithMaxDocumentSize(n int64) Option {
	return func(p *Parser) {
		p.maxBytes = n
		p.maxBytesSet = true
	}
}

// WithMaxDepth sets the maximum XML element nesting depth.
// Defaults to 128. Pass 0 to disable the limit.
func WithMaxDepth(n int) Option {
	return func(p *Parser) {
		p.maxDepth = n
		p.maxDepthSet = true
	}
}

// WithContentImageScan enables or disables scanning HTML content/description
// for a fallback <img> when an item has no explicit image. Default is false.
func WithContentImageScan(enable bool) Option {
	return func(p *Parser) {
		p.contentImageScan = enable
	}
}

// WithKeepSource retains the underlying *rss.Feed, *atom.Feed, or
// *jsonfeed.Feed on the returned *Feed (accessible via Feed.RSS, Feed.Atom,
// Feed.JSONFeed). Default is false.
func WithKeepSource(keep bool) Option {
	return func(p *Parser) {
		p.keepSource = keep
	}
}

// WithDateParser overrides the date parser used across RSS, Atom, and JSON
// Feed parsing. Callers can wrap gofeed.ParseDate to extend it with extra
// formats.
func WithDateParser(fn func(string) (time.Time, error)) Option {
	return func(p *Parser) {
		p.dateParser = fn
	}
}

// WithHTTPClient sets the *http.Client used by ParseURL. Defaults to
// http.DefaultClient.
func WithHTTPClient(c *http.Client) Option {
	return func(p *Parser) {
		p.httpClient = c
	}
}

// WithUserAgent sets the User-Agent header sent by ParseURL. Defaults to
// "Gofeed/2.0". Pass "" to omit the User-Agent header.
func WithUserAgent(ua string) Option {
	return func(p *Parser) {
		p.userAgent = ua
		p.userAgentSet = true
	}
}

// ParseOption provides per-call document metadata to Parse, ParseString,
// ParseResponse, or ParseURL.
type ParseOption func(*parseConfig)

type parseConfig struct {
	baseURL     string
	contentType string
}

// WithBaseURL supplies a fallback base URL used to resolve relative URLs in
// structured fields (and as parent for relative xml:base attributes). On
// ParseResponse it overrides resp.Request.URL.
func WithBaseURL(rawURL string) ParseOption {
	return func(c *parseConfig) {
		c.baseURL = rawURL
	}
}

// WithContentType supplies an HTTP Content-Type charset hint for Parse. On
// ParseResponse it overrides resp.Header.Get("Content-Type").
func WithContentType(ct string) ParseOption {
	return func(c *parseConfig) {
		c.contentType = ct
	}
}

// Parser parses RSS, Atom, and JSON Feed documents into universal *Feed values.
// A Parser is immutable after construction and safe for concurrent use across
// goroutines. The zero value is ready to use with default settings.
type Parser struct {
	maxBytes         int64
	maxBytesSet      bool
	maxDepth         int
	maxDepthSet      bool
	contentImageScan bool
	keepSource       bool
	dateParser       func(string) (time.Time, error)
	httpClient       *http.Client
	userAgent        string
	userAgentSet     bool
}

var defaultParser = NewParser()

// NewParser returns a new immutable Parser configured with opts.
func NewParser(opts ...Option) *Parser {
	p := &Parser{}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	return p
}

// Parse parses an RSS, Atom, or JSON Feed from r using the default Parser.
func Parse(r io.Reader, opts ...ParseOption) (*Feed, error) {
	return defaultParser.Parse(r, opts...)
}

// ParseString parses an RSS, Atom, or JSON Feed string using the default Parser.
func ParseString(s string, opts ...ParseOption) (*Feed, error) {
	return defaultParser.ParseString(s, opts...)
}

// ParseResponse parses an HTTP response using the default Parser. It does not
// close resp.Body.
func ParseResponse(resp *http.Response, opts ...ParseOption) (*Feed, error) {
	return defaultParser.ParseResponse(resp, opts...)
}

// ParseURL fetches rawURL with ctx and parses the response using the default
// Parser.
func ParseURL(ctx context.Context, rawURL string, opts ...ParseOption) (*Feed, error) {
	return defaultParser.ParseURL(ctx, rawURL, opts...)
}

// Detect identifies the feed format from a leading byte prefix without
// consuming an io.Reader. Returns FormatUnknown when data is not a recognized
// RSS, Atom, or JSON Feed.
func Detect(data []byte) Format {
	return detectFormat(data, "")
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

func (p *Parser) client() *http.Client {
	if p.httpClient != nil {
		return p.httpClient
	}
	return http.DefaultClient
}

func (p *Parser) ua() string {
	if p.userAgentSet {
		return p.userAgent
	}
	return defaultUserAgent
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

// ParseString parses a feed string into a universal *Feed.
func (p *Parser) ParseString(s string, opts ...ParseOption) (*Feed, error) {
	return p.Parse(strings.NewReader(s), opts...)
}

// Parse parses an RSS, Atom, or JSON Feed stream into a universal *Feed.
// Only the first 4 KB are peeked for format detection; RSS and Atom streams
// are then parsed incrementally.
func (p *Parser) Parse(r io.Reader, opts ...ParseOption) (*Feed, error) {
	if r == nil {
		return nil, ErrUnknownFormat
	}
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

	br := bufio.NewReaderSize(r, detectionPeekSize)
	prefix, peekErr := br.Peek(detectionPeekSize)
	if peekErr != nil && !errors.Is(peekErr, io.EOF) {
		if lr != nil && lr.Err() == ErrDocumentTooLarge {
			return nil, ErrDocumentTooLarge
		}
		return nil, peekErr
	}

	var (
		feed *Feed
		err  error
	)
	switch detectFormat(prefix, cfg.contentType) {
	case FormatRSS:
		rp := rss.NewParser(
			rss.WithMaxDocumentSize(0), // already limited by lr above
			rss.WithMaxDepth(p.maxElementDepth()),
			rss.WithBaseURL(cfg.baseURL),
			rss.WithContentType(cfg.contentType),
			rss.WithDateParser(p.dateParser),
		)
		rf, perr := rp.Parse(xmlutil.NewXMLReader(br, cfg.contentType))
		if perr != nil {
			err = perr
		} else {
			feed = p.translateRSS(rf)
			if p.keepSource {
				feed.source = rf
			}
		}
	case FormatAtom:
		ap := atom.NewParser(
			atom.WithMaxDocumentSize(0), // already limited by lr above
			atom.WithMaxDepth(p.maxElementDepth()),
			atom.WithBaseURL(cfg.baseURL),
			atom.WithContentType(cfg.contentType),
			atom.WithDateParser(p.dateParser),
		)
		af, perr := ap.Parse(xmlutil.NewXMLReader(br, cfg.contentType))
		if perr != nil {
			err = perr
		} else {
			feed = p.translateAtom(af)
			if p.keepSource {
				feed.source = af
			}
		}
	case FormatJSON:
		jp := jsonfeed.NewParser(
			jsonfeed.WithMaxDocumentSize(0), // already limited by lr above
			jsonfeed.WithBaseURL(cfg.baseURL),
		)
		jf, perr := jp.Parse(br)
		if perr != nil {
			err = perr
		} else {
			feed = p.translateJSONFeed(jf)
			if p.keepSource {
				feed.source = jf
			}
		}
	default:
		if looksLikeHTML(prefix, cfg.contentType) {
			return nil, ErrHTMLDocument
		}
		return nil, ErrUnknownFormat
	}

	if lr != nil && lr.Err() == ErrDocumentTooLarge {
		return nil, ErrDocumentTooLarge
	}
	if err != nil {
		return nil, err
	}
	return feed, nil
}

// ParseResponse parses an HTTP response into a universal *Feed.
//
// ParseResponse reads from resp.Body but does NOT close it; the caller owns
// closing resp.Body. Non-2xx responses return *HTTPError. Content-Type and
// resp.Request.URL (when non-nil) are used as defaults for charset and base
// URL resolution unless overridden by opts.
func (p *Parser) ParseResponse(resp *http.Response, opts ...ParseOption) (*Feed, error) {
	if resp == nil {
		return nil, errors.New("gofeed: nil http.Response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var reqURL string
		if resp.Request != nil && resp.Request.URL != nil {
			reqURL = resp.Request.URL.String()
		}
		return nil, &HTTPError{
			StatusCode: resp.StatusCode,
			Status:     resp.Status,
			URL:        reqURL,
		}
	}
	if resp.Body == nil {
		return nil, annotateEmptyHTMLResponse(ErrUnknownFormat, resp)
	}

	merged := make([]ParseOption, 0, len(opts)+2)
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		merged = append(merged, WithContentType(ct))
	}
	if resp.Request != nil && resp.Request.URL != nil {
		merged = append(merged, WithBaseURL(resp.Request.URL.String()))
	}
	merged = append(merged, opts...)

	feed, err := p.Parse(resp.Body, merged...)
	if err != nil {
		return nil, annotateEmptyHTMLResponse(err, resp)
	}
	return feed, nil
}

// ParseURL fetches rawURL with ctx, parses the response, and closes the body.
// The caller's ctx controls cancellation and deadlines.
func (p *Parser) ParseURL(ctx context.Context, rawURL string, opts ...ParseOption) (*Feed, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	// Setting an explicit empty string suppresses net/http's default
	// "Go-http-client/1.1" User-Agent header.
	req.Header.Set("User-Agent", p.ua())
	req.Header.Set("Accept", defaultAcceptHeader)

	resp, err := p.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	return p.ParseResponse(resp, opts...)
}

func annotateEmptyHTMLResponse(err error, resp *http.Response) error {
	if err != ErrUnknownFormat || resp == nil {
		return err
	}
	mediaType, _, perr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if perr != nil {
		return err
	}
	if mediaType == "text/html" || mediaType == "application/xhtml+xml" {
		return fmt.Errorf("%w (%s, HTTP %d)", ErrHTMLDocument, mediaType, resp.StatusCode)
	}
	return err
}

func detectFormat(data []byte, contentType string) Format {
	if looksLikeJSONFeed(data) {
		return FormatJSON
	}

	c := xmlutil.NewCursor(bytes.NewReader(data), xmlutil.CursorConfig{
		ContentType: contentType,
		MaxDepth:    16,
	})
	for {
		ev, err := c.Next()
		if err != nil {
			return FormatUnknown
		}
		switch ev {
		case xpp.Text:
			if strings.TrimSpace(c.Text()) != "" {
				return FormatUnknown
			}
		case xpp.StartTag:
			switch strings.ToLower(c.Name()) {
			case "rss", "rdf":
				return FormatRSS
			case "feed":
				return FormatAtom
			default:
				return FormatUnknown
			}
		case xpp.EndDocument:
			return FormatUnknown
		}
	}
}

// looksLikeJSONFeed reports whether data begins with a JSON object carrying at
// least one JSON Feed identifying top-level key ("version" or "items"). Works
// on both complete documents and 4 KB truncated prefixes.
func looksLikeJSONFeed(data []byte) bool {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	data = bytes.TrimLeft(data, " \r\n\t")
	if len(data) == 0 || data[0] != '{' {
		return false
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return false
	}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return false
		}
		key, ok := keyTok.(string)
		if !ok {
			return false
		}
		if key == "version" || key == "items" {
			return true
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return false
		}
	}
	return false
}

func looksLikeHTML(data []byte, contentType string) bool {
	decoded, err := io.ReadAll(xmlutil.NewXMLReader(bytes.NewReader(data), contentType))
	if err != nil {
		decoded = data
	}
	trimmed := skipLeadingHTMLTrivia(decoded)
	const window = 64
	if len(trimmed) > window {
		trimmed = trimmed[:window]
	}
	head := strings.ToLower(string(trimmed))
	return startsWithTag(head, "!doctype html") ||
		startsWithTag(head, "html") ||
		startsWithTag(head, "head") ||
		startsWithTag(head, "body")
}

func skipLeadingHTMLTrivia(data []byte) []byte {
	const ws = " \r\n\t"
	for {
		data = bytes.TrimLeft(data, ws)
		if !bytes.HasPrefix(data, []byte("<!--")) {
			return data
		}
		end := bytes.Index(data[4:], []byte("-->"))
		if end < 0 {
			return data
		}
		data = data[4+end+3:]
	}
}

func startsWithTag(head, tag string) bool {
	if !strings.HasPrefix(head, "<"+tag) {
		return false
	}
	rest := head[1+len(tag):]
	if rest == "" {
		return true
	}
	switch rest[0] {
	case ' ', '\t', '\r', '\n', '>', '/':
		return true
	}
	return false
}
