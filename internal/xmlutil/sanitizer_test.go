package xmlutil

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestXMLSanitizerReader(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "c0 controls dropped, tab/lf/cr kept",
			in:   "ab\x08cd\x00ef\tgh\nij\rk\x0b\x0c\x1b\x1f!",
			want: "abcdef\tgh\nij\rk!",
		},
		{
			name: "valid multibyte utf8 and existing replacement char kept",
			in:   "café 日本語 🚀 \uFFFD ok",
			want: "café 日本語 🚀 \uFFFD ok",
		},
		{
			name: "xml 1.0 noncharacters U+FFFE and U+FFFF dropped",
			in:   "a\xef\xbf\xbeb\xef\xbf\xbfc",
			want: "abc",
		},
		{
			name: "invalid utf8 bytes replaced with U+FFFD",
			in:   "caf\xe9 \xff\xfe \x80 ok",
			want: "caf\uFFFD \uFFFD\uFFFD \uFFFD ok",
		},
		{
			name: "truncated utf8 sequences replaced with U+FFFD",
			in:   "pre\xe6\x97mid\xf0\x9f\x9a",
			want: "pre\uFFFD\uFFFDmid\uFFFD\uFFFD\uFFFD",
		},
		{
			name: "utf8 encoded surrogate replaced with U+FFFD",
			in:   "a\xed\xa0\x80b",
			want: "a\uFFFD\uFFFD\uFFFD" + "b",
		},
		{
			name: "all-illegal chunk followed by valid text",
			in:   strings.Repeat("\x00\x08", 3000) + "ok",
			want: "ok",
		},
		{
			name: "empty input",
			in:   "",
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := io.ReadAll(newXMLSanitizerReader(strings.NewReader(tc.in)))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if string(got) != tc.want {
				t.Errorf("got %q, want %q", string(got), tc.want)
			}

			// OneByteReader splits every multi-byte UTF-8 rune, noncharacter,
			// and invalid sequence across Read boundaries.
			got1, err := io.ReadAll(newXMLSanitizerReader(iotest.OneByteReader(strings.NewReader(tc.in))))
			if err != nil {
				t.Fatalf("OneByteReader unexpected error: %v", err)
			}
			if string(got1) != tc.want {
				t.Errorf("OneByteReader got %q, want %q", string(got1), tc.want)
			}
		})
	}
}

func TestXMLSanitizerReader_IOTestContract(t *testing.T) {
	in := "hello\x00 \t\n\r café 日本語 🚀 \xef\xbf\xbe\xef\xbf\xbf \xff\xfe end"
	want := []byte("hello \t\n\r café 日本語 🚀  \uFFFD\uFFFD end")

	if err := iotest.TestReader(newXMLSanitizerReader(strings.NewReader(in)), want); err != nil {
		t.Fatalf("TestReader failed: %v", err)
	}
	if err := iotest.TestReader(newXMLSanitizerReader(iotest.OneByteReader(strings.NewReader(in))), want); err != nil {
		t.Fatalf("TestReader(OneByteReader) failed: %v", err)
	}
}

func TestXMLSanitizerReader_PropagatesError(t *testing.T) {
	boom := errors.New("boom")
	r := io.MultiReader(bytes.NewBufferString("abc\x00日本語"), iotest.ErrReader(boom))
	got, err := io.ReadAll(newXMLSanitizerReader(r))
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if string(got) != "abc日本語" {
		t.Errorf("partial output = %q, want %q", string(got), "abc日本語")
	}
}
