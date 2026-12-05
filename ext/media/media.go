// Package media decodes Media RSS (http://search.yahoo.com/mrss/) metadata
// from an ext.Extensions tree on demand.
package media

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/mmcdole/gofeed/v2/ext"
)

// Extension holds core Media RSS metadata decoded from a feed or item.
type Extension struct {
	Content     []Content   `json:"content,omitzero"`
	Thumbnails  []Thumbnail `json:"thumbnails,omitzero"`
	Groups      []Group     `json:"groups,omitzero"`
	Title       string      `json:"title,omitzero"`
	Description string      `json:"description,omitzero"`
	Keywords    []string    `json:"keywords,omitzero"`
	Credits     []Credit    `json:"credits,omitzero"`
	Ratings     []Rating    `json:"ratings,omitzero"`
	Categories  []Category  `json:"categories,omitzero"`
	Player      Player      `json:"player,omitzero"`
}

// Content represents a media:content element and its common nested metadata.
type Content struct {
	URL         string        `json:"url,omitzero"`
	Type        string        `json:"type,omitzero"`
	Medium      string        `json:"medium,omitzero"`
	FileSize    int64         `json:"fileSize,omitzero"`
	Width       int           `json:"width,omitzero"`
	Height      int           `json:"height,omitzero"`
	Duration    time.Duration `json:"duration,omitzero"`
	IsDefault   bool          `json:"isDefault,omitzero"`
	Title       string        `json:"title,omitzero"`
	Description string        `json:"description,omitzero"`
	Thumbnails  []Thumbnail   `json:"thumbnails,omitzero"`
}

// Thumbnail represents a media:thumbnail element.
type Thumbnail struct {
	URL    string `json:"url,omitzero"`
	Width  int    `json:"width,omitzero"`
	Height int    `json:"height,omitzero"`
	Time   string `json:"time,omitzero"`
}

// Group represents a media:group container element.
type Group struct {
	Content     []Content   `json:"content,omitzero"`
	Thumbnails  []Thumbnail `json:"thumbnails,omitzero"`
	Title       string      `json:"title,omitzero"`
	Description string      `json:"description,omitzero"`
}

// Credit represents a media:credit element.
type Credit struct {
	Role   string `json:"role,omitzero"`
	Scheme string `json:"scheme,omitzero"`
	Value  string `json:"value,omitzero"`
}

// Rating represents a media:rating element.
type Rating struct {
	Scheme string `json:"scheme,omitzero"`
	Value  string `json:"value,omitzero"`
}

// Category represents a media:category element.
type Category struct {
	Scheme string `json:"scheme,omitzero"`
	Label  string `json:"label,omitzero"`
	Value  string `json:"value,omitzero"`
}

// Player represents a media:player element.
type Player struct {
	URL    string `json:"url,omitzero"`
	Width  int    `json:"width,omitzero"`
	Height int    `json:"height,omitzero"`
}

// Decode extracts core Media RSS elements from exts in a single pass.
// The second return value reports whether any Media RSS element was present.
func Decode(exts ext.Extensions) (Extension, bool) {
	var m Extension
	var found bool
	for _, el := range exts {
		if !ext.MatchNamespace(el, "media") {
			continue
		}
		found = true
		switch strings.ToLower(el.Name) {
		case "content":
			m.Content = append(m.Content, decodeContent(el))
		case "thumbnail":
			m.Thumbnails = append(m.Thumbnails, decodeThumbnail(el))
		case "group":
			m.Groups = append(m.Groups, decodeGroup(el))
		case "title":
			if m.Title == "" {
				m.Title = el.Value
			}
		case "description":
			if m.Description == "" {
				m.Description = el.Value
			}
		case "keywords":
			for _, kw := range strings.Split(el.Value, ",") {
				if kw = strings.TrimSpace(kw); kw != "" {
					m.Keywords = append(m.Keywords, kw)
				}
			}
		case "credit":
			m.Credits = append(m.Credits, Credit{
				Role:   el.AttrValue("role"),
				Scheme: el.AttrValue("scheme"),
				Value:  el.Value,
			})
		case "rating":
			m.Ratings = append(m.Ratings, Rating{
				Scheme: el.AttrValue("scheme"),
				Value:  el.Value,
			})
		case "category":
			m.Categories = append(m.Categories, Category{
				Scheme: el.AttrValue("scheme"),
				Label:  el.AttrValue("label"),
				Value:  el.Value,
			})
		case "player":
			if m.Player == (Player{}) {
				m.Player = Player{
					URL:    el.AttrValue("url"),
					Width:  parseInt(el.AttrValue("width")),
					Height: parseInt(el.AttrValue("height")),
				}
			}
		}
	}
	return m, found
}

