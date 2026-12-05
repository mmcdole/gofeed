package shared

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	xpp "github.com/mmcdole/goxpp/v2"

	ext "github.com/mmcdole/gofeed/extensions"
)

func BenchmarkParseExtensionFragmentedText(b *testing.B) {
	for _, n := range []int{1000, 10000, 40000} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			doc := `<value xmlns="urn:example">` + strings.Repeat("a<![CDATA[b]]>", n) + `</value>`
			want := strings.Repeat("ab", n)
			b.ReportAllocs()
			b.SetBytes(int64(len(doc)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				p := NewXMLParser(strings.NewReader(doc))
				if _, err := FindRoot(p); err != nil {
					b.Fatal(err)
				}
				extensions, err := ParseExtension(ext.Extensions{}, p)
				if err != nil {
					b.Fatal(err)
				}
				if got := extensions["urn:example"]["value"][0].Value; got != want {
					b.Fatal("extension text was not preserved")
				}
			}
		})
	}
}

// parserOn returns a NewXMLParser positioned on the first StartTag with the
// given local name.
func parserOn(t *testing.T, doc, name string) *xpp.Parser {
	t.Helper()
	p := NewXMLParser(strings.NewReader(doc))
	for {
		tok, err := p.NextToken()
		if err != nil {
			t.Fatalf("positioning on <%s>: %v", name, err)
		}
		if tok == xpp.StartTag && p.Name() == name {
			return p
		}
		if tok == xpp.EndDocument {
			t.Fatalf("no <%s> element found", name)
		}
	}
}

func TestParseExtensionHTMLEntities(t *testing.T) {
	cases := []struct {
		name string
		text string
		want string
	}{
		{"named", "Caf&eacute;", "Café"},
		{"decimal", "Caf&#233;", "Café"},
		{"hexadecimal", "Caf&#xE9;", "Café"},
		{"escaped named", "Caf&amp;eacute;", "Caf&eacute;"},
		{"numeric ampersand", "Caf&#38;eacute;", "Caf&eacute;"},
		{"escaped numeric", "Caf&amp;#233;", "Caf&#233;"},
		{"CDATA", "<![CDATA[Caf&eacute;]]>", "Caf&eacute;"},
		{"mixed CDATA", "Caf<![CDATA[&eacute;]]> &eacute;", "Caf&eacute; é"},
		{"HTML names", "&copy; &euro; x&nbsp;y", "© € x\u00a0y"},
		{"unknown", "&notAnEntity;", "&notAnEntity;"},
		{"bare ampersand", "Rock & roll", "Rock & roll"},
		{"XML names", "&amp; &lt; &gt; &quot; &apos;", "& < > \" '"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			doc := `<value xmlns="urn:example">` + c.text + `</value>`
			p := parserOn(t, doc, "value")
			extensions, err := ParseExtension(ext.Extensions{}, p)
			if err != nil {
				t.Fatal(err)
			}
			if got := extensions["urn:example"]["value"][0].Value; got != c.want {
				t.Errorf("extension text = %q, want %q", got, c.want)
			}
		})
	}
}

func TestParseExtensionHTMLAttributesAndChildren(t *testing.T) {
	doc := `<value xmlns="urn:example" label="Caf&eacute;" literal="Caf&amp;eacute;">
		<child label="Zo&euml;">Zo&euml;</child>
	</value>`
	p := parserOn(t, doc, "value")
	extensions, err := ParseExtension(ext.Extensions{}, p)
	if err != nil {
		t.Fatal(err)
	}
	value := extensions["urn:example"]["value"][0]
	if got := value.Attrs["label"]; got != "Café" {
		t.Errorf("label = %q, want Café", got)
	}
	if got := value.Attrs["literal"]; got != "Caf&eacute;" {
		t.Errorf("literal = %q, want Caf&eacute;", got)
	}
	child := value.Children["child"][0]
	if child.Value != "Zoë" || child.Attrs["label"] != "Zoë" {
		t.Errorf("child = %+v, want decoded text and label", child)
	}
}

