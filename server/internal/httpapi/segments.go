package httpapi

import (
	"net/http"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

func (s *Server) listSegments(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.ListSegments(r.Context(), r.PathValue("bookId"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, v)
}

// decodeSegment reads a SegmentInput, requiring every field.
func decodeSegment(w http.ResponseWriter, r *http.Request) (library.SegmentInput, bool) {
	var in struct {
		Title     *string `json:"title"`
		StartPage *int    `json:"startPage"`
		EndPage   *int    `json:"endPage"`
	}
	if !decode(w, r, &in) {
		return library.SegmentInput{}, false
	}
	if in.Title == nil || in.StartPage == nil || in.EndPage == nil {
		writeError(w, http.StatusBadRequest, "title, startPage and endPage are required")
		return library.SegmentInput{}, false
	}
	return library.SegmentInput{Title: *in.Title, StartPage: *in.StartPage, EndPage: *in.EndPage}, true
}

func (s *Server) createSegment(w http.ResponseWriter, r *http.Request) {
	in, ok := decodeSegment(w, r)
	if !ok {
		return
	}
	g, err := s.Store.CreateSegment(r.Context(), r.PathValue("bookId"), in, s.Now())
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	writeJSONBody(w, g)
}

func (s *Server) updateSegment(w http.ResponseWriter, r *http.Request) {
	in, ok := decodeSegment(w, r)
	if !ok {
		return
	}
	g, err := s.Store.UpdateSegment(r.Context(), r.PathValue("bookId"), r.PathValue("segmentId"), in, s.Now())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, g)
}

func (s *Server) deleteSegment(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteSegment(r.Context(), r.PathValue("bookId"), r.PathValue("segmentId")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) splitSegment(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Title     string `json:"title"`
		SplitPage *int   `json:"splitPage"`
		Expected  struct {
			Title     string `json:"title"`
			StartPage *int   `json:"startPage"`
			EndPage   *int   `json:"endPage"`
		} `json:"expected"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.SplitPage == nil || in.Expected.StartPage == nil || in.Expected.EndPage == nil || in.Expected.Title == "" {
		writeError(w, http.StatusBadRequest, "splitPage and expected segment are required")
		return
	}
	expected := library.SegmentInput{Title: in.Expected.Title, StartPage: *in.Expected.StartPage, EndPage: *in.Expected.EndPage}
	parts, err := s.Store.SplitSegment(r.Context(), r.PathValue("bookId"), r.PathValue("segmentId"), expected, *in.SplitPage, in.Title, s.Now())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, parts)
}
