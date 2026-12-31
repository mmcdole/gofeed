// Feed date parsing.
//
// Why this does not just loop over stdlib time.Parse layouts:
//  1. Determinism: time.Parse resolves named zones (EST, PDT, JST, etc.) using
//     the host's time.Local, producing a 0 offset whenever the abbreviation
//     doesn't match the local machine. Feed parsing must produce identical
//     instants on every host.
//  2. Real-world quirks: wild feeds mix optional seconds, single-digit fields,
//     12-hour AM/PM, 24:00 midnight rollover, lowercase RFC 3339 t/z, >9
//     fractional digits, comma decimals, RFC 5322 comments/FWS, combined
//     offset+label zones ("GMT-0700", "-0700 MST"), and wrong weekdays.
//     Covering those with time.Parse requires a 60+ layout table plus ad-hoc
//     pre-processing.
//  3. Speed: trying dozens of layouts allocates a *time.ParseError per miss.
//     Hand-parsed ISO 8601 and RFC 5322 fast paths run in ~40-90 ns with
//     0-1 allocs.
//
// Architecture:
//   - Stage 1 (parseISO8601): ISO 8601, RFC 3339, and W3CDTF.
//   - Stage 2 (parseRFC5322): RFC 5322/1123/822/850 and month-name dates.
//   - Stage 3 (parseFallbackLayouts): rare tail formats (Unix/ANSIC/Ruby, dot,
//     and slash dates) delegated to time.ParseInLocation(..., time.UTC) with
//     deterministic named-zone resolution.
//
// Correctness is verified in date_test.go against stdlib time.Parse across
// standard layouts, under non-UTC host time.Local overrides, on calendar and
// rollover edge cases, and via FuzzParseDate.

package feed

import (
	"fmt"
	"strings"
	"time"
)