// FirstImage returns the URL and optional dimensions of the first image found
// across direct media:content (image type/medium or nested media:thumbnail),
// direct media:thumbnail, and nested media:group elements.
func (m Extension) FirstImage() (url string, width, height int) {
	if u, w, h := firstImageFrom(m.Content, m.Thumbnails); u != "" {
		return u, w, h
	}
	for _, g := range m.Groups {
		if u, w, h := firstImageFrom(g.Content, g.Thumbnails); u != "" {
			return u, w, h
		}
	}
	return "", 0, 0
}

func firstImageFrom(contents []Content, thumbs []Thumbnail) (string, int, int) {
	for _, c := range contents {
		if c.URL != "" && (containsImage(c.Type) || containsImage(c.Medium)) {
			return c.URL, c.Width, c.Height
		}
		for _, th := range c.Thumbnails {
			if th.URL != "" {
				return th.URL, th.Width, th.Height
			}
		}
	}
	for _, th := range thumbs {
		if th.URL != "" {
			return th.URL, th.Width, th.Height
		}
	}
	return "", 0, 0
}

func containsImage(s string) bool {
	return strings.Contains(strings.ToLower(s), "image")
}

func decodeContent(el ext.Element) Content {
	fs, _ := strconv.ParseInt(strings.TrimSpace(el.AttrValue("fileSize")), 10, 64)
	c := Content{
		URL:       el.AttrValue("url"),
		Type:      el.AttrValue("type"),
		Medium:    el.AttrValue("medium"),
		FileSize:  fs,
		Width:     parseInt(el.AttrValue("width")),
		Height:    parseInt(el.AttrValue("height")),
		Duration:  parseSeconds(el.AttrValue("duration")),
		IsDefault: strings.EqualFold(strings.TrimSpace(el.AttrValue("isDefault")), "true"),
	}
	for _, child := range el.Children {
		switch strings.ToLower(child.Name) {
		case "thumbnail":
			c.Thumbnails = append(c.Thumbnails, decodeThumbnail(child))
		case "title":
			if c.Title == "" {
				c.Title = child.Value
			}
		case "description":
			if c.Description == "" {
				c.Description = child.Value
			}
		}
	}
	return c
}

func decodeThumbnail(el ext.Element) Thumbnail {
	return Thumbnail{
		URL:    el.AttrValue("url"),
		Width:  parseInt(el.AttrValue("width")),
		Height: parseInt(el.AttrValue("height")),
		Time:   el.AttrValue("time"),
	}
}

func decodeGroup(el ext.Element) Group {
	var g Group
	for _, c := range el.Children {
		switch strings.ToLower(c.Name) {
		case "content":
			g.Content = append(g.Content, decodeContent(c))
		case "thumbnail":
			g.Thumbnails = append(g.Thumbnails, decodeThumbnail(c))
		case "title":
			if g.Title == "" {
				g.Title = c.Value
			}
		case "description":
			if g.Description == "" {
				g.Description = c.Value
			}
		}
	}
	return g
}

const maxSeconds = float64(math.MaxInt64 / int64(time.Second))

func parseSeconds(s string) time.Duration {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	sec, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(sec) || math.IsInf(sec, 0) || sec < 0 || sec >= maxSeconds {
		return 0
	}
	return time.Duration(math.Round(sec * float64(time.Second)))
}

func parseInt(s string) int {
	v, _ := strconv.Atoi(strings.TrimSpace(s))
	return v
}
