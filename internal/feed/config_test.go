package feed_test

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/mmcdole/gofeed/v2/internal/feed"
)

func TestParserConfigLimitsAndDates(t *testing.T) {
	var cfg feed.ParserConfig

	// Zero values use safe defaults.
	if got := cfg.DepthLimit(); got != feed.DefaultMaxDepth {
		t.Fatalf("default DepthLimit = %d, want %d", got, feed.DefaultMaxDepth)
	}
	if _, lr := cfg.WrapReader(strings.NewReader("hello")); lr == nil {
		t.Fatal("expected LimitedReader for default MaxBytes")
	}

	// Positive values apply explicitly.
	cfg.MaxBytes = 1024
	cfg.MaxDepth = 32
	if cfg.DepthLimit() != 32 || cfg.MaxDepth != 32 {
		t.Fatalf("explicit config = (%d, %d)", cfg.DepthLimit(), cfg.MaxDepth)
	}

	// Negative values disable limits (return 0 effective depth, nil LimitedReader).
	cfg.MaxBytes = -1
	cfg.MaxDepth = -5
	if cfg.DepthLimit() != 0 || cfg.MaxDepth != -5 {
		t.Fatalf("unlimited config = (%d, %d)", cfg.DepthLimit(), cfg.MaxDepth)
	}
	r, lr := cfg.WrapReader(strings.NewReader("hello"))
	if lr != nil {
		t.Fatal("expected nil LimitedReader when unlimited")
	}
	if b, err := io.ReadAll(r); err != nil || string(b) != "hello" {
		t.Fatalf("unwrapped read = (%q, %v)", b, err)
	}

	// Zero resets back to defaults.
	cfg.MaxBytes = 0
	cfg.MaxDepth = 0
	if cfg.DepthLimit() != feed.DefaultMaxDepth {
		t.Fatalf("reset DepthLimit = %d, want %d", cfg.DepthLimit(), feed.DefaultMaxDepth)
	}
	if _, lr := cfg.WrapReader(strings.NewReader("hello")); lr == nil {
		t.Fatal("expected LimitedReader after resetting MaxBytes to 0")
	}

	// Limited WrapReader enforces bound.
	cfg.MaxBytes = 3
	r, lr = cfg.WrapReader(strings.NewReader("hello"))
	if _, err := io.ReadAll(r); !errors.Is(err, feed.ErrDocumentTooLarge) || lr.Err() != feed.ErrDocumentTooLarge {
		t.Fatalf("limited read err = %v, lr.Err = %v", err, lr.Err())
	}

	// ParseDate default and custom override.
	if !cfg.ParseDate("").IsZero() {
		t.Fatal("empty date should return zero")
	}
	if cfg.ParseDate("2026-06-15T00:00:00Z").Year() != 2026 {
		t.Fatal("default ParseDate failed")
	}
	want := time.Date(2026, 7, 8, 0, 0, 0, 0, time.UTC)
	cfg.DateParser = func(s string) (time.Time, error) {
		if s == "CUSTOM" {
			return want, nil
		}
		return time.Time{}, errors.New("bad")
	}
	if !cfg.ParseDate("CUSTOM").Equal(want) || !cfg.ParseDate("other").IsZero() {
		t.Fatal("custom DateParser failed")
	}
}

func TestNumberHelpers(t *testing.T) {
	validDec := []string{"0", "42", "-12", "+3.14", ".5", "5.", "1e10", "1.5E-3", "-0.25e+2"}
	for _, s := range validDec {
		if !feed.IsDecimalNumber(s) {
			t.Errorf("IsDecimalNumber(%q) = false, want true", s)
		}
	}
	invalidDec := []string{"", "+", "-", ".", "+.", "1_000", "0x1p4", "NaN", "Inf", "1e", "1e+", "1.2.3", " 1"}
	for _, s := range invalidDec {
		if feed.IsDecimalNumber(s) {
			t.Errorf("IsDecimalNumber(%q) = true, want false", s)
		}
	}

	if v, ok := feed.ParseNonNegDecimalFloat(" 12.5 "); !ok || v != 12.5 {
		t.Errorf("ParseNonNegDecimalFloat = (%v, %v)", v, ok)
	}
	for _, bad := range []string{"", "-1", "+1", "1_000", "1e2", "1.2.3", ".", "NaN"} {
		if _, ok := feed.ParseNonNegDecimalFloat(bad); ok {
			t.Errorf("ParseNonNegDecimalFloat(%q) succeeded, want false", bad)
		}
	}

	if d := feed.ParseSecondsDuration("90.5"); d != 90500*time.Millisecond {
		t.Errorf("ParseSecondsDuration(90.5) = %v", d)
	}
	if d := feed.ParseSecondsDuration("999999999999999999"); d != 0 {
		t.Errorf("overflow ParseSecondsDuration = %v, want 0", d)
	}
	if d := feed.SecondsToDuration(-1); d != 0 {
		t.Errorf("negative SecondsToDuration = %v, want 0", d)
	}
}
