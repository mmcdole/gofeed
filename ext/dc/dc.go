// Package dc decodes Dublin Core (http://purl.org/dc/elements/1.1/) metadata
// from an ext.Extensions tree on demand.
package dc

import (
	"strings"

	"github.com/mmcdole/gofeed/v2/ext"
)

// Extension holds Dublin Core metadata decoded from a feed or item.
type Extension struct {
	Title       []string `json:"title,omitzero"`
	Creator     []string `json:"creator,omitzero"`
	Author      []string `json:"author,omitzero"` // wild-feed alias alongside Creator (not part of DCMES 1.1)
	Subject     []string `json:"subject,omitzero"`
	Description []string `json:"description,omitzero"`
	Publisher   []string `json:"publisher,omitzero"`
	Contributor []string `json:"contributor,omitzero"`
	Date        []string `json:"date,omitzero"`
	Type        []string `json:"type,omitzero"`
	Format      []string `json:"format,omitzero"`
	Identifier  []string `json:"identifier,omitzero"`
	Source      []string `json:"source,omitzero"`
	Language    []string `json:"language,omitzero"`
	Relation    []string `json:"relation,omitzero"`
	Coverage    []string `json:"coverage,omitzero"`
	Rights      []string `json:"rights,omitzero"`
}

// Decode extracts Dublin Core elements from exts in a single pass.
// The second return value reports whether any recognized, non-empty Dublin Core
// element was decoded.
func Decode(exts ext.Extensions) (Extension, bool) {
	var d Extension
	var found bool
	for _, el := range exts {
		if !ext.MatchNamespace(el, "dc") || el.Value == "" {
			continue
		}
		switch strings.ToLower(el.Name) {
		case "title":
			d.Title = append(d.Title, el.Value)
		case "creator":
			d.Creator = append(d.Creator, el.Value)
		case "author":
			d.Author = append(d.Author, el.Value)
		case "subject":
			d.Subject = append(d.Subject, el.Value)
		case "description":
			d.Description = append(d.Description, el.Value)
		case "publisher":
			d.Publisher = append(d.Publisher, el.Value)
		case "contributor":
			d.Contributor = append(d.Contributor, el.Value)
		case "date":
			d.Date = append(d.Date, el.Value)
		case "type":
			d.Type = append(d.Type, el.Value)
		case "format":
			d.Format = append(d.Format, el.Value)
		case "identifier":
			d.Identifier = append(d.Identifier, el.Value)
		case "source":
			d.Source = append(d.Source, el.Value)
		case "language":
			d.Language = append(d.Language, el.Value)
		case "relation":
			d.Relation = append(d.Relation, el.Value)
		case "coverage":
			d.Coverage = append(d.Coverage, el.Value)
		case "rights":
			d.Rights = append(d.Rights, el.Value)
		default:
			continue
		}
		found = true
	}
	return d, found
}
