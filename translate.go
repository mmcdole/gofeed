package gofeed

import (
	"net/mail"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/mmcdole/gofeed/v2/atom"
	"github.com/mmcdole/gofeed/v2/ext"
	"github.com/mmcdole/gofeed/v2/ext/dc"
	"github.com/mmcdole/gofeed/v2/ext/itunes"
	"github.com/mmcdole/gofeed/v2/ext/media"
	"github.com/mmcdole/gofeed/v2/internal/feed"
	"github.com/mmcdole/gofeed/v2/jsonfeed"
	"github.com/mmcdole/gofeed/v2/rss"
)

const ianaRelationPrefix = "http://www.iana.org/assignments/relation/"

// --- RSS Translation ---

func (p *Parser) translateRSS(rf *rss.Feed, baseURL *url.URL) *Feed {
	d, hasDC := dc.Decode(rf.Extensions)
	it, hasIT := itunes.DecodeFeed(rf.Extensions)

	f := &Feed{
		ID:           atomExtValue(rf.Extensions, "id"),
		Title:        rf.Title,
		Description:  rf.Description,
		Language:     rf.Language,
		Copyright:    rf.Copyright,
		Generator:    rf.Generator,
		Published:    rf.PubDate,
		PublishedRaw: rf.PubDateRaw,
		Extensions:   rf.Extensions,
		Items:        make([]Item, 0, len(rf.Items)),
		Format:       FormatRSS,
		Version:      rf.Version,
	}

	if f.Title == "" && hasDC {
		f.Title = firstNonEmpty(d.Title)
	}
	if f.Description == "" && hasDC {
		f.Description = firstNonEmpty(d.Description)
	}
	if f.Description == "" && hasIT {
		f.Description = it.Summary
	}
	if f.Language == "" && hasDC {
		f.Language = firstNonEmpty(d.Language)
	}
	if f.Copyright == "" && hasDC {
		f.Copyright = firstNonEmpty(d.Rights)
	}

	if rf.LastBuildDateRaw != "" {
		f.Updated = rf.LastBuildDate
		f.UpdatedRaw = rf.LastBuildDateRaw
	} else if raw := firstNonEmpty(d.Date); hasDC && raw != "" {
		f.UpdatedRaw = raw
		f.Updated = p.parseDate(raw)
	}

	f.Link, f.FeedLink, f.Links = translateRSSLinks(rf.Link, rf.Links, rf.Extensions)
	f.Authors = translateRSSFeedAuthors(rf, d, hasDC, it, hasIT, baseURL)
	f.Image = translateRSSFeedImage(rf, it, hasIT)
	f.Categories = translateRSSCategories(rf.Categories, d, hasDC, it.Categories, it.Keywords, rf.Extensions)

	for i := range rf.Items {
		f.Items = append(f.Items, p.translateRSSItem(&rf.Items[i], baseURL))
	}
	return f
}

