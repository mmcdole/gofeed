package xmlfeed

import (
	"bytes"
	"encoding/xml"
	"io"
	"mime"
	"strings"

	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/encoding/unicode/utf32"
	"golang.org/x/text/transform"
)

const xmlSniffSize = 1024

var (
	utf8BOM    = []byte{0xEF, 0xBB, 0xBF}
	utf32BEBOM = []byte{0x00, 0x00, 0xFE, 0xFF}
	utf32LEBOM = []byte{0xFF, 0xFE, 0x00, 0x00}
	utf16BEBOM = []byte{0xFE, 0xFF}
	utf16LEBOM = []byte{0xFF, 0xFE}
	encAttrKey = []byte("encoding")
)

// newXMLReader returns an io.Reader that decodes an XML byte stream to UTF-8,
// strips any leading BOM, and sanitizes illegal XML 1.0 characters (C0
// controls, U+FFFE, U+FFFF) while replacing invalid UTF-8 sequences with
// U+FFFD.
//
// Encoding is resolved lazily on the first Read by peeking up to 1024 bytes in
// precedence order:
//  1. Byte Order Mark (UTF-8, UTF-32BE/LE, UTF-16BE/LE)
//  2. BOM-less UTF-16 signature (XML 1.0 Appendix F.1)
//  3. XML declaration encoding="..." pseudo-attribute
//  4. Optional HTTP Content-Type charset parameter
//  5. UTF-8 default (XML 1.0 §4.3.3)
//
// Calling newXMLReader on a reader already returned by newXMLReader is a no-op.
func newXMLReader(r io.Reader, contentType string) io.Reader {
	if _, ok := r.(*xmlReader); ok {
		return r
	}
	return &xmlReader{
		src:         r,
		contentType: contentType,
	}
}

// NewXMLDecoder constructs an encoding/xml.Decoder over a decoded, sanitized
// UTF-8 stream with Strict=false, HTML entity definitions enabled, and a no-op
// CharsetReader so non-UTF-8 prolog declarations are never decoded twice.
func NewXMLDecoder(r io.Reader, contentType string) *xml.Decoder {
	d := xml.NewDecoder(newXMLReader(r, contentType))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	d.CharsetReader = noopCharsetReader
	return d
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
	// Read directly instead of io.ReadFull so a genuine io.ErrUnexpectedEOF
	// from x.src (e.g., truncated gzip or chunked stream) is never mistaken
	// for clean io.EOF on a short document.
	var n int
	var err error
	for n < len(buf) && err == nil {
		var nn int
		nn, err = x.src.Read(buf[n:])
		n += nn
	}
	head := buf[:n]

	var tail io.Reader
	switch {
	case err == nil:
		tail = x.src
	case err == io.EOF:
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

func sniffXMLEncoding(head []byte, contentType string) (encoding.Encoding, int) {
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

	if enc := sniffUTF16WithoutBOM(head); enc != nil {
		return enc, 0
	}

	if label := parseXMLDeclEncoding(head); label != "" {
		if enc, ok := lookupASCIIEncoding(label); ok {
			return enc, 0
		}
	}

	if _, label := ParseContentType(contentType); label != "" {
		if enc, ok := lookupASCIIEncoding(label); ok {
			return enc, 0
		}
	}

	return nil, 0
}

func sniffUTF16WithoutBOM(head []byte) encoding.Encoding {
	// Skip optional UTF-16BE whitespace pairs, then require '<' followed by a
	// markup start byte ('?', '!', or ASCII XML name-start byte).
	for i := 0; i+3 < len(head); i += 2 {
		if head[i] != 0 {
			break
		}
		if isXMLSpace(head[i+1]) {
			continue
		}
		if head[i+1] == '<' && head[i+2] == 0 && isXMLMarkupAfterLT(head[i+3]) {
			return unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM)
		}
		break
	}
	// Same check for UTF-16LE.
	for i := 0; i+3 < len(head); i += 2 {
		if head[i+1] != 0 {
			break
		}
		if isXMLSpace(head[i]) {
			continue
		}
		if head[i] == '<' && head[i+3] == 0 && isXMLMarkupAfterLT(head[i+2]) {
			return unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM)
		}
		break
	}
	return nil
}

func isXMLMarkupAfterLT(b byte) bool {
	return b == '?' || b == '!' || b == '_' || b == ':' ||
		(b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func parseXMLDeclEncoding(head []byte) string {
	s := bytes.TrimLeft(head, " \t\r\n")
	// Tolerate leading XML comments before <?xml ...?> seen in wild feeds.
	for bytes.HasPrefix(s, []byte("<!--")) {
		end := bytes.Index(s[4:], []byte("-->"))
		if end < 0 {
			return ""
		}
		s = bytes.TrimLeft(s[4+end+3:], " \t\r\n")
	}
	if !bytes.HasPrefix(s, []byte("<?xml")) {
		return ""
	}
	s = s[len("<?xml"):]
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

		if bytes.Equal(name, encAttrKey) {
			return strings.TrimSpace(string(val))
		}
	}
	return ""
}

// ParseContentType extracts the effective media type and charset parameter
// from an HTTP Content-Type header value, tolerating duplicate or comma-joined
// values (for example "application/rss+xml, text/xml; charset=ISO-8859-1").
// When multiple values are present, the last valid media type and the last
// explicit charset win.
func ParseContentType(contentType string) (mediaType, charset string) {
	ct := strings.TrimSpace(contentType)
	if ct == "" {
		return "", ""
	}
	if mt, params, err := mime.ParseMediaType(ct); err == nil {
		return mt, strings.TrimSpace(params["charset"])
	}
	parts := splitMediaTypes(ct)
	for i := len(parts) - 1; i >= 0; i-- {
		part := strings.TrimSpace(parts[i])
		if part == "" {
			continue
		}
		mt, params, err := mime.ParseMediaType(part)
		if err != nil {
			continue
		}
		if mediaType == "" {
			mediaType = mt
		}
		if charset == "" {
			charset = strings.TrimSpace(params["charset"])
		}
		if mediaType != "" && charset != "" {
			break
		}
	}
	return mediaType, charset
}

// splitMediaTypes splits a comma-joined Content-Type string on commas outside
// double-quoted parameter values.
func splitMediaTypes(s string) []string {
	var parts []string
	start := 0
	inQuotes := false
	escaped := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			escaped = false
			continue
		}
		switch c {
		case '\\':
			if inQuotes {
				escaped = true
			}
		case '"':
			inQuotes = !inQuotes
		case ',':
			if !inQuotes {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, s[start:])
	return parts
}

// legacyCharsetAliases maps non-WHATWG codepage labels commonly emitted by
// older CMSes and feed generators to canonical WHATWG encoding labels.
var legacyCharsetAliases = map[string]string{
	"cp-1250": "windows-1250",
	"cp-1251": "windows-1251",
	"cp-1252": "windows-1252",
	"cp-1253": "windows-1253",
	"cp-1254": "windows-1254",
	"cp-1255": "windows-1255",
	"cp-1256": "windows-1256",
	"cp-1257": "windows-1257",
	"cp-1258": "windows-1258",
	"cp874":   "windows-874",
	"cp-874":  "windows-874",
	"cp949":   "euc-kr",
	"cp-949":  "euc-kr",
	"uhc":     "euc-kr",
}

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
	if canonical, ok := legacyCharsetAliases[lower]; ok {
		label = canonical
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

func isXMLSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}
