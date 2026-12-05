package shared

import (
	"bytes"
	"encoding/xml"
	"io"
	"mime"
	"strings"

	xpp "github.com/mmcdole/goxpp/v2"
	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/encoding/unicode/utf32"
	"golang.org/x/text/transform"
)

const xmlSniffSize = 1024

var (
	utf8BOM    = []byte{0xEF, 0xBB, 0xBF}
	utf16BEBOM = []byte{0xFE, 0xFF}
	utf16LEBOM = []byte{0xFF, 0xFE}
	utf32BEBOM = []byte{0x00, 0x00, 0xFE, 0xFF}
	utf32LEBOM = []byte{0xFF, 0xFE, 0x00, 0x00}
)

// NewXMLReader returns an io.Reader that decodes an XML byte stream to UTF-8,
// strips any leading BOM, and sanitizes illegal XML 1.0 characters (C0
// controls, U+FFFE, U+FFFF) while replacing invalid UTF-8 sequences with
// U+FFFD.
//
// Encoding is resolved lazily on the first Read by peeking up to 1024 bytes in
// precedence order:
//  1. Byte Order Mark (UTF-8, UTF-16BE/LE, UTF-32BE/LE)
//  2. BOM-less UTF-16/UTF-32 signature (XML 1.0 Appendix F.1)
//  3. XML declaration encoding="..." pseudo-attribute
//  4. Optional HTTP Content-Type charset parameter
//  5. UTF-8 default (XML 1.0 §4.3.3)
//
// Calling NewXMLReader on a reader already returned by NewXMLReader is a
// no-op, so callers that supply an HTTP Content-Type hint can pass the result
// directly into format parsers without double-decoding.
func NewXMLReader(r io.Reader, contentType string) io.Reader {
	if _, ok := r.(*xmlReader); ok {
		return r
	}
	return &xmlReader{
		src:         r,
		contentType: contentType,
	}
}

// NewXMLParser returns a pull parser configured for gofeed: input is decoded
// to clean UTF-8 up front via NewXMLReader, tokenization is non-strict with
// HTML entity definitions enabled, and CharsetReader is a no-op so
// encoding/xml never decodes a non-UTF-8 prolog declaration a second time.
func NewXMLParser(r io.Reader) *xpp.Parser {
	d := xml.NewDecoder(NewXMLReader(r, ""))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	d.CharsetReader = noopCharsetReader
	return xpp.New(d)
}

func noopCharsetReader(_ string, input io.Reader) (io.Reader, error) {
	return input, nil
}

type xmlReader struct {
	src         io.Reader
	contentType string
	out         io.Reader
	initErr     error
}

func (x *xmlReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if x.out == nil && x.initErr == nil {
		x.init()
	}
	if x.initErr != nil {
		return 0, x.initErr
	}
	return x.out.Read(p)
}

func (x *xmlReader) init() {
	buf := make([]byte, xmlSniffSize)
	n, err := io.ReadFull(x.src, buf)
	head := buf[:n]

	var tail io.Reader
	switch {
	case err == nil:
		tail = x.src
	case err == io.EOF || err == io.ErrUnexpectedEOF:
		if n == 0 {
			x.initErr = io.EOF
			return
		}
	default:
		if n == 0 {
			x.initErr = err
			return
		}
		tail = errReader{err: err}
	}

	enc, skipBOM := sniffXMLEncoding(head, x.contentType)
	head = head[skipBOM:]

	var raw io.Reader = bytes.NewReader(head)
	if tail != nil {
		raw = io.MultiReader(raw, tail)
	}
	if enc != nil {
		raw = transform.NewReader(raw, enc.NewDecoder())
	}
	x.out = newXMLSanitizerReader(raw)
}

type errReader struct {
	err error
}

func (e errReader) Read([]byte) (int, error) {
	return 0, e.err
}

// sniffXMLEncoding determines the character encoding and leading BOM length
// from the initial bytes of an XML stream and an optional HTTP Content-Type
// header. A nil Encoding means UTF-8.
func sniffXMLEncoding(head []byte, contentType string) (encoding.Encoding, int) {
	// 1. BOM is authoritative per WHATWG Encoding Standard and RFC 7303 §3.3.
	// Check UTF-32LE before UTF-16LE since both begin with FF FE.
	switch {
	case bytes.HasPrefix(head, utf8BOM):
		return nil, len(utf8BOM)
	case bytes.HasPrefix(head, utf32BEBOM):
		return utf32.UTF32(utf32.BigEndian, utf32.IgnoreBOM), len(utf32BEBOM)
	case bytes.HasPrefix(head, utf32LEBOM):
		return utf32.UTF32(utf32.LittleEndian, utf32.IgnoreBOM), len(utf32LEBOM)
	case bytes.HasPrefix(head, utf16BEBOM):
		return unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM), len(utf16BEBOM)
	case bytes.HasPrefix(head, utf16LEBOM):
		return unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM), len(utf16LEBOM)
	}

	// 2. BOM-less UTF-32 / UTF-16 autodetection (XML 1.0 Appendix F.1).
	if enc := sniffUTF16Or32WithoutBOM(head); enc != nil {
		return enc, 0
	}

	// 3. XML declaration encoding="..." pseudo-attribute.
	if label := parseXMLDeclEncoding(head); label != "" {
		if enc, ok := lookupASCIIEncoding(label); ok {
			return enc, 0
		}
	}

	// 4. Optional HTTP Content-Type charset parameter.
	if label := parseContentTypeCharset(contentType); label != "" {
		if enc, ok := lookupASCIIEncoding(label); ok {
			return enc, 0
		}
	}

	// 5. XML 1.0 §4.3.3 default: UTF-8.
	return nil, 0
}