func (p *Parser) translateRSSItem(ri *rss.Item, baseURL *url.URL) Item {
	d, hasDC := dc.Decode(ri.Extensions)
	it, hasIT := itunes.DecodeItem(ri.Extensions)

	item := Item{
		ID:          ri.GUID.Value,
		Title:       ri.Title,
		Description: ri.Description,
		Content:     ri.Content,
		Extensions:  ri.Extensions,
	}

	if item.Title == "" && hasDC {
		item.Title = firstNonEmpty(d.Title)
	}
	if item.Description == "" && hasDC {
		item.Description = firstNonEmpty(d.Description)
	}
	if item.Description == "" && hasIT {
		item.Description = it.Summary
	}
	if item.Description == "" {
		item.Description = atomExtTextOrXHTML(ri.Extensions, "summary")
	}
	if item.Content != "" {
		item.ContentType = "text/html"
	} else {
		for _, el := range findAtomExt(ri.Extensions, "content") {
			if val := extElementTextOrXHTML(el); val != "" {
				item.Content = val
				item.ContentType = atomContentMediaType(el.AttrValue("type"))
				break
			}
		}
	}

	dcDate := ""
	if hasDC {
		dcDate = firstNonEmpty(d.Date)
	}

	if ri.PubDateRaw != "" {
		item.Published = ri.PubDate
		item.PublishedRaw = ri.PubDateRaw
	} else if dcDate != "" {
		item.PublishedRaw = dcDate
		item.Published = p.parseDate(dcDate)
	} else if raw := atomExtValue(ri.Extensions, "published"); raw != "" {
		item.PublishedRaw = raw
		item.Published = p.parseDate(raw)
	}

	// Prefer explicit atom:updated over dc:date for Updated.
	if raw := atomExtValue(ri.Extensions, "updated"); raw != "" {
		item.UpdatedRaw = raw
		item.Updated = p.parseDate(raw)
	} else if dcDate != "" && ri.PubDateRaw != "" {
		item.UpdatedRaw = dcDate
		item.Updated = p.parseDate(dcDate)
	}

	item.Link, _, item.Links = translateRSSLinks(ri.Link, ri.Links, ri.Extensions)
	item.Authors = translateRSSItemAuthors(ri, d, hasDC, it, hasIT, baseURL)
	item.Categories = translateRSSCategories(ri.Categories, d, hasDC, nil, it.Keywords, ri.Extensions)

	if len(ri.Enclosures) > 0 {
		item.Enclosures = make([]Enclosure, len(ri.Enclosures))
		for i, e := range ri.Enclosures {
			item.Enclosures[i] = Enclosure{URL: e.URL, Type: e.Type, Length: e.Length}
		}
	}
	for _, el := range findAtomExt(ri.Extensions, "link") {
		if canonicalAtomRel(strings.TrimSpace(el.AttrValue("rel"))) != "enclosure" {
			continue
		}
		href := strings.TrimSpace(el.AttrValue("href"))
		if href == "" || hasEnclosureURL(item.Enclosures, href) {
			continue
		}
		length, err := strconv.ParseInt(strings.TrimSpace(el.AttrValue("length")), 10, 64)
		if err != nil || length < 0 {
			length = 0
		}
		item.Enclosures = append(item.Enclosures, Enclosure{
			URL:    href,
			Type:   strings.TrimSpace(el.AttrValue("type")),
			Length: length,
		})
	}

	item.Image = translateRSSItemImage(item.Enclosures, ri.Extensions, it, hasIT)
	return item
}

func translateRSSLinks(primary string, plainLinks []string, exts ext.Extensions) (link, feedLink string, links []Link) {
	link = primary
	for _, u := range plainLinks {
		if u != "" {
			links = append(links, Link{Href: u, Rel: "alternate"})
		}
	}
	for _, el := range findAtomExt(exts, "link") {
		href := strings.TrimSpace(el.AttrValue("href"))
		if href == "" {
			continue
		}
		rel := canonicalAtomRel(strings.TrimSpace(el.AttrValue("rel")))
		if rel == "" {
			rel = "alternate"
		}
		l := Link{
			Href:     href,
			Rel:      rel,
			Type:     strings.TrimSpace(el.AttrValue("type")),
			Title:    strings.TrimSpace(el.AttrValue("title")),
			Hreflang: strings.TrimSpace(el.AttrValue("hreflang")),
		}
		merged := false
		for i := range links {
			if links[i].Href == l.Href && links[i].Rel == l.Rel &&
				(links[i].Type == "" || l.Type == "" || links[i].Type == l.Type) &&
				(links[i].Hreflang == "" || l.Hreflang == "" || links[i].Hreflang == l.Hreflang) {
				if links[i].Type == "" {
					links[i].Type = l.Type
				}
				if links[i].Title == "" {
					links[i].Title = l.Title
				}
				if links[i].Hreflang == "" {
					links[i].Hreflang = l.Hreflang
				}
				merged = true
				break
			}
		}
		if !merged {
			links = append(links, l)
		}
		switch rel {
		case "alternate":
			if link == "" {
				link = href
			}
		case "self":
			if feedLink == "" {
				feedLink = href
			}
		}
	}
	return link, feedLink, links
}

