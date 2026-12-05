package atom_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mmcdole/gofeed/v2/atom"
	"golang.org/x/text/encoding/unicode"
)

func TestParser_Atom10Conformance(t *testing.T) {
	in := `<feed xmlns="http://www.w3.org/2005/Atom" xmlns:xh="http://www.w3.org/1999/xhtml" xml:lang="en">
		<title type="xhtml"><xh:div>Less: <xh:em>&lt;</xh:em></xh:div></title>
		<id>https://example.org/café/feed</id>
		<updated>2026-01-01T12:00:00+02:00</updated>
		<link rel="alternate" href="/home"/>
		<link rel="hub" href="/hub"/>
		<category term="tech" scheme="https://example.org/café/tags" label="Tech"/>
		<entry xml:lang="fr">
			<title>Post 1</title>
			<id>https://example.org/a/../b</id>
			<updated>2026-01-02T12:00:00-05:00</updated>
			<link rel="enclosure" href="/ep.mp3" type="audio/mpeg" length="4096"/>
			<content type="xhtml">
				<div xmlns="http://www.w3.org/1999/xhtml" xml:base="/blog/">
					<p><a href="post.html">Read</a><a id="top"/></p>
				</div>
			</content>
		</entry>
		<entry>
			<title>MIME Types</title>
			<id>urn:uuid:2</id>
			<updated>2026-01-03T00:00:00Z</updated>
			<content type="application/pdf; name=doc.pdf">JVBERi0xLjQK</content>
		</entry>
	</feed>`

	p := atom.NewParser()
	f, err := p.Parse(strings.NewReader(in), atom.WithBaseURL("https://example.org/feeds/atom.xml"))
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	if f.Title != "Less: <em>&lt;</em>" || f.Language != "en" {
		t.Errorf("title/lang = %q / %q", f.Title, f.Language)
	}
	// Absolute IRIs preserved verbatim.
	if f.ID != "https://example.org/café/feed" {
		t.Errorf("ID = %q", f.ID)
	}
	if len(f.Categories) != 1 || f.Categories[0].Scheme != "https://example.org/café/tags" {
		t.Errorf("categories = %+v", f.Categories)
	}
	// Preserves timezone offset (+0200).
	_, off := f.Updated.Zone()
	if off != 2*3600 {
		t.Errorf("Updated offset = %d, want 7200", off)
	}
	// Resolves structured URLs against document BaseURL.
	if len(f.Links) != 2 || f.Links[0].Href != "https://example.org/home" || f.Links[1].Href != "https://example.org/hub" {
		t.Errorf("Links = %+v", f.Links)
	}

	if len(f.Entries) != 2 {
		t.Fatalf("len(Entries) = %d", len(f.Entries))
	}
	e0 := f.Entries[0]
	if e0.Language != "fr" || e0.ID != "https://example.org/a/../b" {
		t.Errorf("e0 lang/id = %q / %q", e0.Language, e0.ID)
	}
	if len(e0.Links) != 1 || e0.Links[0].Href != "https://example.org/ep.mp3" || e0.Links[0].Length != 4096 {
		t.Errorf("e0 links = %+v", e0.Links)
	}
	// Relative xml:base="/blog/" resolves against docBase "https://example.org/feeds/atom.xml"!
	if e0.Content.Value != `<p><a href="https://example.org/blog/post.html">Read</a><a id="top"></a></p>` {
		t.Errorf("e0 content = %q", e0.Content.Value)
	}

	e1 := f.Entries[1]
	if e1.Language != "en" || e1.Content.Value != "%PDF-1.4\n" {
		t.Errorf("e1 lang/content = %q / %q", e1.Language, e1.Content.Value)
	}
}

func TestParser_UTF16AndMaxDepth(t *testing.T) {
	raw, err := unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewEncoder().Bytes(
		[]byte(`<?xml version="1.0" encoding="UTF-16"?><feed xmlns="http://www.w3.org/2005/Atom"><title>日本語 🚀</title><id>urn:uuid:1</id><updated>2026-01-01T00:00:00Z</updated></feed>`),
	)
	if err != nil {
		t.Fatal(err)
	}
	f, err := (&atom.Parser{}).Parse(bytes.NewReader(raw))
	if err != nil || f.Title != "日本語 🚀" {
		t.Errorf("UTF-16 parse = (%+v, %v)", f, err)
	}

	deep := `<feed xmlns="http://www.w3.org/2005/Atom"><title>t</title><entry><content type="xhtml"><div xmlns="http://www.w3.org/1999/xhtml">` +
		strings.Repeat("<div>", 150) + "x" + strings.Repeat("</div>", 150) +
		`</div></content></entry></feed>`
	_, err = atom.NewParser(atom.WithMaxDepth(64)).Parse(strings.NewReader(deep))
	if !errors.Is(err, atom.ErrMaxDepthExceeded) {
		t.Fatalf("err = %v, want atom.ErrMaxDepthExceeded", err)
	}
}

