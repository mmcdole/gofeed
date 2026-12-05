package gofeed

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mmcdole/gofeed/atom"
	ext "github.com/mmcdole/gofeed/extensions"
	"github.com/mmcdole/gofeed/internal/shared"
	"github.com/mmcdole/gofeed/json"
	"github.com/mmcdole/gofeed/rss"
	"golang.org/x/net/html"
)

// Translator converts a particular feed (atom.Feed or rss.Feed of json.Feed)
// into the generic Feed struct
type Translator interface {
	Translate(feed interface{}) (*Feed, error)
}

// DefaultRSSTranslator converts an rss.Feed struct
// into the generic Feed struct.
//
// This default implementation defines a set of
// mapping rules between rss.Feed -> Feed
// for each of the fields in Feed.
type DefaultRSSTranslator struct {
	// DisableContentImageScan turns off the fallback that parses item and
	// feed HTML (content, description) to find a first <img> when no
	// explicit image is present. The scan runs a full HTML parse per item,
	// so large feeds may want it off. Default off (the scan runs), matching
	// historical behavior.
	DisableContentImageScan bool
}

// Translate converts an RSS feed into the universal
// feed type.
func (t *DefaultRSSTranslator) Translate(feed interface{}) (*Feed, error) {
	rss, found := feed.(*rss.Feed)
	if !found {
		return nil, fmt.Errorf("Feed did not match expected type of *rss.Feed")
	}

	result := &Feed{
		Published:       rss.PubDate,
		PublishedParsed: rss.PubDateParsed,
		Generator:       rss.Generator,
		ITunesExt:       rss.ITunesExt,
		DublinCoreExt:   rss.DublinCoreExt,
		Extensions:      rss.Extensions,
		FeedVersion:     rss.Version,
		FeedType:        "rss",
	}

	dc := rss.DublinCoreExt

	result.Title = rss.Title
	if result.Title == "" && dc != nil {
		result.Title = firstString(dc.Title)
	}

	result.Description = rss.Description
	if result.Description == "" && rss.ITunesExt != nil {
		result.Description = rss.ITunesExt.Summary
	}

	result.Language = rss.Language
	if result.Language == "" && dc != nil {
		result.Language = firstString(dc.Language)
	}

	result.Copyright = rss.Copyright
	if result.Copyright == "" && dc != nil {
		result.Copyright = firstString(dc.Rights)
	}

	if rss.LastBuildDate != "" {
		result.Updated = rss.LastBuildDate
		result.UpdatedParsed = rss.LastBuildDateParsed
	} else if dc != nil && dc.Date != nil {
		result.Updated = firstString(dc.Date)
		if date, err := shared.ParseDate(result.Updated); err == nil {
			result.UpdatedParsed = &date
		}
	}

	result.Link = t.translateFeedLink(rss)
	result.FeedLink = t.translateFeedFeedLink(rss)
	result.Links = t.translateFeedLinks(rss)

	if authors := t.translateFeedAuthors(rss); len(authors) > 0 {
		result.Authors = authors
		result.Author = authors[0]
	}

	result.Image = t.translateFeedImage(rss)
	result.Categories = t.translateFeedCategories(rss)

	result.Items = make([]*Item, 0, len(rss.Items))
	for _, i := range rss.Items {
		result.Items = append(result.Items, t.translateFeedItem(i))
	}

	return result, nil
}

