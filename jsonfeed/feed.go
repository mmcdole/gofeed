// Package jsonfeed parses JSON Feed 1.0 and 1.1 documents (https://www.jsonfeed.org/).
//
// The struct types in this package use Go camelCase JSON serialization tags
// consistent with gofeed, rss, and atom rather than the snake_case JSON Feed
// wire format. Always decode JSON Feed documents via Parse or Parser.Parse
// rather than encoding/json.Unmarshal directly.
package jsonfeed

import (
	"encoding/json"
	"time"
)

// Feed describes a JSON Feed 1.0 / 1.1 document.
type Feed struct {
	Version     string                     `json:"version"`
	Title       string                     `json:"title,omitzero"`
	HomePageURL string                     `json:"homePageURL,omitzero"`
	FeedURL     string                     `json:"feedURL,omitzero"`
	Description string                     `json:"description,omitzero"`
	UserComment string                     `json:"userComment,omitzero"`
	NextURL     string                     `json:"nextURL,omitzero"`
	Icon        string                     `json:"icon,omitzero"`
	Favicon     string                     `json:"favicon,omitzero"`
	Author      Author                     `json:"author,omitzero"`  // JSON Feed 1.0
	Authors     []Author                   `json:"authors,omitzero"` // JSON Feed 1.1
	Language    string                     `json:"language,omitzero"`
	Expired     bool                       `json:"expired,omitzero"`
	Hubs        []Hub                      `json:"hubs,omitzero"`
	Items       []Item                     `json:"items"`
	Extensions  map[string]json.RawMessage `json:"extensions,omitzero"`
}

// Item describes an item in a JSON Feed.
type Item struct {
	ID               string                     `json:"id,omitzero"`
	URL              string                     `json:"url,omitzero"`
	ExternalURL      string                     `json:"externalURL,omitzero"`
	Title            string                     `json:"title,omitzero"`
	ContentHTML      string                     `json:"contentHTML,omitzero"`
	ContentText      string                     `json:"contentText,omitzero"`
	Summary          string                     `json:"summary,omitzero"`
	Image            string                     `json:"image,omitzero"`
	BannerImage      string                     `json:"bannerImage,omitzero"`
	DatePublished    time.Time                  `json:"datePublished,omitzero"`
	DatePublishedRaw string                     `json:"datePublishedRaw,omitzero"`
	DateModified     time.Time                  `json:"dateModified,omitzero"`
	DateModifiedRaw  string                     `json:"dateModifiedRaw,omitzero"`
	Author           Author                     `json:"author,omitzero"`  // JSON Feed 1.0
	Authors          []Author                   `json:"authors,omitzero"` // JSON Feed 1.1
	Tags             []string                   `json:"tags,omitzero"`
	Language         string                     `json:"language,omitzero"`
	Attachments      []Attachment               `json:"attachments,omitzero"`
	Extensions       map[string]json.RawMessage `json:"extensions,omitzero"`
}

// Author describes a JSON Feed author object.
type Author struct {
	Name       string                     `json:"name,omitzero"`
	URL        string                     `json:"url,omitzero"`
	Avatar     string                     `json:"avatar,omitzero"`
	Extensions map[string]json.RawMessage `json:"extensions,omitzero"`
}

// Attachment describes a related media resource on a JSON Feed item.
type Attachment struct {
	URL               string                     `json:"url,omitzero"`
	MimeType          string                     `json:"mimeType,omitzero"`
	Title             string                     `json:"title,omitzero"`
	SizeInBytes       int64                      `json:"sizeInBytes,omitzero"`
	DurationInSeconds float64                    `json:"durationInSeconds,omitzero"`
	Extensions        map[string]json.RawMessage `json:"extensions,omitzero"`
}

// Hub describes a real-time notification endpoint on a JSON Feed.
type Hub struct {
	Type       string                     `json:"type,omitzero"`
	URL        string                     `json:"url,omitzero"`
	Extensions map[string]json.RawMessage `json:"extensions,omitzero"`
}
