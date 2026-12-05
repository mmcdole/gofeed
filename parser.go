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
	detectionPeekSize    = 4096
	maxDetectionPeekSize = 64 << 10
	defaultUserAgent     = "Gofeed/2"
	defaultAcceptHeader  = "application/rss+xml, application/atom+xml, application/feed+json, application/xml, text/xml;q=0.9, */*;q=0.8"
)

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

	rp *rss.Parser
	ap *atom.Parser
	jp *jsonfeed.Parser
}

var (
	defaultRSSParser  = rss.NewParser(rss.WithMaxDocumentSize(0))
	defaultAtomParser = atom.NewParser(atom.WithMaxDocumentSize(0))
	defaultJSONParser = jsonfeed.NewParser(jsonfeed.WithMaxDocumentSize(0))
	defaultParser     = NewParser()
)

// NewParser returns a new immutable Parser configured with opts.
func NewParser(opts ...Option) *Parser {
	p := &Parser{}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	// Prebuild immutable subparsers so Parse never allocates them per call.
	// Size limiting is handled once at the outer reader layer.
	p.rp = rss.NewParser(
		rss.WithMaxDocumentSize(0),
		rss.WithMaxDepth(p.maxElementDepth()),
		rss.WithDateParser(p.dateParser),
	)
	p.ap = atom.NewParser(
		atom.WithMaxDocumentSize(0),
		atom.WithMaxDepth(p.maxElementDepth()),
		atom.WithDateParser(p.dateParser),
	)
	p.jp = jsonfeed.NewParser(
		jsonfeed.WithMaxDocumentSize(0),
		jsonfeed.WithDateParser(p.dateParser),
	)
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

// Parse parses an RSS, Atom, or JSON Feed stream into a universal *Feed.
// Parsing is all-or-nothing: malformed or truncated documents return (nil, err)
// wrapped in *ParseError rather than a partial *Feed.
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

	var src io.Reader = br
	var format Format
	if startsWithJSONObject(prefix) {
		format = FormatJSON
	} else {
		format = detectFormat(prefix, cfg.contentType)
		// If the initial 4 KB window filled without finding an XML root tag
		// (for example due to a large license comment or DOCTYPE banner),
		// extend sniffing up to maxDetectionPeekSize without allocating on
		// the common path.
		if format == FormatUnknown && len(prefix) == detectionPeekSize && !looksLikeHTML(prefix, cfg.contentType) {
			head := make([]byte, maxDetectionPeekSize)
			n, rerr := io.ReadFull(br, head)
			if rerr != nil && !errors.Is(rerr, io.EOF) && !errors.Is(rerr, io.ErrUnexpectedEOF) {
				if lr != nil && lr.Err() == ErrDocumentTooLarge {
					return nil, ErrDocumentTooLarge
				}
				return nil, rerr
			}
			prefix = head[:n]
			src = io.MultiReader(bytes.NewReader(prefix), br)
			format = detectFormat(prefix, cfg.contentType)
		}
	}

	var (
		feed *Feed
		err  error
	)
	switch format {
	case FormatRSS:
		rf, perr := p.rssParser().Parse(src,
			rss.WithBaseURL(cfg.baseURL),
			rss.WithContentType(cfg.contentType),
		)
		if perr != nil {
			err = perr
		} else {
			feed = p.translateRSS(rf)
			if p.keepSource {
				feed.source = rf
			}
		}
	case FormatAtom:
		af, perr := p.atomParser().Parse(src,
			atom.WithBaseURL(cfg.baseURL),
			atom.WithContentType(cfg.contentType),
		)
		if perr != nil {
			err = perr
		} else {
			feed = p.translateAtom(af)
			if p.keepSource {
				feed.source = af
			}
		}
	case FormatJSON:
		jf, perr := p.jsonParser().Parse(src, jsonfeed.WithBaseURL(cfg.baseURL))
		if perr != nil {
			if errors.Is(perr, jsonfeed.ErrNotJSONFeed) {
				return nil, ErrUnknownFormat
			}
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
		if errors.Is(err, ErrDocumentTooLarge) || errors.Is(err, ErrMaxDepthExceeded) {
			return nil, err
		}
		return nil, &ParseError{Format: format, Err: err}
	}
	return feed, nil
}

// ParseString parses a feed string into a universal *Feed.
func (p *Parser) ParseString(s string, opts ...ParseOption) (*Feed, error) {
	return p.Parse(strings.NewReader(s), opts...)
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
			Header:     resp.Header.Clone(),
		}
	}

	var cfg parseConfig
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		cfg.contentType = ct
	}
	if resp.Request != nil && resp.Request.URL != nil {
		cfg.baseURL = resp.Request.URL.String()
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	if resp.Body == nil {
		return nil, annotateHTMLResponse(ErrUnknownFormat, cfg.contentType, resp.StatusCode)
	}

	feed, err := p.Parse(resp.Body, WithContentType(cfg.contentType), WithBaseURL(cfg.baseURL))
	if err != nil {
		return nil, annotateHTMLResponse(err, cfg.contentType, resp.StatusCode)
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
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, err
	}
	defer resp.Body.Close()

	return p.ParseResponse(resp, opts...)
}

