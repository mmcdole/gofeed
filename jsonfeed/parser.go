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

	"github.com/mmcdole/gofeed/v2/internal/xmlutil"
)

var (
	// ErrNotJSONFeed is returned when valid JSON does not represent a JSON Feed
	// document (missing a valid JSON Feed "version" and "items" array).
	ErrNotJSONFeed = errors.New("jsonfeed: document is not a JSON Feed")

	// ErrDocumentTooLarge is returned when input exceeds the configured maximum
	// document size.
	ErrDocumentTooLarge = xmlutil.ErrDocumentTooLarge
)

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

// Parse decodes a JSON Feed from r. A single leading UTF-8 BOM is ignored.
func (p *Parser) Parse(r io.Reader, opts ...ParseOption) (*Feed, error) {
	var cfg parseConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	var data []byte
	var err error
	if lim := p.limit(); lim > 0 {
		lr := xmlutil.NewLimitedReader(r, lim)
		data, err = io.ReadAll(lr)
		if lr.Err() == ErrDocumentTooLarge {
			return nil, ErrDocumentTooLarge
		}
	} else {
		data, err = io.ReadAll(r)
	}
	if err != nil {
		return nil, err
	}
	return p.parseBytes(data, cfg.baseURL)
}

// Option configures a jsonfeed.Parser constructed via NewParser.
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
		c.baseURL = xmlutil.ParseBaseURL(rawURL)
	}
}

func (p *Parser) limit() int64 {
	if p.maxBytesSet {
		return p.maxBytes
	}
	return xmlutil.DefaultMaxDocumentSize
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

func (p *Parser) parseBytes(data []byte, baseURL *url.URL) (*Feed, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})

	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(data, &rawMap); err != nil {
		return nil, err
	}
	if rawMap == nil {
		return nil, ErrNotJSONFeed
	}

	// Validate this JSON object actually looks like a JSON Feed:
	// accept if "version" is a recognized JSON Feed version string, OR if
	// "items" is a JSON array of objects (or empty array). This rejects
	// unrelated JSON such as package.json or {"items":[1,2,3]}.
	validVersion := false
	if vraw, ok := rawMap["version"]; ok && !isNullJSON(vraw) {
		var vs string
		if json.Unmarshal(vraw, &vs) == nil && xmlutil.IsJSONFeedVersion(vs) {
			validVersion = true
		}
	}
	validItems := false
	if iraw, ok := rawMap["items"]; ok && !isNullJSON(iraw) {
		trimmed := bytes.TrimSpace(iraw)
		if len(trimmed) > 0 && trimmed[0] == '[' {
			validItems = true
		}
	}
	if !validVersion && !validItems {
		return nil, ErrNotJSONFeed
	}

	f, err := p.decodeFeedMap(rawMap)
	if err != nil {
		return nil, err
	}
	if f.Items == nil {
		f.Items = []Item{}
	}
	if baseURL != nil {
		resolveFeedURLs(f, baseURL)
	}
	return f, nil
}

func (p *Parser) decodeFeedMap(m map[string]json.RawMessage) (*Feed, error) {
	f := &Feed{}
	for k, v := range m {
		if strings.HasPrefix(k, "_") {
			if f.Extensions == nil {
				f.Extensions = make(map[string]json.RawMessage)
			}
			f.Extensions[k] = v
			continue
		}
		if isNullJSON(v) {
			continue
		}
		switch k {
		case "version":
			if err := json.Unmarshal(v, &f.Version); err != nil {
				return nil, err
			}
		case "title":
			if err := json.Unmarshal(v, &f.Title); err != nil {
				return nil, err
			}
		case "home_page_url":
			if err := json.Unmarshal(v, &f.HomePageURL); err != nil {
				return nil, err
			}
		case "feed_url":
			if err := json.Unmarshal(v, &f.FeedURL); err != nil {
				return nil, err
			}
		case "description":
			if err := json.Unmarshal(v, &f.Description); err != nil {
				return nil, err
			}
		case "user_comment":
			if err := json.Unmarshal(v, &f.UserComment); err != nil {
				return nil, err
			}
		case "next_url":
			if err := json.Unmarshal(v, &f.NextURL); err != nil {
				return nil, err
			}
		case "icon":
			if err := json.Unmarshal(v, &f.Icon); err != nil {
				return nil, err
			}
		case "favicon":
			if err := json.Unmarshal(v, &f.Favicon); err != nil {
				return nil, err
			}
		case "language":
			if err := json.Unmarshal(v, &f.Language); err != nil {
				return nil, err
			}
		case "expired":
			f.Expired = coerceBool(v)
		case "author":
			a, err := decodeAuthor(v)
			if err != nil {
				return nil, err
			}
			f.Author = a
		case "authors":
			as, err := decodeAuthors(v, "authors")
			if err != nil {
				return nil, err
			}
			f.Authors = as
		case "hubs":
			if err := json.Unmarshal(v, &f.Hubs); err != nil {
				return nil, err
			}
		case "items":
			var rawItems []json.RawMessage
			if err := json.Unmarshal(v, &rawItems); err != nil {
				return nil, err
			}
			f.Items = make([]Item, len(rawItems))
			for i, raw := range rawItems {
				if isNullJSON(raw) {
					return nil, fmt.Errorf("jsonfeed: items[%d] must not be null", i)
				}
				it, err := p.decodeItem(raw)
				if err != nil {
					return nil, err
				}
				f.Items[i] = it
			}
		}
	}
	return f, nil
}