func TestParser_FullSpecAndAuditEdgeCases(t *testing.T) {
	in := `<feed xmlns="http://www.w3.org/2005/Atom/" xmlns:foaf="http://xmlns.com/foaf/0.1/" xml:base="https://example.org/dir/">
		<title>Main</title>
		<subtitle type="html">&lt;a href="sub.html"&gt;Sub&lt;/a&gt;</subtitle>
		<rights>MIT</rights>
		<icon>/icon.png</icon>
		<logo>/logo.png</logo>
		<generator uri="/gen" version="1.2">Gen</generator>
		<link href=""/>
		<author>
			<name>Real Author</name>
			<foaf:name>Ignored Foreign Name</foaf:name>
			<email>a@example.org</email>
			<uri>/a</uri>
		</author>
		<contributor><name>Contrib</name></contributor>
		<entry>
			<title>E1</title>
			<id>urn:uuid:1</id>
			<updated>2026-01-01T00:00:00Z</updated>
			<published>2025-12-31T00:00:00Z</published>
			<summary>Sum</summary>
			<rights>CC</rights>
			<source>
				<title>Src</title>
				<id>urn:uuid:src</id>
				<updated>2025-01-01T00:00:00Z</updated>
				<subtitle>SSub</subtitle>
				<rights>SRights</rights>
				<icon>/si.png</icon>
				<logo>/sl.png</logo>
				<generator uri="/sg" version="2">SGen</generator>
				<author><name>SrcAuthor</name></author>
				<contributor><name>SrcContrib</name></contributor>
				<category term="sc"/>
				<link href="/slink"/>
			</source>
			<content type="application/pdf">
				JVBE
				Ri0x
				LjQK
			</content>
		</entry>
		<entry>
			<title>XML Content</title>
			<id>urn:uuid:2</id>
			<updated>2026-01-01T00:00:00Z</updated>
			<content type="application/atom+xml"><entry xmlns="http://www.w3.org/2005/Atom"><link href="x"/></entry></content>
		</entry>
	</feed>`

	p := atom.NewParser()
	f, err := p.Parse(strings.NewReader(in))
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	if f.Title != "Main" || f.Subtitle != `<a href="https://example.org/dir/sub.html">Sub</a>` || f.Rights != "MIT" {
		t.Errorf("header = %+v", f)
	}
	if f.Icon != "https://example.org/icon.png" || f.Logo != "https://example.org/logo.png" || f.Generator.URI != "https://example.org/gen" {
		t.Errorf("icon/logo/gen = %q / %q / %+v", f.Icon, f.Logo, f.Generator)
	}
	// Atom empty link href="" resolves to xml:base per RFC 3986 §4.4.
	if len(f.Links) != 1 || f.Links[0].Href != "https://example.org/dir/" {
		t.Errorf("empty href link = %+v", f.Links)
	}
	// Foreign <foaf:name> inside <author> must NOT overwrite <name>.
	if len(f.Authors) != 1 || f.Authors[0].Name != "Real Author" || f.Authors[0].URI != "https://example.org/a" {
		t.Errorf("Authors = %+v", f.Authors)
	}
	if len(f.Entries) != 2 {
		t.Fatalf("len(Entries) = %d", len(f.Entries))
	}
	// Indented multiline base64 decodes cleanly.
	if f.Entries[0].Content.Value != "%PDF-1.4\n" {
		t.Errorf("indented base64 = %q", f.Entries[0].Content.Value)
	}
	if f.Entries[0].Source == nil || f.Entries[0].Source.Title != "Src" || len(f.Entries[0].Source.Authors) != 1 {
		t.Errorf("Source = %+v", f.Entries[0].Source)
	}
	// XML media type emits well-formed XML (preserves xmlns and self-closing <link/>).
	wantXML := `<entry xmlns="http://www.w3.org/2005/Atom"><link href="x"/></entry>`
	if f.Entries[1].Content.Value != wantXML {
		t.Errorf("XML content:\ngot:  %s\nwant: %s", f.Entries[1].Content.Value, wantXML)
	}

	// Escaped XHTML respects configured WithMaxDepth.
	escapedDeep := `<feed version="0.3" xmlns="http://purl.org/atom/ns#"><entry><content type="application/xhtml+xml" mode="escaped">` +
		strings.Repeat("&lt;div&gt;", 40) + "x" + strings.Repeat("&lt;/div&gt;", 40) +
		`</content></entry></feed>`
	_, err = atom.NewParser(atom.WithMaxDepth(15)).Parse(strings.NewReader(escapedDeep))
	if !errors.Is(err, atom.ErrMaxDepthExceeded) {
		t.Errorf("escaped XHTML max depth err = %v, want atom.ErrMaxDepthExceeded", err)
	}

	// Unconditional ErrDocumentTooLarge check when </feed> lands in overflowing chunk.
	small := `<feed xmlns="http://www.w3.org/2005/Atom"><title>1234567890</title></feed>`
	_, err = atom.NewParser(atom.WithMaxDocumentSize(int64(len(small) - 1))).Parse(strings.NewReader(small))
	if !errors.Is(err, atom.ErrDocumentTooLarge) {
		t.Errorf("oversized err = %v, want atom.ErrDocumentTooLarge", err)
	}
}

