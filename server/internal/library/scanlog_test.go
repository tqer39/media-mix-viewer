package library

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

func TestScanLogsRelativePathOfBadArchive(t *testing.T) {
	t.Parallel()
	s, root := setup(t)
	bad := filepath.Join(root, "series-b", "broken.cbz")
	if err := os.MkdirAll(filepath.Dir(bad), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, []byte("not a zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	res, err := Scan(context.Background(), s.DB, s.Root, slog.New(slog.NewTextHandler(&buf, nil)))
	if err == nil {
		t.Fatal("incomplete scan reported success")
	}
	if res.Failed != 1 || res.Added != 3 || res.Seen() != 4 {
		t.Fatalf("result: %+v", res)
	}
	out := buf.String()
	if !strings.Contains(out, `path=series-b/broken.cbz`) {
		t.Fatalf("log should name the archive relative to the root:\n%s", out)
	}
	if strings.Contains(out, "path="+root) {
		t.Fatalf("path should be relative to the root:\n%s", out)
	}
}

func TestScanStoresSizeOfBadCRCPNG(t *testing.T) {
	t.Parallel()
	s, root := setup(t)
	testcbz.WriteEntries(t, filepath.Join(root, "series-c", "crc.cbz"), []testcbz.Entry{
		{Name: "01.png", Data: testcbz.BadCRCPNG(t, 120, 90)},
	})
	scan(t, s)
	b, err := s.GetBook(context.Background(), ID("book", RootLibrary, "series-c/crc.cbz"))
	if err != nil {
		t.Fatal(err)
	}
	if p := b.Pages[0]; p.Width != 120 || p.Height != 90 {
		t.Fatalf("dims: %+v", p)
	}
}