func translateRSSFeedAuthors(rf *rss.Feed, d dc.Extension, hasDC bool, it itunes.Feed, hasIT bool, baseURL *url.URL) []Person {
	if p, ok := personFromText(rf.ManagingEditor); ok {
		return []Person{p}
	}
	if hasDC {
		if ps := personsFromTexts(d.Author); len(ps) > 0 {
			return ps
		}
		if ps := personsFromTexts(d.Creator); len(ps) > 0 {
			return ps
		}
	}
	if hasIT {
		if p, ok := personFromText(it.Author); ok {
			return []Person{p}
		}
		if it.Owner.Name != "" || it.Owner.Email != "" {
			return []Person{{Name: it.Owner.Name, Email: it.Owner.Email}}
		}
	}
	if p, ok := personFromText(rf.WebMaster); ok {
		return []Person{p}
	}
	return atomExtAuthors(rf.Extensions, baseURL)
}

func translateRSSItemAuthors(ri *rss.Item, d dc.Extension, hasDC bool, it itunes.Item, hasIT bool, baseURL *url.URL) []Person {
	if p, ok := personFromText(ri.Author); ok {
		return []Person{p}
	}
	if hasDC {
		if ps := personsFromTexts(d.Author); len(ps) > 0 {
			return ps
		}
		if ps := personsFromTexts(d.Creator); len(ps) > 0 {
			return ps
		}
	}
	if hasIT {
		if p, ok := personFromText(it.Author); ok {
			return []Person{p}
		}
	}
	return atomExtAuthors(ri.Extensions, baseURL)
}

func translateRSSFeedImage(rf *rss.Feed, it itunes.Feed, hasIT bool) Image {
	if rf.Image.URL != "" {
		return Image{
			URL:    rf.Image.URL,
			Title:  rf.Image.Title,
			Width:  rf.Image.Width,
			Height: rf.Image.Height,
		}
	}
	if hasIT && it.Image != "" {
		return Image{URL: it.Image}
	}
	if img := mediaFirstImage(rf.Extensions); img.URL != "" {
		return img
	}
	return Image{}
}

func translateRSSItemImage(enclosures []Enclosure, exts ext.Extensions, it itunes.Item, hasIT bool) Image {
	if hasIT && it.Image != "" {
		return Image{URL: it.Image}
	}
	if img := mediaFirstImage(exts); img.URL != "" {
		return img
	}
	for _, enc := range enclosures {
		if enc.URL != "" && hasImageMIME(enc.Type) {
			return Image{URL: enc.URL}
		}
	}
	return Image{}
}

func translateRSSCategories(
	cats []rss.Category,
	d dc.Extension, hasDC bool,
	itCats []itunes.Category, itKeywords []string,
	exts ext.Extensions,
) []Category {
	type catKey struct{ term, scheme string }
	var out []Category
	var seen map[catKey]bool
	add := func(c Category) {
		term := c.Term
		if term == "" {
			term = c.Label
		}
		if term == "" {
			return
		}
		k := catKey{term: term, scheme: c.Scheme}
		if seen == nil {
			seen = make(map[catKey]bool)
		} else if seen[k] {
			return
		}
		seen[k] = true
		out = append(out, c)
	}
	for _, c := range cats {
		add(Category{Term: c.Value, Scheme: c.Domain})
	}
	var addITunesCats func([]itunes.Category)
	addITunesCats = func(cs []itunes.Category) {
		for _, ic := range cs {
			add(Category{Term: ic.Text})
			addITunesCats(ic.Subcategories)
		}
	}
	addITunesCats(itCats)
	for _, kw := range itKeywords {
		add(Category{Term: kw})
	}
	if hasDC {
		for _, subj := range d.Subject {
			add(Category{Term: subj})
		}
	}
	for _, el := range findAtomExt(exts, "category") {
		add(Category{
			Term:   strings.TrimSpace(el.AttrValue("term")),
			Label:  strings.TrimSpace(el.AttrValue("label")),
			Scheme: strings.TrimSpace(el.AttrValue("scheme")),
		})
	}
	return out
}

// --- Atom Translation ---

