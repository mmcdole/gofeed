package gofeed

import (
	"slices"
	"strings"

	"github.com/mmcdole/gofeed/v2/atom"
	"github.com/mmcdole/gofeed/v2/ext"
	"github.com/mmcdole/gofeed/v2/ext/dc"
	"github.com/mmcdole/gofeed/v2/ext/itunes"
	"github.com/mmcdole/gofeed/v2/ext/media"
	"github.com/mmcdole/gofeed/v2/internal/xmlutil"
	"github.com/mmcdole/gofeed/v2/jsonfeed"
	"github.com/mmcdole/gofeed/v2/rss"
	"golang.org/x/net/html"
)

const ianaRelationPrefix = "http://www.iana.org/assignments/relation/"

func canonicalAtomRel(rel string) string {
	return strings.TrimPrefix(rel, ianaRelationPrefix)
}

func hasImageMIME(typ string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(typ)), "image/")
}

// --- RSS Translation ---

func (p *Parser) translateRSS(rf *rss.Feed) *Feed {
	d, hasDC := dc.Decode(rf.Extensions)
	it, hasIT := itunes.DecodeFeed(rf.Extensions)

	f := &Feed{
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
	if f.Description == "" && hasIT {
		f.Description = it.Summary
	}
	if f.Description == "" && hasDC {
		f.Description = firstNonEmpty(d.Description)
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
	f.Authors = translateRSSFeedAuthors(rf, d, hasDC, it, hasIT)
	f.Image = p.translateRSSFeedImage(rf, it, hasIT)
	f.Categories = translateRSSCategories(rf.Categories, d, hasDC, it.Categories, it.Keywords, rf.Extensions)

	for i := range rf.Items {
		f.Items = append(f.Items, p.translateRSSItem(&rf.Items[i]))
	}
	return f
}

func (p *Parser) translateRSSItem(ri *rss.Item) Item {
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
		item.Description = atomExtValue(ri.Extensions, "summary")
	}
	if item.Content != "" {
		item.ContentType = "text/html"
	} else {
		for _, el := range findAtomExt(ri.Extensions, "content") {
			if el.Value != "" {
				item.Content = el.Value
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
	item.Authors = translateRSSItemAuthors(ri, d, hasDC, it, hasIT)
	item.Categories = translateRSSCategories(ri.Categories, d, hasDC, nil, it.Keywords, ri.Extensions)

	if len(ri.Enclosures) > 0 {
		item.Enclosures = make([]Enclosure, len(ri.Enclosures))
		for i, e := range ri.Enclosures {
			item.Enclosures[i] = Enclosure{URL: e.URL, Type: e.Type, Length: e.Length}
		}
	}

	item.Image = p.translateRSSItemImage(ri, it, hasIT)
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
		href := el.AttrValue("href")
		if href == "" {
			continue
		}
		rel := canonicalAtomRel(el.AttrValue("rel"))
		if rel == "" {
			rel = "alternate"
		}
		l := Link{
			Href:     href,
			Rel:      rel,
			Type:     el.AttrValue("type"),
			Title:    el.AttrValue("title"),
			Hreflang: el.AttrValue("hreflang"),
		}
		merged := false
		for i := range links {
			if links[i].Href == l.Href && links[i].Rel == l.Rel &&
				(links[i].Type == "" || l.Type == "" || links[i].Type == l.Type) {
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
		case "", "alternate":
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

func translateRSSFeedAuthors(rf *rss.Feed, d dc.Extension, hasDC bool, it itunes.Feed, hasIT bool) []Person {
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
	return atomExtAuthors(rf.Extensions)
}

func translateRSSItemAuthors(ri *rss.Item, d dc.Extension, hasDC bool, it itunes.Item, hasIT bool) []Person {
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
	return atomExtAuthors(ri.Extensions)
}

func (p *Parser) translateRSSFeedImage(rf *rss.Feed, it itunes.Feed, hasIT bool) Image {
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
	if !p.contentImageScan {
		return Image{}
	}
	return firstImageFromHTML(rf.Description)
}

func (p *Parser) translateRSSItemImage(ri *rss.Item, it itunes.Item, hasIT bool) Image {
	if hasIT && it.Image != "" {
		return Image{URL: it.Image}
	}
	if img := mediaFirstImage(ri.Extensions); img.URL != "" {
		return img
	}
	for _, enc := range ri.Enclosures {
		if enc.URL != "" && hasImageMIME(enc.Type) {
			return Image{URL: enc.URL}
		}
	}
	if !p.contentImageScan {
		return Image{}
	}
	if img := firstImageFromHTML(ri.Content); img.URL != "" {
		return img
	}
	return firstImageFromHTML(ri.Description)
}

func translateRSSCategories(
	cats []rss.Category,
	d dc.Extension, hasDC bool,
	itCats []itunes.Category, itKeywords []string,
	exts ext.Extensions,
) []Category {
	var out []Category
	seen := map[string]bool{}
	add := func(c Category) {
		key := c.Term
		if key == "" {
			key = c.Label
		}
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, c)
	}
	for _, c := range cats {
		add(Category{Term: c.Value, Scheme: c.Domain})
	}
	for _, ic := range itCats {
		add(Category{Term: ic.Text})
		for _, sub := range ic.Subcategories {
			add(Category{Term: sub.Text})
		}
	}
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
			Term:   el.AttrValue("term"),
			Label:  el.AttrValue("label"),
			Scheme: el.AttrValue("scheme"),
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
	} else if img := mediaFirstImage(af.Extensions); img.URL != "" {
		f.Image = img
	}

	if af.Generator.Value != "" || af.Generator.URI != "" || af.Generator.Version != "" {
		gen := af.Generator.Value
		if v := af.Generator.Version; v != "" {
			if !strings.HasPrefix(v, "v") && !strings.HasPrefix(v, "V") {
				v = "v" + v
			}
			gen += " " + v
		}
		if af.Generator.URI != "" {
			gen += " " + af.Generator.URI
		}
		f.Generator = strings.TrimSpace(gen)
	}

	for i := range af.Entries {
		f.Items = append(f.Items, p.translateAtomEntry(&af.Entries[i], af.Authors))
	}
	return f
}

func (p *Parser) translateAtomEntry(e *atom.Entry, feedAuthors []atom.Person) Item {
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
	authors := e.Authors
	if len(authors) == 0 && e.Source != nil {
		authors = e.Source.Authors
	}
	if len(authors) == 0 {
		authors = feedAuthors
	}
	item.Authors = translateAtomPersons(authors)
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

	item.Image = p.translateAtomEntryImage(e, item.Enclosures)
	return item
}

func (p *Parser) translateAtomEntryImage(e *atom.Entry, enclosures []Enclosure) Image {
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
	if !p.contentImageScan {
		return Image{}
	}
	if img := firstImageFromHTML(e.Content.Value); img.URL != "" {
		return img
	}
	return firstImageFromHTML(e.Summary)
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
	if len(ps) == 0 {
		return nil
	}
	out := make([]Person, len(ps))
	for i, a := range ps {
		out[i] = Person{Name: a.Name, Email: a.Email, URI: a.URI}
	}
	return out
}

func translateAtomCategories(cs []atom.Category) []Category {
	if len(cs) == 0 {
		return nil
	}
	out := make([]Category, 0, len(cs))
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
		ID:          jf.FeedURL,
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
		PublishedRaw: ji.DatePublished,
		Published:    p.parseDate(ji.DatePublished),
		UpdatedRaw:   ji.DateModified,
		Updated:      p.parseDate(ji.DateModified),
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

	item.Image = p.translateJSONItemImage(ji, item.Enclosures)
	return item
}

func (p *Parser) translateJSONItemImage(ji *jsonfeed.Item, enclosures []Enclosure) Image {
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
	if !p.contentImageScan {
		return Image{}
	}
	return firstImageFromHTML(ji.ContentHTML)
}

func translateJSONAuthors(authors []jsonfeed.Author, single jsonfeed.Author) []Person {
	if len(authors) > 0 {
		out := make([]Person, len(authors))
		for i, a := range authors {
			out[i] = Person{Name: a.Name, URI: a.URL, Avatar: a.Avatar}
		}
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
	name, addr := xmlutil.ParseNameAddress(raw)
	if name == "" && addr == "" {
		return Person{}, false
	}
	return Person{Name: name, Email: addr}, true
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

func atomExtAuthors(exts ext.Extensions) []Person {
	var out []Person
	for _, el := range findAtomExt(exts, "author") {
		var p Person
		for _, c := range el.Children {
			switch c.Name {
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
					p.URI = c.Value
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
	u, w, h := m.FirstImage()
	if u == "" {
		return Image{}
	}
	return Image{URL: u, Width: w, Height: h}
}

func firstImageFromHTML(doc string) Image {
	if doc == "" {
		return Image{}
	}
	root, err := html.Parse(strings.NewReader(doc))
	if err != nil {
		return Image{}
	}
	var walk func(*html.Node) Image
	walk = func(n *html.Node) Image {
		if n.Type == html.ElementNode && n.Data == "img" {
			var src, alt string
			for _, a := range n.Attr {
				switch a.Key {
				case "src":
					src = strings.TrimSpace(a.Val)
				case "alt":
					alt = a.Val
				}
			}
			if src != "" {
				return Image{URL: src, Title: alt}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if img := walk(c); img.URL != "" {
				return img
			}
		}
		return Image{}
	}
	return walk(root)
}
