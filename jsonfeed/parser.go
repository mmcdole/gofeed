package jsonfeed

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mmcdole/gofeed/v2/internal/feed"
)

var (
	// ErrNotJSONFeed is returned when valid JSON does not represent a JSON Feed
	// document (missing a valid JSON Feed "version" URL).
	ErrNotJSONFeed = errors.New("jsonfeed: document is not a JSON Feed")

	// ErrDocumentTooLarge is returned when input exceeds the configured maximum
	// document size.
	ErrDocumentTooLarge = feed.ErrDocumentTooLarge

	// ErrMaxDepthExceeded is returned when JSON nesting exceeds the depth limit.
	ErrMaxDepthExceeded = feed.ErrMaxDepthExceeded
)

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// Parser parses JSON Feed 1.0 and 1.1 documents. A Parser is immutable after
// construction and safe for concurrent use across goroutines. The zero value
// is ready to use with default limits.
type Parser struct {
	cfg feed.ParserConfig
}

var defaultParser = &Parser{}

// NewParser returns a configured immutable JSON Feed parser.
func NewParser(opts ...Option) *Parser {
	p := &Parser{}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	return p
}

// Parse decodes a JSON Feed from r using the default Parser.
func Parse(r io.Reader, opts ...ParseOption) (*Feed, error) {
	return defaultParser.Parse(r, opts...)
}

// ParseString decodes a JSON Feed string using the default Parser.
func ParseString(s string, opts ...ParseOption) (*Feed, error) {
	return defaultParser.ParseString(s, opts...)
}

// Parse decodes a JSON Feed from r. A single leading UTF-8 BOM is ignored.
func (p *Parser) Parse(r io.Reader, opts ...ParseOption) (*Feed, error) {
	if r == nil {
		return nil, errors.New("jsonfeed: nil reader")
	}

	var cfg parseConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	r, _ = p.cfg.WrapReader(r)
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	data = bytes.TrimPrefix(data, utf8BOM)

	return p.decodeBytes(data, cfg.baseURL)
}

// ParseString decodes a JSON Feed string.
func (p *Parser) ParseString(s string, opts ...ParseOption) (*Feed, error) {
	return p.Parse(strings.NewReader(s), opts...)
}

// Option configures a jsonfeed.Parser constructed via NewParser.
type Option func(*Parser)

// WithMaxDocumentSize sets the maximum input size in bytes. 0 uses the
// default (32 MiB); negative values disable the limit.
func WithMaxDocumentSize(n int64) Option {
	return func(p *Parser) {
		p.cfg.MaxBytes = n
	}
}

// WithMaxDepth limits nesting of JSON objects and arrays, counting the root as one.
// Zero uses 128. Negative values disable the configured limit, but the
// 10,000-level safety limit always applies.
func WithMaxDepth(n int) Option {
	return func(p *Parser) {
		p.cfg.MaxDepth = n
	}
}

// WithDateParser overrides the date parser used for date_published and
// date_modified fields. A non-nil error leaves the parsed time.Time zero
// while preserving the *Raw field.
func WithDateParser(fn func(string) (time.Time, error)) Option {
	return func(p *Parser) {
		p.cfg.DateParser = fn
	}
}

// ParseOption provides per-document metadata to Parser.Parse.
type ParseOption func(*parseConfig)

type parseConfig struct {
	baseURL *url.URL
}

// WithBaseURL sets a fallback base URL used to resolve relative URLs in the feed.
func WithBaseURL(rawURL string) ParseOption {
	return func(c *parseConfig) {
		c.baseURL = feed.ParseBaseURL(rawURL)
	}
}

func (p *Parser) parseDate(raw string) time.Time {
	return p.cfg.ParseDate(raw)
}

