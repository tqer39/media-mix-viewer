package owner

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The name moves. If the file had both names for a moment, Windows would now and then
// refuse to replace the tag for about a second.
func TestNewNameIsNoSecondLink(t *testing.T) {
	path, dir := folder(t)
	put := func(name, text string) {
		t.Helper()
		must(t, os.WriteFile(filepath.Join(path, name), []byte(text), 0o600))
	}
	put("first", "1")
	must(t, nameNew(dir, "first"))
	if got := files(t, path); got != Name {
		t.Fatal("names are", got)
	}
	put("second", "2")
	if err := nameNew(dir, "second"); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	raw, err := dir.ReadFile(Name)
	if got := files(t, path); err != nil || string(raw) != "1" || got != Name+" second" {
		t.Fatal(string(raw), err, got)
	}
	if err := nameNew(dir, "none"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}
