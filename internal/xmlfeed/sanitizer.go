package xmlfeed

import (
	"io"
	"unicode/utf8"
)

const (
	ctxNormal uint8 = iota
	ctxComment
	ctxCDATA
)

const (
	refNone uint8 = iota
	refAmp        // saw '&'
	refHash       // saw "&#"
	refDigits     // scanning digits after "&#" or "&#x"
)

const (
	commentOpen = "<!--"
	cdataOpen   = "<![CDATA["
)

type xmlSanitizer struct {
	r       io.Reader
	pending [utf8.UTFMax]byte
	pendLen int
	inBuf   []byte
	out     []byte
	outOff  int
	eof     bool
	err     error

	ctx          uint8
	dashCount    uint8 // consecutive '-' seen in ctxComment
	bracketCount uint8 // consecutive ']' seen in ctxCDATA

	markBuf [len(cdataOpen)]byte
	markLen int

	refState  uint8
	refHex    bool
	refDigits int
	refZeros  int
	refCP     uint32
	refSig    []byte
}

// newXMLSanitizerReader wraps a UTF-8 io.Reader and produces valid UTF-8
// containing only characters allowed by XML 1.0 §2.2:
//
//	Char ::= #x9 | #xA | #xD | [#x20-#xD7FF] | [#xE000-#xFFFD] | [#x10000-#x10FFFF]
//
// Illegal C0 control characters, U+FFFE/U+FFFF noncharacters, and numeric
// character references to illegal XML 1.0 code points outside comments and
// CDATA sections (such as &#x08;, &#0;, surrogates, and &#xFFFF;) are dropped.
// Invalid UTF-8 byte sequences (including surrogates and truncated multi-byte
// sequences) are replaced with U+FFFD. Multi-byte UTF-8 runes, CDATA/comment
// delimiters, and character references split across underlying Read boundaries
// are handled consistently regardless of chunk size.
func newXMLSanitizerReader(r io.Reader) io.Reader {
	return &xmlSanitizer{r: r}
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

		atEnd := s.eof || s.err != nil
		if total > 0 {
			s.sanitize(s.inBuf[:total], atEnd)
		}
		if atEnd {
			s.flushPendingState()
		}
	}
}

func (s *xmlSanitizer) sanitize(data []byte, atEnd bool) {
	for i := 0; i < len(data); {
		if s.refState == refNone && s.markLen == 0 {
			start := i
			switch s.ctx {
			case ctxNormal:
				for i < len(data) {
					b := data[i]
					if (b >= 0x20 && b < utf8.RuneSelf) || b == '\t' || b == '\n' || b == '\r' {
						if b == '&' && (i+1 >= len(data) || data[i+1] == '#' || data[i+1] < 0x20 || data[i+1] >= utf8.RuneSelf) {
							break
						}
						if b == '<' && (i+1 >= len(data) || data[i+1] == '!' || data[i+1] < 0x20 || data[i+1] >= utf8.RuneSelf) {
							break
						}
						i++
						continue
					}
					break
				}
			case ctxCDATA:
				for i < len(data) {
					b := data[i]
					if (b >= 0x20 && b < utf8.RuneSelf) || b == '\t' || b == '\n' || b == '\r' {
						if b == ']' || (s.bracketCount == 2 && b == '>') {
							break
						}
						s.bracketCount = 0
						i++
						continue
					}
					break
				}
			case ctxComment:
				for i < len(data) {
					b := data[i]
					if (b >= 0x20 && b < utf8.RuneSelf) || b == '\t' || b == '\n' || b == '\r' {
						if b == '-' || (s.dashCount == 2 && b == '>') {
							break
						}
						s.dashCount = 0
						i++
						continue
					}
					break
				}
			}
			if i > start {
				s.out = append(s.out, data[start:i]...)
			}
			if i >= len(data) {
				break
			}
		}

		b := data[i]

		// Handle non-ASCII UTF-8 runes uniformly across all contexts.
		if b >= utf8.RuneSelf {
			rem := data[i:]
			if !atEnd && len(rem) < utf8.UTFMax && !utf8.FullRune(rem) {
				s.pendLen = copy(s.pending[:], rem)
				return
			}
			r, size := utf8.DecodeRune(rem)
			if r == utf8.RuneError && size == 1 {
				s.flushPendingState()
				s.dashCount, s.bracketCount = 0, 0
				s.out = utf8.AppendRune(s.out, utf8.RuneError)
				i++
				continue
			}
			if r == 0xFFFE || r == 0xFFFF {
				// Drop illegal XML 1.0 noncharacters without breaking any
				// in-progress marker or reference state.
				i += size
				continue
			}
			s.flushPendingState()
			s.dashCount, s.bracketCount = 0, 0
			s.out = append(s.out, rem[:size]...)
			i += size
			continue
		}

		// Drop illegal ASCII C0 control characters across all contexts without
		// flushing in-progress marker or numeric reference state (prevents
		// inputs like "&#\x008;" from synthesizing an illegal "&#8;").
		if b < 0x20 && b != '\t' && b != '\n' && b != '\r' {
			i++
			continue
		}

		// Process legal ASCII byte in current state.
		if s.ctx == ctxCDATA {
			s.out = append(s.out, b)
			switch {
			case b == ']':
				if s.bracketCount < 2 {
					s.bracketCount++
				}
			case b == '>' && s.bracketCount == 2:
				s.ctx = ctxNormal
				s.bracketCount = 0
			default:
				s.bracketCount = 0
			}
			i++
			continue
		}

		if s.ctx == ctxComment {
			s.out = append(s.out, b)
			switch {
			case b == '-':
				if s.dashCount < 2 {
					s.dashCount++
				}
			case b == '>' && s.dashCount == 2:
				s.ctx = ctxNormal
				s.dashCount = 0
			default:
				s.dashCount = 0
			}
			i++
			continue
		}

		// ctxNormal: advance an in-progress numeric character reference.
		if s.refState != refNone {
			if s.stepRef(b) {
				i++
			}
			continue
		}

		// ctxNormal: advance an in-progress "<!--" or "<![CDATA[" prefix.
		if s.markLen > 0 {
			if s.stepMark(b) {
				i++
			}
			continue
		}

		// ctxNormal: start a marker or numeric character reference.
		if b == '&' {
			s.refState = refAmp
			s.refHex = false
			s.refDigits = 0
			s.refZeros = 0
			s.refCP = 0
			s.refSig = s.refSig[:0]
			i++
			continue
		}
		if b == '<' {
			s.markBuf[0] = '<'
			s.markLen = 1
			i++
			continue
		}

		s.out = append(s.out, b)
		i++
	}
}