func (p *Parser) decodeBytes(data []byte, baseURL *url.URL) (*Feed, error) {
	dec := newDecoder(data, p.cfg.DepthLimit())

	tok, err := dec.nextToken()
	if err != nil {
		return nil, err
	}

	// Valid non-object JSON (arrays, primitives, null) is not a JSON Feed;
	// validate syntax and trailing tokens so malformed input still returns a
	// syntax error.
	if tok != json.Delim('{') {
		if err := skipTokenRemainder(dec, tok); err != nil {
			return nil, err
		}
		if err := expectEOF(dec); err != nil {
			return nil, err
		}
		return nil, ErrNotJSONFeed
	}

	f := &Feed{}
	var validVersion bool

	err = decodeObjectBody(dec, &f.Extensions, func(k string) error {
		switch k {
		case "version":
			if err := decodeString(dec, &f.Version); err != nil {
				validVersion = false
				return err
			}
			validVersion = isJSONFeedVersion(f.Version)
		case "title":
			return decodeString(dec, &f.Title)
		case "home_page_url":
			return decodeString(dec, &f.HomePageURL)
		case "feed_url":
			return decodeString(dec, &f.FeedURL)
		case "description":
			return decodeString(dec, &f.Description)
		case "user_comment":
			return decodeString(dec, &f.UserComment)
		case "next_url":
			return decodeString(dec, &f.NextURL)
		case "icon":
			return decodeString(dec, &f.Icon)
		case "favicon":
			return decodeString(dec, &f.Favicon)
		case "language":
			return decodeString(dec, &f.Language)
		case "expired":
			b, err := coerceBool(dec)
			if err != nil {
				return err
			}
			f.Expired = b
		case "author":
			a, err := decodeAuthorValue(dec)
			if err != nil {
				return err
			}
			f.Author = a
		case "authors":
			as, err := decodeAuthorsValue(dec, "authors")
			if err != nil {
				return err
			}
			f.Authors = as
		case "hubs":
			hubs, err := decodeHubsValue(dec)
			if err != nil {
				return err
			}
			f.Hubs = hubs
		case "items":
			items := []Item{}
			ierr := decodeObjectArray(dec, "items", func() error {
				it, err := p.decodeItemBody(dec)
				if err != nil {
					return err
				}
				items = append(items, it)
				return nil
			})
			if ierr != nil {
				return ierr
			}
			f.Items = items
		default:
			return skipJSONValue(dec)
		}
		return nil
	})
	if err != nil {
		// On a schema/type mismatch before seeing a valid root "version" (e.g.
		// package.json with `"author": "Alice"` or `{"items":[1,2,3]}`), verify
		// whether the document is actually a syntactically valid non-feed JSON
		// object before surfacing the field error.
		var syn *json.SyntaxError
		if !validVersion && !errors.Is(err, ErrMaxDepthExceeded) && !errors.As(err, &syn) && !errors.Is(err, io.ErrUnexpectedEOF) {
			hasVer, scanErr := scanRootVersion(data, dec.limit)
			if scanErr != nil {
				return nil, scanErr
			}
			if !hasVer {
				return nil, ErrNotJSONFeed
			}
		}
		return nil, err
	}
	if err := expectEOF(dec); err != nil {
		return nil, err
	}

	if !validVersion {
		return nil, ErrNotJSONFeed
	}

	if f.Items == nil {
		f.Items = []Item{}
	}
	if baseURL != nil {
		resolveFeedURLs(f, baseURL)
	}
	return f, nil
}

// scanRootVersion validates top-level JSON syntax and reports whether the root
// object contains a valid JSON Feed "version" string. Only called on the cold
// error path when a field type mismatch occurs before "version" is seen.
func scanRootVersion(data []byte, limit int) (bool, error) {
	dec := newDecoder(data, limit)
	tok, err := dec.nextToken()
	if err != nil {
		return false, err
	}
	if tok != json.Delim('{') {
		return false, nil
	}
	var validVersion bool
	for dec.More() {
		ktok, err := dec.nextToken()
		if err != nil {
			return false, err
		}
		k, ok := ktok.(string)
		if !ok {
			return false, fmt.Errorf("jsonfeed: expected object key, got %T", ktok)
		}
		if k == "version" {
			vtok, err := dec.nextToken()
			if err != nil {
				return false, err
			}
			if s, ok := vtok.(string); ok {
				validVersion = isJSONFeedVersion(s)
			} else {
				validVersion = false
				if err := skipTokenRemainder(dec, vtok); err != nil {
					return false, err
				}
			}
			continue
		}
		if err := skipJSONValue(dec); err != nil {
			return false, err
		}
	}
	if err := expectDelim(dec, '}'); err != nil {
		return false, err
	}
	if err := expectEOF(dec); err != nil {
		return false, err
	}
	return validVersion, nil
}

