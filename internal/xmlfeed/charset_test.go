package xmlfeed

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/encoding/unicode/utf32"
)

func mustEncode(t *testing.T, enc encoding.Encoding, s string) []byte {
	t.Helper()
	b, err := enc.NewEncoder().Bytes([]byte(s))
	if err != nil {
		t.Fatalf("encode %q: %v", s, err)
	}
	return b
}

func TestXMLReader_Encodings(t *testing.T) {
	utf16LEBOM := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM)
	utf16BEBOM := unicode.UTF16(unicode.BigEndian, unicode.UseBOM)
	utf16LENoBOM := unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM)
	utf16BENoBOM := unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM)

	tests := []struct {
		name        string
		in          []byte
		contentType string
		want        string
	}{
		{
			name: "utf8 plain",
			in:   []byte(`<root>café 日本語 🚀</root>`),
			want: `<root>café 日本語 🚀</root>`,
		},
		{
			name: "utf8 bom stripped",
			in:   append([]byte{0xEF, 0xBB, 0xBF}, []byte(`<root>hi</root>`)...),
			want: `<root>hi</root>`,
		},
		{
			name: "utf16le with bom and surrogate pair",
			in:   mustEncode(t, utf16LEBOM, `<?xml version="1.0" encoding="UTF-16"?><root>café 🚀</root>`),
			want: `<?xml version="1.0" encoding="UTF-16"?><root>café 🚀</root>`,
		},
		{
			name: "utf16be with bom and surrogate pair",
			in:   mustEncode(t, utf16BEBOM, `<?xml version="1.0" encoding="UTF-16"?><root>日本語 🚀</root>`),
			want: `<?xml version="1.0" encoding="UTF-16"?><root>日本語 🚀</root>`,
		},
		{
			name: "utf16le without bom",
			in:   mustEncode(t, utf16LENoBOM, `<?xml version="1.0" encoding="UTF-16LE"?><root>café</root>`),
			want: `<?xml version="1.0" encoding="UTF-16LE"?><root>café</root>`,
		},
		{
			name: "utf16be without bom and no xml decl",
			in:   mustEncode(t, utf16BENoBOM, "\n<rss><title>日本語</title></rss>"),
			want: "\n<rss><title>日本語</title></rss>",
		},
		{
			name: "utf16le strips illegal control and U+FFFE after decode",
			in:   mustEncode(t, utf16LEBOM, "<root>a\x08b\uFFFEc\uFFFFd</root>"),
			want: "<root>abcd</root>",
		},
		{
			name: "iso-2022-jp preserves ESC sequences during decode",
			in:   mustEncode(t, japanese.ISO2022JP, `<?xml version="1.0" encoding="ISO-2022-JP"?><root>日本語テスト</root>`),
			want: `<?xml version="1.0" encoding="ISO-2022-JP"?><root>日本語テスト</root>`,
		},
		{
			name: "iso-8859-1 uses whatwg windows-1252 superset",
			in:   []byte("<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><root>caf\xe9 \x93smart\x94 \x80</root>"),
			want: `<?xml version="1.0" encoding="ISO-8859-1"?><root>café “smart” €</root>`,
		},
		{
			name: "shift_jis declared in xml prolog",
			in:   mustEncode(t, japanese.ShiftJIS, `<?xml version="1.0" encoding="Shift_JIS"?><root>東京</root>`),
			want: `<?xml version="1.0" encoding="Shift_JIS"?><root>東京</root>`,
		},
		{
			name: "euc-jp declared in xml prolog",
			in:   mustEncode(t, japanese.EUCJP, `<?xml version="1.0" encoding="EUC-JP"?><root>大阪</root>`),
			want: `<?xml version="1.0" encoding="EUC-JP"?><root>大阪</root>`,
		},
		{
			name: "gb2312 mapped to gbk",
			in:   mustEncode(t, simplifiedchinese.GBK, `<?xml version="1.0" encoding="GB2312"?><root>中文</root>`),
			want: `<?xml version="1.0" encoding="GB2312"?><root>中文</root>`,
		},
		{
			name: "windows-1251 cyrillic",
			in:   mustEncode(t, charmap.Windows1251, `<?xml version="1.0" encoding="windows-1251"?><root>Привет</root>`),
			want: `<?xml version="1.0" encoding="windows-1251"?><root>Привет</root>`,
		},
		{
			name: "cp-1251 hyphenated alias",
			in:   mustEncode(t, charmap.Windows1251, `<?xml version="1.0" encoding="cp-1251"?><root>Привет</root>`),
			want: `<?xml version="1.0" encoding="cp-1251"?><root>Привет</root>`,
		},
		{
			name: "cp-1252 hyphenated alias",
			in:   mustEncode(t, charmap.Windows1252, `<?xml version="1.0" encoding="CP-1252"?><root>café €</root>`),
			want: `<?xml version="1.0" encoding="CP-1252"?><root>café €</root>`,
		},
		{
			name: "cp949 korean alias",
			in:   mustEncode(t, korean.EUCKR, `<?xml version="1.0" encoding="cp949"?><root>한국어</root>`),
			want: `<?xml version="1.0" encoding="cp949"?><root>한국어</root>`,
		},
		{
			name: "uhc korean alias with extended cp949 byte sequence",
			in:   []byte("<?xml version=\"1.0\" encoding=\"UHC\"?><root>\x94\xee</root>"),
			want: `<?xml version="1.0" encoding="UHC"?><root>뷁</root>`,
		},
		{
			name: "cp874 thai alias",
			in:   mustEncode(t, charmap.Windows874, `<?xml version="1.0" encoding="cp874"?><root>สวัสดี</root>`),
			want: `<?xml version="1.0" encoding="cp874"?><root>สวัสดี</root>`,
		},
		{
			name:        "http content-type charset used when xml has no encoding attr",
			in:          []byte("<rss><title>caf\xe9</title></rss>"),
			contentType: "application/rss+xml; charset=ISO-8859-1",
			want:        "<rss><title>café</title></rss>",
		},
		{
			name:        "comma-joined http content-type uses final charset",
			in:          []byte("<rss><title>caf\xe9</title></rss>"),
			contentType: "application/rss+xml, text/xml; charset=ISO-8859-1",
			want:        "<rss><title>café</title></rss>",
		},
		{
			name:        "comma-joined http content-type final charset overrides earlier charset",
			in:          []byte("<rss><title>caf\xe9</title></rss>"),
			contentType: "text/xml; charset=UTF-8, application/rss+xml; charset=ISO-8859-1",
			want:        "<rss><title>café</title></rss>",
		},
		{
			name:        "comma-joined http content-type falls back to earlier charset when final omits it",
			in:          []byte("<rss><title>caf\xe9</title></rss>"),
			contentType: `text/xml; note="a,b"; charset=ISO-8859-1, application/rss+xml`,
			want:        "<rss><title>café</title></rss>",
		},
		{
			name:        "http content-type charset used when xml prolog omits encoding",
			in:          []byte("<?xml version=\"1.0\"?><rss><title>caf\xe9</title></rss>"),
			contentType: `application/xml; charset="windows-1252"`,
			want:        `<?xml version="1.0"?><rss><title>café</title></rss>`,
		},
		{
			name:        "xml encoding wins over misconfigured http content-type",
			in:          []byte(`<?xml version="1.0" encoding="UTF-8"?><rss><title>café</title></rss>`),
			contentType: "text/xml; charset=ISO-8859-1",
			want:        `<?xml version="1.0" encoding="UTF-8"?><rss><title>café</title></rss>`,
		},
		{
			name:        "utf8 bom wins over xml encoding and http content-type",
			in:          append([]byte{0xEF, 0xBB, 0xBF}, []byte(`<?xml version="1.0" encoding="ISO-8859-1"?><root>café</root>`)...),
			contentType: "application/xml; charset=ISO-8859-1",
			want:        `<?xml version="1.0" encoding="ISO-8859-1"?><root>café</root>`,
		},
		{
			name:        "utf16le bom wins over http content-type",
			in:          mustEncode(t, utf16LEBOM, `<root>café</root>`),
			contentType: "application/xml; charset=UTF-8",
			want:        `<root>café</root>`,
		},
		{
			name: "utf8 bytes misdeclared as utf-16 still decode as utf8",
			in:   []byte(`<?xml version="1.0" encoding="utf-16"?><root>café</root>`),
			want: `<?xml version="1.0" encoding="utf-16"?><root>café</root>`,
		},
		{
			name:        "unknown xml encoding falls back to http content-type",
			in:          []byte("<?xml version=\"1.0\" encoding=\"x-bogus\"?><root>caf\xe9</root>"),
			contentType: "application/xml; charset=ISO-8859-1",
			want:        `<?xml version="1.0" encoding="x-bogus"?><root>café</root>`,
		},
		{
			name: "unknown xml encoding with no content-type defaults to utf8",
			in:   []byte("<?xml version=\"1.0\" encoding=\"x-bogus\"?><root>café \xff</root>"),
			want: "<?xml version=\"1.0\" encoding=\"x-bogus\"?><root>café \uFFFD</root>",
		},
		{
			name: "stray leading NUL not misdetected as utf16",
			in:   []byte("\x00<root>café</root>"),
			want: `<root>café</root>`,
		},
		{
			name: "bom only document yields empty stream",
			in:   []byte{0xFF, 0xFE},
			want: "",
		},
		{
			name: "truncated trailing byte in utf16le replaced with U+FFFD",
			in:   append(mustEncode(t, utf16LEBOM, `<root>ok</root>`), 0x41),
			want: "<root>ok</root>\uFFFD",
		},
		{
			name: "lone high surrogate in utf16le replaced with U+FFFD",
			in:   []byte{0xFF, 0xFE, '<', 0, 'r', 0, '>', 0, 0x00, 0xD8, 'a', 0, '<', 0, '/', 0, 'r', 0, '>', 0},
			want: "<r>\uFFFDa</r>",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := io.ReadAll(newXMLReader(bytes.NewReader(tc.in), tc.contentType))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if string(got) != tc.want {
				t.Errorf("got %q, want %q", string(got), tc.want)
			}

			// Verify sniffing and decoding work identically under 1-byte reads.
			got1, err := io.ReadAll(newXMLReader(iotest.OneByteReader(bytes.NewReader(tc.in)), tc.contentType))
			if err != nil {
				t.Fatalf("OneByteReader unexpected error: %v", err)
			}
			if string(got1) != tc.want {
				t.Errorf("OneByteReader got %q, want %q", string(got1), tc.want)
			}
		})
	}
}

