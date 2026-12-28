package feed

import (
	"strings"
	"testing"
	"time"
)

// Named timezone abbreviations must resolve deterministically to the right
// offset without consulting host time.Local (issue #237).
func TestParseDateNamedZones(t *testing.T) {
	cases := []struct {
		in      string
		wantUTC string
	}{
		{"Mon, 02 Jan 2006 15:04:05 EST", "2006-01-02 20:04:05"},    // -5
		{"Mon,02 January 2006 15:04:05 EST", "2006-01-02 20:04:05"}, // comma without space, full month (issue #308)
		{"Mon, 02 Jan 2006 15:04:05 EDT", "2006-01-02 19:04:05"},    // -4
		{"Mon, 02 Jan 2006 15:04:05 CST", "2006-01-02 21:04:05"},    // -6
		{"Mon, 02 Jan 2006 15:04:05 PST", "2006-01-02 23:04:05"},    // -8
		{"Mon, 02 Jan 2006 15:04:05 PDT", "2006-01-02 22:04:05"},    // -7
		{"Mon, 02 Jan 2006 15:04:05 CEST", "2006-01-02 13:04:05"},   // +2
		{"Mon, 02 Jan 2006 15:04:05 GMT", "2006-01-02 15:04:05"},    // 0
		{"Mon, 02 Jan 2006 15:04:05 UTC", "2006-01-02 15:04:05"},    // 0
		{"Mon, 02 Jan 2006 15:04:05 JST", "2006-01-02 06:04:05"},    // +9
		{"Mon, 02 Jan 2006 15:04:05 AEST", "2006-01-02 05:04:05"},   // +10
		{"Mon, 02 Jan 2006 15:04:05 NZST", "2006-01-02 03:04:05"},   // +12
		{"Mon, 02 Jan 2006 15:04:05 IST", "2006-01-02 09:34:05"},    // +5:30
		{"Mon, 02 Jan 2006 15:04:05 -0700", "2006-01-02 22:04:05"},  // numeric
		{"2006-01-02T15:04:05Z", "2006-01-02 15:04:05"},             // RFC3339
	}
	for _, c := range cases {
		got, err := ParseDate(c.in)
		if err != nil {
			t.Errorf("%q: unexpected error: %v", c.in, err)
			continue
		}
		if g := got.UTC().Format("2006-01-02 15:04:05"); g != c.wantUTC {
			t.Errorf("%q -> %s UTC, want %s", c.in, g, c.wantUTC)
		}
	}
}

// Explicit numeric offsets must never be clobbered by host time.Local or
// adjacent zone labels (e.g. "+0800 (CST)" on TZ=Asia/Shanghai, or "UTC-07:00").
func TestParseDateHostLocalIndependenceAndNumericPrecedence(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err == nil {
		orig := time.Local
		time.Local = shanghai
		defer func() { time.Local = orig }()
	}

	cases := []struct {
		in         string
		wantUTC    string
		wantOffset int
	}{
		{"Mon, 02 Jan 2006 15:04:05 +0800 (CST)", "2006-01-02 07:04:05", 8 * 3600},
		{"Mon, 02 Jan 2006 15:04:05 UTC-07:00", "2006-01-02 22:04:05", -7 * 3600},
		{"Mon, 02 Jan 2006 15:04:05 -0700 UTC", "2006-01-02 22:04:05", -7 * 3600},
		{"Mon Jan 02 2006 15:04:05 GMT-0700 (MST)", "2006-01-02 22:04:05", -7 * 3600},
		{"Mon, 02 Jan 2006 15:04:05 -0700 GMT", "2006-01-02 22:04:05", -7 * 3600},
	}
	for _, c := range cases {
		got, err := ParseDate(c.in)
		if err != nil {
			t.Errorf("%q: unexpected error: %v", c.in, err)
			continue
		}
		if g := got.UTC().Format("2006-01-02 15:04:05"); g != c.wantUTC {
			t.Errorf("%q -> %s UTC, want %s", c.in, g, c.wantUTC)
		}
		if _, off := got.Zone(); off != c.wantOffset {
			t.Errorf("%q -> offset %d, want %d", c.in, off, c.wantOffset)
		}
	}
}

