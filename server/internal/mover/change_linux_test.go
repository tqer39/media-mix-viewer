package mover

import (
	"os"
	"path/filepath"
	"testing"
)

// The source must not have a way to do this. If it gets one all the same, the book stays.
func TestBooksAreNotOwnFiles(t *testing.T) {
	name := testNumber.book()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("a book"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	if removeOwn(dir, ownName{name}) == nil || writeOwn(dir, ownName{name}, []byte("x")) == nil {
		t.Error("not refused")
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "a book" { //nolint:gosec // in the folder of this test
		t.Error(string(raw), err)
	}
}
