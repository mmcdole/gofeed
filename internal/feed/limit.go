package feed

import (
	"errors"
	"io"
)

const (
	// DefaultMaxDocumentSize is the default maximum input size (32 MiB).
	DefaultMaxDocumentSize int64 = 32 << 20
	// DefaultMaxDepth is the default maximum document nesting depth.
	DefaultMaxDepth = 128
)

var (
	// ErrDocumentTooLarge is returned when input exceeds the configured byte limit.
	ErrDocumentTooLarge = errors.New("gofeed: document exceeds max size")
	// ErrMaxDepthExceeded is returned when document nesting exceeds the configured depth limit.
	ErrMaxDepthExceeded = errors.New("gofeed: document nesting exceeds max depth")
)

// LimitedReader wraps r and returns ErrDocumentTooLarge once more than maxBytes
// bytes have been read, rather than silently truncating.
type LimitedReader struct {
	r    io.Reader
	left int64
	err  error
}

// newLimitedReader returns a LimitedReader allowing at most maxBytes bytes.
// Negative maxBytes values are clamped to 0.
func newLimitedReader(r io.Reader, maxBytes int64) *LimitedReader {
	if maxBytes < 0 {
		maxBytes = 0
	}
	return &LimitedReader{r: r, left: maxBytes}
}

func (l *LimitedReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if l.err != nil {
		return 0, l.err
	}
	if int64(len(p)) > l.left {
		p = p[:l.left+1]
	}
	n, err := l.r.Read(p)
	if int64(n) > l.left {
		n = int(l.left)
		err = ErrDocumentTooLarge
	}
	l.left -= int64(n)
	l.err = err
	return n, err
}

// Err returns the terminal error observed by the LimitedReader (if any).
func (l *LimitedReader) Err() error {
	return l.err
}