// ParseDate must match stdlib time.Parse on every standard Go time layout
// (exact instant, nanoseconds, and numeric zone offset).
func TestParseDateMatchesStdlib(t *testing.T) {
	samples := []time.Time{
		time.Date(2006, time.January, 2, 15, 4, 5, 0, time.UTC),
		time.Date(2024, time.February, 29, 23, 59, 59, 987654321, time.FixedZone("", -7*3600)),
		time.Date(2026, time.September, 15, 0, 0, 0, 123000000, time.FixedZone("", 5*3600+30*60)),
		time.Date(1999, time.December, 31, 12, 30, 45, 500000000, time.FixedZone("", 9*3600)),
	}
	numericLayouts := []string{
		time.RFC3339,
		time.RFC3339Nano,
		time.RFC1123Z,
		time.RFC822Z,
		time.RubyDate,
		time.ANSIC,
	}
	utcLayouts := []string{
		time.RFC1123,
		time.RFC822,
		time.RFC850,
		time.UnixDate,
	}

	check := func(layout, rendered string) {
		t.Helper()
		want, err := time.Parse(layout, rendered)
		if err != nil {
			t.Fatalf("stdlib time.Parse(%q, %q) failed: %v", layout, rendered, err)
		}
		got, err := ParseDate(rendered)
		if err != nil {
			t.Errorf("ParseDate(%q) [%s] failed: %v", rendered, layout, err)
			return
		}
		if !got.Equal(want) {
			t.Errorf("ParseDate(%q) [%s] = %v, stdlib = %v", rendered, layout, got, want)
		}
		if got.Nanosecond() != want.Nanosecond() {
			t.Errorf("ParseDate(%q) [%s] nsec = %d, stdlib = %d", rendered, layout, got.Nanosecond(), want.Nanosecond())
		}
		_, gotOff := got.Zone()
		_, wantOff := want.Zone()
		if gotOff != wantOff {
			t.Errorf("ParseDate(%q) [%s] offset = %d, stdlib = %d", rendered, layout, gotOff, wantOff)
		}
	}

	for _, ts := range samples {
		for _, layout := range numericLayouts {
			check(layout, ts.Format(layout))
		}
		utc := ts.UTC()
		for _, layout := range utcLayouts {
			check(layout, utc.Format(layout))
		}
	}
}