func (t *DefaultRSSTranslator) translateFeedItem(rssItem *rss.Item) *Item {
	item := &Item{
		Link:          rssItem.Link,
		DublinCoreExt: rssItem.DublinCoreExt,
		ITunesExt:     rssItem.ITunesExt,
		Extensions:    rssItem.Extensions,
		Custom:        rssItem.Custom,
	}

	dc := rssItem.DublinCoreExt

	item.Title = rssItem.Title
	if item.Title == "" && dc != nil {
		item.Title = firstString(dc.Title)
	}

	item.Description = t.translateItemDescription(rssItem)

	item.Content = rssItem.Content
	if item.Content == "" {
		item.Content = t.atomExtValue(rssItem.Extensions, "content")
	}

	if item.Link == "" {
		item.Link = t.atomExtAlternateLink(rssItem.Extensions)
	}
	if len(rssItem.Links) > 0 {
		item.Links = append(item.Links, rssItem.Links...)
	}
	item.Links = append(item.Links, t.atomExtLinks(rssItem.Extensions)...)

	item.Published = t.translateItemPublished(rssItem)
	item.PublishedParsed = t.translateItemPublishedParsed(rssItem)
	item.Updated = t.translateItemUpdated(rssItem)
	item.UpdatedParsed = t.translateItemUpdatedParsed(rssItem)

	if authors := t.translateItemAuthors(rssItem); len(authors) > 0 {
		item.Authors = authors
		item.Author = authors[0]
	}

	if rssItem.GUID != nil {
		item.GUID = rssItem.GUID.Value
	}

	item.Image = t.translateItemImage(rssItem)
	item.Categories = t.translateItemCategories(rssItem)
	item.Enclosures = t.translateItemEnclosures(rssItem)
	return item
}

func (t *DefaultRSSTranslator) translateFeedLink(rss *rss.Feed) string {
	if rss.Link != "" {
		return rss.Link
	}
	return t.atomExtAlternateLink(rss.Extensions)
}

func (t *DefaultRSSTranslator) translateFeedFeedLink(rss *rss.Feed) (link string) {
	atomExtensions := t.extensionsForKeys([]string{"atom", "atom10", "atom03"}, rss.Extensions)
	for _, ex := range atomExtensions {
		if links, ok := ex["link"]; ok {
			for _, l := range links {
				if canonicalAtomRel(l.Attrs["rel"]) == "self" {
					link = l.Attrs["href"]
				}
			}
		}
	}
	return
}

func (t *DefaultRSSTranslator) translateFeedLinks(rss *rss.Feed) (links []string) {
	if len(rss.Links) > 0 {
		links = append(links, rss.Links...)
	}
	return append(links, t.atomExtLinks(rss.Extensions)...)
}

// atomExtAlternateLink returns the href of the first embedded atom:link with
// rel="alternate" (or no rel), matching the role of a plain RSS <link>.
func (t *DefaultRSSTranslator) atomExtAlternateLink(exts ext.Extensions) string {
	for _, ex := range t.extensionsForKeys([]string{"atom", "atom10", "atom03"}, exts) {
		for _, l := range ex["link"] {
			rel := canonicalAtomRel(l.Attrs["rel"])
			if (rel == "" || rel == "alternate") && l.Attrs["href"] != "" {
				return l.Attrs["href"]
			}
		}
	}
	return ""
}

// atomExtLinks returns the hrefs of embedded atom:link elements with rel
// alternate, self, or omitted.
func (t *DefaultRSSTranslator) atomExtLinks(exts ext.Extensions) (links []string) {
	for _, ex := range t.extensionsForKeys([]string{"atom", "atom10", "atom03"}, exts) {
		for _, l := range ex["link"] {
			rel := canonicalAtomRel(l.Attrs["rel"])
			if (rel == "" || rel == "alternate" || rel == "self") && l.Attrs["href"] != "" {
				links = append(links, l.Attrs["href"])
			}
		}
	}
	return
}

// translateFeedAuthors picks the feed authors from the first populated source:
// managingEditor, webMaster, dc:author, dc:creator, itunes:author, then
// embedded atom:author elements.
func (t *DefaultRSSTranslator) translateFeedAuthors(rss *rss.Feed) []*Person {
	if p := personFromText(rss.ManagingEditor); p != nil {
		return []*Person{p}
	}
	if p := personFromText(rss.WebMaster); p != nil {
		return []*Person{p}
	}
	if rss.DublinCoreExt != nil {
		if ps := personsFromTexts(rss.DublinCoreExt.Author); len(ps) > 0 {
			return ps
		}
		if ps := personsFromTexts(rss.DublinCoreExt.Creator); len(ps) > 0 {
			return ps
		}
	}
	if rss.ITunesExt != nil {
		if p := personFromText(rss.ITunesExt.Author); p != nil {
			return []*Person{p}
		}
	}
	return t.atomExtAuthors(rss.Extensions)
}

