package gofeed

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/mmcdole/gofeed/v2/atom"
	"github.com/mmcdole/gofeed/v2/internal/feed"
	"github.com/mmcdole/gofeed/v2/internal/xmlfeed"
	"github.com/mmcdole/gofeed/v2/jsonfeed"
	"github.com/mmcdole/gofeed/v2/rss"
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
	cfg feed.ParserConfig

	rp *rss.Parser
	ap *atom.Parser
	jp *jsonfeed.Parser
}

var (
	defaultRSSParser  = rss.NewParser(rss.WithMaxDocumentSize(-1))
	defaultAtomParser = atom.NewParser(atom.WithMaxDocumentSize(-1))
	defaultJSONParser = jsonfeed.NewParser(jsonfeed.WithMaxDocumentSize(-1))
	defaultParser     = &Parser{}
)

// NewParser returns a new immutable Parser configured with opts.
func NewParser(opts ...Option) *Parser {
	p := &Parser{}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	// Prebuild immutable subparsers only when depth or date parsing is
	// customized; otherwise reuse the package defaults. Size limiting is
	// handled once at the outer reader layer.
	if p.cfg.RawMaxDepth() != 0 || p.cfg.DateParser() != nil {
		p.rp = rss.NewParser(
			rss.WithMaxDocumentSize(-1),
			rss.WithMaxDepth(p.cfg.RawMaxDepth()),
			rss.WithDateParser(p.cfg.DateParser()),
		)
		p.ap = atom.NewParser(
			atom.WithMaxDocumentSize(-1),
			atom.WithMaxDepth(p.cfg.RawMaxDepth()),
			atom.WithDateParser(p.cfg.DateParser()),
		)
		p.jp = jsonfeed.NewParser(
			jsonfeed.WithMaxDocumentSize(-1),
			jsonfeed.WithDateParser(p.cfg.DateParser()),
		)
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

// ParseURL fetches rawURL with ctx using http.DefaultClient, parses the
// response with the default Parser, and closes the body. For custom HTTP
// clients, headers, retries, or conditional GET, fetch with net/http and call
// ParseResponse.
func ParseURL(ctx context.Context, rawURL string, opts ...ParseOption) (*Feed, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("Accept", defaultAcceptHeader)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, err
	}
	defer resp.Body.Close()

	return defaultParser.ParseResponse(resp, opts...)
}

// Parse parses an RSS, Atom, or JSON Feed stream into a universal *Feed.
// Parsing is all-or-nothing: malformed or truncated documents return (nil, err)
// wrapped in *ParseError rather than a partial *Feed.
func (p *Parser) Parse(r io.Reader, opts ...ParseOption) (*Feed, error) {
	if r == nil {
		return nil, errors.New("gofeed: nil reader")
	}
	var cfg parseConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return p.parse(r, cfg)
}

func (p *Parser) parse(r io.Reader, cfg parseConfig) (*Feed, error) {
	r, lr := p.cfg.WrapReader(r)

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
	var checkedHTML bool
	var isHTML bool
	if startsWithJSONObject(prefix) {
		format = FormatJSON
	} else {
		format = detectXMLFormat(prefix, cfg.contentType)
		// If the initial 4 KB window filled without finding an XML root tag
		// (for example due to a large license comment or DOCTYPE banner),
		// extend sniffing up to maxDetectionPeekSize without allocating on
		// the common path.
		if format == FormatUnknown && len(prefix) == detectionPeekSize {
			isHTML = looksLikeHTML(prefix, cfg.contentType)
			checkedHTML = true
			if !isHTML {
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
				format = detectXMLFormat(prefix, cfg.contentType)
				checkedHTML = false
			}
		}
	}

	var (
		f   *Feed
		err error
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
			f = p.translateRSS(rf, feed.ParseBaseURL(cfg.baseURL))
			if cfg.keepSource {
				f.source = rf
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
			f = p.translateAtom(af)
			if cfg.keepSource {
				f.source = af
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
			f = p.translateJSONFeed(jf)
			if cfg.keepSource {
				f.source = jf
			}
		}
	default:
		if !checkedHTML {
			isHTML = looksLikeHTML(prefix, cfg.contentType)
		}
		if isHTML {
			return nil, ErrHTMLDocument
		}
		return nil, ErrUnknownFormat
	}

	if lr != nil && lr.Err() == ErrDocumentTooLarge {
		return nil, ErrDocumentTooLarge
	}
	if err != nil {
		if errors.Is(err, ErrDocumentTooLarge) || errors.Is(err, ErrMaxDepthExceeded) ||
			errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, &ParseError{Format: format, Err: err}
	}
	return f, nil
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

	f, err := p.parse(resp.Body, cfg)
	if err != nil {
		return nil, annotateHTMLResponse(err, cfg.contentType, resp.StatusCode)
	}
	return f, nil
}

// Option configures a Parser constructed via NewParser.
type Option func(*Parser)

// WithMaxDocumentSize sets the maximum number of bytes read per feed.
// 0 uses the default (32 MiB); negative values disable the limit.
func WithMaxDocumentSize(n int64) Option {
	return func(p *Parser) {
		p.cfg.SetMaxDocumentSize(n)
	}
}

// WithMaxDepth sets the maximum XML element nesting depth.
// 0 uses the default (128); negative values disable the limit.
func WithMaxDepth(n int) Option {
	return func(p *Parser) {
		p.cfg.SetMaxDepth(n)
	}
}

// WithDateParser overrides the date parser used across RSS, Atom, and JSON
// Feed parsing. Callers can wrap gofeed.ParseDate to extend it with extra
// formats. Returning a non-nil error does not abort feed parsing: the parsed
// time.Time field stays zero while the corresponding *Raw field preserves the
// original string.
func WithDateParser(fn func(string) (time.Time, error)) Option {
	return func(p *Parser) {
		p.cfg.SetDateParser(fn)
	}
}

// ParseOption provides per-call document metadata to Parse, ParseString,
// ParseResponse, or ParseURL.
type ParseOption func(*parseConfig)

type parseConfig struct {
	baseURL     string
	contentType string
	keepSource  bool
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

// WithKeepSource retains the underlying *rss.Feed, *atom.Feed, or
// *jsonfeed.Feed on the returned *Feed (accessible via Feed.RSS, Feed.Atom,
// and Feed.JSONFeed).
func WithKeepSource() ParseOption {
	return func(c *parseConfig) {
		c.keepSource = true
	}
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

func (p *Parser) parseDate(raw string) time.Time {
	return p.cfg.ParseDate(raw)
}

func annotateHTMLResponse(err error, contentType string, statusCode int) error {
	if (err != ErrUnknownFormat && err != ErrHTMLDocument) || contentType == "" {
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

func detectXMLFormat(data []byte, contentType string) Format {
	c := xmlfeed.NewCursor(bytes.NewReader(data), xmlfeed.CursorConfig{
		ContentType: contentType,
		MaxDepth:    16,
	})
	for {
		ev, err := c.Next()
		if err != nil {
			return FormatUnknown
		}
		switch ev {
		case xmlfeed.Text:
			if strings.TrimSpace(c.Text()) != "" {
				return FormatUnknown
			}
		case xmlfeed.StartTag:
			switch strings.ToLower(c.Name()) {
			case "rss", "rdf":
				return FormatRSS
			case "feed":
				return FormatAtom
			default:
				return FormatUnknown
			}
		case xmlfeed.EndDocument:
			return FormatUnknown
		}
	}
}

func startsWithJSONObject(data []byte) bool {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	data = bytes.TrimLeft(data, " \r\n\t")
	return len(data) > 0 && data[0] == '{'
}

func looksLikeHTML(data []byte, contentType string) bool {
	decoded, err := io.ReadAll(xmlfeed.NewXMLReader(bytes.NewReader(data), contentType))
	if err != nil {
		decoded = data
	}
	trimmed := skipLeadingHTMLTrivia(decoded)
	const window = 64
	if len(trimmed) > window {
		trimmed = trimmed[:window]
	}
	head := strings.ToLower(string(trimmed))
	return startsWithDoctypeHTML(head) ||
		startsWithTag(head, "html") ||
		startsWithTag(head, "head") ||
		startsWithTag(head, "body")
}

func startsWithDoctypeHTML(head string) bool {
	if !strings.HasPrefix(head, "<!doctype") {
		return false
	}
	rest := head[len("<!doctype"):]
	trimmed := strings.TrimLeft(rest, " \t\r\n")
	if len(trimmed) == len(rest) || !strings.HasPrefix(trimmed, "html") {
		return false
	}
	after := trimmed[len("html"):]
	if after == "" {
		return true
	}
	switch after[0] {
	case ' ', '\t', '\r', '\n', '>', '/':
		return true
	}
	return false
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
