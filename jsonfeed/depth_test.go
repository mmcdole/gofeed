package jsonfeed_test

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/mmcdole/gofeed/v2/jsonfeed"
)

// Compare the raw extension path with the standard decoder's token stream.
func FuzzExtensionDepth(f *testing.F) {
	f.Add(`{"a":[{},{}],"b":[]}`)
	f.Add(`["escaped \" [[", "backslash \\", {"real":[]}] `)
	f.Add(`"[[[{{{"`)
	f.Add(`[1e9999,true,null]`)
	f.Fuzz(func(t *testing.T, raw string) {
		if !json.Valid([]byte(raw)) {
			return
		}
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.UseNumber()
		depth, peak := 0, 0
		for {
			tok, err := dec.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			switch tok {
			case json.Delim('{'), json.Delim('['):
				depth++
				peak = max(peak, depth)
			case json.Delim('}'), json.Delim(']'):
				depth--
			}
		}

		// Reserve one level for the feed object.
		if peak >= 10_000 {
			return
		}
		input := `{"version":"https://jsonfeed.org/version/1","_x":` + raw + "}"
		at := jsonfeed.NewParser(jsonfeed.WithMaxDepth(peak + 1))
		if _, err := at.ParseString(input); err != nil {
			t.Fatalf("at depth %d: %v", peak+1, err)
		}
		if peak > 0 {
			below := jsonfeed.NewParser(jsonfeed.WithMaxDepth(peak))
			if _, err := below.ParseString(input); !errors.Is(err, jsonfeed.ErrMaxDepthExceeded) {
				t.Fatalf("limit %d: got %v, want ErrMaxDepthExceeded", peak, err)
			}
		}
	})
}

func BenchmarkExtensionDepth(b *testing.B) {
	for _, tc := range []struct{ name, value string }{
		{"small", `{"episode":1}`},
		{"text", `{"text":"` + strings.Repeat("a", 64<<10) + `"}`},
		{"wide", `[` + strings.Repeat(`{"k":1},`, 199) + `{"k":1}]`},
	} {
		b.Run(tc.name, func(b *testing.B) {
			input := `{"version":"https://jsonfeed.org/version/1","_x":` + tc.value + "}"
			b.ReportAllocs()
			for b.Loop() {
				if _, err := jsonfeed.ParseString(input); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