// translateFeedImage picks the feed image from the first populated source:
// the channel image, itunes:image, a media:content image, then a scan of the
// channel description HTML (unless disabled).
func (t *DefaultRSSTranslator) translateFeedImage(rss *rss.Feed) *Image {
	if rss.Image != nil {
		return &Image{
			Title: rss.Image.Title,
			URL:   rss.Image.URL,
		}
	}
	if rss.ITunesExt != nil && rss.ITunesExt.Image != "" {
		return &Image{URL: rss.ITunesExt.Image}
	}
	if media, ok := rss.Extensions["media"]; ok {
		if content, ok := media["content"]; ok {
			for _, c := range content {
				if strings.HasPrefix(c.Attrs["type"], "image/") || c.Attrs["medium"] == "image" {
					return &Image{URL: c.Attrs["url"]}
				}
			}
		}
	}
	if t.DisableContentImageScan {
		return nil
	}
	return firstImageFromHtmlDocument(rss.Description)
}

// splitKeywords splits a comma-separated iTunes keywords string into individual
// categories, trimming surrounding whitespace from each and dropping empty
// entries. This mirrors how a plain <category> contributes a trimmed value, so
// "news, politics" yields "news","politics" (not " politics") and "a,,c" does
// not yield an empty category.
func splitKeywords(keywords string) []string {
	parts := strings.Split(keywords, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			result = append(result, p)
		}
	}
	return result
}

// translateFeedCategories merges plain channel categories with itunes
// keywords, itunes categories (and subcategories) and dc:subject values.
func (t *DefaultRSSTranslator) translateFeedCategories(rss *rss.Feed) (categories []string) {
	var cats []string
	if rss.Categories != nil {
		cats = make([]string, 0, len(rss.Categories))
		for _, c := range rss.Categories {
			cats = append(cats, c.Value)
		}
	}

	if rss.ITunesExt != nil && rss.ITunesExt.Keywords != "" {
		cats = append(cats, splitKeywords(rss.ITunesExt.Keywords)...)
	}

	if rss.ITunesExt != nil && rss.ITunesExt.Categories != nil {
		for _, c := range rss.ITunesExt.Categories {
			cats = append(cats, c.Text)
			if c.Subcategory != nil {
				cats = append(cats, c.Subcategory.Text)
			}
		}
	}

	if rss.DublinCoreExt != nil && rss.DublinCoreExt.Subject != nil {
		cats = append(cats, rss.DublinCoreExt.Subject...)
	}

	if len(cats) > 0 {
		categories = cats
	}

	return
}

// translateItemDescription picks the item description from the first
// populated source: description, dc:description, itunes:summary, then an
// embedded atom summary.
func (t *DefaultRSSTranslator) translateItemDescription(rssItem *rss.Item) (desc string) {
	if rssItem.Description != "" {
		desc = rssItem.Description
	} else if rssItem.DublinCoreExt != nil && rssItem.DublinCoreExt.Description != nil {
		desc = firstString(rssItem.DublinCoreExt.Description)
	} else if rssItem.ITunesExt != nil && rssItem.ITunesExt.Summary != "" {
		desc = rssItem.ITunesExt.Summary
	}
	if desc == "" {
		desc = t.atomExtValue(rssItem.Extensions, "summary")
	}
	return
}

func (t *DefaultRSSTranslator) translateItemUpdated(rssItem *rss.Item) (updated string) {
	if rssItem.DublinCoreExt != nil && rssItem.DublinCoreExt.Date != nil {
		updated = firstString(rssItem.DublinCoreExt.Date)
	}
	if updated == "" {
		updated = t.atomExtValue(rssItem.Extensions, "updated")
	}
	return updated
}

func (t *DefaultRSSTranslator) translateItemUpdatedParsed(rssItem *rss.Item) (updated *time.Time) {
	if updatedText := t.translateItemUpdated(rssItem); updatedText != "" {
		if updatedDate, err := shared.ParseDate(updatedText); err == nil {
			updated = &updatedDate
		}
	}
	return
}

