package httpapi

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

func TestPageSignals(t *testing.T) {
	t.Parallel()
	page := func(c color.RGBA) signal {
		im := image.NewRGBA(image.Rect(0, 0, 32, 48))
		for y := range 48 {
			for x := range 32 {
				im.SetRGBA(x, y, c)
			}
		}
		return measure(im)
	}
	body := page(color.RGBA{80, 80, 80, 255})
	cover := page(color.RGBA{255, 0, 0, 255})
	blank := page(color.RGBA{255, 255, 255, 255})
	for _, first := range []signal{body, cover} {
		pages := []signal{first, body, body, blank, body, body, body, blank, body}
		a, b := estimate(pages, 5)
		if a != 4 || b != 7 {
			t.Fatalf("got %d..%d", a, b)
		}
	}
	if a, b := estimate([]signal{body, body, body, cover, cover, body, body, body}, 5); a != 5 || b != 5 {
		t.Fatal("short plate sequence")
	}
	if a, b := estimate([]signal{cover, body, body, body, body}, 2); a != 2 || b != 2 {
		t.Fatal("cover alone or uniform art must not imply a chapter")
	}
}

func TestChapterGrant(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(c *config.Settings) { c.AdminToken = "fixture-admin" })
	var id string
	if err := h.srv.Store.DB.QueryRow("SELECT id FROM visible_books LIMIT 1").Scan(&id); err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/books/" + id
	grant := base + "/chapter-grant"
	if h.do("POST", grant, nil).Code != 403 {
		t.Fatal("reader issued grant")
	}
	h.auth = "fixture-admin"
	g := decodeJSON[struct {
		Token     string
		PageCount int
	}](t, h.do("POST", grant, nil))
	h.auth = g.Token
	agent := base + "/chapter-agent"
	if res := h.do("GET", agent+"/pages/0", nil); res.Code != 200 || res.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("page")
	}
	in := library.SegmentInput{Title: "Fixture", StartPage: 0, EndPage: 1}
	if h.do("POST", base+"/segments", in).Code != 401 || h.do("GET", "/api/v1/books/other/chapter-agent/pages/0", nil).Code != 403 {
		t.Fatal("scope")
	}
	if h.do("POST", agent, in).Code != 204 {
		t.Fatal("proposal")
	}
	h.auth = token
	if len(decodeJSON[[]library.Segment](t, h.do("GET", base+"/segments", nil))) != 0 {
		t.Fatal("auto saved")
	}
	path := base + "/chapter-suggestion/1"
	if got := decodeJSON[library.SegmentInput](t, h.do("GET", path, nil)); got != in {
		t.Fatal(got)
	}
	h.do("POST", base+"/segments", in)
	if h.do("GET", path, nil).Code != 409 {
		t.Fatal("occupied")
	}
	h.auth = g.Token
	if h.do("POST", agent, in).Code != 409 {
		t.Fatal("overlap")
	}
	now := h.srv.Now()
	h.srv.Now = func() time.Time { return now.Add(time.Hour) }
	if h.do("GET", agent+"/pages/0", nil).Code != 403 {
		t.Fatal("expired")
	}
}

func TestRenderedChapterSuggestion(t *testing.T) {
	t.Parallel()
	h := newHarnessWithLog(t, func(c *config.Settings) { c.AdminToken = "fixture-admin" }, io.Discard, func(root string) {
		var entries []testcbz.Entry
		for i := range 9 {
			im := image.NewRGBA(image.Rect(0, 0, 80, 120))
			for y := range 120 {
				for x := range 80 {
					c := color.RGBA{255, 255, 255, 255}
					if i == 0 {
						c = color.RGBA{190, 40, 20, 255}
					} else if i != 3 && i != 7 && x%12 < 5 && y%20 < 17 {
						c = color.RGBA{22, 22, 22, 255}
					}
					im.SetRGBA(x, y, c)
				}
			}
			var buf bytes.Buffer
			if err := png.Encode(&buf, im); err != nil {
				t.Fatal(err)
			}
			entries = append(entries, testcbz.Entry{Name: fmt.Sprintf("%d.png", i), Data: buf.Bytes()})
		}
		testcbz.WriteEntries(t, filepath.Join(root, "fixture", "test.cbz"), entries)
		entries[5].Data = []byte("broken png")
		testcbz.WriteEntries(t, filepath.Join(root, "fixture", "broken.cbz"), entries)
	})
	var id string
	if err := h.srv.Store.DB.QueryRow("SELECT id FROM visible_books WHERE rel_path LIKE '%test.cbz'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	var broken string
	if err := h.srv.Store.DB.QueryRow("SELECT id FROM visible_books WHERE rel_path LIKE '%broken.cbz'").Scan(&broken); err != nil {
		t.Fatal(err)
	}
	badPath := "/api/v1/books/" + broken + "/chapter-suggestion/5"
	if got := decodeJSON[library.SegmentInput](t, h.do("GET", badPath, nil)); got.StartPage != 5 || got.EndPage != 5 || got.Title == "" {
		t.Fatalf("unreadable anchor: %+v", got)
	}
	h.auth = "fixture-admin"
	grant := decodeJSON[struct{ Token string }](t, h.do("POST", "/api/v1/books/"+broken+"/chapter-grant", nil))
	h.auth = grant.Token
	hint := library.SegmentInput{Title: "Fixture TOC", StartPage: 4, EndPage: 7}
	if h.do("POST", "/api/v1/books/"+broken+"/chapter-agent", hint).Code != 204 {
		t.Fatal("proposal rejected")
	}
	h.auth = token
	if got := decodeJSON[library.SegmentInput](t, h.do("GET", badPath, nil)); got != hint {
		t.Fatalf("lost TOC: %+v", got)
	}
	path := "/api/v1/books/" + id
	got := decodeJSON[library.SegmentInput](t, h.do("GET", path+"/chapter-suggestion/5", nil))
	if got.StartPage != 4 || got.EndPage != 7 || got.Title == "" {
		t.Fatalf("rendered proposal: %+v", got)
	}
	h.do("POST", path+"/segments", got)
	book := decodeJSON[library.BookDetail](t, h.do("GET", path, nil))
	if len(book.Segments) != 1 || book.Segments[0].Title != got.Title || book.Segments[0].StartPage != 4 || book.Segments[0].EndPage != 7 {
		t.Fatalf("saved: %+v", book.Segments)
	}
}