func (p *Parser) decodeItemBody(dec *decoder) (Item, error) {
	var it Item
	err := decodeObjectBody(dec, &it.Extensions, func(k string) error {
		switch k {
		case "id":
			s, err := coerceString(dec)
			if err != nil {
				return err
			}
			it.ID = s
		case "url":
			return decodeString(dec, &it.URL)
		case "external_url":
			return decodeString(dec, &it.ExternalURL)
		case "title":
			return decodeString(dec, &it.Title)
		case "content_html":
			return decodeString(dec, &it.ContentHTML)
		case "content_text":
			return decodeString(dec, &it.ContentText)
		case "summary":
			return decodeString(dec, &it.Summary)
		case "image":
			return decodeString(dec, &it.Image)
		case "banner_image":
			return decodeString(dec, &it.BannerImage)
		case "date_published":
			if err := decodeString(dec, &it.DatePublishedRaw); err != nil {
				return err
			}
			it.DatePublished = p.parseDate(it.DatePublishedRaw)
		case "date_modified":
			if err := decodeString(dec, &it.DateModifiedRaw); err != nil {
				return err
			}
			it.DateModified = p.parseDate(it.DateModifiedRaw)
		case "language":
			return decodeString(dec, &it.Language)
		case "tags":
			tags, err := decodeTagsValue(dec)
			if err != nil {
				return err
			}
			it.Tags = tags
		case "author":
			a, err := decodeAuthorValue(dec)
			if err != nil {
				return err
			}
			it.Author = a
		case "authors":
			as, err := decodeAuthorsValue(dec, "item authors")
			if err != nil {
				return err
			}
			it.Authors = as
		case "attachments":
			atts, err := decodeAttachmentsValue(dec)
			if err != nil {
				return err
			}
			it.Attachments = atts
		default:
			return skipJSONValue(dec)
		}
		return nil
	})
	return it, err
}

func decodeTagsValue(dec *decoder) ([]string, error) {
	tok, err := dec.nextToken()
	if err != nil {
		return nil, err
	}
	if tok == nil {
		return nil, nil
	}
	if tok != json.Delim('[') {
		return nil, errors.New("jsonfeed: tags must be an array")
	}
	var out []string
	for dec.More() {
		etok, err := dec.nextToken()
		if err != nil {
			return nil, err
		}
		switch v := etok.(type) {
		case nil:
			// Skip null tag entries instead of emitting empty strings.
		case string:
			out = append(out, v)
		case json.Number:
			out = append(out, v.String())
		case bool:
			out = append(out, strconv.FormatBool(v))
		default:
			return nil, errors.New("jsonfeed: tag must be a string")
		}
	}
	if err := expectDelim(dec, ']'); err != nil {
		return nil, err
	}
	return out, nil
}

func decodeAuthorsValue(dec *decoder, field string) ([]Author, error) {
	var out []Author
	err := decodeObjectArray(dec, field, func() error {
		a, err := decodeAuthorBody(dec)
		if err != nil {
			return err
		}
		out = append(out, a)
		return nil
	})
	return out, err
}

func decodeAuthorValue(dec *decoder) (Author, error) {
	tok, err := dec.nextToken()
	if err != nil {
		return Author{}, err
	}
	if tok == nil {
		return Author{}, nil
	}
	if tok != json.Delim('{') {
		return Author{}, errors.New("jsonfeed: author must be an object")
	}
	return decodeAuthorBody(dec)
}

func decodeAuthorBody(dec *decoder) (Author, error) {
	var a Author
	err := decodeObjectBody(dec, &a.Extensions, func(k string) error {
		switch k {
		case "name":
			return decodeString(dec, &a.Name)
		case "url":
			return decodeString(dec, &a.URL)
		case "avatar":
			return decodeString(dec, &a.Avatar)
		default:
			return skipJSONValue(dec)
		}
	})
	return a, err
}