// ParseDate parses a feed date string (RFC 3339 / ISO 8601 / W3CDTF,
// RFC 5322 / RFC 1123 / RFC 822 / RFC 850, and common CMS/human layouts),
// preserving the parsed timezone offset deterministically without consulting
// the host's local timezone.
//
// For ambiguous slash or hyphen numeric dates (e.g. "02/01/2006"), day-first
// (DD/MM/YYYY) is tried before month-first (MM/DD/YYYY).
func ParseDate(ds string) (time.Time, error) {
	d := strings.TrimSpace(ds)
	if d == "" {
		return time.Time{}, fmt.Errorf("date string is empty")
	}
	if !hasASCIIDigit(d) {
		return time.Time{}, fmt.Errorf("failed to parse date: %s", ds)
	}
	// RFC 5322 FWS allows tabs and folded newlines between tokens.
	if strings.ContainsAny(d, "\t\r\n") {
		d = strings.Join(strings.Fields(d), " ")
	}
	// Strip RFC 5322 parenthesized comments such as "(CST)" or "(UTC)".
	if strings.IndexByte(d, '(') >= 0 {
		d = stripComments(d)
		if d == "" {
			return time.Time{}, fmt.Errorf("failed to parse date: %s", ds)
		}
	}

	if t, ok := parseISO8601(d); ok {
		return t, nil
	}
	if t, ok := parseRFC5322(d); ok {
		return t, nil
	}
	if t, ok := parseFallbackLayouts(d); ok {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("failed to parse date: %s", ds)
}

// --- Stage 1: ISO 8601 / RFC 3339 / W3CDTF ---

// parseISO8601 parses ISO 8601, RFC 3339, and W3CDTF date/time strings:
// YYYY-MM, YYYY-MM-DD (or YYYY-M-D), optional time separated by T/t/space/" T"/" at "
// (including 24:00[:00] midnight rollover and arbitrary fractional seconds),
// and optional Z/z, numeric offset (±HH:MM, ±HHMM, ±HH, ±HH:MM:SS), or named
// timezone abbreviation.
func parseISO8601(s string) (time.Time, bool) {
	// Require 4-digit year followed by '-' (allows optional leading weekday,
	// e.g. "Mon, 2006-01-02 15:04").
	s = trimOptionalWeekday(s)
	if len(s) < 7 || !isDigit(s[0]) || !isDigit(s[1]) || !isDigit(s[2]) || !isDigit(s[3]) || s[4] != '-' {
		return time.Time{}, false
	}
	year := int(s[0]-'0')*1000 + int(s[1]-'0')*100 + int(s[2]-'0')*10 + int(s[3]-'0')
	i := 5

	month, i, ok := readDigits(s, i, 1, 2)
	if !ok {
		return time.Time{}, false
	}
	// W3CDTF YYYY-MM.
	if i == len(s) {
		return buildTime(year, month, 1, 0, 0, 0, 0, false, time.UTC)
	}
	if s[i] != '-' {
		return time.Time{}, false
	}
	i++

	day, i, ok := readDigits(s, i, 1, 2)
	if !ok {
		return time.Time{}, false
	}
	if i == len(s) {
		return buildTime(year, month, day, 0, 0, 0, 0, false, time.UTC)
	}

	// Separator between date and time: T, t, space, " T", or " at ".
	switch s[i] {
	case 'T', 't':
		i++
	case ' ':
		i = skipSpaces(s, i)
		if strings.HasPrefix(s[i:], "at ") || strings.HasPrefix(s[i:], "AT ") {
			i = skipSpaces(s, i+3)
		} else if i < len(s) && (s[i] == 'T' || s[i] == 't') {
			i++
		}
	default:
		return time.Time{}, false
	}

	hour, min, sec, nsec, endOfDay, i, ok := parseClock(s, i)
	if !ok {
		return time.Time{}, false
	}

	i = skipSpaces(s, i)
	loc := time.UTC
	if i < len(s) {
		loc, ok = parseZone(s[i:])
		if !ok {
			return time.Time{}, false
		}
	}
	return buildTime(year, month, day, hour, min, sec, nsec, endOfDay, loc)
}

// --- Stage 2: RFC 5322 / RFC 1123 / RFC 822 / RFC 850 / Month-Name Dates ---

// parseRFC5322 parses RSS/RFC 5322/822/850/1123 and natural month-name dates:
// optional weekday, either "DD Mon YYYY" (or "DD-Mon-YY") or "Mon DD[,] YYYY",
// optional time (24h or 12h AM/PM, optional seconds, 24:00 midnight rollover),
// and optional numeric offset or named timezone abbreviation.
func parseRFC5322(s string) (time.Time, bool) {
	s = trimOptionalWeekday(s)
	if s == "" {
		return time.Time{}, false
	}

	var year, month, day, i int
	var ok bool

	if isDigit(s[0]) {
		// Day-first: "2 Jan 2006", "02-Aug-50", "02 January 2006"
		day, i, ok = readDigits(s, 0, 1, 2)
		if !ok || i >= len(s) {
			return time.Time{}, false
		}
		sep := s[i]
		if sep != ',' && sep != ' ' && sep != '-' {
			return time.Time{}, false
		}
		i = skipSpaces(s, i+1)
		month, i, ok = readMonthName(s, i)
		if !ok {
			return time.Time{}, false
		}
		if i < len(s) && (s[i] == ',' || s[i] == '-') {
			i++
		}
		i = skipSpaces(s, i)
		year, i, ok = readYear(s, i)
		if !ok {
			return time.Time{}, false
		}
	} else {
		// Month-first: "Jan 2, 2006", "January 02 2006"
		month, i, ok = readMonthName(s, 0)
		if !ok {
			return time.Time{}, false
		}
		if i < len(s) && (s[i] == '.' || s[i] == '-') {
			i++
		}
		i = skipSpaces(s, i)
		day, i, ok = readDigits(s, i, 1, 2)
		if !ok {
			return time.Time{}, false
		}
		if i < len(s) && (s[i] == ',' || s[i] == '-') {
			i++
		}
		i = skipSpaces(s, i)
		// Reject "Mon Jan 2 15:04:05 2006" here (time before year) so Stage 3
		// UnixDate/ANSIC/RubyDate handles it cleanly.
		if i < len(s) {
			if _, next, ok2 := readDigits(s, i, 1, 2); ok2 && next < len(s) && s[next] == ':' {
				return time.Time{}, false
			}
		}
		year, i, ok = readYear(s, i)
		if !ok {
			return time.Time{}, false
		}
	}

	// Optional comma after year ("Mon, 2 January 2006, 15:04 -0700").
	if i < len(s) && s[i] == ',' {
		i++
	}
	i = skipSpaces(s, i)

	// Date-only (no time component).
	if i == len(s) {
		return buildTime(year, month, day, 0, 0, 0, 0, false, time.UTC)
	}

	// Optional Drupal-style " - " separator between year and clock
	// ("Tuesday, June 25, 2019 - 19:32").
	if s[i] == '-' && i+1 < len(s) && s[i+1] == ' ' {
		i = skipSpaces(s, i+1)
	}

	hour, min, sec, nsec, endOfDay, i, ok := parseClock(s, i)
	if !ok {
		return time.Time{}, false
	}

	i = skipSpaces(s, i)
	loc := time.UTC
	if i < len(s) {
		loc, ok = parseZone(s[i:])
		if !ok {
			return time.Time{}, false
		}
	}
	return buildTime(year, month, day, hour, min, sec, nsec, endOfDay, loc)
}

// --- Stage 3: Compact Fallback Layouts (UnixDate, Dot/Slash Dates) ---

func parseFallbackLayouts(d string) (time.Time, bool) {
	numeric := fallbackWeekdayNumericLayouts
	named := fallbackWeekdayNamedZoneLayouts
	if isDigit(d[0]) {
		numeric = fallbackDigitNumericLayouts
		named = fallbackDigitNamedZoneLayouts
	}
	for _, f := range numeric {
		if t, err := time.ParseInLocation(f, d, time.UTC); err == nil {
			return t, true
		}
	}
	for _, f := range named {
		t, err := time.ParseInLocation(f, d, time.UTC)
		if err != nil {
			continue
		}
		if t, ok := resolveNamedZone(t); ok {
			return t, true
		}
	}
	return time.Time{}, false
}

// resolveNamedZone maps a zone name parsed by time.ParseInLocation(..., time.UTC)
// to its deterministic fixed offset. Rejects unrecognized abbreviations so
// trailing garbage cannot parse silently as UTC.
func resolveNamedZone(t time.Time) (time.Time, bool) {
	name, offset := t.Zone()
	if name == "" {
		return t, true
	}
	loc, want, ok := lookupZoneAbbrev(strings.ToUpper(name), name)
	if !ok {
		return time.Time{}, false
	}
	if loc == time.UTC || want != offset {
		return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(),
			t.Minute(), t.Second(), t.Nanosecond(), loc), true
	}
	return t, true
}