func (p *Parser) translateAtom(af *atom.Feed) *Feed {
	f := &Feed{
		ID:          af.ID,
		Title:       af.Title,
		Description: af.Subtitle,
		Updated:     af.Updated,
		UpdatedRaw:  af.UpdatedRaw,
		Language:    af.Language,
		Copyright:   af.Rights,
		Generator:   af.Generator.Value,
		Extensions:  af.Extensions,
		Items:       make([]Item, 0, len(af.Entries)),
		Format:      FormatAtom,
		Version:     af.Version,
	}

	f.Link, f.FeedLink, f.Links = translateAtomLinks(af.Links)
	f.Authors = translateAtomPersons(af.Authors)
	f.Categories = translateAtomCategories(af.Categories)

	if af.Logo != "" {
		f.Image = Image{URL: af.Logo}
	} else if af.Icon != "" {
		f.Image = Image{URL: af.Icon}
	} else if it, ok := itunes.DecodeFeed(af.Extensions); ok && it.Image != "" {
		f.Image = Image{URL: it.Image}
	} else if img := mediaFirstImage(af.Extensions); img.URL != "" {
		f.Image = img
	}

	for i := range af.Entries {
		f.Items = append(f.Items, translateAtomEntry(&af.Entries[i], f.Authors))
	}
	return f
}

func translateAtomEntry(e *atom.Entry, feedAuthors []Person) Item {
	item := Item{
		ID:           e.ID,
		Title:        e.Title,
		Description:  e.Summary,
		Content:      e.Content.Value,
		Updated:      e.Updated,
		UpdatedRaw:   e.UpdatedRaw,
		Published:    e.Published,
		PublishedRaw: e.PublishedRaw,
		Extensions:   e.Extensions,
	}
	if item.Content != "" {
		item.ContentType = atomContentMediaType(e.Content.Type)
	}

	item.Link, _, item.Links = translateAtomLinks(e.Links)

	// RFC 4287 §4.1.2: entry inherits authors from source, then feed.
	authors := translateAtomPersons(e.Authors)
	if len(authors) == 0 && e.Source != nil {
		authors = translateAtomPersons(e.Source.Authors)
	}
	if len(authors) == 0 && len(feedAuthors) > 0 {
		authors = slices.Clone(feedAuthors)
	}
	item.Authors = authors
	item.Categories = translateAtomCategories(e.Categories)

	for _, l := range e.Links {
		if canonicalAtomRel(l.Rel) == "enclosure" {
			item.Enclosures = append(item.Enclosures, Enclosure{
				URL:    l.Href,
				Type:   l.Type,
				Length: l.Length,
			})
		}
	}
	// RFC 4287 §4.1.3.2: out-of-line <content src="..." type="..."/>.
	if e.Content.Src != "" {
		if !hasEnclosureURL(item.Enclosures, e.Content.Src) {
			item.Enclosures = append(item.Enclosures, Enclosure{
				URL:  e.Content.Src,
				Type: e.Content.Type,
			})
		}
		if item.Link == "" {
			mt := atomContentMediaType(e.Content.Type)
			if mt == "text/html" || mt == "application/xhtml+xml" {
				item.Link = e.Content.Src
			}
		}
	}

	item.Image = translateAtomEntryImage(e, item.Enclosures)
	return item
}

func translateAtomEntryImage(e *atom.Entry, enclosures []Enclosure) Image {
	if it, ok := itunes.DecodeItem(e.Extensions); ok && it.Image != "" {
		return Image{URL: it.Image}
	}
	if img := mediaFirstImage(e.Extensions); img.URL != "" {
		return img
	}
	for _, enc := range enclosures {
		if enc.URL != "" && hasImageMIME(enc.Type) {
			return Image{URL: enc.URL}
		}
	}
	return Image{}
}

func translateAtomLinks(atomLinks []atom.Link) (link, feedLink string, links []Link) {
	if len(atomLinks) == 0 {
		return "", "", nil
	}
	links = make([]Link, 0, len(atomLinks))
	for _, al := range atomLinks {
		rel := canonicalAtomRel(al.Rel)
		links = append(links, Link{
			Href:     al.Href,
			Rel:      rel,
			Type:     al.Type,
			Title:    al.Title,
			Hreflang: al.Hreflang,
		})
		switch rel {
		case "", "alternate":
			if link == "" {
				link = al.Href
			}
		case "self":
			if feedLink == "" {
				feedLink = al.Href
			}
		}
	}
	return link, feedLink, links
}

func translateAtomPersons(ps []atom.Person) []Person {
	var out []Person
	for _, a := range ps {
		p := Person{Name: a.Name, Email: a.Email, URI: a.URI}
		if p != (Person{}) {
			out = append(out, p)
		}
	}
	return out
}