func decodeHubsValue(dec *decoder) ([]Hub, error) {
	var out []Hub
	err := decodeObjectArray(dec, "hubs", func() error {
		h, err := decodeHubBody(dec)
		if err != nil {
			return err
		}
		out = append(out, h)
		return nil
	})
	return out, err
}

func decodeHubBody(dec *decoder) (Hub, error) {
	var h Hub
	err := decodeObjectBody(dec, &h.Extensions, func(k string) error {
		switch k {
		case "type":
			return decodeString(dec, &h.Type)
		case "url":
			return decodeString(dec, &h.URL)
		default:
			return skipJSONValue(dec)
		}
	})
	return h, err
}

func decodeAttachmentsValue(dec *decoder) ([]Attachment, error) {
	var out []Attachment
	err := decodeObjectArray(dec, "attachments", func() error {
		a, err := decodeAttachmentBody(dec)
		if err != nil {
			return err
		}
		out = append(out, a)
		return nil
	})
	return out, err
}

func decodeAttachmentBody(dec *decoder) (Attachment, error) {
	var a Attachment
	err := decodeObjectBody(dec, &a.Extensions, func(k string) error {
		switch k {
		case "url":
			return decodeString(dec, &a.URL)
		case "mime_type":
			return decodeString(dec, &a.MimeType)
		case "title":
			return decodeString(dec, &a.Title)
		case "size_in_bytes":
			n, err := coerceNonNegInt64(dec)
			if err != nil {
				return err
			}
			a.SizeInBytes = n
		case "duration_in_seconds":
			f, err := coerceNonNegFloat64(dec)
			if err != nil {
				return err
			}
			a.DurationInSeconds = f
		default:
			return skipJSONValue(dec)
		}
		return nil
	})
	return a, err
}

// Decode has already validated the raw JSON. Count containers outside
// strings without allocating a second token stream.
func (dec *decoder) checkExtensionDepth(raw json.RawMessage) error {
	remaining := dec.limit - dec.depth
	// Every open container needs a delimiter. Those in strings only inflate the bound.
	if bytes.Count(raw, []byte("{"))+bytes.Count(raw, []byte("[")) <= remaining {
		return nil
	}
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case '"':
			for i++; i < len(raw) && raw[i] != '"'; i++ {
				if raw[i] == '\\' {
					i++
				}
			}
		case '{', '[':
			remaining--
			if remaining < 0 {
				return ErrMaxDepthExceeded
			}
		case '}', ']':
			remaining++
		}
	}
	return nil
}

// decodeObjectBody reads key/value pairs of an already-opened JSON object,
// capturing "_" extension keys into *exts and dispatching all other keys to fn.
func decodeObjectBody(dec *decoder, exts *map[string]json.RawMessage, fn func(key string) error) error {
	for dec.More() {
		ktok, err := dec.nextToken()
		if err != nil {
			return err
		}
		k, ok := ktok.(string)
		if !ok {
			return fmt.Errorf("jsonfeed: expected object key, got %T", ktok)
		}
		if strings.HasPrefix(k, "_") {
			var raw json.RawMessage
			if err := dec.Decode(&raw); err != nil {
				if err == io.EOF {
					return io.ErrUnexpectedEOF
				}
				return err
			}
			if err := dec.checkExtensionDepth(raw); err != nil {
				return err
			}
			if *exts == nil {
				*exts = make(map[string]json.RawMessage)
			}
			(*exts)[k] = raw
			continue
		}
		if err := fn(k); err != nil {
			return err
		}
	}
	return expectDelim(dec, '}')
}

