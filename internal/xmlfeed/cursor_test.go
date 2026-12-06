package xmlfeed

import (
	"bytes"
	"encoding/xml"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/mmcdole/gofeed/v2/internal/feed"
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

	c := NewCursor(strings.NewReader(xmlDoc), CursorConfig{BaseURL: docBase, MaxDepth: feed.DefaultMaxDepth})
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

func TestCursor_RelativeXMLBaseWithoutDocBase(t *testing.T) {
	// Per RFC 3986 §5.1, a relative xml:base without an absolute document base
	// must not synthesize a spurious leading "/".
	c := NewCursor(strings.NewReader(`<feed xml:base="sub/"><link href="post.html"/></feed>`), CursorConfig{})
	if err := c.FindRoot(); err != nil {
		t.Fatal(err)
	}
	if c.XMLBase() != nil {
		t.Fatalf("XMLBase = %v, want nil for relative xml:base without docBase", c.XMLBase())
	}
	var href string
	if err := c.ForEachChild(func(name string) error {
		href = c.AttrURI("href")
		return nil // Also exercises ForEachChild auto-skip!
	}); err != nil {
		t.Fatal(err)
	}
	if href != "post.html" {
		t.Errorf("href = %q, want post.html", href)
	}
}

func TestCursor_ForEachChildAutoSkipAndDepthZeroGuards(t *testing.T) {
	c := NewCursor(strings.NewReader(`<root><a/><b id="1"><nested/></b><c>ok</c></root>`), CursorConfig{})
	// Calling Skip/ReadText before FindRoot (depth == 0) must be safe no-ops.
	if err := c.Skip(); err != nil {
		t.Fatalf("Skip at depth 0: %v", err)
	}
	if s, err := c.ReadText(); err != nil || s != "" {
		t.Fatalf("ReadText at depth 0 = (%q, %v)", s, err)
	}
	if err := c.FindRoot(); err != nil {
		t.Fatal(err)
	}
	var seen []string
	if err := c.ForEachChild(func(name string) error {
		seen = append(seen, name)
		// Intentionally do not consume child; ForEachChild must auto-skip.
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(seen, ",") != "a,b,c" {
		t.Errorf("seen = %v, want [a b c]", seen)
	}
}

func TestCursor_ReadTextAndReadMarkup(t *testing.T) {
	xmlDoc := `<root>
		<plain>Hello<!-- ignored --> &amp; <![CDATA[a < b]]> <?pi x?></plain>
		<escaped>&lt;p&gt;Hello &amp; world&lt;/p&gt;</escaped>
		<inline>Hello <b>world</b> &amp; <a href="p.html">link</a><br/></inline>
		<rawtext><style>p &gt; a { color: red; }</style><script>if (a &lt; b &amp;&amp; c &gt; d) {}</script></rawtext>
	</root>`

	c := NewCursor(strings.NewReader(xmlDoc), CursorConfig{MaxDepth: feed.DefaultMaxDepth})
	if err := c.FindRoot(); err != nil {
		t.Fatal(err)
	}
	var plain, escaped, inline, rawtext string
	err := c.ForEachChild(func(name string) error {
		var err error
		switch name {
		case "plain":
			plain, err = c.ReadText()
		case "escaped":
			escaped, err = c.ReadMarkup()
		case "inline":
			inline, err = c.ReadMarkup()
		case "rawtext":
			rawtext, err = c.ReadMarkup()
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
	wantRaw := `<style>p > a { color: red; }</style><script>if (a < b && c > d) {}</script>`
	if rawtext != wantRaw {
		t.Errorf("rawtext:\ngot:  %s\nwant: %s", rawtext, wantRaw)
	}
}

func TestCursor_ReadXHTMLPreservesPrefixedAttrsAndResolvesXLink(t *testing.T) {
	in := `<content xml:base="https://example.org/blog/" xmlns:xlink="http://www.w3.org/1999/xlink"><div xmlns="http://www.w3.org/1999/xhtml"><svg><use xlink:href="icons.svg#i"/></svg><style>a > b {}</style></div></content>`
	c := NewCursor(strings.NewReader(in), CursorConfig{MaxDepth: feed.DefaultMaxDepth})
	if err := c.FindRoot(); err != nil {
		t.Fatal(err)
	}
	got, err := c.ReadXHTML()
	if err != nil {
		t.Fatal(err)
	}
	want := `<svg><use xlink:href="https://example.org/blog/icons.svg#i"></use></svg><style>a > b {}</style>`
	if got != want {
		t.Errorf("ReadXHTML:\ngot:  %s\nwant: %s", got, want)
	}

	// Verify streaming ReadXHTML handles multi-sibling, text+div, and nested xml:base.
	cases := []struct {
		in   string
		want string
	}{
		{
			`<content><div id="a">Hi</div><p>More</p></content>`,
			`<div id="a">Hi</div><p>More</p>`,
		},
		{
			`<content><div>Hi</div>   text</content>`,
			`<div>Hi</div>   text`,
		},
		{
			`<content>text<div>Hi</div></content>`,
			`text<div>Hi</div>`,
		},
		{
			`<content xml:base="https://example.org/a/"><div xml:base="b/"><a href="x.html">Go</a></div></content>`,
			`<a href="https://example.org/a/b/x.html">Go</a>`,
		},
	}
	for _, tc := range cases {
		cc := NewCursor(strings.NewReader(tc.in), CursorConfig{MaxDepth: feed.DefaultMaxDepth})
		if err := cc.FindRoot(); err != nil {
			t.Fatal(err)
		}
		got, err := cc.ReadXHTML()
		if err != nil {
			t.Fatalf("ReadXHTML(%s): %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("ReadXHTML(%s) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCursor_ReadExtensionSchemePreservedAndMaxDepth(t *testing.T) {
	xmlDoc := `<root xmlns:pod="http://www.itunes.com/dtds/podcast-1.0.dtd" xmlns:media="http://search.yahoo.com/mrss/">
		<pod:image href="cover.jpg"/>
		<media:category scheme="music">Music</media:category>
		<foo xmlns="urn:custom" id="1">val</foo>
		<dc:creator>Undeclared Prefix</dc:creator>
	</root>`

	docBase := feed.ParseBaseURL("https://example.org/feed.xml")
	c := NewCursor(strings.NewReader(xmlDoc), CursorConfig{BaseURL: docBase, MaxDepth: feed.DefaultMaxDepth})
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
		got = append(got, el.Space+"|"+el.Prefix+"|"+el.Name+"|"+el.Value+"|"+el.AttrValue("href")+"|"+el.AttrValue("scheme"))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"http://www.itunes.com/dtds/podcast-1.0.dtd|pod|image||https://example.org/cover.jpg|",
		"http://search.yahoo.com/mrss/|media|category|Music||music",
		"urn:custom||foo|val||",
		"|dc|creator|Undeclared Prefix||",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("extensions:\ngot:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// MaxDepth enforcement on nested elements leaves cursor depth consistent.
	deep := strings.Repeat("<a>", 20) + "x" + strings.Repeat("</a>", 20)
	c2 := NewCursor(strings.NewReader(deep), CursorConfig{MaxDepth: 10})
	if err := c2.FindRoot(); err != nil {
		t.Fatal(err)
	}
	if err := c2.Skip(); !errors.Is(err, feed.ErrMaxDepthExceeded) {
		t.Fatalf("err = %v, want ErrMaxDepthExceeded", err)
	}
	if c2.depth != 10 {
		t.Errorf("depth after ErrMaxDepthExceeded = %d, want 10", c2.depth)
	}
}

func TestCursor_ReadXMLMarkupSelfContainedNamespaces(t *testing.T) {
	// Inherited xmlns:svg and xmlns:xlink from outer element must be emitted
	// so the extracted XML fragment is self-contained and well-formed.
	in := `<feed xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:svg="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink">` +
		`<content><svg:svg><svg:rect xlink:href="https://example.org"/><link href="x"/></svg:svg></content>` +
		`</feed>`
	c := NewCursor(strings.NewReader(in), CursorConfig{MaxDepth: feed.DefaultMaxDepth})
	if err := c.FindRoot(); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := c.ForEachChild(func(name string) error {
		var err error
		got, err = c.ReadXMLMarkup()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	want := `<svg:svg xmlns:svg="http://www.w3.org/2000/svg"><svg:rect xmlns:xlink="http://www.w3.org/1999/xlink" xlink:href="https://example.org"/><link href="x"/></svg:svg>`
	if got != want {
		t.Errorf("ReadXMLMarkup:\ngot:  %s\nwant: %s", got, want)
	}
	// Unused feed-level xmlns:dc must not leak into the fragment.
	if strings.Contains(got, "dc") {
		t.Errorf("unused xmlns:dc leaked into fragment: %s", got)
	}
	// Fragment must parse cleanly with strict encoding/xml.
	dec := xml.NewDecoder(strings.NewReader(got))
	for {
		if _, err := dec.Token(); err != nil {
			if err.Error() == "EOF" {
				break
			}
			t.Fatalf("extracted XML is not well-formed: %v\n%s", err, got)
		}
	}

	// Attribute whose URI is also bound as default xmlns must retain its prefix,
	// and undeclared attribute prefixes must be preserved rather than dropped.
	in2 := `<content xmlns:ex="urn:x" xmlns="urn:x"><a ex:k="v" foo:bar="1"/></content>`
	c2 := NewCursor(strings.NewReader(in2), CursorConfig{MaxDepth: feed.DefaultMaxDepth})
	if err := c2.FindRoot(); err != nil {
		t.Fatal(err)
	}
	got2, err := c2.ReadXMLMarkup()
	if err != nil {
		t.Fatal(err)
	}
	want2 := `<a xmlns="urn:x" xmlns:ex="urn:x" ex:k="v" foo:bar="1"/>`
	if got2 != want2 {
		t.Errorf("ReadXMLMarkup shadowed/undeclared attr:\ngot:  %s\nwant: %s", got2, want2)
	}

	// Empty url="" on extension must stay "" (not resolve to BaseURL), and empty xml:base="" without docBase must keep XMLBase nil.
	extDoc := `<root xml:base=""><media:thumbnail xmlns:media="http://search.yahoo.com/mrss/" url=""/></root>`
	c3 := NewCursor(bytes.NewReader([]byte(extDoc)), CursorConfig{BaseURL: feed.ParseBaseURL("https://example.org/feed.xml")})
	if err := c3.FindRoot(); err != nil {
		t.Fatal(err)
	}
	err = c3.ForEachChild(func(name string) error {
		el, err := c3.ReadExtension()
		if err != nil {
			return err
		}
		if el.AttrValue("url") != "" {
			t.Errorf("empty ext url resolved to %q, want empty", el.AttrValue("url"))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	c4 := NewCursor(strings.NewReader(`<root xml:base=""/>`), CursorConfig{})
	if err := c4.FindRoot(); err != nil {
		t.Fatal(err)
	}
	if c4.XMLBase() != nil {
		t.Errorf("empty xml:base with nil docBase should keep XMLBase nil, got %v", c4.XMLBase())
	}
}