func lookupZoneAbbrev(upper, display string) (*time.Location, int, bool) {
	off, ok := timezoneAbbreviations[upper]
	if !ok {
		return nil, 0, false
	}
	if off == 0 && (upper == "UTC" || upper == "GMT" || upper == "UT") {
		return time.UTC, 0, true
	}
	return time.FixedZone(display, off), off, true
}

// --- Parsing Primitives ---

func parseClock(s string, i int) (hour, min, sec, nsec int, endOfDay bool, next int, ok bool) {
	hour, i, ok = readDigits(s, i, 1, 2)
	if !ok || i >= len(s) || s[i] != ':' {
		return 0, 0, 0, 0, false, i, false
	}
	i++

	min, i, ok = readDigits(s, i, 1, 2)
	if !ok {
		return 0, 0, 0, 0, false, i, false
	}

	if i < len(s) && s[i] == ':' {
		i++
		sec, i, ok = readDigits(s, i, 1, 2)
		if !ok {
			return 0, 0, 0, 0, false, i, false
		}
		// Optional fractional seconds ('.' or ','); accept >9 digits by
		// keeping the 9 most-significant nanosecond digits.
		if i < len(s) && (s[i] == '.' || s[i] == ',') {
			i++
			fracStart := i
			scale := 100_000_000
			for i < len(s) && isDigit(s[i]) {
				if scale > 0 {
					nsec += int(s[i]-'0') * scale
					scale /= 10
				}
				i++
			}
			if i == fracStart {
				return 0, 0, 0, 0, false, i, false
			}
		}
	}

	// Optional 12-hour meridiem ("AM", "PM", "am", "pm", "a.m.", "p.m.").
	j := skipSpaces(s, i)
	if mer, afterMer, hasMer := readMeridiem(s, j); hasMer {
		if hour < 1 || hour > 12 {
			return 0, 0, 0, 0, false, i, false
		}
		if mer == "pm" && hour != 12 {
			hour += 12
		} else if mer == "am" && hour == 12 {
			hour = 0
		}
		i = afterMer
	} else if hour == 24 {
		if min != 0 || sec != 0 || nsec != 0 {
			return 0, 0, 0, 0, false, i, false
		}
		hour = 0
		endOfDay = true
	}

	return hour, min, sec, nsec, endOfDay, i, true
}

