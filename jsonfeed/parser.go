package jsonfeed

import (
	"bufio"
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
	// document (missing a valid JSON Feed "version" and "items" array).
	ErrNotJSONFeed = errors.New("jsonfeed: document is not a JSON Feed")

	// ErrDocumentTooLarge is returned when input exceeds the configured maximum
	// document size.
	ErrDocumentTooLarge = feed.ErrDocumentTooLarge
)

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// Parser parses JSON Feed 1.0 and 1.1 documents. A Parser is immutable after
// construction and safe for concurrent use across goroutines. The zero value
// is ready to use with default limits.
type Parser struct {
	maxBytes    int64
	maxBytesSet bool
	dateParser  func(string) (time.Time, error)
}

var defaultParser = NewParser()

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

// Parse decodes a JSON Feed from r in a single streaming pass. A single
// leading UTF-8 BOM is ignored.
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

	var lr *feed.LimitedReader
	if lim := p.limit(); lim > 0 {
		lr = feed.NewLimitedReader(r, lim)
		r = lr
	}

	br := bufio.NewReader(r)
	if peek, err := br.Peek(len(utf8BOM)); err == nil && bytes.Equal(peek, utf8BOM) {
		_, _ = br.Discard(len(utf8BOM))
	}

	f, err := p.decodeStream(br, cfg.baseURL)
	if lr != nil && lr.Err() == ErrDocumentTooLarge {
		return nil, ErrDocumentTooLarge
	}
	if err != nil {
		return nil, err
	}
	return f, nil
}

// ParseString decodes a JSON Feed string.
func (p *Parser) ParseString(s string, opts ...ParseOption) (*Feed, error) {
	return p.Parse(strings.NewReader(s), opts...)
}

// Option configures a jsonfeed.Parser constructed via NewParser.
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