// sniffUTF16Or32WithoutBOM detects BOM-less UTF-32 and UTF-16 XML streams by
// checking the null-byte pattern of the first two code units. Checking two
// code units avoids misclassifying a corrupt single-byte stream that happens
// to start with a stray NUL byte.
func sniffUTF16Or32WithoutBOM(head []byte) encoding.Encoding {
	if len(head) >= 8 {
		if head[0] == 0 && head[1] == 0 && head[2] == 0 && isXMLStartByte(head[3]) &&
			head[4] == 0 && head[5] == 0 && head[6] == 0 && isASCIIPrintableOrWS(head[7]) {
			return utf32.UTF32(utf32.BigEndian, utf32.IgnoreBOM)
		}
		if isXMLStartByte(head[0]) && head[1] == 0 && head[2] == 0 && head[3] == 0 &&
			isASCIIPrintableOrWS(head[4]) && head[5] == 0 && head[6] == 0 && head[7] == 0 {
			return utf32.UTF32(utf32.LittleEndian, utf32.IgnoreBOM)
		}
	}
	if len(head) >= 4 {
		if head[0] == 0 && isXMLStartByte(head[1]) && head[2] == 0 && isASCIIPrintableOrWS(head[3]) {
			return unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM)
		}
		if isXMLStartByte(head[0]) && head[1] == 0 && isASCIIPrintableOrWS(head[2]) && head[3] == 0 {
			return unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM)
		}
	}
	return nil
}

func isXMLStartByte(b byte) bool {
	return b == '<' || isXMLSpace(b)
}

func isXMLSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

func isASCIIPrintableOrWS(b byte) bool {
	return (b >= 0x20 && b <= 0x7E) || isXMLSpace(b)
}

// parseXMLDeclEncoding extracts the encoding pseudo-attribute from a leading
// XML declaration (<?xml ... encoding="..."?>), returning "" if absent.
func parseXMLDeclEncoding(head []byte) string {
	s := bytes.TrimLeft(head, " \t\r\n")
	if !bytes.HasPrefix(s, []byte("<?xml")) {
		return ""
	}
	s = s[len("<?xml"):]
	// Require whitespace after "<?xml" so <?xml-stylesheet ...?> does not match.
	if len(s) == 0 || !isXMLSpace(s[0]) {
		return ""
	}
	end := bytes.Index(s, []byte("?>"))
	if end < 0 {
		return ""
	}
	decl := s[:end]

	for i := 0; i < len(decl); {
		wsStart := i
		for i < len(decl) && isXMLSpace(decl[i]) {
			i++
		}
		if i == wsStart || i >= len(decl) {
			break
		}

		nameStart := i
		for i < len(decl) && !isXMLSpace(decl[i]) && decl[i] != '=' {
			i++
		}
		name := decl[nameStart:i]

		for i < len(decl) && isXMLSpace(decl[i]) {
			i++
		}
		if i >= len(decl) || decl[i] != '=' {
			break
		}
		i++
		for i < len(decl) && isXMLSpace(decl[i]) {
			i++
		}
		if i >= len(decl) || (decl[i] != '"' && decl[i] != '\'') {
			break
		}
		quote := decl[i]
		i++

		valStart := i
		for i < len(decl) && decl[i] != quote {
			i++
		}
		if i >= len(decl) {
			break
		}
		val := decl[valStart:i]
		i++

		if string(name) == "encoding" {
			return strings.TrimSpace(string(val))
		}
	}
	return ""
}

func parseContentTypeCharset(contentType string) string {
	if strings.TrimSpace(contentType) == "" {
		return ""
	}
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(params["charset"])
}

// lookupASCIIEncoding resolves a charset label for a stream whose leading
// bytes are ASCII-compatible. Returns (nil, true) for UTF-8 (including
// misdeclared UTF-16/UTF-32 labels on 8-bit streams), (enc, true) for a valid
// non-UTF-8 encoding, and (nil, false) for unrecognized labels.
func lookupASCIIEncoding(label string) (encoding.Encoding, bool) {
	label = strings.TrimSpace(label)
	if label == "" {
		return nil, false
	}
	lower := strings.ToLower(label)
	if strings.HasPrefix(lower, "utf-16") || strings.HasPrefix(lower, "utf-32") ||
		lower == "utf16" || lower == "utf32" || lower == "ucs-2" || lower == "ucs-4" {
		return nil, true
	}
	enc, name := charset.Lookup(label)
	if enc == nil || name == "replacement" {
		return nil, false
	}
	if name == "utf-8" || name == "utf-16be" || name == "utf-16le" {
		return nil, true
	}
	return enc, true
}