// parseZone parses a trailing timezone token: Z/z, numeric offsets (±HHMM,
// ±HH:MM, ±HH, ±HH:MM:SS, with optional leading or trailing zone label like
// "GMT-0700" or "-0700 GMT" or "UTC-07:00"), or a known timezone abbreviation.
// When both a numeric offset and a label appear, the numeric offset always wins.
func parseZone(z string) (*time.Location, bool) {
	z = strings.TrimSpace(z)
	if z == "" {
		return time.UTC, true
	}

	// Single Z/z.
	if z == "Z" || z == "z" {
		return time.UTC, true
	}

	// Numeric offset directly at start: "+0200", "-07:00", "+00", "-0700 MST", "-0700 GMT".
	if z[0] == '+' || z[0] == '-' {
		off, rest, ok := parseNumericOffset(z)
		if !ok {
			return nil, false
		}
		rest = strings.TrimSpace(rest)
		if rest != "" {
			// Allow a single trailing alphabetic zone label (e.g. "-0700 MST", "-0700 GMT").
			if !isASCIIUpperLetters(rest) || len(rest) < 2 || len(rest) > 5 {
				return nil, false
			}
		}
		if off == 0 {
			return time.UTC, true
		}
		return time.FixedZone("", off), true
	}

	// Leading zone label followed by a numeric offset: "GMT-0700", "UTC+02:00", "MST -0700", "GMT+1".
	if idx := strings.IndexAny(z, "+-"); idx > 0 {
		label := strings.TrimSpace(z[:idx])
		if isASCIIUpperLetters(label) && len(label) >= 2 && len(label) <= 5 {
			num := z[idx:]
			if len(num) == 2 {
				num += ":00" // "GMT+1" is one hour, with no minutes
			}
			off, rest, ok := parseNumericOffset(num)
			if ok && strings.TrimSpace(rest) == "" {
				if off == 0 {
					return time.UTC, true
				}
				return time.FixedZone("", off), true
			}
		}
	}

	// Bare timezone abbreviation ("GMT", "EST", "JST", "CEST", etc.).
	if len(z) >= 2 && len(z) <= 5 {
		var buf [5]byte
		for i := 0; i < len(z); i++ {
			b := z[i]
			if b >= 'a' && b <= 'z' {
				b -= 'a' - 'A'
			}
			buf[i] = b
		}
		upper := string(buf[:len(z)])
		if loc, _, ok := lookupZoneAbbrev(upper, upper); ok {
			return loc, true
		}
	}

	return nil, false
}

