package gofeed_test

import (
	jsonEncoding "encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/mmcdole/gofeed"
	"github.com/mmcdole/gofeed/atom"
	"github.com/mmcdole/gofeed/internal/testutil"
	"github.com/mmcdole/gofeed/json"
	"github.com/mmcdole/gofeed/rss"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultRSSTranslator_Translate(t *testing.T) {
	testutil.RunFixtures(t, "testdata/translator/rss/*.xml", func(r io.Reader) (*gofeed.Feed, error) {
		source, err := (&rss.Parser{}).Parse(r)
		if err != nil {
			return nil, err
		}
		return (&gofeed.DefaultRSSTranslator{}).Translate(source)
	})
}

func TestDefaultRSSTranslator_Translate_WrongType(t *testing.T) {
	translator := &gofeed.DefaultRSSTranslator{}
	af, err := translator.Translate("wrong type")
	assert.Nil(t, af)
	assert.NotNil(t, err)
}

func TestDefaultAtomTranslator_Translate(t *testing.T) {
	testutil.RunFixtures(t, "testdata/translator/atom/*.xml", func(r io.Reader) (*gofeed.Feed, error) {
		source, err := (&atom.Parser{}).Parse(r)
		if err != nil {
			return nil, err
		}
		return (&gofeed.DefaultAtomTranslator{}).Translate(source)
	})
}

func TestDefaultAtomTranslator_Translate_WrongType(t *testing.T) {
	translator := &gofeed.DefaultAtomTranslator{}
	af, err := translator.Translate("wrong type")
	assert.Nil(t, af)
	assert.NotNil(t, err)
}

func TestDefaultJSONTranslator_Translate(t *testing.T) {
	testutil.RunFixtures(t, "testdata/translator/json/*.json", func(r io.Reader) (*gofeed.Feed, error) {
		source, err := (&json.Parser{}).Parse(r)
		if err != nil {
			return nil, err
		}
		return (&gofeed.DefaultJSONTranslator{}).Translate(source)
	})
}

func TestDefaultJSONTranslator_Translate_WrongType(t *testing.T) {
	translator := &gofeed.DefaultJSONTranslator{}
	af, err := translator.Translate("wrong type")
	assert.Nil(t, af)
	assert.NotNil(t, err)
}

// A JSON Feed attachment's size_in_bytes maps to the universal Enclosure.Length
// (bytes), not its duration.
func TestJSONAttachmentEnclosureLength(t *testing.T) {
	in := `{"version":"https://jsonfeed.org/version/1","title":"t","items":[{"id":"a","attachments":[{"url":"u","mime_type":"audio/mpeg","size_in_bytes":5000000,"duration_in_seconds":3600}]}]}`
	feed, err := gofeed.NewParser().ParseString(in)
	if err != nil {
		t.Fatal(err)
	}
	require.NotNil(t, feed)
	require.Len(t, feed.Items, 1)
	require.NotNil(t, feed.Items[0])
	require.Len(t, feed.Items[0].Enclosures, 1)
	require.NotNil(t, feed.Items[0].Enclosures[0])
	enc := feed.Items[0].Enclosures[0]
	if enc.Length != "5000000" {
		t.Fatalf("enclosure length = %q, want \"5000000\" (bytes, not duration)", enc.Length)
	}
}

// DisableContentImageScan turns off the HTML-parsing fallback that finds a
// first <img> in feed and item content; explicit images are unaffected.
func TestDisableContentImageScan(t *testing.T) {
	feed := `<rss version="2.0"><channel>
		<description><![CDATA[<p><img src="http://example.org/feed.png"/></p>]]></description>
		<item><description><![CDATA[<img src="http://example.org/item.png">]]></description></item>
	</channel></rss>`

	fp := &rss.Parser{}
	rssFeed, err := fp.Parse(strings.NewReader(feed))
	require.NoError(t, err)

	def := &gofeed.DefaultRSSTranslator{}
	out, err := def.Translate(rssFeed)
	require.NoError(t, err)
	require.NotNil(t, out)
	require.Len(t, out.Items, 1)
	require.NotNil(t, out.Items[0])
	if assert.NotNil(t, out.Image) {
		assert.Equal(t, "http://example.org/feed.png", out.Image.URL)
	}
	if assert.NotNil(t, out.Items[0].Image) {
		assert.Equal(t, "http://example.org/item.png", out.Items[0].Image.URL)
	}

	off := &gofeed.DefaultRSSTranslator{DisableContentImageScan: true}
	out, err = off.Translate(rssFeed)
	require.NoError(t, err)
	require.NotNil(t, out)
	require.Len(t, out.Items, 1)
	require.NotNil(t, out.Items[0])
	assert.Nil(t, out.Image)
	assert.Nil(t, out.Items[0].Image)
}

func TestPersonURLJSON(t *testing.T) {
	for _, tt := range []struct {
		name   string
		person gofeed.Person
		want   string
	}{
		{name: "present", person: gofeed.Person{Name: "Author", URL: "https://example.org/author"}, want: `{"name":"Author","url":"https://example.org/author"}`},
		{name: "absent", person: gofeed.Person{Name: "Author"}, want: `{"name":"Author"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := jsonEncoding.Marshal(tt.person)
			if err != nil {
				t.Fatal(err)
			}
			assert.JSONEq(t, tt.want, string(got))
		})
	}
}

// JSON Feed items without their own authors inherit the feed's top-level
// authors (JSON Feed 1.1) or author (JSON Feed 1.0).
func TestJSONFeedItemAuthorFallback(t *testing.T) {
	t.Run("JSON Feed 1.1 top-level authors fallback", func(t *testing.T) {
		in := `{"version":"https://jsonfeed.org/version/1.1","title":"t",
 "authors":[{"name":"Ann","url":"https://example.com/ann"}],
 "items":[{"id":"1","content_text":"x","authors":[{"name":"Bob"}]},
          {"id":"2","content_text":"x"},
          {"id":"3","content_text":"x","authors":[]}]}`

		feed, err := gofeed.NewParser().ParseString(in)
		require.NoError(t, err)
		require.NotNil(t, feed)
		require.Len(t, feed.Authors, 1)
		assert.Equal(t, "Ann", feed.Authors[0].Name)

		require.Len(t, feed.Items, 3)

		// Item 1 specifies authors, should not inherit
		require.Len(t, feed.Items[0].Authors, 1)
		assert.Equal(t, "Bob", feed.Items[0].Authors[0].Name)

		// Item 2 specifies no authors, should inherit feed authors
		require.Len(t, feed.Items[1].Authors, 1)
		assert.Equal(t, "Ann", feed.Items[1].Authors[0].Name)
		assert.Equal(t, "https://example.com/ann", feed.Items[1].Authors[0].URL)

		// Item 3 explicitly specifies empty authors, should not inherit
		assert.Empty(t, feed.Items[2].Authors)
	})

	t.Run("JSON Feed 1.0 top-level author fallback", func(t *testing.T) {
		in := `{"version":"https://jsonfeed.org/version/1","title":"t",
 "author":{"name":"Ann","url":"https://example.com/ann"},
 "items":[{"id":"1","content_text":"x","author":{"name":"Bob"}},
          {"id":"2","content_text":"x"}]}`

		feed, err := gofeed.NewParser().ParseString(in)
		require.NoError(t, err)
		require.NotNil(t, feed)
		require.NotNil(t, feed.Author)
		assert.Equal(t, "Ann", feed.Author.Name)
		require.Len(t, feed.Authors, 1)
		assert.Equal(t, "Ann", feed.Authors[0].Name)

		require.Len(t, feed.Items, 2)

		// Item 1 specifies author, should not inherit
		require.NotNil(t, feed.Items[0].Author)
		assert.Equal(t, "Bob", feed.Items[0].Author.Name)
		require.Len(t, feed.Items[0].Authors, 1)
		assert.Equal(t, "Bob", feed.Items[0].Authors[0].Name)

		// Item 2 specifies no author, should inherit feed author
		require.NotNil(t, feed.Items[1].Author)
		assert.Equal(t, "Ann", feed.Items[1].Author.Name)
		assert.Equal(t, "https://example.com/ann", feed.Items[1].Author.URL)
		require.Len(t, feed.Items[1].Authors, 1)
		assert.Equal(t, "Ann", feed.Items[1].Authors[0].Name)
	})

	t.Run("Feed without authors leaves item authors nil", func(t *testing.T) {
		in := `{"version":"https://jsonfeed.org/version/1.1","title":"t",
 "items":[{"id":"1","content_text":"x"}]}`

		feed, err := gofeed.NewParser().ParseString(in)
		require.NoError(t, err)
		require.NotNil(t, feed)
		assert.Nil(t, feed.Author)
		assert.Nil(t, feed.Authors)

		require.Len(t, feed.Items, 1)
		assert.Nil(t, feed.Items[0].Author)
		assert.Nil(t, feed.Items[0].Authors)
	})

	t.Run("Multiple inherited authors are cloned per item", func(t *testing.T) {
		in := `{"version":"https://jsonfeed.org/version/1.1","title":"t",
 "authors":[{"name":"Ann"},{"name":"Ben"}],
 "items":[{"id":"1","content_text":"x"},{"id":"2","content_text":"x"}]}`

		feed, err := gofeed.NewParser().ParseString(in)
		require.NoError(t, err)
		require.Len(t, feed.Items, 2)
		require.Len(t, feed.Items[0].Authors, 2)
		assert.Equal(t, "Ann", feed.Items[0].Authors[0].Name)
		assert.Equal(t, "Ben", feed.Items[0].Authors[1].Name)

		feed.Items[0].Authors[0].Name = "Changed"
		assert.Equal(t, "Ann", feed.Authors[0].Name)
		assert.Equal(t, "Ann", feed.Items[1].Authors[0].Name)
	})

	t.Run("Empty top-level authors leaves omitted item authors nil", func(t *testing.T) {
		in := `{"version":"https://jsonfeed.org/version/1.1","title":"t",
 "authors":[],
 "items":[{"id":"1","content_text":"x"}]}`

		feed, err := gofeed.NewParser().ParseString(in)
		require.NoError(t, err)
		require.Len(t, feed.Items, 1)
		assert.Nil(t, feed.Items[0].Authors)
	})
}

// Categories from itunes:keywords trim surrounding whitespace and drop empty
// entries at both feed and item level (issue #367).
func TestITunesKeywordsCategories(t *testing.T) {
	in := `<rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd">
		<channel>
			<title>t</title>
			<itunes:keywords> news, politics , , tech </itunes:keywords>
			<item>
				<title>trimmed and empties dropped</title>
				<itunes:keywords>a,,c, d </itunes:keywords>
			</item>
			<item>
				<title>only separators</title>
				<itunes:keywords> , , </itunes:keywords>
			</item>
		</channel>
	</rss>`

	feed, err := gofeed.NewParser().ParseString(in)
	require.NoError(t, err)
	assert.Equal(t, []string{"news", "politics", "tech"}, feed.Categories)
	require.Len(t, feed.Items, 2)
	assert.Equal(t, []string{"a", "c", "d"}, feed.Items[0].Categories)
	assert.Nil(t, feed.Items[1].Categories)
}

// An RSS item with an embedded atom:link falls back to it for Item.Link and
// collects alternate/self links into Item.Links, mirroring feed-level links
// (issue #369).
func TestRSSItemAtomLinkFallback(t *testing.T) {
	in := `<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom">
		<channel>
			<title>t</title>
			<atom:link rel="alternate" href="https://example.com/"/>
			<item>
				<title>alternate only</title>
				<atom:link rel="alternate" href="https://example.com/1"/>
			</item>
			<item>
				<title>omitted rel defaults to alternate</title>
				<atom:link href="https://example.com/2"/>
			</item>
			<item>
				<title>plain link takes precedence and atom links still collect</title>
				<link>https://example.com/3</link>
				<atom:link rel="alternate" href="https://example.com/3-alt"/>
				<atom:link rel="self" href="https://example.com/3-self"/>
				<atom:link rel="replies" href="https://example.com/3-replies"/>
			</item>
			<item>
				<title>non-alternate rels do not populate Link</title>
				<atom:link rel="self" href="https://example.com/4-self"/>
				<atom:link rel="enclosure" href="https://example.com/4.mp3"/>
			</item>
		</channel>
	</rss>`

	feed, err := gofeed.NewParser().ParseString(in)
	require.NoError(t, err)
	assert.Equal(t, "https://example.com/", feed.Link)
	require.Len(t, feed.Items, 4)

	assert.Equal(t, "https://example.com/1", feed.Items[0].Link)
	assert.Equal(t, []string{"https://example.com/1"}, feed.Items[0].Links)

	assert.Equal(t, "https://example.com/2", feed.Items[1].Link)
	assert.Equal(t, []string{"https://example.com/2"}, feed.Items[1].Links)

	assert.Equal(t, "https://example.com/3", feed.Items[2].Link)
	assert.Equal(t, []string{"https://example.com/3", "https://example.com/3-alt", "https://example.com/3-self"}, feed.Items[2].Links)

	assert.Equal(t, "", feed.Items[3].Link)
	assert.Equal(t, []string{"https://example.com/4-self"}, feed.Items[3].Links)
}

// Per RFC 4287 §4.1.2 / §4.2.1, an Atom entry without its own authors inherits
// from atom:source, then from the containing atom:feed (issue #394).
func TestAtomEntryAuthorInheritance(t *testing.T) {
	in := `<feed xmlns="http://www.w3.org/2005/Atom">
		<title>Example Feed</title>
		<id>urn:uuid:1</id>
		<updated>2026-01-01T00:00:00Z</updated>
		<author><name>Feed Author</name><uri>https://example.org/feed</uri></author>
		<entry>
			<title>Own author</title>
			<id>urn:uuid:2</id>
			<updated>2026-01-01T00:00:00Z</updated>
			<author><name>Entry Author</name></author>
		</entry>
		<entry>
			<title>Source author</title>
			<id>urn:uuid:3</id>
			<updated>2026-01-01T00:00:00Z</updated>
			<source>
				<id>urn:uuid:src</id>
				<author><name>Source Author</name></author>
			</source>
		</entry>
		<entry>
			<title>Feed fallback</title>
			<id>urn:uuid:4</id>
			<updated>2026-01-01T00:00:00Z</updated>
		</entry>
	</feed>`

	feed, err := gofeed.NewParser().ParseString(in)
	require.NoError(t, err)
	require.Len(t, feed.Items, 3)

	require.Len(t, feed.Items[0].Authors, 1)
	assert.Equal(t, "Entry Author", feed.Items[0].Author.Name)

	require.Len(t, feed.Items[1].Authors, 1)
	assert.Equal(t, "Source Author", feed.Items[1].Author.Name)

	require.Len(t, feed.Items[2].Authors, 1)
	assert.Equal(t, "Feed Author", feed.Items[2].Author.Name)
	assert.Equal(t, "https://example.org/feed", feed.Items[2].Author.URL)

	// Inherited authors must not alias the feed's Person structs.
	feed.Items[2].Authors[0].Name = "Changed"
	assert.Equal(t, "Feed Author", feed.Authors[0].Name)
}

// Per RFC 4287 §4.2.7.2, full IANA relation IRIs are equivalent to their short
// names in both Atom feeds and embedded RSS atom:link elements (issue #395).
func TestAtomLinkIANARelationIRIs(t *testing.T) {
	t.Run("Atom feed", func(t *testing.T) {
		in := `<feed xmlns="http://www.w3.org/2005/Atom">
			<title>Example</title>
			<id>urn:uuid:1</id>
			<updated>2026-01-01T00:00:00Z</updated>
			<link rel="http://www.iana.org/assignments/relation/alternate" href="https://example.org/"/>
			<link rel="http://www.iana.org/assignments/relation/self" href="https://example.org/feed.xml"/>
			<entry>
				<title>Post</title>
				<id>urn:uuid:2</id>
				<updated>2026-01-01T00:00:00Z</updated>
				<link rel="http://www.iana.org/assignments/relation/alternate" href="https://example.org/post"/>
				<link rel="http://www.iana.org/assignments/relation/enclosure" href="https://example.org/ep.mp3" type="audio/mpeg" length="1234"/>
			</entry>
		</feed>`

		feed, err := gofeed.NewParser().ParseString(in)
		require.NoError(t, err)
		assert.Equal(t, "https://example.org/", feed.Link)
		assert.Equal(t, "https://example.org/feed.xml", feed.FeedLink)
		assert.Equal(t, []string{"https://example.org/", "https://example.org/feed.xml"}, feed.Links)

		require.Len(t, feed.Items, 1)
		assert.Equal(t, "https://example.org/post", feed.Items[0].Link)
		assert.Equal(t, []string{"https://example.org/post"}, feed.Items[0].Links)
		require.Len(t, feed.Items[0].Enclosures, 1)
		assert.Equal(t, "https://example.org/ep.mp3", feed.Items[0].Enclosures[0].URL)
		assert.Equal(t, "audio/mpeg", feed.Items[0].Enclosures[0].Type)
		assert.Equal(t, "1234", feed.Items[0].Enclosures[0].Length)
	})

	t.Run("RSS embedded atom:link", func(t *testing.T) {
		in := `<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom">
			<channel>
				<title>t</title>
				<atom:link rel="http://www.iana.org/assignments/relation/alternate" href="https://example.org/"/>
				<atom:link rel="http://www.iana.org/assignments/relation/self" href="https://example.org/rss.xml"/>
				<item>
					<title>i</title>
					<atom:link rel="http://www.iana.org/assignments/relation/alternate" href="https://example.org/1"/>
				</item>
			</channel>
		</rss>`

		feed, err := gofeed.NewParser().ParseString(in)
		require.NoError(t, err)
		assert.Equal(t, "https://example.org/", feed.Link)
		assert.Equal(t, "https://example.org/rss.xml", feed.FeedLink)
		assert.Equal(t, []string{"https://example.org/", "https://example.org/rss.xml"}, feed.Links)
		require.Len(t, feed.Items, 1)
		assert.Equal(t, "https://example.org/1", feed.Items[0].Link)
		assert.Equal(t, []string{"https://example.org/1"}, feed.Items[0].Links)
	})
}

// Repeatable dc:creator / dc:author / embedded atom:author elements must all
// be preserved in Authors, including atom:uri -> Person.URL (issue #402).
func TestRSSRepeatableAuthors(t *testing.T) {
	in := `<rss version="2.0" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:atom="http://www.w3.org/2005/Atom">
		<channel>
			<title>Journal</title>
			<dc:creator>Editor One</dc:creator>
			<dc:creator>Editor Two</dc:creator>
			<item>
				<title>Multi dc:creator</title>
				<dc:creator>Alice Smith</dc:creator>
				<dc:creator>Bob Jones &lt;bob@example.org&gt;</dc:creator>
			</item>
			<item>
				<title>Multi atom:author with uri</title>
				<atom:author>
					<atom:name>Carol</atom:name>
					<atom:email>carol@example.org</atom:email>
					<atom:uri>https://carol.example/</atom:uri>
				</atom:author>
				<atom:author>
					<atom:name>Dave</atom:name>
					<atom:uri>https://dave.example/</atom:uri>
				</atom:author>
			</item>
		</channel>
	</rss>`

	feed, err := gofeed.NewParser().ParseString(in)
	require.NoError(t, err)
	require.Len(t, feed.Authors, 2)
	assert.Equal(t, "Editor One", feed.Author.Name)
	assert.Equal(t, "Editor Two", feed.Authors[1].Name)

	require.Len(t, feed.Items, 2)
	require.Len(t, feed.Items[0].Authors, 2)
	assert.Equal(t, &gofeed.Person{Name: "Alice Smith"}, feed.Items[0].Authors[0])
	assert.Equal(t, &gofeed.Person{Name: "Bob Jones", Email: "bob@example.org"}, feed.Items[0].Authors[1])
	assert.Equal(t, feed.Items[0].Authors[0], feed.Items[0].Author)

	require.Len(t, feed.Items[1].Authors, 2)
	assert.Equal(t, &gofeed.Person{Name: "Carol", Email: "carol@example.org", URL: "https://carol.example/"}, feed.Items[1].Authors[0])
	assert.Equal(t, &gofeed.Person{Name: "Dave", URL: "https://dave.example/"}, feed.Items[1].Authors[1])
	assert.Equal(t, feed.Items[1].Authors[0], feed.Items[1].Author)
}

// Apple Podcasts' official lowercase iTunes namespace URI must map to the
// canonical "itunes" prefix regardless of the local XML prefix (issue #401).
func TestLowercaseITunesNamespaceURI(t *testing.T) {
	in := `<rss version="2.0" xmlns:pod="http://www.itunes.com/dtds/podcast-1.0.dtd">
		<channel>
			<title>Show</title>
			<pod:author>Host</pod:author>
			<pod:image href="https://example.org/art.jpg"/>
			<item>
				<title>Ep 1</title>
				<pod:duration>1234</pod:duration>
			</item>
		</channel>
	</rss>`

	feed, err := gofeed.NewParser().ParseString(in)
	require.NoError(t, err)
	require.NotNil(t, feed.ITunesExt)
	assert.Equal(t, "Host", feed.ITunesExt.Author)
	require.NotNil(t, feed.Author)
	assert.Equal(t, "Host", feed.Author.Name)
	require.NotNil(t, feed.Image)
	assert.Equal(t, "https://example.org/art.jpg", feed.Image.URL)
	require.Len(t, feed.Items, 1)
	require.NotNil(t, feed.Items[0].ITunesExt)
	assert.Equal(t, "1234", feed.Items[0].ITunesExt.Duration)
}

// When a primary date field is present but unparseable, the parsed timestamp
// must stay nil instead of silently pulling a different date from a fallback
// field (issue #414).
func TestTranslator_NoSplitBrainPublishedDates(t *testing.T) {
	t.Run("atom entry with unparseable published does not borrow updatedParsed", func(t *testing.T) {
		in := `<feed xmlns="http://www.w3.org/2005/Atom">
			<title>t</title><id>urn:uuid:1</id><updated>2026-01-01T00:00:00Z</updated>
			<entry>
				<title>e</title><id>urn:uuid:2</id>
				<published>not-a-date</published>
				<updated>2026-02-03T04:05:06Z</updated>
			</entry>
		</feed>`
		feed, err := gofeed.NewParser().ParseString(in)
		require.NoError(t, err)
		require.Len(t, feed.Items, 1)
		assert.Equal(t, "not-a-date", feed.Items[0].Published)
		assert.Nil(t, feed.Items[0].PublishedParsed)
		require.NotNil(t, feed.Items[0].UpdatedParsed)
	})

	t.Run("rss item with unparseable pubDate does not borrow dc:date", func(t *testing.T) {
		in := `<rss version="2.0" xmlns:dc="http://purl.org/dc/elements/1.1/">
			<channel>
				<title>t</title>
				<lastBuildDate>not-a-date</lastBuildDate>
				<dc:date>2026-01-01T00:00:00Z</dc:date>
				<item>
					<title>i</title>
					<pubDate>not-a-date</pubDate>
					<dc:date>2026-02-03T04:05:06Z</dc:date>
				</item>
			</channel>
		</rss>`
		feed, err := gofeed.NewParser().ParseString(in)
		require.NoError(t, err)
		assert.Equal(t, "not-a-date", feed.Updated)
		assert.Nil(t, feed.UpdatedParsed)
		require.Len(t, feed.Items, 1)
		assert.Equal(t, "not-a-date", feed.Items[0].Published)
		assert.Nil(t, feed.Items[0].PublishedParsed)
		require.NotNil(t, feed.Items[0].UpdatedParsed)
	})
}

// Atom generator versions that already start with "v" or "V" must not produce
// a doubled "vv" prefix (issue #415).
func TestAtomGeneratorVersionPrefix(t *testing.T) {
	in := `<feed xmlns="http://www.w3.org/2005/Atom">
		<title>t</title><id>urn:uuid:1</id><updated>2026-01-01T00:00:00Z</updated>
		<generator version="v2.0" uri="https://example.org">WordPress</generator>
	</feed>`
	feed, err := gofeed.NewParser().ParseString(in)
	require.NoError(t, err)
	assert.Equal(t, "WordPress v2.0 https://example.org", feed.Generator)
}

// JSON Feed translation must clone item tags so mutating Item.Categories does
// not mutate the original json.Feed retained via KeepOriginalFeed (issue #416).
func TestJSONTranslator_ClonesTags(t *testing.T) {
	in := `{"version":"https://jsonfeed.org/version/1.1","title":"t","items":[{"id":"1","tags":["go","rss"]}]}`
	p := gofeed.NewParser()
	p.KeepOriginalFeed = true
	feed, err := p.ParseString(in)
	require.NoError(t, err)
	require.Len(t, feed.Items, 1)
	feed.Items[0].Categories[0] = "mutated"

	orig, ok := feed.OriginalFeed().(*json.Feed)
	require.True(t, ok)
	assert.Equal(t, []string{"go", "rss"}, orig.Items[0].Tags)
}

// Both RSS and Atom translators must promote media:thumbnail and media:content
// images, including nested media:group elements such as YouTube Atom feeds
// (issue #419).
func TestTranslator_MediaThumbnailAndContentImages(t *testing.T) {
	t.Run("youtube atom media:group thumbnail", func(t *testing.T) {
		in := `<feed xmlns="http://www.w3.org/2005/Atom" xmlns:media="http://search.yahoo.com/mrss/">
			<title>Channel</title><id>urn:uuid:1</id><updated>2026-01-01T00:00:00Z</updated>
			<entry>
				<title>Video</title><id>urn:uuid:2</id><updated>2026-01-01T00:00:00Z</updated>
				<media:group>
					<media:content url="https://example.org/video.mp4" type="video/mp4"/>
					<media:thumbnail url="https://example.org/thumb.jpg" width="480" height="360"/>
				</media:group>
			</entry>
		</feed>`
		feed, err := gofeed.NewParser().ParseString(in)
		require.NoError(t, err)
		require.Len(t, feed.Items, 1)
		require.NotNil(t, feed.Items[0].Image)
		assert.Equal(t, "https://example.org/thumb.jpg", feed.Items[0].Image.URL)
	})

	t.Run("rss direct media:thumbnail", func(t *testing.T) {
		in := `<rss version="2.0" xmlns:media="http://search.yahoo.com/mrss/">
			<channel>
				<title>News</title>
				<item>
					<title>Story</title>
					<media:thumbnail url="https://example.org/story.jpg"/>
				</item>
			</channel>
		</rss>`
		feed, err := gofeed.NewParser().ParseString(in)
		require.NoError(t, err)
		require.Len(t, feed.Items, 1)
		require.NotNil(t, feed.Items[0].Image)
		assert.Equal(t, "https://example.org/story.jpg", feed.Items[0].Image.URL)
	})
}