func (t *DefaultRSSTranslator) translateItemPublished(rssItem *rss.Item) (pubDate string) {
	if rssItem.PubDate != "" {
		return rssItem.PubDate
	} else if rssItem.DublinCoreExt != nil && rssItem.DublinCoreExt.Date != nil {
		return firstString(rssItem.DublinCoreExt.Date)
	}
	return t.atomExtValue(rssItem.Extensions, "published")
}

func (t *DefaultRSSTranslator) translateItemPublishedParsed(rssItem *rss.Item) (pubDate *time.Time) {
	if rssItem.PubDate != "" {
		return rssItem.PubDateParsed
	}
	pubDateText := ""
	if rssItem.DublinCoreExt != nil && rssItem.DublinCoreExt.Date != nil {
		pubDateText = firstString(rssItem.DublinCoreExt.Date)
	}
	if pubDateText == "" {
		pubDateText = t.atomExtValue(rssItem.Extensions, "published")
	}
	if pubDateText != "" {
		if pubDateParsed, err := shared.ParseDate(pubDateText); err == nil {
			pubDate = &pubDateParsed
		}
	}
	return
}

// translateItemAuthors picks the item authors from the first populated source:
// author, dc:author, dc:creator, itunes:author, then embedded atom:author
// elements.
func (t *DefaultRSSTranslator) translateItemAuthors(rssItem *rss.Item) []*Person {
	if p := personFromText(rssItem.Author); p != nil {
		return []*Person{p}
	}
	if rssItem.DublinCoreExt != nil {
		if ps := personsFromTexts(rssItem.DublinCoreExt.Author); len(ps) > 0 {
			return ps
		}
		if ps := personsFromTexts(rssItem.DublinCoreExt.Creator); len(ps) > 0 {
			return ps
		}
	}
	if rssItem.ITunesExt != nil {
		if p := personFromText(rssItem.ITunesExt.Author); p != nil {
			return []*Person{p}
		}
	}
	return t.atomExtAuthors(rssItem.Extensions)
}

// translateItemImage picks the item image from the first populated source:
// itunes:image, a media:content or media:thumbnail image, an image enclosure,
// then a scan of the item content and description HTML (unless disabled).
func (t *DefaultRSSTranslator) translateItemImage(rssItem *rss.Item) *Image {
	if rssItem.ITunesExt != nil && rssItem.ITunesExt.Image != "" {
		return &Image{URL: rssItem.ITunesExt.Image}
	}
	if img := mediaImage(rssItem.Extensions); img != nil {
		return img
	}
	for _, enc := range rssItem.Enclosures {
		if strings.HasPrefix(enc.Type, "image/") {
			return &Image{URL: enc.URL}
		}
	}
	if t.DisableContentImageScan {
		return nil
	}
	if img := firstImageFromHtmlDocument(rssItem.Content); img != nil {
		return img
	}
	if img := firstImageFromHtmlDocument(rssItem.Description); img != nil {
		return img
	}
	return nil
}

// mediaImage extracts the first image URL from Media RSS extensions, checking
// media:content (image type/medium) and media:thumbnail directly and inside
// media:group containers.
func mediaImage(extensions ext.Extensions) *Image {
	media, ok := extensions["media"]
	if !ok {
		return nil
	}
	if img := mediaImageFromChildren(media); img != nil {
		return img
	}
	for _, g := range media["group"] {
		if img := mediaImageFromChildren(g.Children); img != nil {
			return img
		}
	}
	return nil
}

func mediaImageFromChildren(children map[string][]ext.Extension) *Image {
	for _, c := range children["content"] {
		if u := c.Attrs["url"]; u != "" && (strings.Contains(c.Attrs["type"], "image") || strings.Contains(c.Attrs["medium"], "image")) {
			return &Image{URL: u}
		}
	}
	for _, th := range children["thumbnail"] {
		if u := th.Attrs["url"]; u != "" {
			return &Image{URL: u}
		}
	}
	return nil
}