// parseNumericOffset parses ±HHMM, ±HH:MM, ±HH:MM:SS, ±HH, or single-digit
// colon offsets (±H:MM, ±H:MM:SS) at the start of s.
func parseNumericOffset(s string) (offsetSec int, rest string, ok bool) {
	if len(s) < 3 || (s[0] != '+' && s[0] != '-') || !isDigit(s[1]) {
		return 0, "", false
	}
	sign := 1
	if s[0] == '-' {
		sign = -1
	}
	var hh, i int
	if isDigit(s[2]) {
		hh = int(s[1]-'0')*10 + int(s[2]-'0')
		i = 3
	} else if s[2] == ':' {
		hh = int(s[1] - '0')
		i = 2
	} else {
		return 0, "", false
	}
	if hh > 23 {
		return 0, "", false
	}
	var mm, ss int
	if i < len(s) && s[i] == ':' {
		if i+2 >= len(s) || !isDigit(s[i+1]) || !isDigit(s[i+2]) {
			return 0, "", false
		}
		mm = int(s[i+1]-'0')*10 + int(s[i+2]-'0')
		if mm > 59 {
			return 0, "", false
		}
		i += 3
		if i < len(s) && s[i] == ':' {
			if i+2 >= len(s) || !isDigit(s[i+1]) || !isDigit(s[i+2]) {
				return 0, "", false
			}
			ss = int(s[i+1]-'0')*10 + int(s[i+2]-'0')
			if ss > 59 {
				return 0, "", false
			}
			i += 3
		}
	} else if i+1 < len(s) && isDigit(s[i]) && isDigit(s[i+1]) {
		mm = int(s[i]-'0')*10 + int(s[i+1]-'0')
		if mm > 59 {
			return 0, "", false
		}
		i += 2
	}
	if i < len(s) && isDigit(s[i]) {
		return 0, "", false
	}
	return sign * (hh*3600 + mm*60 + ss), s[i:], true
}

func buildTime(year, month, day, hour, min, sec, nsec int, endOfDay bool, loc *time.Location) (time.Time, bool) {
	if month < 1 || month > 12 || day < 1 || day > 31 ||
		hour < 0 || hour > 23 || min < 0 || min > 59 || sec < 0 || sec > 59 ||
		nsec < 0 || nsec > 999_999_999 {
		return time.Time{}, false
	}
	if loc == nil {
		loc = time.UTC
	}
	t := time.Date(year, time.Month(month), day, hour, min, sec, nsec, loc)
	if t.Year() != year || int(t.Month()) != month || t.Day() != day {
		return time.Time{}, false
	}
	if endOfDay {
		if hour != 0 || min != 0 || sec != 0 || nsec != 0 {
			return time.Time{}, false
		}
		t = t.AddDate(0, 0, 1)
	}
	return t, true
}

// --- Small Token Helpers ---

func trimOptionalWeekday(s string) string {
	i := 0
	for i < len(s) && isASCIILetter(s[i]) {
		i++
	}
	if i < 3 || i > 9 || i >= len(s) {
		return s
	}
	if !isWeekdayName(s[:i]) {
		return s
	}
	j := skipSpaces(s, i)
	if j < len(s) && s[j] == ',' {
		j = skipSpaces(s, j+1)
	} else if j == i {
		// Require whitespace or comma after weekday.
		return s
	}
	return s[j:]
}

func isWeekdayName(w string) bool {
	if len(w) < 3 || len(w) > 9 {
		return false
	}
	var buf [9]byte
	for i := 0; i < len(w); i++ {
		b := w[i]
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		buf[i] = b
	}
	switch string(buf[:len(w)]) {
	case "mon", "monday",
		"tue", "tues", "tuesday",
		"wed", "wednesday",
		"thu", "thur", "thurs", "thursday",
		"fri", "friday",
		"sat", "saturday",
		"sun", "sunday":
		return true
	}
	return false
}