// Representative formats across ISO 8601, RFC 5322, natural month-name,
// 12-hour AM/PM, Unix/Ruby/ANSIC, dot, and slash dates (issue #119).
func TestParseDateFormats(t *testing.T) {
	cases := []struct {
		in      string
		wantUTC string
	}{
		{"Mon, 02 Jan 2006 15:04:05 -0700", "2006-01-02 22:04:05"},
		{"Mon, 2 Jan 2006 15:04:05 -0700", "2006-01-02 22:04:05"},
		{"02 Jan 2006 15:04:05 -0700", "2006-01-02 22:04:05"},
		{"2006-01-02T15:04:05-07:00", "2006-01-02 22:04:05"},
		{"2006-01-02 15:04:05 +02:00", "2006-01-02 13:04:05"},
		{"2006-01-02T15:04:05+02", "2006-01-02 13:04:05"},
		{"2006-01-02T15:04:05+05:30:00", "2006-01-02 09:34:05"},
		{"2006-01-02T15:04:05.500Z", "2006-01-02 15:04:05"},
		{"2006-01-02T15:04:05,500Z", "2006-01-02 15:04:05"},
		{"2006-01-02T15:04:05.123456789999Z", "2006-01-02 15:04:05"}, // >9 frac digits
		{"2006-01-02 15:04:05", "2006-01-02 15:04:05"},
		{"2006-01-02 at 15:04:05", "2006-01-02 15:04:05"},
		{"2006-01-02", "2006-01-02 00:00:00"},
		{"2006 January 2", "2006-01-02 00:00:00"},
		{"2 Jan 2006", "2006-01-02 00:00:00"},
		{"Jan 2, 2006", "2006-01-02 00:00:00"},
		{"Thurs, Sept. 15, 2006 12:00 PM", "2006-09-15 12:00:00"},  // noon
		{"Tues, Sept 15, 2006 12:00 AM", "2006-09-15 00:00:00"},    // midnight
		{"January 2, 2006, 3:04 p.m.", "2006-01-02 15:04:00"},      // properly PM, not AM
		{"January 2, 2006 12:05 a.m.", "2006-01-02 00:05:00"},
		{"Mon Jan  2 15:04:05 2006", "2006-01-02 15:04:05"},        // ANSIC
		{"Mon Jan  2 15:04:05 MST 2006", "2006-01-02 22:04:05"},    // UnixDate
		{"Mon Jan 02 15:04:05 -0700 2006", "2006-01-02 22:04:05"},  // RubyDate
		{"02.01.2006 15:04:05", "2006-01-02 15:04:05"},
		{"02.01.2006 -0700", "2006-01-02 07:00:00"},
		{"15:04 02.01.2006 -0700", "2006-01-02 22:04:00"},
		{"2006/01/02", "2006-01-02 00:00:00"},
		{"02/01/2006", "2006-01-02 00:00:00"},                      // DD/MM preferred when ambiguous
		{"01/15/2006", "2006-01-15 00:00:00"},                      // falls back to MM/DD when day > 12
		{"1/15/2006 3:04:05 PM MST", "2006-01-15 22:04:05"},        // Stage 3 digit named zone
		{"06/1/2 15:04", "2006-01-02 15:04:00"},                    // Stage 3 2-digit year
		{"Mon, 2006-01-02 15:04", "2006-01-02 15:04:00"},
		{"2024-02-29T12:00:00Z", "2024-02-29 12:00:00"},            // leap day
		{"Fri, 21 Nov 1997 09:55:06 -0600 (outer (nested))", "1997-11-21 15:55:06"},
	}
	for _, c := range cases {
		got, err := ParseDate(c.in)
		if err != nil {
			t.Errorf("%q: unexpected error: %v", c.in, err)
			continue
		}
		if g := got.UTC().Format("2006-01-02 15:04:05"); g != c.wantUTC {
			t.Errorf("%q -> %s UTC, want %s", c.in, g, c.wantUTC)
		}
	}

	// Verify exact nanosecond preservation (dot, comma, and >9 fractional digits).
	for _, tc := range []struct {
		in       string
		wantNsec int
	}{
		{"2006-01-02T15:04:05.5Z", 500_000_000},
		{"2006-01-02T15:04:05,25Z", 250_000_000},
		{"2006-01-02T15:04:05.123456789999Z", 123_456_789},
	} {
		got, err := ParseDate(tc.in)
		if err != nil {
			t.Errorf("%q: unexpected error: %v", tc.in, err)
			continue
		}
		if got.Nanosecond() != tc.wantNsec {
			t.Errorf("%q -> nsec=%d, want %d", tc.in, got.Nanosecond(), tc.wantNsec)
		}
	}
}

// RFC 5322 §4.3 maps two-digit years 50–99 to 1950–1999 and 00–49 to 2000–2049
// across all RFC 5322 shapes including weekday-less and commented dates (issue #387).
func TestParseDateRFC5322TwoDigitYears(t *testing.T) {
	cases := []struct {
		in      string
		wantUTC string
	}{
		{"Mon, 02 Aug 49 12:00:00 -0000", "2049-08-02 12:00:00"},
		{"Mon, 02 Aug 50 12:00:00 -0000", "1950-08-02 12:00:00"},
		{"02 Aug 50 12:00:00 -0000", "1950-08-02 12:00:00"},
		{"Mon, 02 Aug 50 12:00:00 -0000 (UTC)", "1950-08-02 12:00:00"},
		{"Mon, 02 Aug 68 12:00:00 -0000", "1968-08-02 12:00:00"},
		{"Mon, 02 Aug 69 12:00:00 -0000", "1969-08-02 12:00:00"},
		{"02 Aug 50 12:00 MST", "1950-08-02 19:00:00"},
		{"Monday, 02-Aug-50 12:00:00 MST", "1950-08-02 19:00:00"},
	}
	for _, c := range cases {
		got, err := ParseDate(c.in)
		if err != nil {
			t.Errorf("%q: unexpected error: %v", c.in, err)
			continue
		}
		if g := got.UTC().Format("2006-01-02 15:04:05"); g != c.wantUTC {
			t.Errorf("%q -> %s UTC, want %s", c.in, g, c.wantUTC)
		}
	}
}