func TestXMLReader_Idempotent(t *testing.T) {
	// Wrapping a reader already decoded from ISO-8859-1 must NOT decode a
	// second time even though the UTF-8 stream still declares ISO-8859-1.
	in := []byte("<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><root>caf\xe9</root>")
	first := newXMLReader(bytes.NewReader(in), "")
	second := newXMLReader(first, "application/xml; charset=ISO-8859-1")
	if first != second {
		t.Fatalf("newXMLReader did not return existing xmlReader unchanged")
	}

	got, err := io.ReadAll(second)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := `<?xml version="1.0" encoding="ISO-8859-1"?><root>café</root>`
	if string(got) != want {
		t.Errorf("got %q, want %q", string(got), want)
	}
}

func TestXMLReader_StreamsPastSniffWindow(t *testing.T) {
	// Body longer than xmlSniffSize (1024 bytes) in both UTF-16LE and ISO-8859-1.
	body := `<?xml version="1.0" encoding="ISO-8859-1"?><root>` + strings.Repeat("café ", 600) + `</root>`
	latin1 := mustEncode(t, charmap.Windows1252, body)
	if err := iotest.TestReader(newXMLReader(bytes.NewReader(latin1), ""), []byte(body)); err != nil {
		t.Fatalf("ISO-8859-1 TestReader failed: %v", err)
	}

	utf16Body := `<?xml version="1.0" encoding="UTF-16"?><root>` + strings.Repeat("日本語 ", 500) + `</root>`
	utf16Bytes := mustEncode(t, unicode.UTF16(unicode.LittleEndian, unicode.UseBOM), utf16Body)
	if err := iotest.TestReader(newXMLReader(bytes.NewReader(utf16Bytes), ""), []byte(utf16Body)); err != nil {
		t.Fatalf("UTF-16LE TestReader failed: %v", err)
	}
}