// WithDateParser overrides the date parser used for date_published and
// date_modified fields. A non-nil error leaves the parsed time.Time zero
// while preserving the *Raw field.
func WithDateParser(fn func(string) (time.Time, error)) Option {
	return func(p *Parser) {
		p.dateParser = fn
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

func (p *Parser) limit() int64 {
	if p.maxBytesSet {
		return p.maxBytes
	}
	return feed.DefaultMaxDocumentSize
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

func (p *Parser) decodeStream(r io.Reader, baseURL *url.URL) (*Feed, error) {
	dec := json.NewDecoder(r)
	dec.UseNumber()

	tok, err := dec.Token()
	if err != nil {
		if err == io.EOF {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, err
	}

	// Valid non-object JSON (arrays, primitives, null) is not a JSON Feed;
	// validate syntax and trailing tokens so malformed input still returns a
	// syntax error.
	if tok != json.Delim('{') {
		if tok == json.Delim('[') {
			if err := skipAfterDelim(dec, ']'); err != nil {
				return nil, err
			}
		}
		if err := expectEOF(dec); err != nil {
			return nil, err
		}
		return nil, ErrNotJSONFeed
	}

	f := &Feed{}
	var validVersion bool
	var validItems bool
	var rootTypeErr error
	var itemsErr error

	handleRootField := func(k string) error {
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
			items, ok, ierr := p.decodeItemsValue(dec)
			if ierr != nil {
				var fte fieldTypeError
				if errors.As(ierr, &fte) {
					validItems = false
					itemsErr = fte.err
					return nil
				}
				return ierr
			}
			f.Items = items
			validItems = ok
			itemsErr = nil
		default:
			return skipJSONValue(dec)
		}
		return nil
	}

	err = decodeObjectBody(dec, &f.Extensions, func(k string) error {
		ferr := handleRootField(k)
		if ferr == nil {
			return nil
		}
		var fte fieldTypeError
		if errors.As(ferr, &fte) {
			// Value decoders leave dec positioned cleanly after the mismatched
			// value, so defer type errors until we know whether this document
			// is actually a JSON Feed (or unrelated JSON like package.json).
			if rootTypeErr == nil {
				rootTypeErr = fte.err
			}
			return nil
		}
		return ferr
	})
	if err != nil {
		return nil, err
	}
	if err := expectEOF(dec); err != nil {
		return nil, err
	}

	if validVersion {
		if rootTypeErr != nil {
			return nil, rootTypeErr
		}
		if itemsErr != nil {
			return nil, itemsErr
		}
	} else if !validItems || rootTypeErr != nil || itemsErr != nil {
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

// decodeItemsValue decodes the root "items" field, always leaving dec
// positioned cleanly after the "items" value when returning a fieldTypeError.
func (p *Parser) decodeItemsValue(dec *json.Decoder) ([]Item, bool, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, false, err
	}
	if tok == nil {
		return nil, false, nil
	}
	if tok != json.Delim('[') {
		if serr := skipTokenRemainder(dec, tok); serr != nil {
			return nil, false, serr
		}
		return nil, false, fieldTypeError{errors.New("jsonfeed: items must be an array")}
	}

	items := []Item{}
	var firstErr error
	for i := 0; dec.More(); i++ {
		etok, err := dec.Token()
		if err != nil {
			return nil, false, err
		}
		if etok != json.Delim('{') {
			if serr := skipTokenRemainder(dec, etok); serr != nil {
				return nil, false, serr
			}
			if firstErr == nil {
				if etok == nil {
					firstErr = fmt.Errorf("jsonfeed: items[%d] must not be null", i)
				} else {
					firstErr = fmt.Errorf("jsonfeed: items[%d] must be an object", i)
				}
			}
			continue
		}
		if firstErr != nil {
			if serr := skipAfterDelim(dec, '}'); serr != nil {
				return nil, false, serr
			}
			continue
		}
		it, err := p.decodeItemBody(dec)
		if err != nil {
			var fte fieldTypeError
			if errors.As(err, &fte) {
				firstErr = fte.err
				continue
			}
			return nil, false, err
		}
		items = append(items, it)
	}
	if err := expectDelim(dec, ']'); err != nil {
		return nil, false, err
	}
	if firstErr != nil {
		return nil, false, fieldTypeError{firstErr}
	}
	return items, true, nil
}

func (p *Parser) decodeItemBody(dec *json.Decoder) (Item, error) {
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

func decodeTagsValue(dec *json.Decoder) ([]string, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if tok == nil {
		return nil, nil
	}
	if tok != json.Delim('[') {
		if serr := skipTokenRemainder(dec, tok); serr != nil {
			return nil, serr
		}
		return nil, fieldTypeError{errors.New("jsonfeed: tags must be an array")}
	}
	var out []string
	for dec.More() {
		etok, err := dec.Token()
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
			if serr := skipTokenRemainder(dec, etok); serr != nil {
				return nil, serr
			}
			if serr := skipAfterDelim(dec, ']'); serr != nil {
				return nil, serr
			}
			return nil, fieldTypeError{errors.New("jsonfeed: tag must be a string")}
		}
	}
	if err := expectDelim(dec, ']'); err != nil {
		return nil, err
	}
	return out, nil
}

func decodeAuthorsValue(dec *json.Decoder, field string) ([]Author, error) {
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

func decodeAuthorValue(dec *json.Decoder) (Author, error) {
	tok, err := dec.Token()
	if err != nil {
		return Author{}, err
	}
	if tok == nil {
		return Author{}, nil
	}
	if tok != json.Delim('{') {
		if serr := skipTokenRemainder(dec, tok); serr != nil {
			return Author{}, serr
		}
		return Author{}, fieldTypeError{errors.New("jsonfeed: author must be an object")}
	}
	return decodeAuthorBody(dec)
}

func decodeAuthorBody(dec *json.Decoder) (Author, error) {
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

func decodeHubsValue(dec *json.Decoder) ([]Hub, error) {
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

func decodeHubBody(dec *json.Decoder) (Hub, error) {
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

func decodeAttachmentsValue(dec *json.Decoder) ([]Attachment, error) {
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

func decodeAttachmentBody(dec *json.Decoder) (Attachment, error) {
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

// fieldTypeError marks a JSON value type mismatch where the decoder has
// already been synchronized past the mismatched value/container. Syntax and
// I/O errors are never wrapped in fieldTypeError and always abort immediately.
type fieldTypeError struct{ err error }

func (e fieldTypeError) Error() string { return e.err.Error() }
func (e fieldTypeError) Unwrap() error { return e.err }

// decodeObjectBody reads key/value pairs of an already-opened JSON object,
// capturing "_" extension keys into *exts and dispatching all other keys to fn.
// On a fieldTypeError from fn, it drains the remainder of the object before
// returning so callers stay synchronized with dec.
func decodeObjectBody(dec *json.Decoder, exts *map[string]json.RawMessage, fn func(key string) error) error {
	for dec.More() {
		ktok, err := dec.Token()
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
				return err
			}
			if *exts == nil {
				*exts = make(map[string]json.RawMessage)
			}
			(*exts)[k] = raw
			continue
		}
		if err := fn(k); err != nil {
			var fte fieldTypeError
			if errors.As(err, &fte) {
				if serr := skipAfterDelim(dec, '}'); serr != nil {
					return serr
				}
				return fte
			}
			return err
		}
	}
	return expectDelim(dec, '}')
}

// decodeObjectArray decodes a JSON array of non-null objects, calling elemFn
// immediately after consuming each element's opening '{'. On a type mismatch
// it drains the remainder of the array so callers stay synchronized with dec.
func decodeObjectArray(dec *json.Decoder, field string, elemFn func() error) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok == nil {
		return nil
	}
	if tok != json.Delim('[') {
		if serr := skipTokenRemainder(dec, tok); serr != nil {
			return serr
		}
		return fieldTypeError{fmt.Errorf("jsonfeed: %s must be an array", field)}
	}
	for i := 0; dec.More(); i++ {
		etok, err := dec.Token()
		if err != nil {
			return err
		}
		if etok == nil {
			if serr := skipAfterDelim(dec, ']'); serr != nil {
				return serr
			}
			return fieldTypeError{fmt.Errorf("jsonfeed: %s[%d] must not be null", field, i)}
		}
		if etok != json.Delim('{') {
			if serr := skipTokenRemainder(dec, etok); serr != nil {
				return serr
			}
			if serr := skipAfterDelim(dec, ']'); serr != nil {
				return serr
			}
			return fieldTypeError{fmt.Errorf("jsonfeed: %s[%d] must be an object", field, i)}
		}
		if err := elemFn(); err != nil {
			var fte fieldTypeError
			if errors.As(err, &fte) {
				if serr := skipAfterDelim(dec, ']'); serr != nil {
					return serr
				}
				return fte
			}
			return err
		}
	}
	return expectDelim(dec, ']')
}

func decodeString(dec *json.Decoder, dst *string) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok == nil {
		return nil
	}
	s, ok := tok.(string)
	if !ok {
		if serr := skipTokenRemainder(dec, tok); serr != nil {
			return serr
		}
		return fieldTypeError{fmt.Errorf("jsonfeed: expected string, got %T", tok)}
	}
	*dst = s
	return nil
}

func skipTokenRemainder(dec *json.Decoder, tok json.Token) error {
	switch tok {
	case json.Delim('{'):
		return skipAfterDelim(dec, '}')
	case json.Delim('['):
		return skipAfterDelim(dec, ']')
	}
	return nil
}

func expectDelim(dec *json.Decoder, want rune) error {
	tok, err := dec.Token()
	if err != nil {
		if err == io.EOF {
			return io.ErrUnexpectedEOF
		}
		return err
	}
	if tok != json.Delim(want) {
		return fmt.Errorf("jsonfeed: expected %q, got %v", want, tok)
	}
	return nil
}

func expectEOF(dec *json.Decoder) error {
	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			return errors.New("jsonfeed: trailing data after JSON value")
		}
		return err
	}
	return nil
}

func skipJSONValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	switch tok {
	case json.Delim('{'):
		return skipAfterDelim(dec, '}')
	case json.Delim('['):
		return skipAfterDelim(dec, ']')
	}
	return nil
}

func skipAfterDelim(dec *json.Decoder, closeDelim rune) error {
	for dec.More() {
		if closeDelim == '}' {
			// Consume object key.
			if _, err := dec.Token(); err != nil {
				return err
			}
		}
		if err := skipJSONValue(dec); err != nil {
			return err
		}
	}
	return expectDelim(dec, closeDelim)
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

func coerceString(dec *json.Decoder) (string, error) {
	var raw json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		return "", err
	}
	s := bytes.TrimSpace(raw)
	if len(s) == 0 || bytes.Equal(s, []byte("null")) {
		return "", nil
	}
	var str string
	if err := json.Unmarshal(s, &str); err == nil {
		return str, nil
	}
	var n json.Number
	if err := json.Unmarshal(s, &n); err == nil {
		return n.String(), nil
	}
	return string(s), nil
}

func coerceBool(dec *json.Decoder) (bool, error) {
	tok, err := dec.Token()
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
		if v == '{' {
			return false, skipAfterDelim(dec, '}')
		}
		return false, skipAfterDelim(dec, ']')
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

func isValidDecimalNumberString(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[i] == '+' || s[i] == '-' {
		i++
	}
	if i >= len(s) {
		return false
	}
	var digits int
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		digits++
		i++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			digits++
			i++
		}
	}
	if digits == 0 {
		return false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		expDigits := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			expDigits++
			i++
		}
		if expDigits == 0 {
			return false
		}
	}
	return i == len(s)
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

func coerceNonNegInt64(dec *json.Decoder) (int64, error) {
	tok, err := dec.Token()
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
		if !isValidDecimalNumberString(s) {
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
		if v == '{' {
			return 0, skipAfterDelim(dec, '}')
		}
		return 0, skipAfterDelim(dec, ']')
	default:
		return 0, nil
	}
}

func coerceNonNegFloat64(dec *json.Decoder) (float64, error) {
	tok, err := dec.Token()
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
		if !isValidDecimalNumberString(s) {
			return 0, nil
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 {
			return f, nil
		}
		return 0, nil
	case json.Delim:
		if v == '{' {
			return 0, skipAfterDelim(dec, '}')
		}
		return 0, skipAfterDelim(dec, ']')
	default:
		return 0, nil
	}
}