// RFC 3339 §5.6 allows lower-case "t" and "z" (issue #371).
func TestParseDateRFC3339LowerCase(t *testing.T) {
	for _, in := range []string{
		"2006-01-02t15:04:05Z",
		"2006-01-02T15:04:05z",
		"2006-01-02t15:04:05z",
		"2006-01-02t15:04:05.500z",
		"2006-01-02t17:04:05+02:00",
	} {
		got, err := ParseDate(in)
		if err != nil {
			t.Errorf("%q: unexpected error: %v", in, err)
			continue
		}
		if g := got.UTC().Format("2006-01-02 15:04:05"); g != "2006-01-02 15:04:05" {
			t.Errorf("%q -> %s UTC, want 2006-01-02 15:04:05", in, g)
		}
	}
}

// Every fallback layout must round-trip the reference time accurately
// (checking actual parsed fields, not just err == nil).
func TestFallbackLayoutsRoundTrip(t *testing.T) {
	ref := time.Date(2006, time.January, 2, 15, 4, 5, 0, time.FixedZone("MST", -7*3600))
	all := make([]string, 0,
		len(fallbackWeekdayNumericLayouts)+len(fallbackWeekdayNamedZoneLayouts)+
			len(fallbackDigitNumericLayouts)+len(fallbackDigitNamedZoneLayouts))
	all = append(all, fallbackWeekdayNumericLayouts...)
	all = append(all, fallbackWeekdayNamedZoneLayouts...)
	all = append(all, fallbackDigitNumericLayouts...)
	all = append(all, fallbackDigitNamedZoneLayouts...)

	for _, layout := range all {
		rendered := ref.Format(layout)
		got, err := time.ParseInLocation(layout, rendered, time.UTC)
		if err != nil {
			t.Errorf("layout %q cannot parse its own rendering %q: %v", layout, rendered, err)
			continue
		}
		if got.Year() != 2006 || got.Month() != time.January || got.Day() != 2 {
			t.Errorf("layout %q rendered %q -> %v, want 2006-01-02", layout, rendered, got)
		}
		if strings.Contains(layout, "15") || strings.Contains(layout, "3:") {
			if got.Hour() != 15 || got.Minute() != 4 {
				t.Errorf("layout %q rendered %q -> %02d:%02d, want 15:04", layout, rendered, got.Hour(), got.Minute())
			}
		}
		if strings.Contains(layout, "-0700") {
			if _, off := got.Zone(); off != -7*3600 {
				t.Errorf("layout %q rendered %q -> offset %d, want -25200", layout, rendered, off)
			}
		}
	}
}

// Slash dates with a zone name are day-first with and without seconds, and fall
// back to month-first only when the second number cannot be a month.
func TestParseDateSlashNamedZoneDayFirst(t *testing.T) {
	cases := []struct {
		in      string
		wantUTC string
	}{
		{"02/01/2006 15:04 MST", "2006-01-02 22:04:00"},
		{"02/01/2006 15:04:05 MST", "2006-01-02 22:04:05"},
		{"02/01/2006 15:04:05 GMT", "2006-01-02 15:04:05"},
		{"25/12/2006 15:04:05 GMT", "2006-12-25 15:04:05"},
		{"12/25/2006 15:04:05 GMT", "2006-12-25 15:04:05"},
	}
	for _, c := range cases {
		got, err := ParseDate(c.in)
		if err != nil {
			t.Errorf("%q: unexpected error: %v", c.in, err)
			continue
		}
		if g := got.UTC().Format("2006-01-02 15:04:05"); g != c.wantUTC {
			t.Errorf("%q -> %s UTC, want %s", c.in, g, c.wantUTC)
		}
	}
}