func TestParser_Atom03HistoricalRegressionsAndOptions(t *testing.T) {
	t.Run("Atom 0.3 fields, mode=escaped/base64, author homepage, source modified", func(t *testing.T) {
		in := `<feed xmlns="http://purl.org/atom/ns#">
			<title>Old Feed</title>
			<tagline>Tag</tagline>
			<copyright>CP</copyright>
			<modified>2006-01-02t15:04:05z</modified>
			<author><name>Alice</name><url>https://alice.example/</url></author>
			<contributor><name>Bob</name><homepage>https://bob.example/</homepage></contributor>
			<entry>
				<title>Escaped &amp; Base64</title>
				<issued>2006-01-01t00:00:00Z</issued>
				<modified>2006-01-02T00:00:00z</modified>
				<content mode="escaped">&lt;p&gt;Café &amp;amp; Brot&lt;/p&gt;</content>
				<summary mode="base64">SGVsbG8=</summary>
				<author><name>EAuth</name><email>e@example.org</email></author>
				<contributor><name>EContrib</name></contributor>
				<category term="legacy" label="Legacy"/>
				<source><title>OldSrc</title><modified>2005-05-05T00:00:00Z</modified></source>
			</entry>
			<entry>
				<title>Escaped CDATA</title>
				<content mode="escaped"><![CDATA[<p>Café &amp; Brot</p>]]></content>
			</entry>
		</feed>`

		f, err := atom.NewParser().Parse(strings.NewReader(in))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if f.Version != "0.3" || f.Subtitle != "Tag" || f.Rights != "CP" || f.Updated.Year() != 2006 {
			t.Errorf("feed header = %+v", f)
		}
		if len(f.Authors) != 1 || f.Authors[0].URI != "https://alice.example/" {
			t.Errorf("authors = %+v", f.Authors)
		}
		if len(f.Contributors) != 1 || f.Contributors[0].URI != "https://bob.example/" {
			t.Errorf("contributors = %+v", f.Contributors)
		}
		if len(f.Entries) != 2 {
			t.Fatalf("len(Entries) = %d", len(f.Entries))
		}
		e0 := f.Entries[0]
		if e0.Published.Day() != 1 || e0.Updated.Day() != 2 {
			t.Errorf("issue #371 dates: pub=%v upd=%v", e0.Published, e0.Updated)
		}
		if e0.Content.Value != "<p>Café &amp; Brot</p>" || e0.Summary != "Hello" {
			t.Errorf("issue #391 escaped/base64: content=%q summary=%q", e0.Content.Value, e0.Summary)
		}
		if e0.Source == nil || e0.Source.Updated.Year() != 2005 {
			t.Errorf("issue #275 source modified: %+v", e0.Source)
		}
		if len(e0.Authors) != 1 || len(e0.Contributors) != 1 || len(e0.Categories) != 1 {
			t.Errorf("entry metadata = %+v / %+v / %+v", e0.Authors, e0.Contributors, e0.Categories)
		}
		if f.Entries[1].Content.Value != "<p>Café &amp; Brot</p>" {
			t.Errorf("issue #391 CDATA content = %q", f.Entries[1].Content.Value)
		}
	})

	t.Run("issue #358 nested xml:base file, binary content src, WithDateParser and WithContentType", func(t *testing.T) {
		in := `<feed xmlns="http://www.w3.org/2005/Atom" xml:base="https://example.com/feeds/feed.xml">
			<title>Base</title>
			<updated>CUSTOM</updated>
			<link href="post"/>
			<link href="?page=2"/>
			<entry xml:base="archive/entry.xml">
				<title>Nested</title>
				<link href="post"/>
				<summary type="html">&lt;a href="#part"&gt;Read&lt;/a&gt;</summary>
				<content type="image/png" src="img.png"/>
			</entry>
			<entry>
				<title>Inline binary</title>
				<content type="image/png">iVBORw0KGgo=</content>
			</entry>
			<entry>
				<title>Unparseable date</title>
				<updated>NOT_A_DATE</updated>
				<content type="text/plain">Plain text</content>
			</entry>
		</feed>`

		wantTime := time.Date(2026, 6, 7, 8, 9, 10, 0, time.UTC)
		p := atom.NewParser(atom.WithDateParser(func(s string) (time.Time, error) {
			if s == "CUSTOM" {
				return wantTime, nil
			}
			return time.Time{}, errors.New("nope")
		}))
		f, err := p.Parse(strings.NewReader(in))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if !f.Updated.Equal(wantTime) || f.UpdatedRaw != "CUSTOM" {
			t.Errorf("Updated = %v / %q", f.Updated, f.UpdatedRaw)
		}
		if f.Links[0].Href != "https://example.com/feeds/post" || f.Links[1].Href != "https://example.com/feeds/feed.xml?page=2" {
			t.Errorf("issue #358 feed links = %+v", f.Links)
		}
		e0 := f.Entries[0]
		if e0.Links[0].Href != "https://example.com/feeds/archive/post" {
			t.Errorf("issue #358 entry link = %q", e0.Links[0].Href)
		}
		if e0.Summary != `<a href="https://example.com/feeds/archive/entry.xml#part">Read</a>` {
			t.Errorf("issue #358 summary = %q", e0.Summary)
		}
		if e0.Content.Src != "https://example.com/feeds/archive/img.png" {
			t.Errorf("content src = %q", e0.Content.Src)
		}
		// Binary inline base64 (image/png) is decoded.
		if !strings.HasPrefix(f.Entries[1].Content.Value, "\x89PNG") {
			t.Errorf("binary image/png decode = %q", f.Entries[1].Content.Value)
		}
		if !f.Entries[2].Updated.IsZero() || f.Entries[2].UpdatedRaw != "NOT_A_DATE" || f.Entries[2].Content.Value != "Plain text" {
			t.Errorf("e2 = %+v", f.Entries[2])
		}

		// WithContentType decodes ISO-8859-1 Atom document.
		latin := "<feed xmlns=\"http://www.w3.org/2005/Atom\"><title>Caf\xe9</title></feed>"
		fl, err := atom.NewParser().Parse(strings.NewReader(latin), atom.WithContentType("application/atom+xml; charset=ISO-8859-1"))
		if err != nil || fl.Title != "Café" {
			t.Errorf("WithContentType = (%+v, %v)", fl, err)
		}
	})

	t.Run("audit regressions: default rel=alternate, RFC 4287 XML MIME types, XHTML xml:lang", func(t *testing.T) {
		in := `<feed xmlns="http://www.w3.org/2005/Atom">
			<title>Atom</title>
			<link href="https://example.org/"/>
			<entry>
				<title>XML DTD</title>
				<content type="application/xml-dtd"><doc>x</doc></content>
			</entry>
			<entry>
				<title>XHTML xml:lang</title>
				<content type="xhtml"><div xmlns="http://www.w3.org/1999/xhtml"><p lang="fr" xml:lang="fr">Bonjour</p></div></content>
			</entry>
		</feed>`
		f, err := atom.NewParser().Parse(strings.NewReader(in))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if len(f.Links) != 1 || f.Links[0].Rel != "alternate" {
			t.Errorf("default link rel = %+v, want alternate", f.Links)
		}
		if f.Entries[0].Content.Value != "<doc>x</doc>" {
			t.Errorf("application/xml-dtd content = %q, want <doc>x</doc>", f.Entries[0].Content.Value)
		}
		if f.Entries[1].Content.Value != `<p lang="fr" xml:lang="fr">Bonjour</p>` {
			t.Errorf("XHTML xml:lang content = %q", f.Entries[1].Content.Value)
		}
	})
}
