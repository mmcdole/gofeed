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

	"github.com/mmcdole/gofeed/atom"
	"github.com/mmcdole/gofeed/internal/shared"
	"github.com/mmcdole/gofeed/json"
	"github.com/mmcdole/gofeed/rss"
)

// defaultRequestTimeout bounds ParseURL, which would otherwise use a client
// with no timeout and hang forever on a slow or unresponsive server.
// ParseURLWithContext callers manage their own context and are not subject to
// this.
const defaultRequestTimeout = 30 * time.Second

// defaultAcceptHeader advertises feed MIME types for content-negotiated
// endpoints while still accepting any fallback representation.
const defaultAcceptHeader = "application/rss+xml, application/atom+xml, application/feed+json, application/xml, text/xml;q=0.9, */*;q=0.8"

// ErrResponseTooLarge is returned when a response body exceeds Parser.MaxByteSize.
var ErrResponseTooLarge = errors.New("gofeed: response body exceeds MaxByteSize")

// ErrFeedTypeNotDetected is returned when the detection system can not figure
// out the Feed format
var ErrFeedTypeNotDetected = errors.New("failed to detect feed type")

// HTTPError represents an HTTP error returned by a server.
type HTTPError struct {
	StatusCode int
	Status     string
}

// Error returns the string representation of the HTTP error.
func (err HTTPError) Error() string {
	return fmt.Sprintf("http error: %s", err.Status)
}

// Parser is a universal feed parser that detects
// a given feed type, parsers it, and translates it
// to the universal feed type.
type Parser struct {
	AtomTranslator Translator
	RSSTranslator  Translator
	JSONTranslator Translator
	UserAgent      string
	AuthConfig     *Auth
	Client         *http.Client
	// MaxByteSize limits how many bytes ParseURL/ParseURLWithContext will read
	// from a response body. Zero means no limit. Exceeding it returns
	// ErrResponseTooLarge rather than silently truncating.
	MaxByteSize int64
	// KeepOriginalFeed retains the source rss/atom/json feed on the result,
	// accessible via Feed.OriginalFeed(). Off by default: keeping it holds a
	// second copy of the feed in memory for the lifetime of the result.
	KeepOriginalFeed bool
	rp               *rss.Parser
	ap               *atom.Parser
	jp               *json.Parser
}

// Auth is a structure allowing to
// use the BasicAuth during the HTTP request
// It must be instantiated with your new Parser
type Auth struct {
	Username string
	Password string
}

// Shared defaults used when the corresponding Parser field is unset. The
// default translators are stateless and http.Client is safe for concurrent
// use, so single shared instances are fine and avoid per-parse allocation.
var (
	defaultAtomTranslator = &DefaultAtomTranslator{}
	defaultRSSTranslator  = &DefaultRSSTranslator{}
	defaultJSONTranslator = &DefaultJSONTranslator{}
	defaultClient         = &http.Client{}
)

// NewParser creates a universal feed parser.
func NewParser() *Parser {
	fp := Parser{
		rp:        &rss.Parser{},
		ap:        &atom.Parser{},
		jp:        &json.Parser{},
		UserAgent: "Gofeed/1.0",
	}
	return &fp
}

// detectionPeekSize is how many leading bytes Parse inspects to detect the
// feed type. The root element appears within the first few KB of any real
// feed; bounding the peek lets the XML parsers stream the rest of the input
// instead of the whole feed being buffered just for detection. A feed whose
// root element starts beyond this window is not detected.
const detectionPeekSize = 4096

// Parse parses a RSS or Atom or JSON feed into
// the universal gofeed.Feed.  It takes an
// io.Reader which should return the xml/json content.
//
// Only the first few KB are buffered to detect the feed type; RSS and Atom
// content is then parsed incrementally from the reader. JSON feeds are read
// fully into memory, as JSON decoding needs the complete document.
func (f *Parser) Parse(feed io.Reader) (*Feed, error) {
	return f.parse(feed, "")
}