func readMonthName(s string, i int) (int, int, bool) {
	start := i
	for i < len(s) && isASCIILetter(s[i]) {
		i++
	}
	n := i - start
	if n < 3 || n > 9 {
		return 0, start, false
	}
	var buf [9]byte
	for k := 0; k < n; k++ {
		b := s[start+k]
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		buf[k] = b
	}
	switch string(buf[:n]) {
	case "jan", "january":
		return 1, i, true
	case "feb", "february":
		return 2, i, true
	case "mar", "march":
		return 3, i, true
	case "apr", "april":
		return 4, i, true
	case "may":
		return 5, i, true
	case "jun", "june":
		return 6, i, true
	case "jul", "july":
		return 7, i, true
	case "aug", "august":
		return 8, i, true
	case "sep", "sept", "september":
		return 9, i, true
	case "oct", "october":
		return 10, i, true
	case "nov", "november":
		return 11, i, true
	case "dec", "december":
		return 12, i, true
	}
	return 0, start, false
}

// readYear parses a 4-digit year or a 2-digit year pivoted per RFC 5322 §4.3
// (00–49 -> 2000–2049, 50–99 -> 1950–1999).
func readYear(s string, i int) (int, int, bool) {
	start := i
	val := 0
	for i < len(s) && isDigit(s[i]) && i-start < 4 {
		val = val*10 + int(s[i]-'0')
		i++
	}
	// Reject 5+ digit numbers.
	if i < len(s) && isDigit(s[i]) {
		return 0, start, false
	}
	switch i - start {
	case 4:
		return val, i, true
	case 2:
		if val >= 50 {
			return 1900 + val, i, true
		}
		return 2000 + val, i, true
	default:
		return 0, start, false
	}
}

func readMeridiem(s string, i int) (string, int, bool) {
	rem := s[i:]
	if len(rem) < 2 {
		return "", i, false
	}
	for _, cand := range []struct {
		text string
		norm string
	}{
		{"a.m.", "am"},
		{"p.m.", "pm"},
		{"am", "am"},
		{"pm", "pm"},
	} {
		if len(rem) >= len(cand.text) && strings.EqualFold(rem[:len(cand.text)], cand.text) {
			end := i + len(cand.text)
			// Must be end-of-string or followed by whitespace/separator, not another letter.
			if end == len(s) || !isASCIILetter(s[end]) {
				return cand.norm, end, true
			}
		}
	}
	return "", i, false
}

// stripComments removes RFC 5322 parenthesized comments (including nested ones)
// and collapses resulting whitespace.
func stripComments(s string) string {
	var buf strings.Builder
	buf.Grow(len(s))
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 {
				buf.WriteByte(s[i])
			}
		}
	}
	if depth != 0 {
		// Unbalanced parenthesis: keep original string so invalid inputs fail cleanly.
		return s
	}
	return strings.Join(strings.Fields(buf.String()), " ")
}

func readDigits(s string, i, minLen, maxLen int) (int, int, bool) {
	start := i
	val := 0
	for i < len(s) && isDigit(s[i]) && i-start < maxLen {
		val = val*10 + int(s[i]-'0')
		i++
	}
	if i-start < minLen {
		return 0, start, false
	}
	if i < len(s) && isDigit(s[i]) {
		return 0, start, false
	}
	return val, i, true
}

func skipSpaces(s string, i int) int {
	for i < len(s) && s[i] == ' ' {
		i++
	}
	return i
}

func hasASCIIDigit(s string) bool {
	for i := 0; i < len(s); i++ {
		if isDigit(s[i]) {
			return true
		}
	}
	return false
}

func isDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isASCIIUpperLetters(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 'A' || s[i] > 'Z' {
			return false
		}
	}
	return true
}

// --- Static Tables ---