// translateItemCategories merges plain item categories with itunes keywords,
// dc:subject values and embedded atom:category terms.
func (t *DefaultRSSTranslator) translateItemCategories(rssItem *rss.Item) (categories []string) {
	var cats []string
	if rssItem.Categories != nil {
		cats = make([]string, 0, len(rssItem.Categories))
		for _, c := range rssItem.Categories {
			cats = append(cats, c.Value)
		}
	}

	if rssItem.ITunesExt != nil && rssItem.ITunesExt.Keywords != "" {
		cats = append(cats, splitKeywords(rssItem.ITunesExt.Keywords)...)
	}

	if rssItem.DublinCoreExt != nil && rssItem.DublinCoreExt.Subject != nil {
		cats = append(cats, rssItem.DublinCoreExt.Subject...)
	}

	for _, m := range t.extensionsForKeys([]string{"atom", "atom10", "atom03"}, rssItem.Extensions) {
		for _, c := range m["category"] {
			if term := c.Attrs["term"]; term != "" {
				cats = append(cats, term)
			}
		}
	}

	if len(cats) > 0 {
		categories = cats
	}

	return
}

func (t *DefaultRSSTranslator) translateItemEnclosures(rssItem *rss.Item) (enclosures []*Enclosure) {
	for _, enc := range rssItem.Enclosures {
		enclosures = append(enclosures, &Enclosure{
			URL:    enc.URL,
			Type:   enc.Type,
			Length: enc.Length,
		})
	}
	return
}

func (t *DefaultRSSTranslator) extensionsForKeys(keys []string, extensions ext.Extensions) (matches []map[string][]ext.Extension) {
	matches = []map[string][]ext.Extension{}

	if extensions == nil {
		return
	}

	for _, key := range keys {
		if match, ok := extensions[key]; ok {
			matches = append(matches, match)
		}
	}
	return
}

// atomExtValue returns the text of the first matching Atom element embedded in
// an RSS feed (across the atom/atom10/atom03 namespaces), or "" if absent. This
// promotes Atom tags in RSS to the universal fields, the same way dc:/itunes:
// values already are.
func (t *DefaultRSSTranslator) atomExtValue(exts ext.Extensions, name string) string {
	for _, m := range t.extensionsForKeys([]string{"atom", "atom10", "atom03"}, exts) {
		if es, ok := m[name]; ok && len(es) > 0 {
			return es[0].Value
		}
	}
	return ""
}

// atomExtAuthors extracts all embedded atom:author elements (name, email, uri)
// from an RSS channel or item's extensions.
func (t *DefaultRSSTranslator) atomExtAuthors(exts ext.Extensions) []*Person {
	var authors []*Person
	for _, m := range t.extensionsForKeys([]string{"atom", "atom10", "atom03"}, exts) {
		for _, a := range m["author"] {
			name := firstExtChildValue(a, "name")
			email := firstExtChildValue(a, "email")
			uri := firstExtChildValue(a, "uri")
			if uri == "" {
				uri = firstExtChildValue(a, "url")
			}
			if uri == "" {
				uri = firstExtChildValue(a, "homepage")
			}
			if name != "" || email != "" || uri != "" {
				authors = append(authors, &Person{Name: name, Email: email, URL: uri})
			}
		}
	}
	return authors
}

func firstExtChildValue(parent ext.Extension, child string) string {
	if cs, ok := parent.Children[child]; ok && len(cs) > 0 {
		return cs[0].Value
	}
	return ""
}

// firstString returns the first entry of a string slice, or "" when empty.
func firstString(entries []string) string {
	if len(entries) == 0 {
		return ""
	}
	return entries[0]
}

// personFromText builds a Person from a free-form author string like
// "Example Name (example@site.com)", or returns nil when the text is blank.
func personFromText(text string) *Person {
	name, address := shared.ParseNameAddress(text)
	if name == "" && address == "" {
		return nil
	}
	return &Person{Name: name, Email: address}
}

// personsFromTexts converts a slice of free-form author strings into Persons,
// dropping blank entries.
func personsFromTexts(entries []string) []*Person {
	var out []*Person
	for _, e := range entries {
		if p := personFromText(e); p != nil {
			out = append(out, p)
		}
	}
	return out
}

