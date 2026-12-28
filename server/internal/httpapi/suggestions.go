package httpapi

import (
	"crypto/rand"
	"crypto/subtle"
	"fmt"
	"image"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/tqer39/media-mix-viewer/server/internal/imaging"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

// Keep proposals separate from saved chapters. A new grant revokes the old one.
type chapterGrant struct {
	token   string
	expires time.Time
	hints   []library.SegmentInput
	issuer  string // the device, or empty for the shared token
}
type chapterState struct {
	sync.Mutex
	grants   map[string]*chapterGrant
	analysis sync.Mutex
}

func (s *Server) grantChapter(w http.ResponseWriter, r *http.Request) {
	if !s.admin(r) || !s.Settings.AuthEnabled() {
		writeError(w, 403, "authenticated admin required")
		return
	}
	b, err := s.Store.GetBook(r.Context(), r.PathValue("bookId"))
	if err != nil {
		s.fail(w, err)
		return
	}
	now := s.Now()
	g := &chapterGrant{token: rand.Text(), expires: now.Add(30 * time.Minute)}
	if !s.issue(w, r, func(issuer string) {
		g.issuer = issuer
		s.chapters.add(b.ID, g, now)
	}) {
		return
	}
	writeJSON(w, map[string]any{"token": g.token, "pageCount": b.PageCount})
}

func (c *chapterState) add(book string, grant *chapterGrant, now time.Time) {
	c.Lock()
	defer c.Unlock()
	if c.grants == nil {
		c.grants = make(map[string]*chapterGrant)
	}
	for id, g := range c.grants {
		if !now.Before(g.expires) {
			delete(c.grants, id)
		}
	}
	c.grants[book] = grant
}

func overlaps(in library.SegmentInput, segments []library.Segment) bool {
	for _, v := range segments {
		if v.StartPage <= in.EndPage && v.EndPage >= in.StartPage {
			return true
		}
	}
	return false
}

func (s *Server) chapterAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("bookId")
	c := &s.chapters
	c.Lock()
	g := c.grants[id]
	c.Unlock()
	if g == nil || !s.Now().Before(g.expires) || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+g.token)) != 1 {
		writeError(w, 403, "invalid grant")
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		w.Header().Set("Cache-Control", "no-store")
		s.getPage(w, r)
		return
	}
	in, ok := decodeSegment(w, r)
	if !ok {
		return
	}
	b, err := s.Store.GetBook(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.StartPage < 0 || in.EndPage < in.StartPage || in.EndPage >= b.PageCount || in.Title == "" || utf8.RuneCountInString(in.Title) > library.MaxSegmentTitle || strings.ContainsAny(in.Title, "\r\n\x00") {
		writeError(w, 400, "invalid proposal")
		return
	}
	c.Lock()
	defer c.Unlock()
	if c.grants[id] != g || !s.Now().Before(g.expires) {
		writeError(w, 403, "expired grant")
		return
	}
	if overlaps(in, b.Segments) || len(g.hints) >= 128 {
		writeError(w, 409, "occupied or full")
		return
	}
	for _, h := range g.hints {
		if h.StartPage <= in.EndPage && h.EndPage >= in.StartPage {
			writeError(w, 409, "occupied")
			return
		}
	}
	g.hints = append(g.hints, in)
	w.WriteHeader(204)
}

type signal struct {
	ink, chroma float64
	valid       bool
}

func measure(im image.Image) signal {
	b := im.Bounds()
	var n, ink, chroma float64
	for y := b.Min.Y; y < b.Max.Y; y += max(1, b.Dy()/64) {
		for x := b.Min.X; x < b.Max.X; x += max(1, b.Dx()/64) {
			r, g, blue, a := im.At(x, y).RGBA()
			n++
			if a > 0 && (r+g+blue)/3 < a*9/10 {
				ink++
			}
			if max(r, g, blue)-min(r, g, blue) > 9000 {
				chroma++
			}
		}
	}
	return signal{ink / n, chroma / n, true}
}

