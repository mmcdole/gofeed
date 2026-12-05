// Package itunes decodes Apple Podcasts / iTunes RSS extension metadata from
// an ext.Extensions tree on demand.
package itunes

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/mmcdole/gofeed/v2/ext"
)

// Feed holds feed-level iTunes podcast metadata.
type Feed struct {
	Author     string     `json:"author,omitzero"`
	Block      bool       `json:"block,omitzero"`
	Categories []Category `json:"categories,omitzero"`
	Explicit   *bool      `json:"explicit,omitzero"`
	Keywords   []string   `json:"keywords,omitzero"`
	Owner      Owner      `json:"owner,omitzero"`
	Subtitle   string     `json:"subtitle,omitzero"`
	Summary    string     `json:"summary,omitzero"`
	Image      string     `json:"image,omitzero"`
	Complete   bool       `json:"complete,omitzero"`
	NewFeedURL string     `json:"newFeedUrl,omitzero"`
	Type       string     `json:"type,omitzero"`
}

// Item holds episode-level iTunes podcast metadata.
type Item struct {
	Title             string        `json:"title,omitzero"`
	Author            string        `json:"author,omitzero"`
	Block             bool          `json:"block,omitzero"`
	Duration          time.Duration `json:"duration,omitzero"`
	DurationRaw       string        `json:"durationRaw,omitzero"`
	Explicit          *bool         `json:"explicit,omitzero"`
	Keywords          []string      `json:"keywords,omitzero"`
	Subtitle          string        `json:"subtitle,omitzero"`
	Summary           string        `json:"summary,omitzero"`
	Image             string        `json:"image,omitzero"`
	IsClosedCaptioned bool          `json:"isClosedCaptioned,omitzero"`
	Episode           int           `json:"episode,omitzero"`
	Season            int           `json:"season,omitzero"`
	Order             int           `json:"order,omitzero"`
	EpisodeType       string        `json:"episodeType,omitzero"`
}

// Category represents an itunes:category element and any nested subcategories.
type Category struct {
	Text          string     `json:"text,omitzero"`
	Subcategories []Category `json:"subcategories,omitzero"`
}

// Owner represents an itunes:owner element.
type Owner struct {
	Name  string `json:"name,omitzero"`
	Email string `json:"email,omitzero"`
}

// DecodeFeed decodes feed-level iTunes metadata from exts in a single pass.
// The second return value reports whether any iTunes element was present.
func DecodeFeed(exts ext.Extensions) (Feed, bool) {
	var f Feed
	var found bool
	for _, el := range exts {
		if !ext.MatchNamespace(el, "itunes") {
			continue
		}
		found = true
		switch strings.ToLower(el.Name) {
		case "author":
			if f.Author == "" {
				f.Author = el.Value
			}
		case "block":
			if !f.Block {
				f.Block = parseYesNo(el.Value)
			}
		case "explicit":
			if f.Explicit == nil {
				f.Explicit = parseExplicit(el.Value)
			}
		case "keywords":
			f.Keywords = append(f.Keywords, parseKeywords(el.Value)...)
		case "subtitle":
			if f.Subtitle == "" {
				f.Subtitle = el.Value
			}
		case "summary":
			if f.Summary == "" {
				f.Summary = el.Value
			}
		case "image":
			if f.Image == "" {
				f.Image = el.AttrValue("href")
			}
		case "complete":
			if !f.Complete {
				f.Complete = parseYesNo(el.Value)
			}
		case "new-feed-url":
			if f.NewFeedURL == "" {
				f.NewFeedURL = el.Value
			}
		case "type":
			if f.Type == "" {
				f.Type = el.Value
			}
		case "owner":
			if f.Owner == (Owner{}) {
				f.Owner = decodeOwner(el)
			}
		case "category":
			f.Categories = append(f.Categories, decodeCategory(el))
		}
	}
	return f, found
}

