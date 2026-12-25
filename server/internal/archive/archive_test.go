package archive

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

func TestListPagesNaturalOrder(t *testing.T) {
	p := filepath.Join(t.TempDir(), "book.cbz")
	testcbz.Write(t, p, testcbz.Mixed())
	pages, err := ListPages(p)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for i, pg := range pages {
		if pg.Index != i {
			t.Errorf("index %d != %d", pg.Index, i)
		}
		names = append(names, pg.Name)
	}
	want := []string{"1.jpg", "2.png", "3.jpg", "4.jpg", "10.jpg"}
	if len(names) != len(want) {
		t.Fatalf("got %v", names)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("got %v want %v", names, want)
		}
	}
}

func TestReadPage(t *testing.T) {
	p := filepath.Join(t.TempDir(), "book.cbz")
	testcbz.Write(t, p, testcbz.Mixed())
	b, err := ReadPage(p, "2.png")
	if err != nil || len(b) == 0 {
		t.Fatalf("read: %v", err)
	}
	if _, err := ReadPage(p, "missing.jpg"); !errors.Is(err, ErrNoEntry) {
		t.Fatalf("want ErrNoEntry, got %v", err)
	}
}

func TestWalk(t *testing.T) {
	p := filepath.Join(t.TempDir(), "book.cbz")
	testcbz.Write(t, p, testcbz.Mixed())
	n := 0
	err := Walk(p, func(pg PageEntry, r io.Reader) error {
		b, err := io.ReadAll(r)
		if err != nil || len(b) == 0 {
			t.Errorf("page %s empty: %v", pg.Name, err)
		}
		n++
		return nil
	})
	if err != nil || n != 5 {
		t.Fatalf("walk: %v, n=%d", err, n)
	}
}

func TestResolveWithin(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "series"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveWithin(root, "series/book.cbz"); err != nil {
		t.Fatalf("inside: %v", err)
	}
	for _, rel := range []string{"../x", "series/../../x"} {
		if _, err := ResolveWithin(root, rel); !errors.Is(err, ErrOutsideRoot) {
			t.Errorf("%q: want ErrOutsideRoot, got %v", rel, err)
		}
	}
}
