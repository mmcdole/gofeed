// Package testutil contains helpers used only by gofeed's tests.
package testutil

import (
	"os"
	"testing"
)

// ReadFile reads a test input, failing the current test if it is unavailable.
func ReadFile(t testing.TB, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	return data
}