// End-of-day hour 24:00[:00] rolls cleanly to 00:00 of the next day without
// host DST interference, while non-midnight 24:xx is rejected.
func TestParseDateEndOfDayHour(t *testing.T) {
	la, err := time.LoadLocation("America/Los_Angeles")
	if err == nil {
		orig := time.Local
		time.Local = la
		defer func() { time.Local = orig }()
	}

	cases := []struct {
		in      string
		wantUTC string
	}{
		{"Sun, 07 Dec 2025 24:00:00 GMT", "2025-12-08 00:00:00"},
		{"Sun, 07 Dec 2025 24:00:00 +0200", "2025-12-07 22:00:00"},
		{"Sun, 07 Dec 2025 24:00:00 EST", "2025-12-08 05:00:00"},
		{"Sun, 07 Dec 2025 24:00:00", "2025-12-08 00:00:00"},
		{"Sun, 08 Mar 2026 24:00:00 -0800", "2026-03-09 08:00:00"}, // across US spring-forward DST
		{"2025-12-07T24:00:00Z", "2025-12-08 00:00:00"},
		{"2025-12-07t24:00:00z", "2025-12-08 00:00:00"},
		{"2025-12-07 24:00:00", "2025-12-08 00:00:00"},
		{"Wed, 31 Dec 2025 24:00:00 GMT", "2026-01-01 00:00:00"},
		{"Sat, 28 Feb 2026 24:00:00 GMT", "2026-03-01 00:00:00"},
		{"2025-12-07T24:00Z", "2025-12-08 00:00:00"},
	}
	for _, c := range cases {
		got, err := ParseDate(c.in)
		if err != nil {
			t.Errorf("%q: unexpected error: %v", c.in, err)
			continue
		}
		if g := got.UTC().Format("2006-01-02 15:04:05"); g != c.wantUTC {
			t.Errorf("%q -> %s UTC, want %s", c.in, g, c.wantUTC)
		}
	}

	for _, bad := range []string{
		"2025-12-07T24:30:00Z",
		"2025-12-07T24:00:01Z",
		"2025-12-07T24:00:00.5Z",
		"Sun, 07 Dec 2025 24:15:00 GMT",
	} {
		if got, err := ParseDate(bad); err == nil {
			t.Errorf("ParseDate(%q) = %v, want error", bad, got)
		}
	}
}

// Valid RFC 5322 dates (comments, FWS, optional weekday/seconds), space+z
// RFC 3339, and W3CDTF YYYY-MM must parse cleanly (issue #400).
func TestParseDateRFC5322AndW3CDTF(t *testing.T) {
	cases := []struct {
		in      string
		wantUTC string
	}{
		{"Fri, 21 Nov 1997 09:55:06 -0600 (CST)", "1997-11-21 15:55:06"},
		{"Mon,\t02 Jan 2006\n\t15:04:05 GMT", "2006-01-02 15:04:05"},
		{"02 Jan 2006 15:04 -0700", "2006-01-02 22:04:00"},
		{"2 Jan 2006 15:04 GMT", "2006-01-02 15:04:00"},
		{"Mon, 2 Jan 2006 15:04:05 Z", "2006-01-02 15:04:05"},
		{"2 Jan 2006 15:04:05 UT", "2006-01-02 15:04:05"},
		{"2026-01-02 15:04:05z", "2026-01-02 15:04:05"},
		{"2026-01", "2026-01-01 00:00:00"},
	}
	for _, c := range cases {
		got, err := ParseDate(c.in)
		if err != nil {
			t.Errorf("%q: unexpected error: %v", c.in, err)
			continue
		}
		if g := got.UTC().Format("2006-01-02 15:04:05"); g != c.wantUTC {
			t.Errorf("%q -> %s UTC, want %s", c.in, g, c.wantUTC)
		}
	}
}