// Local xmlns:* declarations must not overwrite real attributes with the same
// local name (issue #405).
func TestParseExtensionXMLNSDoesNotClobberAttr(t *testing.T) {
	doc := `<rss><channel><item><type:content url="https://example.org/pic.jpg" type="image/jpeg" xmlns:type="http://search.yahoo.com/mrss/"/></item></channel></rss>`
	p := parserOn(t, doc, "content")
	extensions, err := ParseExtension(ext.Extensions{}, p)
	if err != nil {
		t.Fatal(err)
	}
	content := extensions["media"]["content"][0]
	if got := content.Attrs["type"]; got != "image/jpeg" {
		t.Errorf("Attrs[\"type\"] = %q, want image/jpeg", got)
	}
	if got := content.Attrs["url"]; got != "https://example.org/pic.jpg" {
		t.Errorf("Attrs[\"url\"] = %q, want https://example.org/pic.jpg", got)
	}
}

// Default xmlns="..." declarations must not leak into Extension.Attrs (issue #413).
func TestParseExtensionDefaultXMLNSSkipped(t *testing.T) {
	doc := `<rss><channel><item><foo xmlns="urn:example" id="1">val</foo></item></channel></rss>`
	p := parserOn(t, doc, "foo")
	extensions, err := ParseExtension(ext.Extensions{}, p)
	if err != nil {
		t.Fatal(err)
	}
	foo := extensions["urn:example"]["foo"][0]
	if _, leaked := foo.Attrs["xmlns"]; leaked {
		t.Errorf("default xmlns leaked into Attrs: %v", foo.Attrs)
	}
	if foo.Attrs["id"] != "1" || foo.Value != "val" {
		t.Errorf("unexpected foo: %+v", foo)
	}
}

// Deeply nested extension elements must fail with ErrMaxXMLDepth rather than
// overflowing the stack (issue #417).
func TestParseExtensionMaxDepth(t *testing.T) {
	depth := MaxXMLDepth + 10
	doc := `<rss><channel><item>` +
		`<x:n xmlns:x="urn:example">` +
		strings.Repeat(`<x:n>`, depth) +
		strings.Repeat(`</x:n>`, depth) +
		`</x:n></item></channel></rss>`
	p := parserOn(t, doc, "n")
	_, err := ParseExtension(ext.Extensions{}, p)
	if !errors.Is(err, ErrMaxXMLDepth) {
		t.Fatalf("err = %v, want ErrMaxXMLDepth", err)
	}
}

func TestIsExtension(t *testing.T) {
	doc := `<rss xmlns:itunes="http://www.itunes.com/DTDs/PodCast-1.0.dtd" xmlns:content="http://purl.org/rss/1.0/modules/content/">
		<channel>
			<title>t</title>
			<itunes:author>a</itunes:author>
			<content:encoded>c</content:encoded>
		</channel>
	</rss>`

	cases := []struct {
		element string
		want    bool
	}{
		{"title", false},  // no namespace
		{"author", true},  // iTunes namespace
		{"encoded", true}, // content namespace
	}
	for _, c := range cases {
		p := parserOn(t, doc, c.element)
		if got := IsExtension(p, ""); got != c.want {
			t.Errorf("IsExtension(<%s>) = %v, want %v", c.element, got, c.want)
		}
	}
}

func TestIsExtensionUsesResolvedNamespace(t *testing.T) {
	doc := `<rss xmlns:a="http://www.w3.org/2005/Atom"><channel><a:link/></channel></rss>`
	p := parserOn(t, doc, "link")

	if IsExtension(p, Atom10Namespace) {
		t.Error("Atom namespace should be native when the Atom parser supplies it")
	}
	if !IsExtension(p, "") {
		t.Error("Atom namespace should be an extension when the RSS parser supplies only its native namespace")
	}
}

