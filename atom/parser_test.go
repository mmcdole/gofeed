package atom_test

import (
	"strings"
	"testing"

	"github.com/mmcdole/gofeed/atom"
	"github.com/mmcdole/gofeed/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParser_Parse(t *testing.T) {
	testutil.RunFixtures(t, "../testdata/parser/atom/*.xml", (&atom.Parser{}).Parse)
}

// Per RFC 4287 §4.2.6.1 and §4.2.2.2, valid absolute IRIs in atom:id and
// atom:category/@scheme must be preserved character-for-character when an
// xml:base is in scope, and an empty scheme must stay empty (issue #403).
func TestParser_Parse_AtomIDAndSchemePreserveAbsoluteIRIs(t *testing.T) {
	in := `<feed xmlns="http://www.w3.org/2005/Atom" xml:base="https://example.org/blog/">
		<title>Café</title>
		<id>https://example.org/café/feed</id>
		<updated>2026-01-01T00:00:00Z</updated>
		<category term="tech" scheme="https://example.org/café/tags"/>
		<category term="empty" scheme=""/>
		<entry>
			<title>Post</title>
			<id>https://example.org/a/../b</id>
			<updated>2026-01-01T00:00:00Z</updated>
		</entry>
	</feed>`

	f, err := (&atom.Parser{}).Parse(strings.NewReader(in))
	require.NoError(t, err)
	assert.Equal(t, "https://example.org/café/feed", f.ID)
	require.Len(t, f.Categories, 2)
	assert.Equal(t, "https://example.org/café/tags", f.Categories[0].Scheme)
	assert.Equal(t, "", f.Categories[1].Scheme)
	require.Len(t, f.Entries, 1)
	assert.Equal(t, "https://example.org/a/../b", f.Entries[0].ID)
}