// stepRef feeds one legal ASCII byte into an in-progress numeric character
// reference. Returns true if b was consumed, or false if the partial reference
// was flushed and b must be re-processed in ctxNormal.
func (s *xmlSanitizer) stepRef(b byte) bool {
	switch s.refState {
	case refAmp:
		if b == '#' {
			s.refState = refHash
			return true
		}
		s.flushRef()
		return false

	case refHash:
		if b == 'x' {
			s.refHex = true
			s.refState = refDigits
			return true
		}
		s.refState = refDigits
		return s.stepRef(b)

	case refDigits:
		if b == ';' {
			if s.refDigits > 0 && !isLegalXMLChar(s.refCP) {
				// Drop illegal XML 1.0 numeric character reference.
				s.resetRef()
				return true
			}
			s.flushRef()
			s.out = append(s.out, ';')
			return true
		}
		var d uint32
		switch {
		case b >= '0' && b <= '9':
			d = uint32(b - '0')
		case s.refHex && b >= 'a' && b <= 'f':
			d = uint32(b-'a') + 10
		case s.refHex && b >= 'A' && b <= 'F':
			d = uint32(b-'A') + 10
		default:
			s.flushRef()
			return false
		}
		s.refDigits++
		if s.refCP == 0 && b == '0' {
			s.refZeros++
			return true
		}
		if s.refCP <= 0x10FFFF {
			if s.refHex {
				s.refCP = s.refCP*16 + d
			} else {
				s.refCP = s.refCP*10 + d
			}
		}
		s.refSig = append(s.refSig, b)
		return true
	}
	return true
}

func (s *xmlSanitizer) resetRef() {
	s.refState = refNone
	s.refHex = false
	s.refDigits = 0
	s.refZeros = 0
	s.refCP = 0
	s.refSig = s.refSig[:0]
}

func (s *xmlSanitizer) flushRef() {
	if s.refState == refNone {
		return
	}
	s.out = append(s.out, '&')
	if s.refState >= refHash {
		s.out = append(s.out, '#')
	}
	if s.refHex {
		s.out = append(s.out, 'x')
	}
	for range s.refZeros {
		s.out = append(s.out, '0')
	}
	s.out = append(s.out, s.refSig...)
	s.resetRef()
}

// stepMark feeds one legal ASCII byte into an in-progress "<!--" or "<![CDATA["
// prefix. Returns true if b was consumed, or false if markBuf was flushed and b
// must be re-processed in ctxNormal.
func (s *xmlSanitizer) stepMark(b byte) bool {
	s.markBuf[s.markLen] = b
	nextLen := s.markLen + 1
	cand := string(s.markBuf[:nextLen])

	if cand == commentOpen {
		s.out = append(s.out, commentOpen...)
		s.markLen = 0
		s.ctx = ctxComment
		s.dashCount = 0
		return true
	}
	if cand == cdataOpen {
		s.out = append(s.out, cdataOpen...)
		s.markLen = 0
		s.ctx = ctxCDATA
		s.bracketCount = 0
		return true
	}
	if (nextLen < len(commentOpen) && commentOpen[:nextLen] == cand) ||
		(nextLen < len(cdataOpen) && cdataOpen[:nextLen] == cand) {
		s.markLen = nextLen
		return true
	}

	s.out = append(s.out, s.markBuf[:s.markLen]...)
	s.markLen = 0
	return false
}

func (s *xmlSanitizer) flushPendingState() {
	if s.refState != refNone {
		s.flushRef()
	}
	if s.markLen > 0 {
		s.out = append(s.out, s.markBuf[:s.markLen]...)
		s.markLen = 0
	}
}

func isLegalXMLChar(cp uint32) bool {
	return cp == 0x09 || cp == 0x0A || cp == 0x0D ||
		(cp >= 0x20 && cp <= 0xD7FF) ||
		(cp >= 0xE000 && cp <= 0xFFFD) ||
		(cp >= 0x10000 && cp <= 0x10FFFF)
}