func (p *Parser) decodeItem(data []byte) (Item, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return Item{}, err
	}
	var it Item
	for k, v := range m {
		if strings.HasPrefix(k, "_") {
			if it.Extensions == nil {
				it.Extensions = make(map[string]json.RawMessage)
			}
			it.Extensions[k] = v
			continue
		}
		if isNullJSON(v) {
			continue
		}
		switch k {
		case "id":
			it.ID = coerceString(v)
		case "url":
			if err := json.Unmarshal(v, &it.URL); err != nil {
				return Item{}, err
			}
		case "external_url":
			if err := json.Unmarshal(v, &it.ExternalURL); err != nil {
				return Item{}, err
			}
		case "title":
			if err := json.Unmarshal(v, &it.Title); err != nil {
				return Item{}, err
			}
		case "content_html":
			if err := json.Unmarshal(v, &it.ContentHTML); err != nil {
				return Item{}, err
			}
		case "content_text":
			if err := json.Unmarshal(v, &it.ContentText); err != nil {
				return Item{}, err
			}
		case "summary":
			if err := json.Unmarshal(v, &it.Summary); err != nil {
				return Item{}, err
			}
		case "image":
			if err := json.Unmarshal(v, &it.Image); err != nil {
				return Item{}, err
			}
		case "banner_image":
			if err := json.Unmarshal(v, &it.BannerImage); err != nil {
				return Item{}, err
			}
		case "date_published":
			if err := json.Unmarshal(v, &it.DatePublishedRaw); err != nil {
				return Item{}, err
			}
			it.DatePublished = p.parseDate(it.DatePublishedRaw)
		case "date_modified":
			if err := json.Unmarshal(v, &it.DateModifiedRaw); err != nil {
				return Item{}, err
			}
			it.DateModified = p.parseDate(it.DateModifiedRaw)
		case "language":
			if err := json.Unmarshal(v, &it.Language); err != nil {
				return Item{}, err
			}
		case "tags":
			if err := json.Unmarshal(v, &it.Tags); err != nil {
				return Item{}, err
			}
		case "author":
			a, err := decodeAuthor(v)
			if err != nil {
				return Item{}, err
			}
			it.Author = a
		case "authors":
			as, err := decodeAuthors(v, "item authors")
			if err != nil {
				return Item{}, err
			}
			it.Authors = as
		case "attachments":
			var rawAtts []json.RawMessage
			if err := json.Unmarshal(v, &rawAtts); err != nil {
				return Item{}, err
			}
			it.Attachments = make([]Attachment, len(rawAtts))
			for i, raw := range rawAtts {
				if isNullJSON(raw) {
					return Item{}, fmt.Errorf("jsonfeed: attachments[%d] must not be null", i)
				}
				att, err := decodeAttachment(raw)
				if err != nil {
					return Item{}, err
				}
				it.Attachments[i] = att
			}
		}
	}
	return it, nil
}

func decodeAuthors(data []byte, field string) ([]Author, error) {
	var rawAuthors []json.RawMessage
	if err := json.Unmarshal(data, &rawAuthors); err != nil {
		return nil, err
	}
	out := make([]Author, len(rawAuthors))
	for i, raw := range rawAuthors {
		if isNullJSON(raw) {
			return nil, fmt.Errorf("jsonfeed: %s[%d] must not be null", field, i)
		}
		a, err := decodeAuthor(raw)
		if err != nil {
			return nil, err
		}
		out[i] = a
	}
	return out, nil
}

func decodeAuthor(data []byte) (Author, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return Author{}, err
	}
	var a Author
	for k, v := range m {
		if strings.HasPrefix(k, "_") {
			if a.Extensions == nil {
				a.Extensions = make(map[string]json.RawMessage)
			}
			a.Extensions[k] = v
			continue
		}
		if isNullJSON(v) {
			continue
		}
		switch k {
		case "name":
			if err := json.Unmarshal(v, &a.Name); err != nil {
				return Author{}, err
			}
		case "url":
			if err := json.Unmarshal(v, &a.URL); err != nil {
				return Author{}, err
			}
		case "avatar":
			if err := json.Unmarshal(v, &a.Avatar); err != nil {
				return Author{}, err
			}
		}
	}
	return a, nil
}