func TestXMLReader_PropagatesError(t *testing.T) {
	boom := errors.New("boom")

	t.Run("immediate error", func(t *testing.T) {
		_, err := io.ReadAll(newXMLReader(iotest.ErrReader(boom), ""))
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want %v", err, boom)
		}
	})

	t.Run("error during sniff", func(t *testing.T) {
		r := io.MultiReader(strings.NewReader("<root>hi"), iotest.ErrReader(boom))
		got, err := io.ReadAll(newXMLReader(r, ""))
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want %v", err, boom)
		}
		if string(got) != "<root>hi" {
			t.Errorf("got %q, want %q", string(got), "<root>hi")
		}
	})

	t.Run("error after sniff window", func(t *testing.T) {
		prefix := "<root>" + strings.Repeat("a", xmlSniffSize+100)
		r := io.MultiReader(strings.NewReader(prefix), iotest.ErrReader(boom))
		got, err := io.ReadAll(newXMLReader(r, ""))
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want %v", err, boom)
		}
		if string(got) != prefix {
			t.Errorf("got len %d, want len %d", len(got), len(prefix))
		}
	})
}

func TestParseXMLDeclEncoding(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{`<?xml version="1.0" encoding="ISO-8859-1"?>`, "ISO-8859-1"},
		{`<?xml version='1.0' encoding = 'Shift_JIS' standalone='yes'?>`, "Shift_JIS"},
		{"  \r\n <?xml version=\"1.0\" encoding=\"ISO-2022-JP\"?>", "ISO-2022-JP"},
		{`<?xml version="1.0"?>`, ""},
		{`<?xml version="1.0" encoding=""?>`, ""},
		{`<?xml-stylesheet type="text/xsl" encoding="ISO-8859-1"?>`, ""},
		{`<?xml version="1.0" myencoding="ISO-8859-1"?>`, ""},
		{`<?xml version="1.0" foo="encoding='ISO-8859-1'" encoding="UTF-8"?>`, "UTF-8"},
		{`<!-- leading comment --><?xml version="1.0" encoding="ISO-8859-1"?>`, "ISO-8859-1"},
		{`<rss version="2.0">`, ""},
		{`<?xml version="1.0" encoding="ISO-8859-1"`, ""}, // unterminated
	}
	for _, tc := range tests {
		if got := parseXMLDeclEncoding([]byte(tc.in)); got != tc.want {
			t.Errorf("parseXMLDeclEncoding(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestNewXMLParser_UTF16AndISO2022JP(t *testing.T) {
	// UTF-16LE with encoding="UTF-16" must not double-decode inside encoding/xml.
	utf16Doc := mustEncode(t, unicode.UTF16(unicode.LittleEndian, unicode.UseBOM),
		`<?xml version="1.0" encoding="UTF-16"?><root>café 🚀</root>`)
	c := NewCursor(bytes.NewReader(utf16Doc), CursorConfig{})
	if err := c.FindRoot(); err != nil {
		t.Fatalf("UTF-16 FindRoot failed: %v", err)
	}
	text, err := c.ReadText()
	if err != nil {
		t.Fatalf("UTF-16 ReadText failed: %v", err)
	}
	if text != "café 🚀" {
		t.Errorf("UTF-16 text = %q, want %q", text, "café 🚀")
	}

	// ISO-2022-JP must not have ESC (0x1B) bytes stripped before decoding.
	jpDoc := mustEncode(t, japanese.ISO2022JP,
		`<?xml version="1.0" encoding="ISO-2022-JP"?><root>日本語</root>`)
	c2 := NewCursor(bytes.NewReader(jpDoc), CursorConfig{})
	if err := c2.FindRoot(); err != nil {
		t.Fatalf("ISO-2022-JP FindRoot failed: %v", err)
	}
	text, err = c2.ReadText()
	if err != nil {
		t.Fatalf("ISO-2022-JP ReadText failed: %v", err)
	}
	if text != "日本語" {
		t.Errorf("ISO-2022-JP text = %q, want %q", text, "日本語")
	}
}

func TestXMLReader_UnexpectedEOFAndUTF32AndStrictUTF16Sniff(t *testing.T) {
	// io.ErrUnexpectedEOF within the 1 KiB sniff window must be propagated, not swallowed as io.EOF.
	trunc := io.MultiReader(strings.NewReader("<rss>"), errReader{err: io.ErrUnexpectedEOF})
	_, err := io.ReadAll(newXMLReader(trunc, ""))
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("truncated stream err = %v, want io.ErrUnexpectedEOF", err)
	}

	// UTF-32LE and UTF-32BE BOMs must decode cleanly instead of misdetecting as UTF-16LE.
	for _, tc := range []struct {
		name string
		enc  encoding.Encoding
	}{
		{"UTF-32LE", utf32.UTF32(utf32.LittleEndian, utf32.UseBOM)},
		{"UTF-32BE", utf32.UTF32(utf32.BigEndian, utf32.UseBOM)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := mustEncode(t, tc.enc, `<root>café 🚀</root>`)
			got, err := io.ReadAll(newXMLReader(bytes.NewReader(doc), ""))
			if err != nil {
				t.Fatalf("ReadAll: %v", err)
			}
			if string(got) != `<root>café 🚀</root>` {
				t.Errorf("got %q", string(got))
			}
		})
	}

	// Corrupted UTF-8 starting with spaces and NUL bytes must not sniff as UTF-16LE.
	if enc := sniffUTF16WithoutBOM([]byte(" \x00 \x00<rss/>")); enc != nil {
		t.Errorf("sniffUTF16WithoutBOM falsely detected %v on space+NUL prefix", enc)
	}
}
