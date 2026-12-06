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
	if got := cfg.MaxDocumentSize(); got != feed.DefaultMaxDocumentSize {
		t.Fatalf("default MaxDocumentSize = %d, want %d", got, feed.DefaultMaxDocumentSize)
	}
	if got := cfg.MaxDepth(); got != feed.DefaultMaxDepth {
		t.Fatalf("default MaxDepth = %d, want %d", got, feed.DefaultMaxDepth)
	}

	// Positive values apply explicitly.
	cfg.SetMaxDocumentSize(1024)
	cfg.SetMaxDepth(32)
	if cfg.MaxDocumentSize() != 1024 || cfg.MaxDepth() != 32 || cfg.RawMaxDepth() != 32 {
		t.Fatalf("explicit config = (%d, %d, %d)", cfg.MaxDocumentSize(), cfg.MaxDepth(), cfg.RawMaxDepth())
	}

	// Negative values disable limits (return 0 effective limit).
	cfg.SetMaxDocumentSize(-1)
	cfg.SetMaxDepth(-5)
	if cfg.MaxDocumentSize() != 0 || cfg.MaxDepth() != 0 || cfg.RawMaxDepth() != -5 {
		t.Fatalf("unlimited config = (%d, %d, %d)", cfg.MaxDocumentSize(), cfg.MaxDepth(), cfg.RawMaxDepth())
	}
	r, lr := cfg.WrapReader(strings.NewReader("hello"))
	if lr != nil {
		t.Fatal("expected nil LimitedReader when unlimited")
	}
	if b, err := io.ReadAll(r); err != nil || string(b) != "hello" {
		t.Fatalf("unwrapped read = (%q, %v)", b, err)
	}

	// Zero resets back to defaults.
	cfg.SetMaxDocumentSize(0)
	cfg.SetMaxDepth(0)
	if cfg.MaxDocumentSize() != feed.DefaultMaxDocumentSize || cfg.MaxDepth() != feed.DefaultMaxDepth {
		t.Fatalf("reset config = (%d, %d)", cfg.MaxDocumentSize(), cfg.MaxDepth())
	}

	// Limited WrapReader enforces bound.
	cfg.SetMaxDocumentSize(3)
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
	cfg.SetDateParser(func(s string) (time.Time, error) {
		if s == "CUSTOM" {
			return want, nil
		}
		return time.Time{}, errors.New("bad")
	})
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