func TestParseExtension(t *testing.T) {
	doc := `<rss xmlns:itunes="http://www.itunes.com/DTDs/PodCast-1.0.dtd">
		<channel>
			<itunes:owner>
				<itunes:name>Alice</itunes:name>
				<itunes:email>a@example.org</itunes:email>
			</itunes:owner>
			<itunes:category text="Tech"/>
			<itunes:category text="News"/>
		</channel>
	</rss>`

	p := NewXMLParser(strings.NewReader(doc))
	extensions := ext.Extensions{}
	for {
		tok, err := p.NextToken()
		if err != nil {
			t.Fatal(err)
		}
		if tok == xpp.EndDocument {
			break
		}
		if tok == xpp.StartTag && IsExtension(p, "") {
			extensions, err = ParseExtension(extensions, p)
			if err != nil {
				t.Fatal(err)
			}
		}
	}

	owner := extensions["itunes"]["owner"]
	if len(owner) != 1 {
		t.Fatalf("owner entries = %d, want 1", len(owner))
	}
	if got := owner[0].Children["name"][0].Value; got != "Alice" {
		t.Errorf("owner name = %q, want Alice", got)
	}
	if got := owner[0].Children["email"][0].Value; got != "a@example.org" {
		t.Errorf("owner email = %q, want a@example.org", got)
	}

	cats := extensions["itunes"]["category"]
	if len(cats) != 2 {
		t.Fatalf("category entries = %d, want 2 (same-name elements must append)", len(cats))
	}
	if cats[0].Attrs["text"] != "Tech" || cats[1].Attrs["text"] != "News" {
		t.Errorf("category attrs = %v, %v", cats[0].Attrs, cats[1].Attrs)
	}
	if cats[0].Name != "category" {
		t.Errorf("extension Name = %q, want category", cats[0].Name)
	}
}

func TestPrefixForNamespace(t *testing.T) {
	doc := `<rss xmlns:pod="http://www.itunes.com/DTDs/PodCast-1.0.dtd" xmlns:custom="http://example.org/ns" xmlns:a="http://www.w3.org/2005/Atom" xmlns:legacy="http://purl.org/atom/ns#">
		<channel><pod:author>a</pod:author><a:link/><legacy:link/></channel>
	</rss>`
	p := parserOn(t, doc, "author")

	// A canonical namespace URI maps to its canonical prefix, not the
	// prefix the feed used.
	if got := PrefixForNamespace("http://www.itunes.com/DTDs/PodCast-1.0.dtd", p); got != "itunes" {
		t.Errorf("canonical = %q, want itunes", got)
	}
	if got := PrefixForNamespace("http://www.itunes.com/dtds/podcast-1.0.dtd", p); got != "itunes" {
		t.Errorf("lowercase canonical = %q, want itunes", got)
	}
	// Whitespace-padded URIs map the same way.
	if got := PrefixForNamespace(" http://www.itunes.com/DTDs/PodCast-1.0.dtd ", p); got != "itunes" {
		t.Errorf("padded canonical = %q, want itunes", got)
	}
	// A feed-declared namespace maps to the feed's prefix.
	if got := PrefixForNamespace("http://example.org/ns", p); got != "custom" {
		t.Errorf("feed-declared = %q, want custom", got)
	}
	// An undeclared prefix comes through encoding/xml as the raw prefix in
	// Space; it maps to itself.
	if got := PrefixForNamespace("media", p); got != "media" {
		t.Errorf("undeclared = %q, want media", got)
	}
	atom := parserOn(t, doc, "link")
	if got := PrefixForNamespace(Atom10Namespace, atom); got != "atom" {
		t.Errorf("Atom canonical = %q, want atom", got)
	}
	if got := PrefixForNamespace(Atom03Namespace, atom); got != "atom03" {
		t.Errorf("Atom 0.3 canonical = %q, want atom03", got)
	}
	defaultOnly := parserOn(t, `<root><value xmlns="urn:example"/></root>`, "value")
	if got := PrefixForNamespace("urn:example", defaultOnly); got != "urn:example" {
		t.Errorf("default namespace = %q, want urn:example", got)
	}
}

// NewXMLParser must be non-strict (real feeds carry bare ampersands) and must
// convert declared non-UTF-8 encodings.
func TestNewXMLParserLeniencyAndCharset(t *testing.T) {
	p := parserOn(t, `<root>Fish & Chips</root>`, "root")
	text, err := p.NextText()
	if err != nil {
		t.Fatalf("bare ampersand should tokenize in non-strict mode: %v", err)
	}
	if !strings.Contains(text, "&") {
		t.Errorf("text = %q, want the ampersand preserved", text)
	}

	// 0xE9 is é in ISO-8859-1 and invalid UTF-8; parsing it proves the
	// charset reader is wired up.
	latin1 := `<?xml version="1.0" encoding="ISO-8859-1"?><root>caf` + "\xe9" + `</root>`
	p2 := parserOn(t, latin1, "root")
	text, err = p2.NextText()
	if err != nil {
		t.Fatal(err)
	}
	if text != "café" {
		t.Errorf("text = %q, want café", text)
	}
}
