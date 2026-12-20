package httpapi

import (
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

func TestPageSignals(t *testing.T) {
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
	if a, b := estimate([]signal{cover, body, body, body, body}, 2); a != 2 || b != 2 {
		t.Fatal("cover alone or uniform art must not imply a chapter")
	}
}

func TestChapterGrant(t *testing.T) {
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
	if h.do("GET", agent+"/pages/0", nil).Code != 200 {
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
