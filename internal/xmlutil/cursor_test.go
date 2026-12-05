package xmlutil

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

func TestCursor_BaseURLAndXMLLang(t *testing.T) {
	docBase, _ := url.Parse("https://example.org/feeds/atom.xml")
	xmlDoc := `<feed xml:lang="en">
		<link href="/home"/>
		<entry xml:base="/blog/" xml:lang="fr">
			<link href="post.html"/>
			<content xml:base="2026/">body</content>
		</entry>
		<entry>
			<link href="other.html"/>
		</entry>
	</feed>`

	c := NewCursor(strings.NewReader(xmlDoc), CursorConfig{BaseURL: docBase, MaxDepth: DefaultMaxDepth})
	if err := c.FindRoot(); err != nil {
		t.Fatal(err)
	}
	if c.Lang() != "en" {
		t.Errorf("root lang = %q, want en", c.Lang())
	}
	if c.XMLBase() != nil {
		t.Errorf("root XMLBase = %v, want nil (only docBase set)", c.XMLBase())
	}
	if c.BaseURL().String() != "https://example.org/feeds/atom.xml" {
		t.Errorf("root BaseURL = %v", c.BaseURL())
	}

	var links []string
	var langs []string
	var contentXMLBase string
	err := c.ForEachChild(func(name string) error {
		switch name {
		case "link":
			links = append(links, c.AttrURI("href"))
			return c.Skip()
		case "entry":
			langs = append(langs, c.Lang())
			return c.ForEachChild(func(child string) error {
				switch child {
				case "link":
					links = append(links, c.AttrURI("href"))
					return c.Skip()
				case "content":
					if b := c.XMLBase(); b != nil {
						contentXMLBase = b.String()
					}
					_, err := c.ReadText()
					return err
				default:
					return c.Skip()
				}
			})
		default:
			return c.Skip()
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	wantLinks := []string{
		"https://example.org/home",
		"https://example.org/blog/post.html",
		"https://example.org/feeds/other.html",
	}
	if strings.Join(links, ",") != strings.Join(wantLinks, ",") {
		t.Errorf("links = %v, want %v", links, wantLinks)
	}
	if strings.Join(langs, ",") != "fr,en" {
		t.Errorf("langs = %v, want [fr en]", langs)
	}
	if contentXMLBase != "https://example.org/blog/2026/" {
		t.Errorf("content XMLBase = %q, want https://example.org/blog/2026/", contentXMLBase)
	}
}

func TestCursor_ReadTextAndReadMarkup(t *testing.T) {
	xmlDoc := `<root>
		<plain>Hello<!-- ignored --> &amp; <![CDATA[a < b]]> <?pi x?></plain>
		<escaped>&lt;p&gt;Hello &amp; world&lt;/p&gt;</escaped>
		<inline>Hello <b>world</b> &amp; <a href="p.html">link</a><br/></inline>
	</root>`

	c := NewCursor(strings.NewReader(xmlDoc), CursorConfig{MaxDepth: DefaultMaxDepth})
	if err := c.FindRoot(); err != nil {
		t.Fatal(err)
	}
	var plain, escaped, inline string
	err := c.ForEachChild(func(name string) error {
		var err error
		switch name {
		case "plain":
			plain, err = c.ReadText()
		case "escaped":
			escaped, err = c.ReadMarkup()
		case "inline":
			inline, err = c.ReadMarkup()
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if plain != "Hello & a < b" {
		t.Errorf("plain = %q, want %q", plain, "Hello & a < b")
	}
	if escaped != "<p>Hello & world</p>" {
		t.Errorf("escaped = %q, want %q", escaped, "<p>Hello & world</p>")
	}
	if inline != `Hello <b>world</b> &amp; <a href="p.html">link</a><br>` {
		t.Errorf("inline = %q", inline)
	}
}

func TestCursor_ReadExtensionAndMaxDepth(t *testing.T) {
	xmlDoc := `<root xmlns:pod="http://www.itunes.com/dtds/podcast-1.0.dtd">
		<pod:image href="cover.jpg"/>
		<foo xmlns="urn:custom" id="1">val</foo>
		<dc:creator>Undeclared Prefix</dc:creator>
	</root>`

	docBase, _ := url.Parse("https://example.org/feed.xml")
	c := NewCursor(strings.NewReader(xmlDoc), CursorConfig{BaseURL: docBase, MaxDepth: DefaultMaxDepth})
	if err := c.FindRoot(); err != nil {
		t.Fatal(err)
	}
	var got []string
	err := c.ForEachChild(func(name string) error {
		el, err := c.ReadExtension()
		if err != nil {
			return err
		}
		if _, leaked := el.Attr("xmlns"); leaked {
			t.Errorf("xmlns leaked into %+v", el)
		}
		got = append(got, el.Space+"|"+el.Prefix+"|"+el.Name+"|"+el.Value+"|"+el.AttrValue("href"))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"http://www.itunes.com/dtds/podcast-1.0.dtd|pod|image||https://example.org/cover.jpg",
		"urn:custom||foo|val|",
		"|dc|creator|Undeclared Prefix|",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("extensions:\ngot:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// MaxDepth enforcement on nested elements.
	deep := strings.Repeat("<a>", 20) + "x" + strings.Repeat("</a>", 20)
	c2 := NewCursor(strings.NewReader(deep), CursorConfig{MaxDepth: 10})
	if err := c2.FindRoot(); err != nil {
		t.Fatal(err)
	}
	if err := c2.Skip(); !errors.Is(err, ErrMaxDepthExceeded) {
		t.Fatalf("err = %v, want ErrMaxDepthExceeded", err)
	}
}

func TestParseNameAddress(t *testing.T) {
	tests := []struct {
		in, name, addr string
	}{
		{"Jane Doe <jane@example.com>", "Jane Doe", "jane@example.com"},
		{`"Doe, Jane" <jane@example.com>`, "Doe, Jane", "jane@example.com"},
		{"jane@example.com (Jane Doe)", "Jane Doe", "jane@example.com"},
		{"Jane Doe (jane@example.com)", "Jane Doe", "jane@example.com"},
		{"jane@example.com", "", "jane@example.com"},
		{"Just A Name", "Just A Name", ""},
	}
	for _, tc := range tests {
		n, a := ParseNameAddress(tc.in)
		if n != tc.name || a != tc.addr {
			t.Errorf("ParseNameAddress(%q) = (%q, %q), want (%q, %q)", tc.in, n, a, tc.name, tc.addr)
		}
	}
}
