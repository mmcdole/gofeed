// Package jsonfeed parses JSON Feed 1.0 and 1.1 documents (https://www.jsonfeed.org/).
package jsonfeed

import "encoding/json"

// Feed describes a JSON Feed 1.0 / 1.1 document.
type Feed struct {
	Version     string                     `json:"version"`
	Title       string                     `json:"title,omitzero"`
	HomePageURL string                     `json:"home_page_url,omitzero"`
	FeedURL     string                     `json:"feed_url,omitzero"`
	Description string                     `json:"description,omitzero"`
	UserComment string                     `json:"user_comment,omitzero"`
	NextURL     string                     `json:"next_url,omitzero"`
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
	ID            string                     `json:"id,omitzero"`
	URL           string                     `json:"url,omitzero"`
	ExternalURL   string                     `json:"external_url,omitzero"`
	Title         string                     `json:"title,omitzero"`
	ContentHTML   string                     `json:"content_html,omitzero"`
	ContentText   string                     `json:"content_text,omitzero"`
	Summary       string                     `json:"summary,omitzero"`
	Image         string                     `json:"image,omitzero"`
	BannerImage   string                     `json:"banner_image,omitzero"`
	DatePublished string                     `json:"date_published,omitzero"`
	DateModified  string                     `json:"date_modified,omitzero"`
	Author        Author                     `json:"author,omitzero"`  // JSON Feed 1.0
	Authors       []Author                   `json:"authors,omitzero"` // JSON Feed 1.1
	Tags          []string                   `json:"tags,omitzero"`
	Language      string                     `json:"language,omitzero"`
	Attachments   []Attachment               `json:"attachments,omitzero"`
	Extensions    map[string]json.RawMessage `json:"extensions,omitzero"`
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
	MimeType          string                     `json:"mime_type,omitzero"`
	Title             string                     `json:"title,omitzero"`
	SizeInBytes       int64                      `json:"size_in_bytes,omitzero"`
	DurationInSeconds int64                      `json:"duration_in_seconds,omitzero"`
	Extensions        map[string]json.RawMessage `json:"extensions,omitzero"`
}

// Hub describes a real-time notification endpoint on a JSON Feed.
type Hub struct {
	Type string `json:"type,omitzero"`
	URL  string `json:"url,omitzero"`
}
