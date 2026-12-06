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
	Title      string     `json:"title,omitzero"`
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
	NewFeedURL string     `json:"newFeedURL,omitzero"`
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
// The second return value reports whether any recognized feed-level iTunes
// element was decoded.
func DecodeFeed(exts ext.Extensions) (Feed, bool) {
	var f Feed
	var found, seenBlock, seenComplete bool
	for _, el := range exts {
		if !ext.MatchNamespace(el, "itunes") {
			continue
		}
		switch strings.ToLower(el.Name) {
		case "title":
			if f.Title == "" {
				f.Title = el.Value
			}
		case "author":
			if f.Author == "" {
				f.Author = el.Value
			}
		case "block":
			if !seenBlock {
				f.Block = parseYesNo(el.Value)
				seenBlock = true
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
				f.Image = decodeImageURL(el)
			}
		case "complete":
			if !seenComplete {
				f.Complete = parseYesNo(el.Value)
				seenComplete = true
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
		default:
			continue
		}
		found = true
	}
	return f, found
}

// DecodeItem decodes item-level iTunes metadata from exts in a single pass.
// The second return value reports whether any recognized item-level iTunes
// element was decoded.
func DecodeItem(exts ext.Extensions) (Item, bool) {
	var it Item
	var found, seenBlock, seenCC bool
	for _, el := range exts {
		if !ext.MatchNamespace(el, "itunes") {
			continue
		}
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
			if !seenBlock {
				it.Block = parseYesNo(el.Value)
				seenBlock = true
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
				it.Image = decodeImageURL(el)
			}
		case "isclosedcaptioned":
			if !seenCC {
				it.IsClosedCaptioned = parseYesNo(el.Value)
				seenCC = true
			}
		case "episode":
			if it.Episode == 0 {
				it.Episode = parsePositiveInt(el.Value)
			}
		case "season":
			if it.Season == 0 {
				it.Season = parsePositiveInt(el.Value)
			}
		case "order":
			if it.Order == 0 {
				it.Order = parsePositiveInt(el.Value)
			}
		case "episodetype":
			if it.EpisodeType == "" {
				it.EpisodeType = el.Value
			}
		default:
			continue
		}
		found = true
	}
	return it, found
}

func isITunesChild(el ext.Element) bool {
	return ext.MatchNamespace(el, "itunes") || (el.Space == "" && el.Prefix == "")
}

func decodeImageURL(el ext.Element) string {
	if href := strings.TrimSpace(el.AttrValue("href")); href != "" {
		return href
	}
	return strings.TrimSpace(el.Value)
}

func decodeOwner(el ext.Element) Owner {
	var o Owner
	for _, c := range el.Children {
		if !isITunesChild(c) {
			continue
		}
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
		if isITunesChild(sub) && strings.EqualFold(sub.Name, "category") {
			c.Subcategories = append(c.Subcategories, decodeCategory(sub))
		}
	}
	return c
}

func parsePositiveInt(raw string) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return 0
	}
	return n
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
// form (with optional fractional seconds), returning 0 if malformed, negative,
// or out of time.Duration range.
func parseDuration(s string) time.Duration {
	s = strings.TrimSpace(s)
	if s == "" || s[0] == '-' || s[0] == '+' {
		return 0
	}
	parts := strings.Split(s, ":")
	var totalSec float64
	switch len(parts) {
	case 1:
		sec, ok := parseNonNegDecimalFloat(parts[0])
		if !ok {
			return 0
		}
		totalSec = sec
	case 2:
		min, ok1 := parseNonNegDecimalInt(parts[0])
		sec, ok2 := parseNonNegDecimalFloat(parts[1])
		if !ok1 || !ok2 {
			return 0
		}
		totalSec = float64(min)*60 + sec
	case 3:
		hr, ok1 := parseNonNegDecimalInt(parts[0])
		min, ok2 := parseNonNegDecimalInt(parts[1])
		sec, ok3 := parseNonNegDecimalFloat(parts[2])
		if !ok1 || !ok2 || !ok3 {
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

func parseNonNegDecimalInt(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

func parseNonNegDecimalFloat(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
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
				return 0, false
			}
		default:
			return 0, false
		}
	}
	if digits == 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0, false
	}
	return v, true
}