func translateAtomCategories(cs []atom.Category) []Category {
	var out []Category
	for _, c := range cs {
		if c.Term != "" || c.Label != "" {
			out = append(out, Category{Term: c.Term, Label: c.Label, Scheme: c.Scheme})
		}
	}
	return out
}

// --- JSON Feed Translation ---

func (p *Parser) translateJSONFeed(jf *jsonfeed.Feed) *Feed {
	f := &Feed{
		Title:       jf.Title,
		Description: jf.Description,
		Link:        jf.HomePageURL,
		FeedLink:    jf.FeedURL,
		Language:    jf.Language,
		Items:       make([]Item, 0, len(jf.Items)),
		Format:      FormatJSON,
		Version:     normalizeJSONFeedVersion(jf.Version),
	}

	if jf.HomePageURL != "" {
		f.Links = append(f.Links, Link{Href: jf.HomePageURL, Rel: "alternate"})
	}
	if jf.FeedURL != "" {
		f.Links = append(f.Links, Link{Href: jf.FeedURL, Rel: "self"})
	}
	if jf.NextURL != "" {
		f.Links = append(f.Links, Link{Href: jf.NextURL, Rel: "next"})
	}
	for _, h := range jf.Hubs {
		if h.URL != "" {
			f.Links = append(f.Links, Link{Href: h.URL, Rel: "hub", Type: h.Type})
		}
	}

	if jf.Icon != "" {
		f.Image = Image{URL: jf.Icon}
	} else if jf.Favicon != "" {
		f.Image = Image{URL: jf.Favicon}
	}

	f.Authors = translateJSONAuthors(jf.Authors, jf.Author)

	for i := range jf.Items {
		f.Items = append(f.Items, p.translateJSONItem(&jf.Items[i], f.Authors))
	}
	return f
}

func (p *Parser) translateJSONItem(ji *jsonfeed.Item, feedAuthors []Person) Item {
	item := Item{
		ID:           ji.ID,
		Title:        ji.Title,
		Description:  ji.Summary,
		Content:      ji.ContentHTML,
		Link:         ji.URL,
		Published:    ji.DatePublished,
		PublishedRaw: ji.DatePublishedRaw,
		Updated:      ji.DateModified,
		UpdatedRaw:   ji.DateModifiedRaw,
	}

	if item.Content != "" {
		item.ContentType = "text/html"
	} else if ji.ContentText != "" {
		item.Content = ji.ContentText
		item.ContentType = "text/plain"
	}
	if item.Link == "" {
		item.Link = ji.ExternalURL
	}
	if ji.URL != "" {
		item.Links = append(item.Links, Link{Href: ji.URL, Rel: "alternate"})
	}
	if ji.ExternalURL != "" {
		item.Links = append(item.Links, Link{Href: ji.ExternalURL, Rel: "related"})
	}

	authors := translateJSONAuthors(ji.Authors, ji.Author)
	if len(authors) == 0 && len(feedAuthors) > 0 {
		authors = slices.Clone(feedAuthors)
	}
	item.Authors = authors

	for _, tag := range ji.Tags {
		if tag = strings.TrimSpace(tag); tag != "" {
			item.Categories = append(item.Categories, Category{Term: tag})
		}
	}

	if len(ji.Attachments) > 0 {
		item.Enclosures = make([]Enclosure, len(ji.Attachments))
		for i, a := range ji.Attachments {
			item.Enclosures[i] = Enclosure{
				URL:    a.URL,
				Type:   a.MimeType,
				Length: a.SizeInBytes,
			}
		}
	}

	item.Image = translateJSONItemImage(ji, item.Enclosures)
	return item
}

func translateJSONItemImage(ji *jsonfeed.Item, enclosures []Enclosure) Image {
	if ji.Image != "" {
		return Image{URL: ji.Image}
	}
	if ji.BannerImage != "" {
		return Image{URL: ji.BannerImage}
	}
	for _, enc := range enclosures {
		if enc.URL != "" && hasImageMIME(enc.Type) {
			return Image{URL: enc.URL}
		}
	}
	return Image{}
}