func (f *Parser) parse(feed io.Reader, contentType string) (*Feed, error) {
	// Peek at the start of the stream to detect the feed type, without
	// consuming it: the format parser below reads from the beginning. A
	// reader error here surfaces as itself rather than as a failed type
	// detection; io.EOF just means the whole feed fit inside the window.
	br := bufio.NewReaderSize(feed, detectionPeekSize)
	prefix, err := br.Peek(detectionPeekSize)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}

	switch detectFeedType(prefix, contentType) {
	case FeedTypeAtom:
		return f.parseAtomFeed(shared.NewXMLReader(br, contentType))
	case FeedTypeRSS:
		return f.parseRSSFeed(shared.NewXMLReader(br, contentType))
	case FeedTypeJSON:
		return f.parseJSONFeed(br)
	}

	// When the input isn't a recognizable feed, distinguish an HTML document
	// (error page, login wall, bot challenge) from a bare detection failure
	// while keeping errors.Is(err, ErrFeedTypeNotDetected) true.
	if looksLikeHTML(prefix, contentType) {
		return nil, fmt.Errorf("%w: got an HTML document, not a feed", ErrFeedTypeNotDetected)
	}
	return nil, ErrFeedTypeNotDetected
}

// looksLikeHTML reports whether data begins with an HTML document rather than a
// feed. It inspects the same leading bytes used for feed detection and is used
// only to make the "not a feed" error clearer, never to parse anything.
// Recognized starts are an HTML doctype and the html/head/body root elements
// (optionally preceded by whitespace, BOM, or comments).
func looksLikeHTML(data []byte, contentType string) bool {
	decoded, err := io.ReadAll(shared.NewXMLReader(bytes.NewReader(data), contentType))
	if err != nil {
		decoded = data
	}
	trimmed := skipLeadingHTMLTrivia(decoded)

	// Lowercase a short, bounded prefix for a case-insensitive match; only the
	// opening tag matters, so a small window is plenty and avoids copying a
	// large buffer.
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

// skipLeadingHTMLTrivia strips leading whitespace and HTML comments so pages
// that open with a comment before <!DOCTYPE html> or <html> are still
// recognized without treating bare comments as HTML. Any leading BOM has
// already been stripped by shared.NewXMLReader.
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

// startsWithTag reports whether head opens with the given tag name, requiring a
// tag delimiter after it so that, e.g., "html" matches <html> and <html lang>
// but not a <htmlish> element.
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

// ParseURL fetches the contents of a given url and
// attempts to parse the response into the universal feed type. It applies a
// default request timeout; use ParseURLWithContext to control cancellation.
func (f *Parser) ParseURL(feedURL string) (feed *Feed, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), defaultRequestTimeout)
	defer cancel()
	return f.ParseURLWithContext(feedURL, ctx)
}