// DecodeItem decodes item-level iTunes metadata from exts in a single pass.
// The second return value reports whether any iTunes element was present.
func DecodeItem(exts ext.Extensions) (Item, bool) {
	var it Item
	var found bool
	for _, el := range exts {
		if !ext.MatchNamespace(el, "itunes") {
			continue
		}
		found = true
		switch strings.ToLower(el.Name) {
		case "title":
			if it.Title == "" {
				it.Title = el.Value
			}
		case "author":
			if it.Author == "" {
				it.Author = el.Value
			}
		case "block":
			if !it.Block {
				it.Block = parseYesNo(el.Value)
			}
		case "duration":
			if it.DurationRaw == "" {
				it.DurationRaw = el.Value
				it.Duration = parseDuration(el.Value)
			}
		case "explicit":
			if it.Explicit == nil {
				it.Explicit = parseExplicit(el.Value)
			}
		case "keywords":
			it.Keywords = append(it.Keywords, parseKeywords(el.Value)...)
		case "subtitle":
			if it.Subtitle == "" {
				it.Subtitle = el.Value
			}
		case "summary":
			if it.Summary == "" {
				it.Summary = el.Value
			}
		case "image":
			if it.Image == "" {
				it.Image = el.AttrValue("href")
			}
		case "isclosedcaptioned":
			if !it.IsClosedCaptioned {
				it.IsClosedCaptioned = parseYesNo(el.Value)
			}
		case "episode":
			if it.Episode == 0 {
				it.Episode, _ = strconv.Atoi(strings.TrimSpace(el.Value))
			}
		case "season":
			if it.Season == 0 {
				it.Season, _ = strconv.Atoi(strings.TrimSpace(el.Value))
			}
		case "order":
			if it.Order == 0 {
				it.Order, _ = strconv.Atoi(strings.TrimSpace(el.Value))
			}
		case "episodetype":
			if it.EpisodeType == "" {
				it.EpisodeType = el.Value
			}
		}
	}
	return it, found
}

func decodeOwner(el ext.Element) Owner {
	var o Owner
	for _, c := range el.Children {
		switch strings.ToLower(c.Name) {
		case "name":
			if o.Name == "" {
				o.Name = c.Value
			}
		case "email":
			if o.Email == "" {
				o.Email = c.Value
			}
		}
	}
	return o
}

func decodeCategory(el ext.Element) Category {
	c := Category{Text: el.AttrValue("text")}
	for _, sub := range el.Children {
		if strings.EqualFold(sub.Name, "category") {
			c.Subcategories = append(c.Subcategories, decodeCategory(sub))
		}
	}
	return c
}

func parseKeywords(raw string) []string {
	var out []string
	for _, kw := range strings.Split(raw, ",") {
		if kw = strings.TrimSpace(kw); kw != "" {
			out = append(out, kw)
		}
	}
	return out
}

func parseYesNo(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "yes", "true":
		return true
	}
	return false
}

func parseExplicit(s string) *bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "yes", "true", "explicit":
		v := true
		return &v
	case "no", "false", "clean":
		v := false
		return &v
	}
	return nil
}

const maxDurationSeconds = float64(math.MaxInt64 / int64(time.Second))

// parseDuration parses Apple Podcasts durations in "SS", "MM:SS", or "HH:MM:SS"
// form (with optional fractional seconds), returning 0 if malformed or out of
// time.Duration range.
func parseDuration(s string) time.Duration {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	parts := strings.Split(s, ":")
	var totalSec float64
	switch len(parts) {
	case 1:
		sec, err := strconv.ParseFloat(parts[0], 64)
		if err != nil || math.IsNaN(sec) || math.IsInf(sec, 0) || sec < 0 {
			return 0
		}
		totalSec = sec
	case 2:
		min, err1 := strconv.ParseInt(parts[0], 10, 64)
		sec, err2 := strconv.ParseFloat(parts[1], 64)
		if err1 != nil || err2 != nil || min < 0 || math.IsNaN(sec) || math.IsInf(sec, 0) || sec < 0 {
			return 0
		}
		totalSec = float64(min)*60 + sec
	case 3:
		hr, err1 := strconv.ParseInt(parts[0], 10, 64)
		min, err2 := strconv.ParseInt(parts[1], 10, 64)
		sec, err3 := strconv.ParseFloat(parts[2], 64)
		if err1 != nil || err2 != nil || err3 != nil || hr < 0 || min < 0 || math.IsNaN(sec) || math.IsInf(sec, 0) || sec < 0 {
			return 0
		}
		totalSec = float64(hr)*3600 + float64(min)*60 + sec
	default:
		return 0
	}
	if totalSec >= maxDurationSeconds {
		return 0
	}
	return time.Duration(math.Round(totalSec * float64(time.Second)))
}
