// Package atom parses Atom 0.3 and 1.0 (RFC 4287) XML feeds.
package atom

import (
	"time"

	"github.com/mmcdole/gofeed/v2/ext"
)

// Feed represents a parsed Atom feed.
type Feed struct {
	Title        string         `json:"title,omitzero"`
	ID           string         `json:"id,omitzero"`
	Updated      time.Time      `json:"updated,omitzero"`
	UpdatedRaw   string         `json:"updatedRaw,omitzero"`
	Subtitle     string         `json:"subtitle,omitzero"`
	Links        []Link         `json:"links,omitzero"`
	Language     string         `json:"language,omitzero"`
	Generator    Generator      `json:"generator,omitzero"`
	Icon         string         `json:"icon,omitzero"`
	Logo         string         `json:"logo,omitzero"`
	Rights       string         `json:"rights,omitzero"`
	Contributors []Person       `json:"contributors,omitzero"`
	Authors      []Person       `json:"authors,omitzero"`
	Categories   []Category     `json:"categories,omitzero"`
	Entries      []Entry        `json:"entries"`
	Extensions   ext.Extensions `json:"extensions,omitzero"`
	Version      string         `json:"version,omitzero"`
}

// Entry represents an Atom entry element.
type Entry struct {
	Title        string         `json:"title,omitzero"`
	ID           string         `json:"id,omitzero"`
	Updated      time.Time      `json:"updated,omitzero"`
	UpdatedRaw   string         `json:"updatedRaw,omitzero"`
	Published    time.Time      `json:"published,omitzero"`
	PublishedRaw string         `json:"publishedRaw,omitzero"`
	Summary      string         `json:"summary,omitzero"`
	Language     string         `json:"language,omitzero"`
	Authors      []Person       `json:"authors,omitzero"`
	Contributors []Person       `json:"contributors,omitzero"`
	Categories   []Category     `json:"categories,omitzero"`
	Links        []Link         `json:"links,omitzero"`
	Rights       string         `json:"rights,omitzero"`
	Source       *Source        `json:"source,omitzero"`
	Content      Content        `json:"content,omitzero"`
	Extensions   ext.Extensions `json:"extensions,omitzero"`
}

// Category represents an Atom category element.
type Category struct {
	Term   string `json:"term,omitzero"`
	Scheme string `json:"scheme,omitzero"`
	Label  string `json:"label,omitzero"`
}

// Person represents an Atom person construct (author or contributor).
type Person struct {
	Name  string `json:"name,omitzero"`
	Email string `json:"email,omitzero"`
	URI   string `json:"uri,omitzero"`
}

// Link represents an Atom link element.
type Link struct {
	Href     string `json:"href,omitzero"`
	Hreflang string `json:"hreflang,omitzero"`
	Rel      string `json:"rel,omitzero"`
	Type     string `json:"type,omitzero"`
	Title    string `json:"title,omitzero"`
	Length   int64  `json:"length,omitzero"`
}

// Content represents an Atom content element.
type Content struct {
	Src   string `json:"src,omitzero"`
	Type  string `json:"type,omitzero"`
	Value string `json:"value,omitzero"`
}

// Generator represents an Atom generator element.
type Generator struct {
	Value   string `json:"value,omitzero"`
	URI     string `json:"uri,omitzero"`
	Version string `json:"version,omitzero"`
}

// Source represents an Atom source element inside an entry.
type Source struct {
	Title        string         `json:"title,omitzero"`
	ID           string         `json:"id,omitzero"`
	Updated      time.Time      `json:"updated,omitzero"`
	UpdatedRaw   string         `json:"updatedRaw,omitzero"`
	Subtitle     string         `json:"subtitle,omitzero"`
	Links        []Link         `json:"links,omitzero"`
	Language     string         `json:"language,omitzero"`
	Generator    Generator      `json:"generator,omitzero"`
	Icon         string         `json:"icon,omitzero"`
	Logo         string         `json:"logo,omitzero"`
	Rights       string         `json:"rights,omitzero"`
	Contributors []Person       `json:"contributors,omitzero"`
	Authors      []Person       `json:"authors,omitzero"`
	Categories   []Category     `json:"categories,omitzero"`
	Extensions   ext.Extensions `json:"extensions,omitzero"`
}