// ParseURLWithContext fetches contents of a given url and
// attempts to parse the response into the universal feed type.
// You can instantiate the Auth structure with your Username and Password
// to use the BasicAuth during the HTTP call.
// It will be automatically added to the header of the request
// Request could be canceled or timeout via given context
func (f *Parser) ParseURLWithContext(feedURL string, ctx context.Context) (feed *Feed, err error) {
	client := f.httpClient()

	req, err := http.NewRequestWithContext(ctx, "GET", feedURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", f.UserAgent)
	req.Header.Set("Accept", defaultAcceptHeader)

	if f.AuthConfig != nil && f.AuthConfig.Username != "" && f.AuthConfig.Password != "" {
		req.SetBasicAuth(f.AuthConfig.Username, f.AuthConfig.Password)
	}

	resp, err := client.Do(req)

	if err != nil {
		return nil, err
	}

	if resp != nil {
		defer func() {
			if ce := resp.Body.Close(); ce != nil && err == nil {
				err = ce
			}
		}()
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, HTTPError{
			StatusCode: resp.StatusCode,
			Status:     resp.Status,
		}
	}

	contentType := resp.Header.Get("Content-Type")
	if f.MaxByteSize <= 0 {
		feed, err = f.parse(resp.Body, contentType)
		if err != nil {
			return nil, annotateNonFeedResponse(err, resp)
		}
		return feed, nil
	}
	body := &limitedReader{r: resp.Body, left: f.MaxByteSize}
	feed, err = f.parse(body, contentType)
	if body.err == ErrResponseTooLarge {
		return nil, ErrResponseTooLarge
	}
	if err != nil {
		return nil, annotateNonFeedResponse(err, resp)
	}
	// XML parsers stop at the root's closing tag. Check the remaining body
	// through the same limit before returning success, including any error
	// that a buffered parser has not observed yet.
	if _, err = io.Copy(io.Discard, body); err != nil {
		return nil, err
	}
	return feed, nil
}

// annotateNonFeedResponse adds HTTP status and HTML content-type context when
// Parse returned bare ErrFeedTypeNotDetected (for example an HTTP 202 bot
// challenge with an empty text/html body). Errors already annotated by Parse
// are returned unchanged.
func annotateNonFeedResponse(err error, resp *http.Response) error {
	if err != ErrFeedTypeNotDetected || resp == nil {
		return err
	}
	mediaType, _, perr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if perr != nil {
		return err
	}
	if mediaType == "text/html" || mediaType == "application/xhtml+xml" {
		return fmt.Errorf("%w: got %s response (HTTP %d), not a feed", ErrFeedTypeNotDetected, mediaType, resp.StatusCode)
	}
	return err
}

// limitedReader returns ErrResponseTooLarge once more than the configured
// number of bytes has been read, rather than silently truncating (which would
// produce a corrupt partial parse).
type limitedReader struct {
	r    io.Reader
	left int64
	err  error
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if l.err != nil {
		return 0, l.err
	}
	// Read at most one byte beyond the limit to distinguish overflow from
	// an exact-size response. The comparison also keeps left+1 from overflowing.
	if int64(len(p)) > l.left {
		p = p[:l.left+1]
	}
	n, err := l.r.Read(p)
	if int64(n) > l.left {
		n = int(l.left)
		err = ErrResponseTooLarge
	}
	l.left -= int64(n)
	l.err = err
	return n, err
}

// ParseString parses a feed XML string and into the
// universal feed type.
func (f *Parser) ParseString(feed string) (*Feed, error) {
	return f.Parse(strings.NewReader(feed))
}

func (f *Parser) parseAtomFeed(feed io.Reader) (*Feed, error) {
	af, err := f.ap.Parse(feed)
	if err != nil {
		return nil, err
	}
	result, err := f.atomTrans().Translate(af)
	f.keepOriginal(result, af)
	return result, err
}

func (f *Parser) parseRSSFeed(feed io.Reader) (*Feed, error) {
	rf, err := f.rp.Parse(feed)
	if err != nil {
		return nil, err
	}

	result, err := f.rssTrans().Translate(rf)
	f.keepOriginal(result, rf)
	return result, err
}

func (f *Parser) parseJSONFeed(feed io.Reader) (*Feed, error) {
	jf, err := f.jp.Parse(feed)
	if err != nil {
		return nil, err
	}
	result, err := f.jsonTrans().Translate(jf)
	f.keepOriginal(result, jf)
	return result, err
}

// keepOriginal stashes the source feed on the result when KeepOriginalFeed is
// set. Gating here keeps the Translator interface free of parse options.
func (f *Parser) keepOriginal(result *Feed, original interface{}) {
	if f.KeepOriginalFeed && result != nil {
		result.originalFeed = original
	}
}

// These accessors return a shared default when the corresponding field is
// unset. They must not write back to the Parser: doing so races when one Parser
// is shared across goroutines (a common pattern for crawlers).

func (f *Parser) atomTrans() Translator {
	if f.AtomTranslator != nil {
		return f.AtomTranslator
	}
	return defaultAtomTranslator
}

func (f *Parser) rssTrans() Translator {
	if f.RSSTranslator != nil {
		return f.RSSTranslator
	}
	return defaultRSSTranslator
}

func (f *Parser) jsonTrans() Translator {
	if f.JSONTranslator != nil {
		return f.JSONTranslator
	}
	return defaultJSONTranslator
}

func (f *Parser) httpClient() *http.Client {
	if f.Client != nil {
		return f.Client
	}
	return defaultClient
}