// decodeObjectArray decodes a JSON array of non-null objects, calling elemFn
// immediately after consuming each element's opening '{'.
func decodeObjectArray(dec *decoder, field string, elemFn func() error) error {
	tok, err := dec.nextToken()
	if err != nil {
		return err
	}
	if tok == nil {
		return nil
	}
	if tok != json.Delim('[') {
		return fmt.Errorf("jsonfeed: %s must be an array", field)
	}
	for i := 0; dec.More(); i++ {
		etok, err := dec.nextToken()
		if err != nil {
			return err
		}
		if etok == nil {
			return fmt.Errorf("jsonfeed: %s[%d] must not be null", field, i)
		}
		if etok != json.Delim('{') {
			return fmt.Errorf("jsonfeed: %s[%d] must be an object", field, i)
		}
		if err := elemFn(); err != nil {
			return err
		}
	}
	return expectDelim(dec, ']')
}

func decodeString(dec *decoder, dst *string) error {
	tok, err := dec.nextToken()
	if err != nil {
		return err
	}
	if tok == nil {
		return nil
	}
	s, ok := tok.(string)
	if !ok {
		return fmt.Errorf("jsonfeed: expected string, got %T", tok)
	}
	*dst = s
	return nil
}

type decoder struct {
	*json.Decoder
	depth int
	limit int
}

func newDecoder(data []byte, limit int) *decoder {
	// Classic encoding/json does not bound nesting when reading tokens.
	const maxDepth = 10_000
	if limit == 0 || limit > maxDepth {
		limit = maxDepth
	}
	return &decoder{Decoder: numberDecoder(data), limit: limit}
}

func numberDecoder(data []byte) *json.Decoder {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec
}

// nextToken reads the next expected JSON token, translating premature io.EOF
// (such as EOF right after ':' or ',') to io.ErrUnexpectedEOF.
func (dec *decoder) nextToken() (json.Token, error) {
	tok, err := dec.Token()
	if err == io.EOF {
		return nil, io.ErrUnexpectedEOF
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return tok, err
	}
	switch delim {
	case '{', '[':
		dec.depth++
		if dec.depth > dec.limit {
			return nil, ErrMaxDepthExceeded
		}
	case '}', ']':
		dec.depth--
	}
	return tok, err
}

func expectDelim(dec *decoder, want rune) error {
	tok, err := dec.nextToken()
	if err != nil {
		return err
	}
	if tok != json.Delim(want) {
		return fmt.Errorf("jsonfeed: expected %q, got %v", want, tok)
	}
	return nil
}

func expectEOF(dec *decoder) error {
	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			return errors.New("jsonfeed: trailing data after JSON value")
		}
		return err
	}
	return nil
}

func skipJSONValue(dec *decoder) error {
	tok, err := dec.nextToken()
	if err != nil {
		return err
	}
	return skipTokenRemainder(dec, tok)
}

func skipTokenRemainder(dec *decoder, tok json.Token) error {
	if tok != json.Delim('{') && tok != json.Delim('[') {
		return nil
	}

	start := dec.depth
	for dec.depth >= start {
		if _, err := dec.nextToken(); err != nil {
			return err
		}
	}
	return nil
}

func isJSONFeedVersion(raw string) bool {
	s := strings.ToLower(strings.TrimRight(strings.TrimSpace(raw), "/"))
	var ver string
	switch {
	case strings.HasPrefix(s, "https://jsonfeed.org/version/"):
		ver = s[len("https://jsonfeed.org/version/"):]
	case strings.HasPrefix(s, "http://jsonfeed.org/version/"):
		ver = s[len("http://jsonfeed.org/version/"):]
	default:
		return false
	}
	if ver == "1" {
		return true
	}
	if !strings.HasPrefix(ver, "1.") || len(ver) == 2 {
		return false
	}
	for i := 2; i < len(ver); i++ {
		if ver[i] < '0' || ver[i] > '9' {
			return false
		}
	}
	return true
}