// Invalid calendar dates, unknown zones, and garbage must be rejected.
func TestParseDateRejectsInvalid(t *testing.T) {
	for _, bad := range []string{
		"",
		"   ",
		"not a date at all",
		"2025-02-29T12:00:00Z", // non-leap year
		"2026-02-30",
		"2026-04-31T00:00:00Z",
		"2026-13-01",
		"Mon, 31 Feb 2026 12:00:00 GMT",
		"Mon, 02 Jan 2006 15:04:05 NOTAZONE",
		"Mon, 02 Jan 2006 15:04:05 +9900",
		"Mon, 02 Jan 2006 15:04:05 -0700 (unclosed",
		"Mon, 99 Xyz 2026 99:99:99 QQQ",
		"January 2, 2006 0:30 AM",
		"January 2, 2006 13:00 PM",
		"2006-01-02T15:04:05.Z",
		"Mon, 2 Jan 2006 -",
		"2021-11-01T12:00:00+5",
		"2021-11-01T12:00:00+500",
		"2021-11-01T12:00:00+5:60",
	} {
		if got, err := ParseDate(bad); err == nil {
			t.Errorf("ParseDate(%q) = %v, want error", bad, got)
		}
	}
}

func TestParseDateRealWorldEdgeCases(t *testing.T) {
	cases := []struct {
		in      string
		wantUTC time.Time
		wantOff int
	}{
		// MET / MEST European timezone abbreviations.
		{
			in:      "Thu, 30 Apr 2015 08:57:00 MET",
			wantUTC: time.Date(2015, 4, 30, 7, 57, 0, 0, time.UTC),
			wantOff: 1 * 3600,
		},
		{
			in:      "Thu, 30 Apr 2015 08:57:00 MEST",
			wantUTC: time.Date(2015, 4, 30, 6, 57, 0, 0, time.UTC),
			wantOff: 2 * 3600,
		},
		// Year-first slash dates with single- or double-digit month/day and time.
		{
			in:      "2016/6/29 15:07:41",
			wantUTC: time.Date(2016, 6, 29, 15, 7, 41, 0, time.UTC),
			wantOff: 0,
		},
		{
			in:      "2016/06/29 15:07:41",
			wantUTC: time.Date(2016, 6, 29, 15, 7, 41, 0, time.UTC),
			wantOff: 0,
		},
		{
			in:      "2016/6/29 15:07",
			wantUTC: time.Date(2016, 6, 29, 15, 7, 0, 0, time.UTC),
			wantOff: 0,
		},
		{
			in:      "2016/6/29",
			wantUTC: time.Date(2016, 6, 29, 0, 0, 0, 0, time.UTC),
			wantOff: 0,
		},
		{
			in:      "2016/6/29 15:07:41 MEST",
			wantUTC: time.Date(2016, 6, 29, 13, 7, 41, 0, time.UTC),
			wantOff: 2 * 3600,
		},
		// ISO 8601 split over lines, as in the science.org news feed.
		{
			in:      "2026-12-24\nT02:00:00\nZ",
			wantUTC: time.Date(2026, 12, 24, 2, 0, 0, 0, time.UTC),
			wantOff: 0,
		},
		{
			in:      "2026-12-24 T02:00:00 -05:00",
			wantUTC: time.Date(2026, 12, 24, 7, 0, 0, 0, time.UTC),
			wantOff: -5 * 3600,
		},
		// Drupal-style " - " separator between year and clock.
		{
			in:      "Tuesday, June 25, 2019 - 19:32",
			wantUTC: time.Date(2019, 6, 25, 19, 32, 0, 0, time.UTC),
			wantOff: 0,
		},
		{
			in:      "June 25, 2019 - 19:32",
			wantUTC: time.Date(2019, 6, 25, 19, 32, 0, 0, time.UTC),
			wantOff: 0,
		},
		{
			in:      "Mon, 2 Jan 2006 - 15:04:05 -0500",
			wantUTC: time.Date(2006, 1, 2, 20, 4, 5, 0, time.UTC),
			wantOff: -5 * 3600,
		},
		// Single-digit hour numeric offsets with colon.
		{
			in:      "2021-11-01T12:00:00+0:00",
			wantUTC: time.Date(2021, 11, 1, 12, 0, 0, 0, time.UTC),
			wantOff: 0,
		},
		{
			in:      "2021-11-01T12:00:00-5:00",
			wantUTC: time.Date(2021, 11, 1, 17, 0, 0, 0, time.UTC),
			wantOff: -5 * 3600,
		},
		{
			in:      "2021-11-01T12:00:00+5:30",
			wantUTC: time.Date(2021, 11, 1, 6, 30, 0, 0, time.UTC),
			wantOff: 5*3600 + 30*60,
		},
		{
			in:      "Mon, 01 Nov 2021 12:00:00 +0:00",
			wantUTC: time.Date(2021, 11, 1, 12, 0, 0, 0, time.UTC),
			wantOff: 0,
		},
	}

	for _, tc := range cases {
		got, err := ParseDate(tc.in)
		if err != nil {
			t.Errorf("ParseDate(%q) error = %v", tc.in, err)
			continue
		}
		if !got.Equal(tc.wantUTC) {
			t.Errorf("ParseDate(%q) = %v, want %v", tc.in, got.UTC(), tc.wantUTC)
		}
		if _, off := got.Zone(); off != tc.wantOff {
			t.Errorf("ParseDate(%q) offset = %d, want %d", tc.in, off, tc.wantOff)
		}
	}
}

