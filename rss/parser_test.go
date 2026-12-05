package rss_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/mmcdole/gofeed/internal/testutil"
	"github.com/mmcdole/gofeed/rss"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/unicode"
)

func TestParser_Parse(t *testing.T) {
	testutil.RunFixtures(t, "../testdata/parser/rss/*.xml", (&rss.Parser{}).Parse)
}

func TestParser_Parse_CloudTruncated(t *testing.T) {
	// A stream that ends inside <cloud> must surface the underlying XML
	// error from the skip to the matching end tag.
	feed := `<rss version="2.0"><channel><cloud domain="x"><child>`
	fp := &rss.Parser{}
	_, err := fp.Parse(strings.NewReader(feed))
	assert.Error(t, err)
}

func TestParser_Parse_KnownForeignRootNamespace(t *testing.T) {
	// Only an unrecognized root default namespace is tolerated as RSS
	// core; a recognized extension namespace keeps its meaning, so this
	// channel stays foreign and is skipped.
	feed := `<rss version="2.0" xmlns="http://www.w3.org/2005/Atom"><channel><title>x</title></channel></rss>`
	f, err := (&rss.Parser{}).Parse(strings.NewReader(feed))
	require.NoError(t, err)
	require.NotNil(t, f)
	assert.Empty(t, f.Title)
}

func TestParser_Parse_UnknownRoot(t *testing.T) {
	// Neither <rss> nor <rdf>: the parse must fail rather than return an
	// empty feed.
	_, err := (&rss.Parser{}).Parse(strings.NewReader(`<foo><channel/></foo>`))
	assert.Error(t, err)
}

// Nested extension elements and <textInput><link> must resolve relative URLs
// against the in-scope xml:base (issue #404).
func TestParser_Parse_NestedExtensionAndTextInputXMLBase(t *testing.T) {
	feed := `<rss version="2.0" xmlns:media="http://search.yahoo.com/mrss/" xml:base="https://example.org/media/">
		<channel>
			<title>Videos</title>
			<textInput>
				<title>Search</title>
				<description>Find</description>
				<name>q</name>
				<link>search</link>
			</textInput>
			<item>
				<title>Clip</title>
				<media:group>
					<media:content url="clip.mp4" type="video/mp4"/>
				</media:group>
			</item>
		</channel>
	</rss>`

	f, err := (&rss.Parser{}).Parse(strings.NewReader(feed))
	require.NoError(t, err)
	require.NotNil(t, f.TextInput)
	assert.Equal(t, "https://example.org/media/search", f.TextInput.Link)
	require.Len(t, f.Items, 1)
	groups := f.Items[0].Extensions["media"]["group"]
	require.Len(t, groups, 1)
	contents := groups[0].Children["content"]
	require.Len(t, contents, 1)
	assert.Equal(t, "https://example.org/media/clip.mp4", contents[0].Attrs["url"])
}

// RSS 1.0/0.9 feeds that declare the RSS namespace on <channel> instead of
// <rdf:RDF> must still report Version "1.0" / "0.9" (issue #406).
func TestParser_Parse_RDFVersionOnChannel(t *testing.T) {
	for _, tc := range []struct {
		name string
		ns   string
		want string
	}{
		{"RSS 1.0", "http://purl.org/rss/1.0/", "1.0"},
		{"RSS 0.9", "http://my.netscape.com/rdf/simple/0.9/", "0.9"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			feed := `<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
				<channel xmlns="` + tc.ns + `" rdf:about="https://example.org/feed.rdf">
					<title>Example</title>
					<link>https://example.org/</link>
					<description>d</description>
				</channel>
				<item xmlns="` + tc.ns + `" rdf:about="https://example.org/1">
					<title>Item</title>
					<link>https://example.org/1</link>
				</item>
			</rdf:RDF>`

			f, err := (&rss.Parser{}).Parse(strings.NewReader(feed))
			require.NoError(t, err)
			assert.Equal(t, tc.want, f.Version)
			assert.Equal(t, "Example", f.Title)
			require.Len(t, f.Items, 1)
		})
	}
}

// XML comments and processing instructions inside text elements are not
// character data (XML 1.0 §2.5-2.6) and must be ignored without corrupting
// titles, dates, or GUIDs, while preserving comments inside CDATA (issue #398).
func TestParser_Parse_XMLCommentsInTextElements(t *testing.T) {
	feed := `<rss version="2.0"><channel>
		<title>My Blog<!-- v2 --></title>
		<link>https://example.org/</link>
		<description><![CDATA[<!-- keep in cdata --><p>News</p>]]></description>
		<item>
			<title>Post<?pi ignored?></title>
			<pubDate><!-- tz -->Mon, 02 Jan 2006 15:04:05 GMT</pubDate>
			<guid>https://example.org/1<!-- id --></guid>
		</item>
	</channel></rss>`

	f, err := (&rss.Parser{}).Parse(strings.NewReader(feed))
	require.NoError(t, err)
	assert.Equal(t, "My Blog", f.Title)
	assert.Equal(t, "<!-- keep in cdata --><p>News</p>", f.Description)
	require.Len(t, f.Items, 1)
	assert.Equal(t, "Post", f.Items[0].Title)
	assert.Equal(t, "Mon, 02 Jan 2006 15:04:05 GMT", f.Items[0].PubDate)
	require.NotNil(t, f.Items[0].PubDateParsed)
	assert.Equal(t, "2006-01-02T15:04:05Z", f.Items[0].PubDateParsed.UTC().Format("2006-01-02T15:04:05Z"))
	assert.Equal(t, "https://example.org/1", f.Items[0].GUID.Value)
}

// Standalone rss.Parser.Parse must handle UTF-16 and ISO-2022-JP feeds
// directly without going through gofeed.Parser (issue #285).
func TestParser_Parse_UTF16AndISO2022JP(t *testing.T) {
	utf16Raw, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes(
		[]byte(`<?xml version="1.0" encoding="UTF-16"?><rss version="2.0"><channel><title>Café 🚀</title></channel></rss>`),
	)
	require.NoError(t, err)
	f, err := (&rss.Parser{}).Parse(bytes.NewReader(utf16Raw))
	require.NoError(t, err)
	assert.Equal(t, "Café 🚀", f.Title)

	jpRaw, err := japanese.ISO2022JP.NewEncoder().Bytes(
		[]byte(`<?xml version="1.0" encoding="ISO-2022-JP"?><rss version="2.0"><channel><title>日本語</title></channel></rss>`),
	)
	require.NoError(t, err)
	f2, err := (&rss.Parser{}).Parse(bytes.NewReader(jpRaw))
	require.NoError(t, err)
	assert.Equal(t, "日本語", f2.Title)
}