func decodeAttachment(data []byte) (Attachment, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return Attachment{}, err
	}
	var a Attachment
	for k, v := range m {
		if strings.HasPrefix(k, "_") {
			if a.Extensions == nil {
				a.Extensions = make(map[string]json.RawMessage)
			}
			a.Extensions[k] = v
			continue
		}
		if isNullJSON(v) {
			continue
		}
		switch k {
		case "url":
			if err := json.Unmarshal(v, &a.URL); err != nil {
				return Attachment{}, err
			}
		case "mime_type":
			if err := json.Unmarshal(v, &a.MimeType); err != nil {
				return Attachment{}, err
			}
		case "title":
			if err := json.Unmarshal(v, &a.Title); err != nil {
				return Attachment{}, err
			}
		case "size_in_bytes":
			a.SizeInBytes = coerceInt64(v)
		case "duration_in_seconds":
			a.DurationInSeconds = coerceFloat64(v)
		}
	}
	return a, nil
}

func resolveFeedURLs(f *Feed, base *url.URL) {
	f.HomePageURL = xmlutil.ResolveURL(base, f.HomePageURL)
	f.FeedURL = xmlutil.ResolveURL(base, f.FeedURL)
	f.NextURL = xmlutil.ResolveURL(base, f.NextURL)
	f.Icon = xmlutil.ResolveURL(base, f.Icon)
	f.Favicon = xmlutil.ResolveURL(base, f.Favicon)
	f.Author.URL = xmlutil.ResolveURL(base, f.Author.URL)
	f.Author.Avatar = xmlutil.ResolveURL(base, f.Author.Avatar)
	for i := range f.Authors {
		f.Authors[i].URL = xmlutil.ResolveURL(base, f.Authors[i].URL)
		f.Authors[i].Avatar = xmlutil.ResolveURL(base, f.Authors[i].Avatar)
	}
	for i := range f.Hubs {
		f.Hubs[i].URL = xmlutil.ResolveURL(base, f.Hubs[i].URL)
	}
	for i := range f.Items {
		it := &f.Items[i]
		it.URL = xmlutil.ResolveURL(base, it.URL)
		it.ExternalURL = xmlutil.ResolveURL(base, it.ExternalURL)
		it.Image = xmlutil.ResolveURL(base, it.Image)
		it.BannerImage = xmlutil.ResolveURL(base, it.BannerImage)
		it.Author.URL = xmlutil.ResolveURL(base, it.Author.URL)
		it.Author.Avatar = xmlutil.ResolveURL(base, it.Author.Avatar)
		for j := range it.Authors {
			it.Authors[j].URL = xmlutil.ResolveURL(base, it.Authors[j].URL)
			it.Authors[j].Avatar = xmlutil.ResolveURL(base, it.Authors[j].Avatar)
		}
		for j := range it.Attachments {
			it.Attachments[j].URL = xmlutil.ResolveURL(base, it.Attachments[j].URL)
		}
	}
}

func isNullJSON(raw json.RawMessage) bool {
	s := bytes.TrimSpace(raw)
	return len(s) == 0 || bytes.Equal(s, []byte("null"))
}

func coerceString(raw json.RawMessage) string {
	if isNullJSON(raw) {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err == nil {
		return n.String()
	}
	return strings.TrimSpace(string(raw))
}

func coerceBool(raw json.RawMessage) bool {
	if isNullJSON(raw) {
		return false
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err == nil {
		return b
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		b, _ := strconv.ParseBool(strings.TrimSpace(s))
		return b
	}
	return false
}

// maxInt64Float is 2^63 (9223372036854775808.0). Any float64 f with
// f < -maxInt64Float || f >= maxInt64Float cannot fit in int64.
const maxInt64Float = 1 << 63

func floatToInt64(f float64) int64 {
	if math.IsNaN(f) || math.IsInf(f, 0) || f < -maxInt64Float || f >= maxInt64Float {
		return 0
	}
	return int64(f)
}

func coerceInt64(raw json.RawMessage) int64 {
	if isNullJSON(raw) {
		return 0
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err == nil {
		if i, err := n.Int64(); err == nil {
			return i
		}
		if f, err := n.Float64(); err == nil {
			return floatToInt64(f)
		}
		return 0
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		s = strings.TrimSpace(s)
		if i, err := strconv.ParseInt(s, 10, 64); err == nil {
			return i
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return floatToInt64(f)
		}
	}
	return 0
}

func coerceFloat64(raw json.RawMessage) float64 {
	if isNullJSON(raw) {
		return 0
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err == nil {
		if f, err := n.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f
		}
		return 0
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if f, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f
		}
	}
	return 0
}
