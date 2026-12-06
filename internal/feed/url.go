// Package feed provides format-agnostic, pure-stdlib primitives shared by the
// RSS, Atom, JSON Feed, and universal gofeed parsers: date parsing, document
// size limits, and RFC 3986 URL resolution.
package feed

import (
	"net/url"
	"strings"
)

const xmlWhitespace = " \t\r\n"

// ParseBaseURL parses an absolute base URL string, returning nil if empty,
// invalid, or relative (lacking a URI scheme).
func ParseBaseURL(raw string) *url.URL {
	raw = strings.Trim(raw, xmlWhitespace)
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return nil
	}
	return u
}

// ResolveRef resolves raw relative to base per RFC 3986 (including resolving
// an empty reference "" to base). When base is nil or relative, raw is trimmed
// and returned without normalizing through url.Parse.
func ResolveRef(base *url.URL, raw string) string {
	s := strings.Trim(raw, xmlWhitespace)
	if base == nil || base.Scheme == "" {
		return s
	}
	rel, err := url.Parse(s)
	if err != nil {
		return s
	}
	return base.ResolveReference(rel).String()
}

// ResolveURL resolves non-empty raw against base, keeping empty strings empty
// and leaving raw unchanged when base is nil or url.Parse rejects raw.
func ResolveURL(base *url.URL, raw string) string {
	s := strings.Trim(raw, xmlWhitespace)
	if s == "" {
		return ""
	}
	return ResolveRef(base, s)
}

// ResolveIRI resolves raw against base only when raw does not already carry an
// RFC 3986 URI scheme, preserving absolute IRIs character-for-character.
func ResolveIRI(base *url.URL, raw string) string {
	s := strings.Trim(raw, xmlWhitespace)
	if base == nil || base.Scheme == "" || s == "" || hasURIScheme(s) {
		return s
	}
	return ResolveURL(base, s)
}

func hasURIScheme(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == ':':
			return i > 0
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
		case i > 0 && ((c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.'):
		default:
			return false
		}
	}
	return false
}
