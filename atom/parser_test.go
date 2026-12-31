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

func TestParser_Atom10(t *testing.T) {
	t.Run("core fields, IRIs, timezone preservation, links, and relative xml:base", func(t *testing.T) {
		in := `<feed xmlns="http://www.w3.org/2005/Atom" xmlns:xh="http://www.w3.org/1999/xhtml" xml:lang="en">
			<title type="xhtml"><xh:div>Less: <xh:em>&lt;</xh:em></xh:div></title>
			<id>https://example.org/café/feed</id>
			<updated>2026-01-01T12:00:00+02:00</updated>
			<link href="/home"/>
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

		f, err := atom.Parse(strings.NewReader(in), atom.WithBaseURL("https://example.org/feeds/atom.xml"))
		if err != nil {
			t.Fatalf("Parse error: %v", err)
		}
		if f.Title != "Less: <em>&lt;</em>" || f.Language != "en" {
			t.Errorf("title/lang = %q / %q", f.Title, f.Language)
		}
		if f.ID != "https://example.org/café/feed" {
			t.Errorf("ID = %q", f.ID)
		}
		if len(f.Categories) != 1 || f.Categories[0].Scheme != "https://example.org/café/tags" {
			t.Errorf("categories = %+v", f.Categories)
		}
		_, off := f.Updated.Zone()
		if off != 2*3600 {
			t.Errorf("Updated offset = %d, want 7200", off)
		}
		// Default rel="alternate" per RFC 4287 §4.2.7.2.
		if len(f.Links) != 2 || f.Links[0].Href != "https://example.org/home" || f.Links[0].Rel != "alternate" || f.Links[1].Href != "https://example.org/hub" {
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
		if e0.Content.Value != `<p><a href="https://example.org/blog/post.html">Read</a><a id="top"></a></p>` {
			t.Errorf("e0 content = %q", e0.Content.Value)
		}
		if e1 := f.Entries[1]; e1.Language != "en" || e1.Content.Value != "%PDF-1.4\n" {
			t.Errorf("e1 lang/content = %q / %q", e1.Language, e1.Content.Value)
		}
	})

	t.Run("trailing-slash namespace, source, generator, foreign author child, and empty href", func(t *testing.T) {
		in := `<feed xmlns="http://www.w3.org/2005/Atom/" xmlns:foaf="http://xmlns.com/foaf/0.1/" xmlns:dc="http://purl.org/dc/elements/1.1/" xml:base="https://example.org/dir/">
			<title>Main</title>
			<subtitle type="html">&lt;a href="sub.html"&gt;Sub&lt;/a&gt;</subtitle>
			<rights>MIT</rights>
			<icon>/icon.png</icon>
			<logo>/logo.png</logo>
			<generator uri="/gen" version="1.2">Gen</generator>
			<link href=""/>
			<dc:publisher>Pub</dc:publisher>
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
				<dc:creator>EntryDC</dc:creator>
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
					<dc:subject>SrcExt</dc:subject>
				</source>
			</entry>
		</feed>`

		f, err := atom.NewParser().Parse(strings.NewReader(in))
		if err != nil {
			t.Fatalf("Parse error: %v", err)
		}
		if f.Title != "Main" || f.Subtitle != `<a href="https://example.org/dir/sub.html">Sub</a>` || f.Rights != "MIT" {
			t.Errorf("header = %+v", f)
		}
		if f.Icon != "https://example.org/icon.png" || f.Logo != "https://example.org/logo.png" || f.Generator.URI != "https://example.org/gen" {
			t.Errorf("icon/logo/gen = %q / %q / %+v", f.Icon, f.Logo, f.Generator)
		}
		if f.Extensions.Value("dc", "publisher") != "Pub" {
			t.Errorf("feed extensions = %+v", f.Extensions)
		}
		if len(f.Links) != 1 || f.Links[0].Href != "https://example.org/dir/" || f.Links[0].Rel != "alternate" {
			t.Errorf("empty href link = %+v", f.Links)
		}
		if len(f.Authors) != 1 || f.Authors[0].Name != "Real Author" || f.Authors[0].URI != "https://example.org/a" {
			t.Errorf("Authors = %+v", f.Authors)
		}
		e0 := f.Entries[0]
		if e0.Extensions.Value("dc", "creator") != "EntryDC" {
			t.Errorf("entry extensions = %+v", e0.Extensions)
		}
		if e0.Source == nil || e0.Source.Title != "Src" || len(e0.Source.Authors) != 1 || e0.Source.Extensions.Value("dc", "subject") != "SrcExt" {
			t.Errorf("Source = %+v", e0.Source)
		}
	})

	t.Run("nested file xml:base resolution and content src", func(t *testing.T) {
		in := `<feed xmlns="http://www.w3.org/2005/Atom" xml:base="https://example.com/feeds/feed.xml">
			<title>Base</title>
			<link href="post"/>
			<link href="?page=2"/>
			<entry xml:base="archive/entry.xml">
				<title>Nested</title>
				<link href="post"/>
				<summary type="html">&lt;a href="#part"&gt;Read&lt;/a&gt;</summary>
				<content type="image/png" src="img.png"/>
			</entry>
		</feed>`

		f, err := atom.NewParser().Parse(strings.NewReader(in))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if f.Links[0].Href != "https://example.com/feeds/post" || f.Links[1].Href != "https://example.com/feeds/feed.xml?page=2" {
			t.Errorf("feed links = %+v", f.Links)
		}
		e0 := f.Entries[0]
		if e0.Links[0].Href != "https://example.com/feeds/archive/post" {
			t.Errorf("entry link = %q", e0.Links[0].Href)
		}
		if e0.Summary != `<a href="https://example.com/feeds/archive/entry.xml#part">Read</a>` {
			t.Errorf("summary = %q", e0.Summary)
		}
		if e0.Content.Src != "https://example.com/feeds/archive/img.png" {
			t.Errorf("content src = %q", e0.Content.Src)
		}
	})
}

func TestParser_TextConstructsAndMediaTypes(t *testing.T) {
	in := `<feed xmlns="http://www.w3.org/2005/Atom" xml:base="https://example.org/dir/">
		<title>Constructs</title>
		<entry>
			<title>Indented base64 and binary summary</title>
			<summary type="image/png">iVBORw0KGgo=</summary>
			<content type="application/pdf">
				JVBE
				Ri0x
				LjQK
			</content>
		</entry>
		<entry>
			<title>Binary application summary and invalid base64 fallback</title>
			<summary type="application/pdf">JVBERi0xLjQK</summary>
			<content type="application/octet-stream">!!!not-base64!!!</content>
		</entry>
		<entry>
			<title>XML media types</title>
			<summary type="application/xml" mode="escaped">&lt;doc&gt;escaped&lt;/doc&gt;</summary>
			<content type="application/atom+xml"><entry xmlns="http://www.w3.org/2005/Atom"><link href="x"/></entry></content>
		</entry>
		<entry>
			<title>RFC 4287 XML DTD</title>
			<summary type="text/xml-external-parsed-entity"><part>p</part></summary>
			<content type="application/xml-dtd"><doc>x</doc></content>
		</entry>
		<entry>
			<title>XHTML xml:lang and escaped XHTML with xml:base</title>
			<summary type="application/xhtml+xml" mode="escaped">&lt;div xmlns="http://www.w3.org/1999/xhtml"&gt;&lt;a href="p.html"&gt;Go&lt;/a&gt;&lt;/div&gt;</summary>
			<content type="xhtml"><div xmlns="http://www.w3.org/1999/xhtml"><p lang="fr" xml:lang="fr">Bonjour</p></div></content>
		</entry>
		<entry>
			<title>Malformed MIME params, unknown type, and invalid mode=base64</title>
			<summary mode="base64">***bad***</summary>
			<content type="text/html; =broken">&lt;a href="a.html"&gt;link&lt;/a&gt;</content>
		</entry>
		<entry>
			<title>Unknown non-MIME type and malformed escaped XHTML fallback</title>
			<summary type="application/xhtml+xml" mode="escaped">&lt;a href="m.html"&gt;unclosed</summary>
			<content type="custom">Hello</content>
		</entry>
	</feed>`

	f, err := atom.NewParser().Parse(strings.NewReader(in))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(f.Entries) != 7 {
		t.Fatalf("len(Entries) = %d", len(f.Entries))
	}

	// Non-UTF-8 binary base64 (PNG) stays base64-encoded so Content/Summary strings
	// remain valid UTF-8 and JSON-safe; valid UTF-8 base64 payloads decode cleanly.
	if f.Entries[0].Summary != "iVBORw0KGgo=" || f.Entries[0].Content.Value != "%PDF-1.4\n" {
		t.Errorf("e0 = %+v", f.Entries[0])
	}
	if f.Entries[1].Summary != "%PDF-1.4\n" || f.Entries[1].Content.Value != "!!!not-base64!!!" {
		t.Errorf("e1 = %+v", f.Entries[1])
	}
	wantXML := `<entry xmlns="http://www.w3.org/2005/Atom"><link href="x"/></entry>`
	if f.Entries[2].Summary != "<doc>escaped</doc>" || f.Entries[2].Content.Value != wantXML {
		t.Errorf("e2 = %+v", f.Entries[2])
	}
	if f.Entries[3].Summary != `<part xmlns="http://www.w3.org/2005/Atom">p</part>` || f.Entries[3].Content.Value != `<doc xmlns="http://www.w3.org/2005/Atom">x</doc>` {
		t.Errorf("e3 = %+v", f.Entries[3])
	}
	if f.Entries[4].Summary != `<div xmlns="http://www.w3.org/1999/xhtml"><a href="https://example.org/dir/p.html">Go</a></div>` || f.Entries[4].Content.Value != `<p lang="fr" xml:lang="fr">Bonjour</p>` {
		t.Errorf("e4 = %+v", f.Entries[4])
	}
	if f.Entries[5].Summary != "***bad***" || f.Entries[5].Content.Value != `<a href="https://example.org/dir/a.html">link</a>` {
		t.Errorf("e5 = %+v", f.Entries[5])
	}
	if !strings.Contains(f.Entries[6].Summary, "https://example.org/dir/m.html") || f.Entries[6].Content.Value != "Hello" {
		t.Errorf("e6 = %+v", f.Entries[6])
	}
}

func TestParser_Atom03(t *testing.T) {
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
			<title>Escaped CDATA and created fallback</title>
			<created>2006-03-04T00:00:00Z</created>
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
		t.Errorf("dates: pub=%v upd=%v", e0.Published, e0.Updated)
	}
	if e0.Content.Value != "<p>Café &amp; Brot</p>" || e0.Summary != "Hello" {
		t.Errorf("escaped/base64: content=%q summary=%q", e0.Content.Value, e0.Summary)
	}
	if e0.Source == nil || e0.Source.Updated.Year() != 2005 {
		t.Errorf("source modified: %+v", e0.Source)
	}
	if len(e0.Authors) != 1 || len(e0.Contributors) != 1 || len(e0.Categories) != 1 {
		t.Errorf("entry metadata = %+v / %+v / %+v", e0.Authors, e0.Contributors, e0.Categories)
	}
	if f.Entries[1].Content.Value != "<p>Café &amp; Brot</p>" {
		t.Errorf("CDATA content = %q", f.Entries[1].Content.Value)
	}
}

func TestParser_CharsetsOptionsAndErrors(t *testing.T) {
	// UTF-16BE with BOM.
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

	// WithContentType decodes ISO-8859-1.
	latin := "<feed xmlns=\"http://www.w3.org/2005/Atom\"><title>Caf\xe9</title></feed>"
	fl, err := atom.NewParser().Parse(strings.NewReader(latin), atom.WithContentType("application/atom+xml; charset=ISO-8859-1"))
	if err != nil || fl.Title != "Café" {
		t.Errorf("WithContentType = (%+v, %v)", fl, err)
	}

	// WithDateParser + negative limit opt-out (-1 = unlimited, 0 = default).
	wantTime := time.Date(2026, 6, 7, 8, 9, 10, 0, time.UTC)
	p := atom.NewParser(
		atom.WithMaxDocumentSize(-1),
		atom.WithMaxDepth(-1),
		atom.WithDateParser(func(s string) (time.Time, error) {
			if s == "CUSTOM" {
				return wantTime, nil
			}
			return time.Time{}, errors.New("nope")
		}),
	)
	fd, err := p.Parse(strings.NewReader(`<feed xmlns="http://www.w3.org/2005/Atom"><updated>CUSTOM</updated><entry><updated>BAD</updated><content type="text/plain">Plain</content></entry></feed>`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !fd.Updated.Equal(wantTime) || !fd.Entries[0].Updated.IsZero() || fd.Entries[0].UpdatedRaw != "BAD" {
		t.Errorf("dates = %+v", fd)
	}

	// Wrong root element returns an atom-prefixed error.
	if _, err := atom.NewParser().Parse(strings.NewReader(`<rss version="2.0"/>`)); err == nil || !strings.Contains(err.Error(), "atom:") {
		t.Errorf("wrong root err = %v, want atom: error", err)
	}

	// Empty document fails cleanly.
	if _, err := atom.NewParser().Parse(strings.NewReader("")); err == nil {
		t.Error("expected error on empty input")
	}

	// MaxDepth exceeded in inline XHTML.
	deep := `<feed xmlns="http://www.w3.org/2005/Atom"><title>t</title><entry><content type="xhtml"><div xmlns="http://www.w3.org/1999/xhtml">` +
		strings.Repeat("<div>", 150) + "x" + strings.Repeat("</div>", 150) +
		`</div></content></entry></feed>`
	if _, err := atom.NewParser(atom.WithMaxDepth(64)).Parse(strings.NewReader(deep)); !errors.Is(err, atom.ErrMaxDepthExceeded) {
		t.Fatalf("err = %v, want atom.ErrMaxDepthExceeded", err)
	}

	// ErrDocumentTooLarge fires both on FindRoot and when </feed> lands in overflowing chunk.
	small := `<feed xmlns="http://www.w3.org/2005/Atom"><title>1234567890</title></feed>`
	if _, err := atom.NewParser(atom.WithMaxDocumentSize(int64(len(small) - 1))).Parse(strings.NewReader(small)); !errors.Is(err, atom.ErrDocumentTooLarge) {
		t.Errorf("oversized err = %v, want atom.ErrDocumentTooLarge", err)
	}
	if _, err := atom.NewParser(atom.WithMaxDocumentSize(5)).Parse(strings.NewReader(strings.Repeat(" ", 20) + small)); !errors.Is(err, atom.ErrDocumentTooLarge) {
		t.Errorf("oversized prolog err = %v, want atom.ErrDocumentTooLarge", err)
	}
}

func TestParse_NamespaceTolerance(t *testing.T) {
	cases := []struct {
		name    string
		xml     string
		wantVer string
	}{
		{
			name:    "lowercase atom namespace",
			xml:     `<feed xmlns="http://www.w3.org/2005/atom"><title>T</title><entry><title>E</title><author><name>A</name></author></entry></feed>`,
			wantVer: "1.0",
		},
		{
			name:    "https trailing slash atom namespace",
			xml:     `<feed xmlns="https://www.w3.org/2005/Atom/"><title>T</title><entry><title>E</title><author><name>A</name></author></entry></feed>`,
			wantVer: "1.0",
		},
		{
			name:    "https atom 0.3 namespace",
			xml:     `<feed xmlns="https://purl.org/atom/ns#"><title>T</title><entry><title>E</title><author><name>A</name></author></entry></feed>`,
			wantVer: "0.3",
		},
		{
			name:    "undeclared atom prefix",
			xml:     `<atom:feed><atom:title>T</atom:title><atom:entry><atom:title>E</atom:title><atom:author><atom:name>A</atom:name></atom:author></atom:entry></atom:feed>`,
			wantVer: "1.0",
		},
		{
			name:    "bogus default namespace on feed",
			xml:     `<feed xmlns="http://example.org/custom-atom"><title>T</title><entry><title>E</title><author><name>A</name></author></entry></feed>`,
			wantVer: "1.0",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, err := atom.Parse(strings.NewReader(tc.xml))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if f.Version != tc.wantVer || f.Title != "T" || len(f.Entries) != 1 || f.Entries[0].Title != "E" || len(f.Entries[0].Authors) != 1 || f.Entries[0].Authors[0].Name != "A" {
				t.Errorf("got %+v", f)
			}
		})
	}
}

func TestParse_AuditHardening(t *testing.T) {
	// Parse(nil) must return an error instead of panicking.
	if _, err := atom.Parse(nil); err == nil || !strings.Contains(err.Error(), "atom:") {
		t.Errorf("Parse(nil) err = %v, want atom: error", err)
	}

	// RFC 4287 §4.2.6 & §4.2.2.2: atom:id and category/@scheme must not be resolved against BaseURL.
	// Also verifies negative link length, namespaced version attr ignored, empty <source/> -> nil,
	// non-empty <source> inherits Language, and Atom 1.0 vs 0.3 precedence + empty-duplicate preservation.
	in := `<feed xmlns="http://www.w3.org/2005/Atom" xmlns:ext="urn:ext" ext:version="9" xml:lang="en">
		<id>feed-1</id>
		<title>Good Title</title>
		<title></title>
		<subtitle>Atom 1.0 Sub</subtitle>
		<tagline>Atom 0.3 Tag</tagline>
		<rights>Atom 1.0 Rights</rights>
		<copyright>Atom 0.3 Copy</copyright>
		<updated>2026-05-01T00:00:00Z</updated>
		<modified>2020-01-01T00:00:00Z</modified>
		<category term="go" scheme="tags"/>
		<link href="file.bin" length="-42"/>
		<entry>
			<id>post-42</id>
			<published>2026-05-02T00:00:00Z</published>
			<issued>2020-01-02T00:00:00Z</issued>
			<issued></issued>
			<created>2019-01-01T00:00:00Z</created>
			<source/>
			<content type="application/vnd.acme.xhtml">SGVsbG8=</content>
		</entry>
		<entry>
			<id>post-43</id>
			<source><title>Origin</title></source>
		</entry>
	</feed>`
	f, err := atom.Parse(strings.NewReader(in), atom.WithBaseURL("https://example.org/feeds/atom.xml"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if f.Version != "1.0" {
		t.Errorf("Version = %q, want 1.0", f.Version)
	}
	if f.ID != "feed-1" || f.Entries[0].ID != "post-42" {
		t.Errorf("IDs mutated: feed=%q entry=%q", f.ID, f.Entries[0].ID)
	}
	if len(f.Categories) != 1 || f.Categories[0].Scheme != "tags" {
		t.Errorf("category scheme mutated: %+v", f.Categories)
	}
	if f.Title != "Good Title" || f.Subtitle != "Atom 1.0 Sub" || f.Rights != "Atom 1.0 Rights" || f.UpdatedRaw != "2026-05-01T00:00:00Z" {
		t.Errorf("precedence/clobbering failed: %+v", f)
	}
	if f.Links[0].Length != 0 {
		t.Errorf("negative link length = %d, want 0", f.Links[0].Length)
	}
	if f.Entries[0].PublishedRaw != "2026-05-02T00:00:00Z" {
		t.Errorf("published clobbered: %q", f.Entries[0].PublishedRaw)
	}
	if f.Entries[0].Source != nil {
		t.Errorf("empty <source/> should produce nil, got %+v", f.Entries[0].Source)
	}
	if f.Entries[0].Content.Value != "Hello" {
		t.Errorf("application/vnd.acme.xhtml = %q, want Base64-decoded Hello", f.Entries[0].Content.Value)
	}
	if f.Entries[1].Source == nil || f.Entries[1].Source.Language != "en" || f.Entries[1].Source.Title != "Origin" {
		t.Errorf("non-empty source = %+v", f.Entries[1].Source)
	}

	// Atom 0.3 escaped/base64 HTML and XHTML resolve relative URLs against xml:base
	// without spinning up an XML sub-cursor.
	escaped := `<feed xmlns="http://purl.org/atom/ns#" xml:base="https://example.org/a/">
		<entry>
			<content type="application/xhtml+xml" mode="escaped">&lt;p&gt;A&lt;/p&gt;&lt;a href="x.html"&gt;B&lt;/a&gt;</content>
		</entry>
		<entry>
			<summary type="text/html" mode="base64">PGEgaHJlZj0iaS5odG1sIj5IaTwvYT4=</summary>
			<content type="application/xhtml+xml" mode="base64">PGRpdiB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMTk5OS94aHRtbCI+PGEgaHJlZj0iai5odG1sIj5YPC9hPjwvZGl2Pg==</content>
		</entry>
	</feed>`
	ef, err := atom.Parse(strings.NewReader(escaped))
	if err != nil {
		t.Fatalf("Parse escaped: %v", err)
	}
	if ef.Entries[0].Content.Value != `<p>A</p><a href="https://example.org/a/x.html">B</a>` {
		t.Errorf("escaped XHTML xml:base = %q", ef.Entries[0].Content.Value)
	}
	if ef.Entries[1].Summary != `<a href="https://example.org/a/i.html">Hi</a>` {
		t.Errorf("base64 HTML xml:base = %q", ef.Entries[1].Summary)
	}
	if ef.Entries[1].Content.Value != `<div xmlns="http://www.w3.org/1999/xhtml"><a href="https://example.org/a/j.html">X</a></div>` {
		t.Errorf("base64 XHTML xml:base = %q", ef.Entries[1].Content.Value)
	}

	// HTTPS XHTML namespace on <div> wrapper still unwraps cleanly.
	hf, err := atom.ParseString(`<feed xmlns="http://www.w3.org/2005/Atom"><entry><content type="xhtml"><div xmlns="https://www.w3.org/1999/xhtml"><p>HTTPS</p></div></content></entry></feed>`)
	if err != nil || hf.Entries[0].Content.Value != "<p>HTTPS</p>" {
		t.Errorf("HTTPS XHTML unwrap = (%+v, %v)", hf, err)
	}
}

func TestParseSrcsetXMLBase(t *testing.T) {
	const in = `<feed xmlns="http://www.w3.org/2005/Atom" xml:base="https://example.org/blog/">
		<entry>
			<summary type="html">&lt;img src="a.png" srcset="a.png 1x, a-2x.png 2x"&gt;</summary>
			<content type="xhtml"><div xmlns="http://www.w3.org/1999/xhtml"><picture><source srcset="a.webp" type="image/webp"/><img src="a.png"/></picture></div></content>
		</entry>
	</feed>`
	f, err := atom.ParseString(in)
	if err != nil {
		t.Fatalf("ParseString: %v", err)
	}
	e := f.Entries[0]
	if want := `<img src="https://example.org/blog/a.png" srcset="https://example.org/blog/a.png 1x, https://example.org/blog/a-2x.png 2x"/>`; e.Summary != want {
		t.Errorf("HTML srcset = %q, want %q", e.Summary, want)
	}
	if want := `<picture><source srcset="https://example.org/blog/a.webp" type="image/webp"><img src="https://example.org/blog/a.png"></picture>`; e.Content.Value != want {
		t.Errorf("XHTML srcset = %q, want %q", e.Content.Value, want)
	}
}

func TestInlineTextContentSpace(t *testing.T) {
	const feed = `<feed xmlns="http://www.w3.org/2005/Atom" xml:space="preserve">`
	tests := []struct {
		name, input, want string
	}{
		{"content", `<feed><entry><content type="text/csv" xml:space="preserve"> 042,17&#13;&#10;042,21 </content></entry></feed>`, " 042,17\r\n042,21 "},
		{"entry", `<feed><entry xml:space="preserve"><content type="TEXT/PLAIN; charset=utf-8"> <![CDATA[ a ]]>&amp;b&#9;</content></entry></feed>`, "  a &b\t"},
		{"feed", feed + `<entry><content type="text/tab-separated-values">&#9;A&#9;</content></entry></feed>`, "\tA\t"},
		{"whitespace only", feed + `<entry><content type="text/plain">  </content></entry></feed>`, "  "},
		{"content reset", feed + `<entry><content xml:space="default" type="text/plain"> a </content></entry></feed>`, "a"},
		{"unqualified attribute", `<feed><entry><content type="text/plain" space="preserve"> a </content></entry></feed>`, "a"},
		{"ordinary text", feed + `<entry><content type="text"> a </content></entry></feed>`, "a"},
		{"html", feed + `<entry><content type="text/html"> &lt;b&gt;x&lt;/b&gt; </content></entry></feed>`, "<b>x</b>"},
		{"xml", feed + `<entry><content type="text/xml"> a </content></entry></feed>`, "a"},
		{"external", feed + `<entry><content type="text/csv" src="data.csv"> a </content></entry></feed>`, "a"},
		{"Atom 0.3", `<feed xmlns="http://purl.org/atom/ns#" xml:space="preserve"><entry><content type="text/plain"> a </content></entry></feed>`, "a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := atom.Parse(strings.NewReader(tt.input))
			if err != nil {
				t.Fatal(err)
			}
			if got := f.Entries[0].Content.Value; got != tt.want {
				t.Errorf("content = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestContentSpaceScope(t *testing.T) {
	in := `<feed xmlns="http://www.w3.org/2005/Atom" xml:space="preserve" xml:lang="en" xml:base="https://example.org/">
		<entry xml:space="default" xml:lang="fr" xml:base="fr/">
			<summary type="html">&lt;img srcset="a.png 1x"&gt;</summary>
			<content type="text/plain"> first </content>
		</entry>
		<entry xml:space="default"><content type="text/plain" xml:space="preserve"> second </content></entry>
		<entry>
			<title> title </title>
			<link href="post"/>
			<summary type="text/plain"> summary </summary>
			<content type="text/plain"> third </content>
		</entry>
	</feed>`
	f, err := atom.Parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Entries) != 3 {
		t.Fatalf("got %d entries, want 3", len(f.Entries))
	}
	for i, want := range []string{"first", " second ", " third "} {
		if got := f.Entries[i].Content.Value; got != want {
			t.Errorf("entry %d content = %q, want %q", i, got, want)
		}
	}
	if e := f.Entries[0]; e.Language != "fr" || e.Summary != `<img srcset="https://example.org/fr/a.png 1x"/>` {
		t.Errorf("nested language = %q, summary = %q", e.Language, e.Summary)
	}
	if e := f.Entries[2]; e.Language != "en" || len(e.Links) != 1 || e.Links[0].Href != "https://example.org/post" {
		t.Errorf("restored language = %q, links = %+v", e.Language, e.Links)
	}
	if e := f.Entries[2]; e.Title != "title" || e.Summary != "summary" {
		t.Errorf("title = %q, summary = %q", e.Title, e.Summary)
	}
}