// Fallback layouts cover uncommon non-ISO, non-RFC5322 feed date formats
// (Unix/ANSIC/Ruby, dot-separated European dates, and slash/hyphen numeric
// dates), partitioned by leading token shape. All layouts are parsed with
// time.ParseInLocation(..., time.UTC) so host time.Local never leaks.
var fallbackWeekdayNumericLayouts = []string{
	time.RubyDate, // "Mon Jan 02 15:04:05 -0700 2006"
	time.ANSIC,    // "Mon Jan _2 15:04:05 2006"
	"Mon Jan 2 15:04 2006",
}

var fallbackWeekdayNamedZoneLayouts = []string{
	time.UnixDate, // "Mon Jan _2 15:04:05 MST 2006"
	"Mon Jan 2 15:04:05 2006 MST",
}

var fallbackDigitNumericLayouts = []string{
	"2006/1/2 15:04:05 -0700",
	"2006/1/2 15:04:05",
	"2006/1/2 15:04",
	"2006/1/2",
	"2006 January 2",
	"2.1.2006 15:04:05",
	"2.1.2006 15:04",
	"2.1.2006 -0700",
	"2.1.2006",
	"15:04 2.1.2006 -0700",
	"2/1/2006 15:04:05",
	"2/1/2006 15:04",
	"2/1/2006 - 15:04",
	"2/1/2006",
	"2-1-2006",
	"1/2/2006 3:04:05 PM",
	"1/2/2006 3:04 PM",
	"1/2/2006 15:04:05",
	"1/2/2006 - 15:04",
	"1/2/2006",
	"1-2-2006",
	"06/1/2 15:04",
	"06-1-2 15:04",
}

var fallbackDigitNamedZoneLayouts = []string{
	"2006/1/2 15:04:05 MST",
	"2006/1/2 15:04 MST",
	"2/1/2006 15:04 MST",
	"2-1-2006 15:04:05 MST",
	"1/2/2006 3:04:05 PM MST",
	"1/2/2006 15:04:05 MST",
	// After month-first, so that it only reads dates which are not valid there.
	"2/1/2006 15:04:05 MST",
}

// timezoneAbbreviations maps common feed timezone abbreviations to their fixed
// offset in seconds from UTC. Resolved deterministically without consulting
// time.Local. Where abbreviations are globally ambiguous (e.g. CST, BST, EST),
// we use the North American / Western European reading that dominates
// real-world feeds.
var timezoneAbbreviations = map[string]int{
	"UT":   0,
	"GMT":  0,
	"UTC":  0,
	"WET":  0,
	"WEST": 1 * 3600,
	"BST":  1 * 3600,
	"CET":  1 * 3600,
	"CEST": 2 * 3600,
	"MET":  1 * 3600,
	"MEST": 2 * 3600,
	"EET":  2 * 3600,
	"EEST": 3 * 3600,
	"MSK":  3 * 3600,

	"NST":  -3*3600 - 1800,
	"NDT":  -2*3600 - 1800,
	"AST":  -4 * 3600,
	"ADT":  -3 * 3600,
	"EST":  -5 * 3600,
	"EDT":  -4 * 3600,
	"CST":  -6 * 3600,
	"CDT":  -5 * 3600,
	"MST":  -7 * 3600,
	"MDT":  -6 * 3600,
	"PST":  -8 * 3600,
	"PDT":  -7 * 3600,
	"AKST": -9 * 3600,
	"AKDT": -8 * 3600,
	"HST":  -10 * 3600,
	"BRT":  -3 * 3600,

	"IST":  5*3600 + 1800,
	"SGT":  8 * 3600,
	"HKT":  8 * 3600,
	"AWST": 8 * 3600,
	"JST":  9 * 3600,
	"KST":  9 * 3600,
	"ACST": 9*3600 + 1800,
	"ACDT": 10*3600 + 1800,
	"AEST": 10 * 3600,
	"AEDT": 11 * 3600,
	"NZST": 12 * 3600,
	"NZDT": 13 * 3600,
}