func translateJSONAuthors(authors []jsonfeed.Author, single jsonfeed.Author) []Person {
	var out []Person
	for _, a := range authors {
		p := Person{Name: a.Name, URI: a.URL, Avatar: a.Avatar}
		if p != (Person{}) {
			out = append(out, p)
		}
	}
	if len(out) > 0 {
		return out
	}
	if single.Name != "" || single.URL != "" || single.Avatar != "" {
		return []Person{{Name: single.Name, URI: single.URL, Avatar: single.Avatar}}
	}
	return nil
}

func normalizeJSONFeedVersion(raw string) string {
	switch strings.ToLower(strings.TrimRight(strings.TrimSpace(raw), "/")) {
	case "https://jsonfeed.org/version/1", "https://jsonfeed.org/version/1.0",
		"http://jsonfeed.org/version/1", "http://jsonfeed.org/version/1.0":
		return "1.0"
	case "https://jsonfeed.org/version/1.1", "http://jsonfeed.org/version/1.1":
		return "1.1"
	default:
		return raw
	}
}

// --- Shared Translation Helpers ---

func firstNonEmpty(ss []string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

func personFromText(raw string) (Person, bool) {
	name, addr := parseNameAddress(raw)
	if name == "" && addr == "" {
		return Person{}, false
	}
	return Person{Name: name, Email: addr}, true
}

// parseNameAddress splits a free-form author string into a name and email
// address using RFC 5322 parsing via net/mail.ParseAddress, falling back to
// the non-RFC RSS "Name (email)" convention.
func parseNameAddress(text string) (name, address string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", ""
	}
	if addr, err := mail.ParseAddress(text); err == nil && addr.Address != "" {
		if strings.ContainsRune(text, '<') || hasEmailDomain(addr.Address) {
			name := strings.TrimSpace(addr.Name)
			if name == "" && text[len(text)-1] == ')' {
				if gt := strings.LastIndexByte(text, '>'); gt >= 0 {
					tail := strings.TrimSpace(text[gt+1:])
					if len(tail) >= 2 && tail[0] == '(' && tail[len(tail)-1] == ')' {
						name = strings.TrimSpace(tail[1 : len(tail)-1])
					}
				}
			}
			return name, addr.Address
		}
	}
	if text[len(text)-1] == ')' {
		if i := strings.LastIndexByte(text, '('); i > 0 {
			inside := strings.TrimSpace(text[i+1 : len(text)-1])
			if addr, err := mail.ParseAddress(inside); err == nil && addr.Address == inside && hasEmailDomain(addr.Address) {
				return unquoteName(strings.TrimSpace(text[:i])), addr.Address
			}
		}
	}
	return text, ""
}

func hasEmailDomain(addr string) bool {
	at := strings.LastIndexByte(addr, '@')
	if at <= 0 || at >= len(addr)-1 {
		return false
	}
	domain := addr[at+1:]
	dot := strings.IndexByte(domain, '.')
	return dot > 0 && dot < len(domain)-1
}

func unquoteName(name string) string {
	if len(name) >= 2 && name[0] == '"' && name[len(name)-1] == '"' {
		var b strings.Builder
		for i := 1; i < len(name)-1; i++ {
			if name[i] == '\\' && i+1 < len(name)-1 {
				i++
			}
			b.WriteByte(name[i])
		}
		return strings.TrimSpace(b.String())
	}
	return name
}

func personsFromTexts(raws []string) []Person {
	var out []Person
	for _, r := range raws {
		if p, ok := personFromText(r); ok {
			out = append(out, p)
		}
	}
	return out
}

func findAtomExt(exts ext.Extensions, name string) []ext.Element {
	var out []ext.Element
	for _, el := range exts {
		if !strings.EqualFold(el.Name, name) {
			continue
		}
		if ext.MatchNamespace(el, "atom") || ext.MatchNamespace(el, "atom03") ||
			(el.Space == "" && strings.EqualFold(el.Prefix, "atom10")) {
			out = append(out, el)
		}
	}
	return out
}

func atomContentMediaType(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if semi := strings.IndexByte(s, ';'); semi >= 0 {
		s = strings.TrimSpace(s[:semi])
	}
	switch s {
	case "", "text":
		return "text/plain"
	case "html":
		return "text/html"
	case "xhtml":
		return "application/xhtml+xml"
	default:
		return s
	}
}

