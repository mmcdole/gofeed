package gofeed_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/mmcdole/gofeed"
	"github.com/mmcdole/gofeed/internal/testutil"
	"github.com/stretchr/testify/assert"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/encoding/unicode/utf32"
)

func TestDetectFeedType(t *testing.T) {
	var feedTypeTests = []struct {
		file     string
		expected gofeed.FeedType
	}{
		{"atom03_feed.xml", gofeed.FeedTypeAtom},
		{"atom10_feed.xml", gofeed.FeedTypeAtom},
		{"rss_feed.xml", gofeed.FeedTypeRSS},
		{"rss_feed_bom.xml", gofeed.FeedTypeRSS},
		{"rss_feed_leading_spaces.xml", gofeed.FeedTypeRSS},
		{"rdf_feed.xml", gofeed.FeedTypeRSS},
		{"unknown_feed.xml", gofeed.FeedTypeUnknown},
		{"empty_feed.xml", gofeed.FeedTypeUnknown},
		{"json10_feed.json", gofeed.FeedTypeJSON},
	}

	for _, test := range feedTypeTests {
		t.Run(test.file, func(t *testing.T) {
			data := testutil.ReadFile(t, "testdata/parser/universal/"+test.file)
			actual := gofeed.DetectFeedType(bytes.NewReader(data))
			assert.Equal(t, test.expected, actual)
		})
	}
}

// Examples

func ExampleDetectFeedType() {
	feedData := `<rss version="2.0">
<channel>
<title>Sample Feed</title>
</channel>
</rss>`
	feedType := gofeed.DetectFeedType(strings.NewReader(feedData))
	if feedType == gofeed.FeedTypeRSS {
		fmt.Println("Wow! This is an RSS feed!")
	}
}

// A reader that fails mid-stream must yield FeedTypeUnknown, not a type
// guessed from the partial prefix (issue #311).
func TestDetectFeedType_ReaderError(t *testing.T) {
	r := io.MultiReader(strings.NewReader(`<rss version="2.0"></rss>`), iotest.ErrReader(errors.New("boom")))
	assert.Equal(t, gofeed.FeedTypeUnknown, gofeed.DetectFeedType(r))
}

// JSON detection must work from a bounded prefix; the JSON parser validates
// the complete document after detection (issue #344).
func TestDetectFeedType_JSONPrefix(t *testing.T) {
	prefix := `{"version":"https://jsonfeed.org/version/1.1","items":[{`
	assert.Equal(t, gofeed.FeedTypeJSON, gofeed.DetectFeedType(strings.NewReader(prefix)))
}

// DetectFeedType must recognize valid UTF-16, UTF-32, and ISO-2022-JP feeds
// (XML 1.0 §4.3.3 & Appendix F.1) and reject documents with leading prose
// before the root element (issue #285).
func TestDetectFeedType_EncodingsAndLeadingText(t *testing.T) {
	encode := func(t *testing.T, fn func([]byte) ([]byte, error), s string) []byte {
		t.Helper()
		b, err := fn([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	rssDoc := `<?xml version="1.0" encoding="UTF-16"?><rss version="2.0"><channel><title>Hi</title></channel></rss>`
	atomDoc := `<?xml version="1.0" encoding="UTF-16"?><feed xmlns="http://www.w3.org/2005/Atom"><title>Hi</title></feed>`

	tests := []struct {
		name string
		data []byte
		want gofeed.FeedType
	}{
		{
			name: "utf16le bom rss",
			data: encode(t, unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes, rssDoc),
			want: gofeed.FeedTypeRSS,
		},
		{
			name: "utf16be bom atom",
			data: encode(t, unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewEncoder().Bytes, atomDoc),
			want: gofeed.FeedTypeAtom,
		},
		{
			name: "utf16le without bom rss",
			data: encode(t, unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM).NewEncoder().Bytes, rssDoc),
			want: gofeed.FeedTypeRSS,
		},
		{
			name: "utf16be without bom atom",
			data: encode(t, unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM).NewEncoder().Bytes, atomDoc),
			want: gofeed.FeedTypeAtom,
		},
		{
			name: "utf32le bom rss",
			data: encode(t, utf32.UTF32(utf32.LittleEndian, utf32.UseBOM).NewEncoder().Bytes, rssDoc),
			want: gofeed.FeedTypeRSS,
		},
		{
			name: "iso-2022-jp rss",
			data: encode(t, japanese.ISO2022JP.NewEncoder().Bytes, `<?xml version="1.0" encoding="ISO-2022-JP"?><rss version="2.0"><channel><title>日本語</title></channel></rss>`),
			want: gofeed.FeedTypeRSS,
		},
		{
			name: "leading control byte before rss",
			data: []byte("\x00\x0b<rss version=\"2.0\"><channel></channel></rss>"),
			want: gofeed.FeedTypeRSS,
		},
		{
			name: "leading prose before rss is not a feed",
			data: []byte("hello world <rss version=\"2.0\"><channel></channel></rss>"),
			want: gofeed.FeedTypeUnknown,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, gofeed.DetectFeedType(bytes.NewReader(tc.data)))
		})
	}
}

// DetectFeedType must not read unbounded input when sniffing large feeds.
func TestDetectFeedType_BoundedRead(t *testing.T) {
	// A reader that starts with a valid RSS opening tag and would fail if read
	// past the 4 KB detection window.
	prefix := `<rss version="2.0"><channel><title>` + strings.Repeat("a", 8192)
	r := io.MultiReader(strings.NewReader(prefix), iotest.ErrReader(errors.New("read too far")))
	assert.Equal(t, gofeed.FeedTypeRSS, gofeed.DetectFeedType(r))
}
