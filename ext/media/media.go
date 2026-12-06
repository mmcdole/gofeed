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

// Content represents a media:content element and its nested Media RSS metadata.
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
	Keywords    []string      `json:"keywords,omitzero"`
	Credits     []Credit      `json:"credits,omitzero"`
	Ratings     []Rating      `json:"ratings,omitzero"`
	Categories  []Category    `json:"categories,omitzero"`
	Player      Player        `json:"player,omitzero"`
}

// Thumbnail represents a media:thumbnail element.
type Thumbnail struct {
	URL    string `json:"url,omitzero"`
	Width  int    `json:"width,omitzero"`
	Height int    `json:"height,omitzero"`
	Time   string `json:"time,omitzero"`
}

// Group represents a media:group container element and its nested metadata.
type Group struct {
	Content     []Content   `json:"content,omitzero"`
	Thumbnails  []Thumbnail `json:"thumbnails,omitzero"`
	Title       string      `json:"title,omitzero"`
	Description string      `json:"description,omitzero"`
	Keywords    []string    `json:"keywords,omitzero"`
	Credits     []Credit    `json:"credits,omitzero"`
	Ratings     []Rating    `json:"ratings,omitzero"`
	Categories  []Category  `json:"categories,omitzero"`
	Player      Player      `json:"player,omitzero"`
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
// The second return value reports whether any recognized Media RSS element was
// decoded.
func Decode(exts ext.Extensions) (Extension, bool) {
	var m Extension
	var found bool
	for _, el := range exts {
		if !ext.MatchNamespace(el, "media") {
			continue
		}
		switch strings.ToLower(el.Name) {
		case "content":
			m.Content = append(m.Content, decodeContent(el))
			found = true
		case "thumbnail":
			m.Thumbnails = append(m.Thumbnails, decodeThumbnail(el))
			found = true
		case "group":
			m.Groups = append(m.Groups, decodeGroup(el))
			found = true
		default:
			if decodeMeta(el, &m.Title, &m.Description, &m.Keywords, &m.Credits, &m.Ratings, &m.Categories, &m.Player) {
				found = true
			}
		}
	}
	return m, found
}

// FirstImage returns the first image thumbnail found across direct
// media:content (image type/medium or nested media:thumbnail), direct
// media:thumbnail, and nested media:group elements.
func (m Extension) FirstImage() (Thumbnail, bool) {
	if th, ok := firstImageFrom(m.Content, m.Thumbnails); ok {
		return th, true
	}
	for _, g := range m.Groups {
		if th, ok := firstImageFrom(g.Content, g.Thumbnails); ok {
			return th, true
		}
	}
	return Thumbnail{}, false
}

func firstImageFrom(contents []Content, thumbs []Thumbnail) (Thumbnail, bool) {
	for _, c := range contents {
		if c.URL != "" && (isImageType(c.Type) || isImageMedium(c.Medium)) {
			return Thumbnail{URL: c.URL, Width: c.Width, Height: c.Height}, true
		}
		for _, th := range c.Thumbnails {
			if th.URL != "" {
				return th, true
			}
		}
	}
	for _, th := range thumbs {
		if th.URL != "" {
			return th, true
		}
	}
	return Thumbnail{}, false
}

func isImageType(s string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(s)), "image/")
}

func isImageMedium(s string) bool {
	return strings.EqualFold(strings.TrimSpace(s), "image")
}

func isMediaChild(el ext.Element) bool {
	return ext.MatchNamespace(el, "media") || (el.Space == "" && el.Prefix == "")
}

func decodeMeta(el ext.Element, title, desc *string, keywords *[]string, credits *[]Credit, ratings *[]Rating, categories *[]Category, player *Player) bool {
	switch strings.ToLower(el.Name) {
	case "title":
		if *title == "" {
			*title = el.Value
		}
	case "description":
		if *desc == "" {
			*desc = el.Value
		}
	case "keywords":
		for _, kw := range strings.Split(el.Value, ",") {
			if kw = strings.TrimSpace(kw); kw != "" {
				*keywords = append(*keywords, kw)
			}
		}
	case "credit":
		*credits = append(*credits, Credit{
			Role:   el.AttrValue("role"),
			Scheme: el.AttrValue("scheme"),
			Value:  el.Value,
		})
	case "rating":
		*ratings = append(*ratings, Rating{
			Scheme: el.AttrValue("scheme"),
			Value:  el.Value,
		})
	case "category":
		*categories = append(*categories, Category{
			Scheme: el.AttrValue("scheme"),
			Label:  el.AttrValue("label"),
			Value:  el.Value,
		})
	case "player":
		if *player == (Player{}) {
			*player = Player{
				URL:    el.AttrValue("url"),
				Width:  parseNonNegInt(el.AttrValue("width")),
				Height: parseNonNegInt(el.AttrValue("height")),
			}
		}
	default:
		return false
	}
	return true
}

func decodeContent(el ext.Element) Content {
	fs, err := strconv.ParseInt(strings.TrimSpace(el.AttrValue("fileSize")), 10, 64)
	if err != nil || fs < 0 {
		fs = 0
	}
	c := Content{
		URL:       el.AttrValue("url"),
		Type:      el.AttrValue("type"),
		Medium:    el.AttrValue("medium"),
		FileSize:  fs,
		Width:     parseNonNegInt(el.AttrValue("width")),
		Height:    parseNonNegInt(el.AttrValue("height")),
		Duration:  parseSeconds(el.AttrValue("duration")),
		IsDefault: strings.EqualFold(strings.TrimSpace(el.AttrValue("isDefault")), "true"),
	}
	for _, child := range el.Children {
		if !isMediaChild(child) {
			continue
		}
		if strings.EqualFold(child.Name, "thumbnail") {
			c.Thumbnails = append(c.Thumbnails, decodeThumbnail(child))
			continue
		}
		decodeMeta(child, &c.Title, &c.Description, &c.Keywords, &c.Credits, &c.Ratings, &c.Categories, &c.Player)
	}
	return c
}

func decodeThumbnail(el ext.Element) Thumbnail {
	return Thumbnail{
		URL:    el.AttrValue("url"),
		Width:  parseNonNegInt(el.AttrValue("width")),
		Height: parseNonNegInt(el.AttrValue("height")),
		Time:   el.AttrValue("time"),
	}
}

func decodeGroup(el ext.Element) Group {
	var g Group
	for _, c := range el.Children {
		if !isMediaChild(c) {
			continue
		}
		switch strings.ToLower(c.Name) {
		case "content":
			g.Content = append(g.Content, decodeContent(c))
		case "thumbnail":
			g.Thumbnails = append(g.Thumbnails, decodeThumbnail(c))
		default:
			decodeMeta(c, &g.Title, &g.Description, &g.Keywords, &g.Credits, &g.Ratings, &g.Categories, &g.Player)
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
	var digits, dots int
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			digits++
		case c == '.':
			dots++
			if dots > 1 {
				return 0
			}
		default:
			return 0
		}
	}
	if digits == 0 {
		return 0
	}
	sec, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(sec) || math.IsInf(sec, 0) || sec < 0 || sec >= maxSeconds {
		return 0
	}
	return time.Duration(math.Round(sec * float64(time.Second)))
}

func parseNonNegInt(s string) int {
	v, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || v < 0 {
		return 0
	}
	return v
}