// A blank verso ends a story. Sparse title pages and sustained changes of
// palette can start one. Ignore isolated colour plates and failed decodes.
func estimate(p []signal, at int) (int, int) {
	if !p[at].valid {
		return at, at
	}
	lo, hi := -1, len(p)
	for i := 1; i < len(p); i++ {
		prev, cur := p[i-1], p[i]
		if !prev.valid || !cur.valid || cur.ink < 0.005 {
			continue
		}
		boundary := prev.ink < 0.005
		if i+1 < len(p) && p[i+1].valid {
			next := p[i+1]
			boundary = boundary || (cur.ink < 0.14 && prev.ink > cur.ink*3 && next.ink > cur.ink*3)
			if i >= 3 && i+2 < len(p) && p[i+2].valid && p[i-2].valid && p[i-3].valid {
				color := cur.chroma > 0.12
				boundary = boundary || ((p[i+2].chroma > 0.12) == color && (next.chroma > 0.12) == color && (prev.chroma > 0.12) != color && (p[i-2].chroma > 0.12) != color && (p[i-3].chroma > 0.12) != color)
			}
		}
		if !boundary {
			continue
		}
		if i <= at {
			lo = i
		} else {
			hi = i
			break
		}
	}
	if lo < 0 && hi == len(p) {
		return at, at
	}
	return max(0, lo), hi - 1
}

func (s *Server) chapterSuggestion(w http.ResponseWriter, r *http.Request) {
	b, err := s.Store.GetBook(r.Context(), r.PathValue("bookId"))
	if err != nil {
		s.fail(w, err)
		return
	}
	at, err := strconv.Atoi(r.PathValue("pageIndex"))
	if err != nil || at < 0 || at >= b.PageCount {
		writeError(w, 404, "page not found")
		return
	}
	lo, hi := 0, b.PageCount-1
	for _, v := range b.Segments {
		switch {
		case v.EndPage < at:
			lo = max(lo, v.EndPage+1)
		case v.StartPage > at:
			hi = min(hi, v.StartPage-1)
		default:
			writeError(w, 409, "occupied")
			return
		}
	}
	c := &s.chapters
	c.Lock()
	var hint library.SegmentInput
	if g := c.grants[b.ID]; g != nil && s.Now().Before(g.expires) {
		for _, v := range g.hints {
			if v.EndPage >= b.PageCount || overlaps(v, b.Segments) {
				continue
			}
			if v.StartPage <= at && at <= v.EndPage {
				hint = v
				break
			}
			if v.EndPage < at {
				lo = max(lo, v.EndPage+1)
			} else {
				hi = min(hi, v.StartPage-1)
			}
		}
	}
	c.Unlock()
	if hint.Title != "" {
		writeJSON(w, hint)
		return
	}

	// Bound CPU and memory even for large volumes and concurrent readers.
	if !c.analysis.TryLock() {
		writeError(w, 503, "analysis busy")
		return
	}
	defer c.analysis.Unlock()
	left, right := max(lo, at-16), min(hi, at+16)
	pages := make([]signal, right-left+1)
	// Decode the anchor first. A damaged page is never evidence for extending
	// a chapter, and no signals beyond a gap should influence either boundary.
	read := func(i int) bool {
		if r.Context().Err() != nil {
			return false
		}
		file, _, name, err := s.Store.OpenPage(r.Context(), b.ID, i)
		if err != nil {
			return false
		}
		defer file.Close()
		data, _, err := s.Renderer.RenderFile(file, name, 128)
		if err != nil || r.Context().Err() != nil {
			return false
		}
		im, err := imaging.Decode(data)
		if err != nil {
			return false
		}
		pages[i-left] = measure(im)
		return true
	}
	first, last := at, at
	if read(at) {
		for first > left && read(first-1) {
			first--
		}
		for last < right && read(last+1) {
			last++
		}
	}
	if r.Context().Err() != nil {
		return
	}
	pages = pages[first-left : last-left+1]
	left, right = first, last
	a, z := estimate(pages, at-left)
	a += left
	z += left
	if a == left && left > lo {
		a = at
	}
	if z == right && right < hi {
		z = at
	}
	title := fmt.Sprintf("p.%d（仮）", a+1)
	if b.Meta != nil && b.Meta.Title != "" && utf8.RuneCountInString(b.Meta.Title) < 160 {
		title = b.Meta.Title + " · " + title
	}
	writeJSON(w, library.SegmentInput{Title: title, StartPage: a, EndPage: z})
}
