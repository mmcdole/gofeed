package shared

import (
	"io"
	"unicode/utf8"
)

// newXMLSanitizerReader wraps a UTF-8 io.Reader and produces valid UTF-8
// containing only characters allowed by XML 1.0 §2.2:
//
//	Char ::= #x9 | #xA | #xD | [#x20-#xD7FF] | [#xE000-#xFFFD] | [#x10000-#x10FFFF]
//
// Illegal C0 control characters and the U+FFFE/U+FFFF noncharacters are
// dropped, and invalid UTF-8 byte sequences (including surrogates and
// truncated multi-byte sequences) are replaced with U+FFFD. Multi-byte UTF-8
// runes split across underlying Read boundaries are reassembled cleanly.
func newXMLSanitizerReader(r io.Reader) io.Reader {
	return &xmlSanitizer{r: r}
}

type xmlSanitizer struct {
	r       io.Reader
	pending [utf8.UTFMax]byte // trailing incomplete UTF-8 bytes carried across Read calls
	pendLen int
	inBuf   []byte
	out     []byte
	outOff  int
	eof     bool
	err     error // deferred non-EOF error from r, surfaced after out is drained
}

func (s *xmlSanitizer) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for {
		if s.outOff < len(s.out) {
			n := copy(p, s.out[s.outOff:])
			s.outOff += n
			if s.outOff == len(s.out) {
				s.out = s.out[:0]
				s.outOff = 0
			}
			return n, nil
		}
		if s.err != nil {
			return 0, s.err
		}
		if s.eof {
			return 0, io.EOF
		}

		if s.inBuf == nil {
			s.inBuf = make([]byte, 4096)
		}
		copy(s.inBuf, s.pending[:s.pendLen])
		n, err := s.r.Read(s.inBuf[s.pendLen:])
		total := s.pendLen + n
		s.pendLen = 0

		if err == io.EOF {
			s.eof = true
		} else if err != nil {
			s.err = err
		}

		if total > 0 {
			s.sanitize(s.inBuf[:total], s.eof || s.err != nil)
		}
	}
}

func (s *xmlSanitizer) sanitize(data []byte, atEnd bool) {
	for i := 0; i < len(data); {
		// Fast path: copy runs of legal ASCII bytes verbatim without rune decoding.
		start := i
		for i < len(data) {
			b := data[i]
			if (b >= 0x20 && b < utf8.RuneSelf) || b == '\t' || b == '\n' || b == '\r' {
				i++
				continue
			}
			break
		}
		if i > start {
			s.out = append(s.out, data[start:i]...)
		}
		if i >= len(data) {
			break
		}

		// Illegal C0 control byte (< 0x20 other than \t, \n, \r): drop.
		if data[i] < utf8.RuneSelf {
			i++
			continue
		}

		// Multi-byte UTF-8 sequence.
		rem := data[i:]
		if !atEnd && len(rem) < utf8.UTFMax && !utf8.FullRune(rem) {
			s.pendLen = copy(s.pending[:], rem)
			return
		}

		r, size := utf8.DecodeRune(rem)
		if r == utf8.RuneError && size == 1 {
			s.out = utf8.AppendRune(s.out, utf8.RuneError)
			i++
			continue
		}
		if r == 0xFFFE || r == 0xFFFF {
			i += size
			continue
		}
		s.out = append(s.out, rem[:size]...)
		i += size
	}
}
