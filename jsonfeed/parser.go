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

	"github.com/mmcdole/gofeed/v2/internal/xmlutil"
)

// ErrNotJSONFeed is returned when valid JSON does not contain JSON Feed
// identifying fields (neither "version" nor "items").
var ErrNotJSONFeed = errors.New("gofeed: JSON document is not a JSON Feed")

// Option configures a jsonfeed.Parser.
type Option func(*Parser)

// WithMaxDocumentSize sets the maximum input size in bytes. Zero disables the limit.
func WithMaxDocumentSize(n int64) Option {
	return func(p *Parser) {
		p.maxBytes = n
		p.maxBytesSet = true
	}
}

// WithBaseURL sets a fallback base URL used to resolve relative URLs in the feed.
func WithBaseURL(rawURL string) Option {
	return func(p *Parser) {
		p.baseURL = xmlutil.ParseBaseURL(rawURL)
	}
}

// Parser parses JSON Feed 1.0 and 1.1 documents. The zero value is ready to
// use with default limits.
type Parser struct {
	maxBytes    int64
	maxBytesSet bool
	baseURL     *url.URL
}

// NewParser returns a configured JSON Feed parser.
func NewParser(opts ...Option) *Parser {
	p := &Parser{}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	return p
}

func (p *Parser) limit() int64 {
	if p.maxBytesSet {
		return p.maxBytes
	}
	return xmlutil.DefaultMaxDocumentSize
}

// Parse decodes a JSON Feed from r. A single leading UTF-8 BOM is ignored.
func (p *Parser) Parse(r io.Reader) (*Feed, error) {
	if lim := p.limit(); lim > 0 {
		lr := xmlutil.NewLimitedReader(r, lim)
		data, err := io.ReadAll(lr)
		if lr.Err() == xmlutil.ErrDocumentTooLarge {
			return nil, xmlutil.ErrDocumentTooLarge
		}
		if err != nil {
			return nil, err
		}
		return p.parseBytes(data)
	}

	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return p.parseBytes(data)
}

func (p *Parser) parseBytes(data []byte) (*Feed, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})

	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(data, &rawMap); err != nil {
		return nil, err
	}
	if rawMap == nil {
		return nil, ErrNotJSONFeed
	}
	if _, hasVersion := rawMap["version"]; !hasVersion {
		if _, hasItems := rawMap["items"]; !hasItems {
			return nil, ErrNotJSONFeed
		}
	}

	var f Feed
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, err
	}
	if f.Items == nil {
		f.Items = []Item{}
	}
	if p.baseURL != nil {
		resolveFeedURLs(&f, p.baseURL)
	}
	return &f, nil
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

// UnmarshalJSON decodes Feed with lenient coercion on expired, null-element
// rejection on authors/items, and capture of underscore-prefixed extensions.
func (f *Feed) UnmarshalJSON(data []byte) error {
	type alias Feed
	aux := &struct {
		Expired json.RawMessage   `json:"expired"`
		Authors []json.RawMessage `json:"authors"`
		Items   []json.RawMessage `json:"items"`
		*alias
	}{alias: (*alias)(f)}
	if err := json.Unmarshal(data, aux); err != nil {
		return err
	}

	if aux.Authors != nil {
		f.Authors = make([]Author, len(aux.Authors))
		for i, raw := range aux.Authors {
			if isNullJSON(raw) {
				return fmt.Errorf("gofeed: JSON feed authors[%d] must not be null", i)
			}
			if err := json.Unmarshal(raw, &f.Authors[i]); err != nil {
				return err
			}
		}
	}
	if aux.Items != nil {
		f.Items = make([]Item, len(aux.Items))
		for i, raw := range aux.Items {
			if isNullJSON(raw) {
				return fmt.Errorf("gofeed: JSON feed items[%d] must not be null", i)
			}
			if err := json.Unmarshal(raw, &f.Items[i]); err != nil {
				return err
			}
		}
	}
	f.Expired = coerceBool(aux.Expired)
	f.Extensions = extractUnderscoreExtensions(data)
	return nil
}

// UnmarshalJSON decodes Item with lenient ID coercion, null-element rejection
// on authors, and capture of underscore-prefixed extensions.
func (it *Item) UnmarshalJSON(data []byte) error {
	type alias Item
	aux := &struct {
		ID      json.RawMessage   `json:"id"`
		Authors []json.RawMessage `json:"authors"`
		*alias
	}{alias: (*alias)(it)}
	if err := json.Unmarshal(data, aux); err != nil {
		return err
	}
	if aux.Authors != nil {
		it.Authors = make([]Author, len(aux.Authors))
		for i, raw := range aux.Authors {
			if isNullJSON(raw) {
				return fmt.Errorf("gofeed: JSON feed item authors[%d] must not be null", i)
			}
			if err := json.Unmarshal(raw, &it.Authors[i]); err != nil {
				return err
			}
		}
	}
	it.ID = coerceString(aux.ID)
	it.Extensions = extractUnderscoreExtensions(data)
	return nil
}

// UnmarshalJSON decodes Author and captures underscore-prefixed extensions.
func (a *Author) UnmarshalJSON(data []byte) error {
	type alias Author
	if err := json.Unmarshal(data, (*alias)(a)); err != nil {
		return err
	}
	a.Extensions = extractUnderscoreExtensions(data)
	return nil
}

// UnmarshalJSON decodes Attachment with lenient numeric coercion and captures
// underscore-prefixed extensions.
func (a *Attachment) UnmarshalJSON(data []byte) error {
	type alias Attachment
	aux := &struct {
		SizeInBytes       json.RawMessage `json:"size_in_bytes"`
		DurationInSeconds json.RawMessage `json:"duration_in_seconds"`
		*alias
	}{alias: (*alias)(a)}
	if err := json.Unmarshal(data, aux); err != nil {
		return err
	}
	a.SizeInBytes = coerceInt64(aux.SizeInBytes)
	a.DurationInSeconds = coerceInt64(aux.DurationInSeconds)
	a.Extensions = extractUnderscoreExtensions(data)
	return nil
}

func extractUnderscoreExtensions(data []byte) map[string]json.RawMessage {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil
	}
	var exts map[string]json.RawMessage
	for k, v := range raw {
		if strings.HasPrefix(k, "_") {
			if exts == nil {
				exts = make(map[string]json.RawMessage)
			}
			exts[k] = v
		}
	}
	return exts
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

func coerceInt64(raw json.RawMessage) int64 {
	if isNullJSON(raw) {
		return 0
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err == nil {
		if i, err := n.Int64(); err == nil {
			return i
		}
		if f, err := n.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return int64(f)
		}
		return 0
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		s = strings.TrimSpace(s)
		if i, err := strconv.ParseInt(s, 10, 64); err == nil {
			return i
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return int64(f)
		}
	}
	return 0
}
