package feed

import (
	"math"
	"strconv"
	"strings"
	"time"
)

const maxDurationSeconds = float64(math.MaxInt64 / int64(time.Second))

// IsDecimalNumber reports whether s is a strict ASCII decimal number (optional
// sign, integer and/or fractional digits, optional exponent). It rejects
// Go-specific strconv.ParseFloat syntax such as underscores ("1_000"), hex
// floats ("0x1p4"), "NaN", and "Inf".
func IsDecimalNumber(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[i] == '+' || s[i] == '-' {
		i++
	}
	if i >= len(s) {
		return false
	}
	var digits int
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		digits++
		i++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			digits++
			i++
		}
	}
	if digits == 0 {
		return false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		expDigits := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			expDigits++
			i++
		}
		if expDigits == 0 {
			return false
		}
	}
	return i == len(s)
}

// ParseNonNegDecimalFloat parses an unsigned ASCII decimal float (digits with
// at most one decimal point, no sign or exponent) after trimming whitespace.
func ParseNonNegDecimalFloat(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	var digits, dots int
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			digits++
		case c == '.':
			dots++
			if dots > 1 {
				return 0, false
			}
		default:
			return 0, false
		}
	}
	if digits == 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0, false
	}
	return v, true
}

// SecondsToDuration converts non-negative seconds to a time.Duration,
// returning 0 when sec is negative, NaN/Inf, or would overflow time.Duration.
func SecondsToDuration(sec float64) time.Duration {
	if math.IsNaN(sec) || math.IsInf(sec, 0) || sec < 0 || sec >= maxDurationSeconds {
		return 0
	}
	return time.Duration(math.Round(sec * float64(time.Second)))
}

// ParseSecondsDuration parses an unsigned ASCII decimal seconds string into a
// time.Duration, returning 0 on invalid or out-of-range input.
func ParseSecondsDuration(s string) time.Duration {
	sec, ok := ParseNonNegDecimalFloat(s)
	if !ok {
		return 0
	}
	return SecondsToDuration(sec)
}