// Option configures a Parser constructed via NewParser.
type Option func(*Parser)

// WithMaxDocumentSize sets the maximum number of bytes read per feed.
// Defaults to 32 MiB. Pass 0 to disable the limit.
func WithMaxDocumentSize(n int64) Option {
	return func(p *Parser) {
		if n < 0 {
			n = 0
		}
		p.maxBytes = n
		p.maxBytesSet = true
	}
}

// WithMaxDepth sets the maximum XML element nesting depth.
// Defaults to 128. Pass 0 to disable the limit.
func WithMaxDepth(n int) Option {
	return func(p *Parser) {
		if n < 0 {
			n = 0
		}
		p.maxDepth = n
		p.maxDepthSet = true
	}
}

// WithContentImageScan enables or disables scanning HTML content and
// description fields for a fallback <img> when a feed or item has no explicit
// image. Default is false.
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
// formats. Returning a non-nil error does not abort feed parsing: the parsed
// time.Time field stays zero while the corresponding *Raw field preserves the
// original string.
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
// "Gofeed/2". Pass "" to omit the User-Agent header.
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

func (p *Parser) rssParser() *rss.Parser {
	if p.rp != nil {
		return p.rp
	}
	return defaultRSSParser
}

func (p *Parser) atomParser() *atom.Parser {
	if p.ap != nil {
		return p.ap
	}
	return defaultAtomParser
}

func (p *Parser) jsonParser() *jsonfeed.Parser {
	if p.jp != nil {
		return p.jp
	}
	return defaultJSONParser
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

func annotateHTMLResponse(err error, contentType string, statusCode int) error {
	if err != ErrUnknownFormat || contentType == "" {
		return err
	}
	mediaType, _, perr := mime.ParseMediaType(contentType)
	if perr != nil {
		return err
	}
	if mediaType == "text/html" || mediaType == "application/xhtml+xml" {
		return fmt.Errorf("%w (%s, HTTP %d)", ErrHTMLDocument, mediaType, statusCode)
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

func startsWithJSONObject(data []byte) bool {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	data = bytes.TrimLeft(data, " \r\n\t")
	return len(data) > 0 && data[0] == '{'
}

// looksLikeJSONFeed reports whether data begins with a JSON object carrying a
// JSON Feed "version" URL (jsonfeed.org/version/...) or an "items" array of
// objects (or empty array). Works on both complete documents and 4 KB
// truncated prefixes, while rejecting unrelated JSON such as package.json or
// {"items":[1,2,3]}.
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
		switch key {
		case "version":
			valTok, err := dec.Token()
			if err != nil {
				return false
			}
			if vs, ok := valTok.(string); ok && xmlutil.IsJSONFeedVersion(vs) {
				return true
			}
			// Value might be a composite delimiter if weird; abort on non-scalar.
			if d, ok := valTok.(json.Delim); ok && (d == '{' || d == '[') {
				return false
			}
		case "items":
			valTok, err := dec.Token()
			if err != nil {
				return false
			}
			if valTok != json.Delim('[') {
				if d, ok := valTok.(json.Delim); ok && d == '{' {
					return false
				}
				continue
			}
			// Check first element of items array (empty array or object element).
			nextTok, err := dec.Token()
			if err != nil {
				return false
			}
			if nextTok == json.Delim(']') || nextTok == json.Delim('{') {
				return true
			}
			return false
		default:
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return false
			}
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
		switch {
		case bytes.HasPrefix(data, []byte("<!--")):
			end := bytes.Index(data[4:], []byte("-->"))
			if end < 0 {
				return data
			}
			data = data[4+end+3:]
		case bytes.HasPrefix(data, []byte("<?")):
			end := bytes.Index(data[2:], []byte("?>"))
			if end < 0 {
				return data
			}
			data = data[2+end+2:]
		default:
			return data
		}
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