func atomExtValue(exts ext.Extensions, name string) string {
	for _, el := range findAtomExt(exts, name) {
		if el.Value != "" {
			return el.Value
		}
	}
	return ""
}

func atomExtTextOrXHTML(exts ext.Extensions, name string) string {
	for _, el := range findAtomExt(exts, name) {
		if val := extElementTextOrXHTML(el); val != "" {
			return val
		}
	}
	return ""
}

// extElementTextOrXHTML returns el.Value when non-empty, or serializes inline
// XHTML children (unwrapping a single <div> wrapper) for embedded
// <atom:content type="xhtml"> / <atom:summary type="xhtml"> in RSS feeds.
func extElementTextOrXHTML(el ext.Element) string {
	if el.Value != "" {
		return el.Value
	}
	if len(el.Children) == 0 {
		return ""
	}
	children := el.Children
	var divText string
	if len(children) == 1 && strings.EqualFold(children[0].Name, "div") {
		divText = children[0].Value
		children = children[0].Children
	}
	var buf strings.Builder
	if divText != "" {
		writeEscapedText(&buf, divText)
	}
	for _, ch := range children {
		renderExtHTML(&buf, ch)
	}
	return strings.TrimSpace(buf.String())
}

var extVoidHTML = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr": true, "img": true, "input": true, "link": true, "meta": true,
	"param": true, "source": true, "track": true, "wbr": true,
}

func renderExtHTML(buf *strings.Builder, el ext.Element) {
	buf.WriteByte('<')
	buf.WriteString(el.Name)
	for _, a := range el.Attrs {
		buf.WriteByte(' ')
		buf.WriteString(a.Name)
		buf.WriteString(`="`)
		writeEscapedAttr(buf, a.Value)
		buf.WriteByte('"')
	}
	buf.WriteByte('>')
	if len(el.Children) == 0 && el.Value == "" && extVoidHTML[strings.ToLower(el.Name)] {
		return
	}
	if el.Value != "" {
		writeEscapedText(buf, el.Value)
	}
	for _, ch := range el.Children {
		renderExtHTML(buf, ch)
	}
	buf.WriteString("</")
	buf.WriteString(el.Name)
	buf.WriteByte('>')
}

func writeEscapedText(buf *strings.Builder, s string) {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '&':
			buf.WriteString("&amp;")
		case '<':
			buf.WriteString("&lt;")
		case '>':
			buf.WriteString("&gt;")
		default:
			buf.WriteByte(s[i])
		}
	}
}

func writeEscapedAttr(buf *strings.Builder, s string) {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '&':
			buf.WriteString("&amp;")
		case '<':
			buf.WriteString("&lt;")
		case '>':
			buf.WriteString("&gt;")
		case '"':
			buf.WriteString("&quot;")
		default:
			buf.WriteByte(s[i])
		}
	}
}

func hasEnclosureURL(encs []Enclosure, u string) bool {
	for _, e := range encs {
		if e.URL == u {
			return true
		}
	}
	return false
}

func atomExtAuthors(exts ext.Extensions, baseURL *url.URL) []Person {
	var out []Person
	for _, el := range findAtomExt(exts, "author") {
		var p Person
		for _, c := range el.Children {
			switch strings.ToLower(c.Name) {
			case "name":
				if p.Name == "" {
					p.Name = c.Value
				}
			case "email":
				if p.Email == "" {
					p.Email = c.Value
				}
			case "uri", "url", "homepage":
				if p.URI == "" {
					p.URI = feed.ResolveURL(baseURL, c.Value)
				}
			}
		}
		if p == (Person{}) && el.Value != "" {
			if parsed, ok := personFromText(el.Value); ok {
				p = parsed
			}
		}
		if p != (Person{}) {
			out = append(out, p)
		}
	}
	return out
}

func mediaFirstImage(exts ext.Extensions) Image {
	m, ok := media.Decode(exts)
	if !ok {
		return Image{}
	}
	img, ok := m.FirstImage()
	if !ok {
		return Image{}
	}
	return Image{URL: img.URL, Width: img.Width, Height: img.Height}
}

func canonicalAtomRel(rel string) string {
	return strings.TrimPrefix(rel, ianaRelationPrefix)
}

func hasImageMIME(typ string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(typ)), "image/")
}