func firstImageFromHtmlDocument(document string) *Image {
	doc, err := html.Parse(bytes.NewBufferString(document))
	if err != nil {
		return nil
	}
	if img := firstImgWithSrc(doc); img != nil {
		for _, attr := range img.Attr {
			if attr.Key == "src" {
				return &Image{URL: attr.Val}
			}
		}
	}
	return nil
}

// firstImgWithSrc returns the first <img> element in document order that
// carries a src attribute.
func firstImgWithSrc(n *html.Node) *html.Node {
	if n.Type == html.ElementNode && n.Data == "img" {
		for _, attr := range n.Attr {
			if attr.Key == "src" {
				return n
			}
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if img := firstImgWithSrc(c); img != nil {
			return img
		}
	}
	return nil
}

// DefaultAtomTranslator converts an atom.Feed struct
// into the generic Feed struct.
//
// This default implementation defines a set of
// mapping rules between atom.Feed -> Feed
// for each of the fields in Feed.
type DefaultAtomTranslator struct{}

// Translate converts an Atom feed into the universal
// feed type.
func (t *DefaultAtomTranslator) Translate(feed interface{}) (*Feed, error) {
	atomFeed, found := feed.(*atom.Feed)
	if !found {
		return nil, fmt.Errorf("Feed did not match expected type of *atom.Feed")
	}

	result := &Feed{
		Title:         atomFeed.Title,
		Description:   atomFeed.Subtitle,
		Updated:       atomFeed.Updated,
		UpdatedParsed: atomFeed.UpdatedParsed,
		Language:      atomFeed.Language,
		Copyright:     atomFeed.Rights,
		Extensions:    atomFeed.Extensions,
		FeedVersion:   atomFeed.Version,
		FeedType:      "atom",
	}

	if l := firstLinkWithRel("alternate", atomFeed.Links); l != nil {
		result.Link = l.Href
	}
	if l := firstLinkWithRel("self", atomFeed.Links); l != nil {
		result.FeedLink = l.Href
	}
	for _, l := range atomFeed.Links {
		rel := canonicalAtomRel(l.Rel)
		if rel == "" || rel == "alternate" || rel == "self" {
			result.Links = append(result.Links, l.Href)
		}
	}

	if len(atomFeed.Authors) > 0 {
		result.Authors = atomPersons(atomFeed.Authors)
		result.Author = result.Authors[0]
	}

	if atomFeed.Logo != "" {
		result.Image = &Image{URL: atomFeed.Logo}
	} else if atomFeed.Icon != "" {
		result.Image = &Image{URL: atomFeed.Icon}
	}

	if atomFeed.Generator != nil {
		generator := atomFeed.Generator.Value
		if v := atomFeed.Generator.Version; v != "" {
			if !strings.HasPrefix(v, "v") && !strings.HasPrefix(v, "V") {
				v = "v" + v
			}
			generator += " " + v
		}
		if atomFeed.Generator.URI != "" {
			generator += " " + atomFeed.Generator.URI
		}
		result.Generator = strings.TrimSpace(generator)
	}

	result.Categories = atomCategories(atomFeed.Categories)

	result.Items = make([]*Item, 0, len(atomFeed.Entries))
	for _, entry := range atomFeed.Entries {
		result.Items = append(result.Items, t.translateFeedItem(entry, atomFeed.Authors))
	}

	return result, nil
}

func (t *DefaultAtomTranslator) translateFeedItem(entry *atom.Entry, feedAuthors []*atom.Person) *Item {
	item := &Item{
		Title:         entry.Title,
		Description:   entry.Summary,
		Updated:       entry.Updated,
		UpdatedParsed: entry.UpdatedParsed,
		GUID:          entry.ID,
		Extensions:    entry.Extensions,
	}

	if entry.Content != nil {
		item.Content = entry.Content.Value
	}

	if l := firstLinkWithRel("alternate", entry.Links); l != nil {
		item.Link = l.Href
	}
	for _, l := range entry.Links {
		rel := canonicalAtomRel(l.Rel)
		if rel == "" || rel == "alternate" || rel == "self" {
			item.Links = append(item.Links, l.Href)
		}
	}

	// Published falls back to the update time when absent.
	if entry.Published != "" {
		item.Published = entry.Published
		item.PublishedParsed = entry.PublishedParsed
	} else {
		item.Published = entry.Updated
		item.PublishedParsed = entry.UpdatedParsed
	}

	// RFC 4287 §4.1.2: an entry without authors inherits from its source,
	// then from the containing feed.
	authors := entry.Authors
	if len(authors) == 0 && entry.Source != nil {
		authors = entry.Source.Authors
	}
	if len(authors) == 0 {
		authors = feedAuthors
	}
	if len(authors) > 0 {
		item.Authors = atomPersons(authors)
		item.Author = item.Authors[0]
	}

	item.Image = mediaImage(entry.Extensions)
	item.Categories = atomCategories(entry.Categories)

	for _, l := range entry.Links {
		if canonicalAtomRel(l.Rel) == "enclosure" {
			item.Enclosures = append(item.Enclosures, &Enclosure{
				URL:    l.Href,
				Length: l.Length,
				Type:   l.Type,
			})
		}
	}

	return item
}

const ianaRelationPrefix = "http://www.iana.org/assignments/relation/"

// canonicalAtomRel normalizes a full IANA relation IRI to its short name per
// RFC 4287 §4.2.7.2, leaving other relation values unchanged.
func canonicalAtomRel(rel string) string {
	return strings.TrimPrefix(rel, ianaRelationPrefix)
}

// firstLinkWithRel returns the first link carrying the given rel, or nil.
func firstLinkWithRel(rel string, links []*atom.Link) *atom.Link {
	for _, link := range links {
		if canonicalAtomRel(link.Rel) == rel {
			return link
		}
	}
	return nil
}

// atomPersons converts atom persons to universal Persons.
func atomPersons(persons []*atom.Person) []*Person {
	if persons == nil {
		return nil
	}
	out := make([]*Person, 0, len(persons))
	for _, p := range persons {
		out = append(out, &Person{Name: p.Name, Email: p.Email, URL: p.URI})
	}
	return out
}

// atomCategories flattens atom categories, using the label when present and
// the term otherwise.
func atomCategories(categories []*atom.Category) []string {
	if categories == nil {
		return nil
	}
	out := make([]string, 0, len(categories))
	for _, c := range categories {
		if c.Label != "" {
			out = append(out, c.Label)
		} else {
			out = append(out, c.Term)
		}
	}
	return out
}

// DefaultJSONTranslator converts an json.Feed struct
// into the generic Feed struct.
//
// This default implementation defines a set of
// mapping rules between json.Feed -> Feed
// for each of the fields in Feed.
type DefaultJSONTranslator struct{}

// Translate converts an JSON feed into the universal
// feed type.
func (t *DefaultJSONTranslator) Translate(feed interface{}) (*Feed, error) {
	jsonFeed, found := feed.(*json.Feed)
	if !found {
		return nil, fmt.Errorf("Feed did not match expected type of *json.Feed")
	}

	result := &Feed{
		FeedVersion: jsonFeed.Version,
		Title:       jsonFeed.Title,
		Link:        jsonFeed.HomePageURL,
		FeedLink:    jsonFeed.FeedURL,
		Description: jsonFeed.Description,
		Language:    jsonFeed.Language,
		FeedType:    "json",
	}

	if jsonFeed.HomePageURL != "" {
		result.Links = append(result.Links, jsonFeed.HomePageURL)
	}
	if jsonFeed.FeedURL != "" {
		result.Links = append(result.Links, jsonFeed.FeedURL)
	}

	// The icon is used over json.Feed.Image: the spec describes it as the
	// square image suitable for a timeline, which is what Feed.Image holds.
	if jsonFeed.Icon != "" {
		result.Image = &Image{URL: jsonFeed.Icon}
	}

	if jsonFeed.Author != nil {
		result.Author = jsonPerson(jsonFeed.Author)
	}
	if jsonFeed.Authors != nil {
		result.Authors = jsonPersons(jsonFeed.Authors)
	} else if result.Author != nil {
		result.Authors = []*Person{result.Author}
	}

	// The feed-level times mirror the first (most recent) item's.
	if len(jsonFeed.Items) > 0 {
		result.Updated = jsonFeed.Items[0].DateModified
		if date, err := shared.ParseDate(result.Updated); err == nil {
			result.UpdatedParsed = &date
		}
		result.Published = jsonFeed.Items[0].DatePublished
		if date, err := shared.ParseDate(result.Published); err == nil {
			result.PublishedParsed = &date
		}
	}

	result.Items = make([]*Item, 0, len(jsonFeed.Items))
	for _, i := range jsonFeed.Items {
		result.Items = append(result.Items, t.translateFeedItem(i, result))
	}

	// TODO UserComment is missing in global Feed
	// TODO NextURL is missing in global Feed
	// TODO Favicon is missing in global Feed
	// TODO Exipred is missing in global Feed
	// TODO Hubs is not supported in json.Feed
	// TODO Extensions is not supported in json.Feed
	return result, nil
}

func (t *DefaultJSONTranslator) translateFeedItem(jsonItem *json.Item, feed *Feed) *Item {
	item := &Item{
		GUID:        jsonItem.ID,
		Link:        jsonItem.URL,
		Title:       jsonItem.Title,
		Description: jsonItem.Summary,
		Published:   jsonItem.DatePublished,
		Updated:     jsonItem.DateModified,
	}

	if jsonItem.URL != "" {
		item.Links = append(item.Links, jsonItem.URL)
	}
	if jsonItem.ExternalURL != "" {
		item.Links = append(item.Links, jsonItem.ExternalURL)
	}

	item.Content = jsonItem.ContentHTML
	if item.Content == "" {
		item.Content = jsonItem.ContentText
	}

	if jsonItem.Image != "" {
		item.Image = &Image{URL: jsonItem.Image}
	} else if jsonItem.BannerImage != "" {
		item.Image = &Image{URL: jsonItem.BannerImage}
	}

	if jsonItem.DatePublished != "" {
		if date, err := shared.ParseDate(jsonItem.DatePublished); err == nil {
			item.PublishedParsed = &date
		}
	}
	if jsonItem.DateModified != "" {
		if date, err := shared.ParseDate(jsonItem.DateModified); err == nil {
			item.UpdatedParsed = &date
		}
	}

	if jsonItem.Author != nil {
		item.Author = jsonPerson(jsonItem.Author)
	}
	if jsonItem.Authors != nil {
		item.Authors = jsonPersons(jsonItem.Authors)
	} else if item.Author != nil {
		item.Authors = []*Person{item.Author}
	}

	if jsonItem.Author == nil && jsonItem.Authors == nil && feed != nil {
		if feed.Author != nil {
			a := *feed.Author
			item.Author = &a
		}
		if len(feed.Authors) > 0 {
			item.Authors = make([]*Person, len(feed.Authors))
			for i, a := range feed.Authors {
				if a != nil {
					cp := *a
					item.Authors[i] = &cp
				}
			}
		}
	}

	if len(jsonItem.Tags) > 0 {
		item.Categories = slices.Clone(jsonItem.Tags)
	}

	if jsonItem.Attachments != nil {
		for _, attachment := range *jsonItem.Attachments {
			e := &Enclosure{
				URL:  attachment.URL,
				Type: attachment.MimeType,
			}
			// RSS enclosure length is the size in bytes, not the duration.
			if attachment.SizeInBytes > 0 {
				e.Length = fmt.Sprintf("%d", attachment.SizeInBytes)
			}
			// Title is not defined in global enclosure
			item.Enclosures = append(item.Enclosures, e)
		}
	}

	// TODO ExternalURL is missing in global Feed
	// TODO BannerImage is missing in global Feed
	// Author.Avatar is missing in global feed
	return item
}

// jsonPersons converts json feed authors to universal Persons, splitting
// free-form "Name (email)" values.
func jsonPersons(authors []*json.Author) []*Person {
	out := make([]*Person, 0, len(authors))
	for _, a := range authors {
		out = append(out, jsonPerson(a))
	}
	return out
}

// jsonPerson preserves the author URL alongside the parsed name and email.
func jsonPerson(author *json.Author) *Person {
	name, address := shared.ParseNameAddress(author.Name)
	return &Person{Name: name, Email: address, URL: author.URL}
}