// A zone label may be followed by a one-digit hour offset ("GMT+1", "UTC+8").
func TestParseDateLabeledSingleDigitOffsets(t *testing.T) {
	cases := []struct {
		in      string
		wantUTC time.Time
		wantOff int
	}{
		{"Thu, 24 Sep 2020 20:00:00 GMT+1", time.Date(2020, 9, 24, 19, 0, 0, 0, time.UTC), 1 * 3600},
		{"Sun, 27 Dec 2020 20:15:00 UTC+8", time.Date(2020, 12, 27, 12, 15, 0, 0, time.UTC), 8 * 3600},
		{"Tue, 20 Mar 2012 20:30:00 GMT-5", time.Date(2012, 3, 21, 1, 30, 0, 0, time.UTC), -5 * 3600},
		{"2020-12-27 20:15:00 GMT+8", time.Date(2020, 12, 27, 12, 15, 0, 0, time.UTC), 8 * 3600},
		{"Thu, 24 Sep 2020 20:00:00 GMT+0", time.Date(2020, 9, 24, 20, 0, 0, 0, time.UTC), 0},
	}
	for _, tc := range cases {
		got, err := ParseDate(tc.in)
		if err != nil {
			t.Errorf("ParseDate(%q) error = %v", tc.in, err)
			continue
		}
		if !got.Equal(tc.wantUTC) {
			t.Errorf("ParseDate(%q) = %v, want %v", tc.in, got.UTC(), tc.wantUTC)
		}
		if _, off := got.Zone(); off != tc.wantOff {
			t.Errorf("ParseDate(%q) offset = %d, want %d", tc.in, off, tc.wantOff)
		}
	}
}

func FuzzParseDate(f *testing.F) {
	for _, seed := range []string{
		"",
		"2006-01-02T15:04:05.123456789Z",
		"2006-01-02 15:04:05+02:00",
		"2025-12-07T24:00:00Z",
		"Mon, 02 Jan 2006 15:04:05 -0700 (CST)",
		"Mon, 02 Aug 50 12:00:00 GMT",
		"January 2, 2006, 3:04 p.m.",
		"Mon Jan  2 15:04:05 MST 2006",
		"02.01.2006 15:04:05",
		"1/15/2006 3:04:05 PM MST",
		"not a date at all",
		"(((unclosed",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got, err := ParseDate(s)
		if err != nil {
			return
		}
		if got.Location() == nil {
			t.Errorf("ParseDate(%q) returned nil location", s)
		}
		got2, err2 := ParseDate(s)
		if err2 != nil || !got.Equal(got2) {
			t.Errorf("ParseDate(%q) not deterministic: (%v, %v) vs (%v, %v)", s, got, err, got2, err2)
		}
	})
}

func BenchmarkParseDate(b *testing.B) {
	cases := []struct {
		name string
		in   string
	}{
		{"NamedZoneGMT", "Mon, 10 Aug 2026 10:00:00 GMT"},
		{"NumericOffset", "Mon, 10 Aug 2026 10:00:00 +0000"},
		{"RFC3339", "2026-08-10T10:00:00Z"},
		{"Unparseable", "not a date at all"},
		{"UnparseableZoneTail", "Mon, 99 Xyz 2026 99:99:99 QQQ"},
	}
	for _, c := range cases {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_, _ = ParseDate(c.in)
			}
		})
	}
}
