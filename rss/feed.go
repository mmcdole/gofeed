// Package rss parses RSS 0.9, 1.0 (RDF), and 2.0 XML feeds.
package rss

import (
	"time"

	"github.com/mmcdole/gofeed/v2/ext"
)

// Feed represents a parsed RSS feed.
type Feed struct {
	Title            string         `json:"title,omitzero"`
	Link             string         `json:"link,omitzero"`
	Links            []string       `json:"links,omitzero"`
	Description      string         `json:"description,omitzero"`
	Language         string         `json:"language,omitzero"`
	Copyright        string         `json:"copyright,omitzero"`
	ManagingEditor   string         `json:"managingEditor,omitzero"`
	WebMaster        string         `json:"webMaster,omitzero"`
	PubDate          time.Time      `json:"pubDate,omitzero"`
	PubDateRaw       string         `json:"pubDateRaw,omitzero"`
	LastBuildDate    time.Time      `json:"lastBuildDate,omitzero"`
	LastBuildDateRaw string         `json:"lastBuildDateRaw,omitzero"`
	Categories       []Category     `json:"categories,omitzero"`
	Generator        string         `json:"generator,omitzero"`
	Docs             string         `json:"docs,omitzero"`
	TTL              int            `json:"ttl,omitzero"`
	Image            Image          `json:"image,omitzero"`
	Rating           string         `json:"rating,omitzero"`
	SkipHours        []string       `json:"skipHours,omitzero"`
	SkipDays         []string       `json:"skipDays,omitzero"`
	Cloud            Cloud          `json:"cloud,omitzero"`
	TextInput        TextInput      `json:"textInput,omitzero"`
	Extensions       ext.Extensions `json:"extensions,omitzero"`
	Items            []Item         `json:"items"`
	Version          string         `json:"version,omitzero"`
}

// Item represents an RSS item element.
type Item struct {
	Title       string         `json:"title,omitzero"`
	Link        string         `json:"link,omitzero"`
	Links       []string       `json:"links,omitzero"`
	Description string         `json:"description,omitzero"`
	Content     string         `json:"content,omitzero"`
	Author      string         `json:"author,omitzero"`
	Categories  []Category     `json:"categories,omitzero"`
	Comments    string         `json:"comments,omitzero"`
	Enclosures  []Enclosure    `json:"enclosures,omitzero"`
	GUID        GUID           `json:"guid,omitzero"`
	PubDate     time.Time      `json:"pubDate,omitzero"`
	PubDateRaw  string         `json:"pubDateRaw,omitzero"`
	Source      Source         `json:"source,omitzero"`
	Extensions  ext.Extensions `json:"extensions,omitzero"`
}

// Image represents an RSS channel image element.
type Image struct {
	URL         string `json:"url,omitzero"`
	Link        string `json:"link,omitzero"`
	Title       string `json:"title,omitzero"`
	Width       int    `json:"width,omitzero"`
	Height      int    `json:"height,omitzero"`
	Description string `json:"description,omitzero"`
}

// Enclosure represents an RSS enclosure element.
type Enclosure struct {
	URL    string `json:"url,omitzero"`
	Length int64  `json:"length,omitzero"`
	Type   string `json:"type,omitzero"`
}

// GUID represents an RSS guid element.
type GUID struct {
	Value       string `json:"value,omitzero"`
	IsPermaLink bool   `json:"isPermaLink,omitzero"`
}

// Source represents an RSS source element.
type Source struct {
	Title string `json:"title,omitzero"`
	URL   string `json:"url,omitzero"`
}

// Category represents an RSS category element.
type Category struct {
	Domain string `json:"domain,omitzero"`
	Value  string `json:"value,omitzero"`
}

// TextInput represents an RSS textInput element.
type TextInput struct {
	Title       string `json:"title,omitzero"`
	Description string `json:"description,omitzero"`
	Name        string `json:"name,omitzero"`
	Link        string `json:"link,omitzero"`
}

// Cloud represents an RSS cloud element.
type Cloud struct {
	Domain            string `json:"domain,omitzero"`
	Port              int    `json:"port,omitzero"`
	Path              string `json:"path,omitzero"`
	RegisterProcedure string `json:"registerProcedure,omitzero"`
	Protocol          string `json:"protocol,omitzero"`
}