func resolveFeedURLs(f *Feed, base *url.URL) {
	f.HomePageURL = feed.ResolveURL(base, f.HomePageURL)
	f.FeedURL = feed.ResolveURL(base, f.FeedURL)
	f.NextURL = feed.ResolveURL(base, f.NextURL)
	f.Icon = feed.ResolveURL(base, f.Icon)
	f.Favicon = feed.ResolveURL(base, f.Favicon)
	f.Author.URL = feed.ResolveURL(base, f.Author.URL)
	f.Author.Avatar = feed.ResolveURL(base, f.Author.Avatar)
	for i := range f.Authors {
		f.Authors[i].URL = feed.ResolveURL(base, f.Authors[i].URL)
		f.Authors[i].Avatar = feed.ResolveURL(base, f.Authors[i].Avatar)
	}
	for i := range f.Hubs {
		f.Hubs[i].URL = feed.ResolveURL(base, f.Hubs[i].URL)
	}
	for i := range f.Items {
		it := &f.Items[i]
		it.URL = feed.ResolveURL(base, it.URL)
		it.ExternalURL = feed.ResolveURL(base, it.ExternalURL)
		it.Image = feed.ResolveURL(base, it.Image)
		it.BannerImage = feed.ResolveURL(base, it.BannerImage)
		it.Author.URL = feed.ResolveURL(base, it.Author.URL)
		it.Author.Avatar = feed.ResolveURL(base, it.Author.Avatar)
		for j := range it.Authors {
			it.Authors[j].URL = feed.ResolveURL(base, it.Authors[j].URL)
			it.Authors[j].Avatar = feed.ResolveURL(base, it.Authors[j].Avatar)
		}
		for j := range it.Attachments {
			it.Attachments[j].URL = feed.ResolveURL(base, it.Attachments[j].URL)
		}
	}
}

func coerceString(dec *decoder) (string, error) {
	tok, err := dec.nextToken()
	if err != nil {
		return "", err
	}
	switch v := tok.(type) {
	case nil:
		return "", nil
	case string:
		return v, nil
	case json.Number:
		return v.String(), nil
	case bool:
		return strconv.FormatBool(v), nil
	default:
		if err := skipTokenRemainder(dec, tok); err != nil {
			return "", err
		}
		return "", nil
	}
}

func coerceBool(dec *decoder) (bool, error) {
	tok, err := dec.nextToken()
	if err != nil {
		return false, err
	}
	switch v := tok.(type) {
	case nil:
		return false, nil
	case bool:
		return v, nil
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return i == 1, nil
		}
		return false, nil
	case string:
		b, _ := strconv.ParseBool(strings.TrimSpace(v))
		return b, nil
	case json.Delim:
		return false, skipTokenRemainder(dec, v)
	default:
		return false, nil
	}
}

// maxInt64Float is 2^63 (9223372036854775808.0). Any float64 f >= maxInt64Float
// cannot fit in a non-negative int64.
const maxInt64Float = 1 << 63

func nonNegFloatToInt64(f float64) int64 {
	if math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f >= maxInt64Float {
		return 0
	}
	return int64(f)
}

func coerceNonNegInt64(dec *decoder) (int64, error) {
	tok, err := dec.nextToken()
	if err != nil {
		return 0, err
	}
	switch v := tok.(type) {
	case nil:
		return 0, nil
	case json.Number:
		if i, err := v.Int64(); err == nil {
			if i < 0 {
				return 0, nil
			}
			return i, nil
		}
		if f, err := v.Float64(); err == nil {
			return nonNegFloatToInt64(f), nil
		}
		return 0, nil
	case string:
		s := strings.TrimSpace(v)
		if !feed.IsDecimalNumber(s) {
			return 0, nil
		}
		if i, err := strconv.ParseInt(s, 10, 64); err == nil {
			if i < 0 {
				return 0, nil
			}
			return i, nil
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return nonNegFloatToInt64(f), nil
		}
		return 0, nil
	case json.Delim:
		return 0, skipTokenRemainder(dec, v)
	default:
		return 0, nil
	}
}

func coerceNonNegFloat64(dec *decoder) (float64, error) {
	tok, err := dec.nextToken()
	if err != nil {
		return 0, err
	}
	switch v := tok.(type) {
	case nil:
		return 0, nil
	case json.Number:
		if f, err := v.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 {
			return f, nil
		}
		return 0, nil
	case string:
		s := strings.TrimSpace(v)
		if !feed.IsDecimalNumber(s) {
			return 0, nil
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 {
			return f, nil
		}
		return 0, nil
	case json.Delim:
		return 0, skipTokenRemainder(dec, v)
	default:
		return 0, nil
	}
}
