package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

// Hold a consistent view across multi-query book reads and archive swaps.
func (s *Server) guardPageEdit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Settings.PageTrash != "" && (strings.HasPrefix(r.URL.Path, "/api/v1/books/") || strings.HasPrefix(r.URL.Path, "/api/v1/admin/mounts/")) {
			s.pageGate.RLock()
			defer s.pageGate.RUnlock()
		}
		next.ServeHTTP(w, r)
	})
}

// Run after ServeMux resolves the book ID, including escaped path components.
// An unedited book has no revision and remains compatible with old clients.
func (s *Server) pageWrite(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		visible, err := s.Store.Visible(r.Context(), r.PathValue("bookId"))
		if err == nil && !visible {
			// No revision, or a conflict would tell a hidden book from an unknown
			// one. No ID either, in case the book is shown again just now.
			r.SetPathValue("bookId", "")
			next(w, r)
			return
		}
		revision, err := s.Store.PageRevision(r.Context(), r.PathValue("bookId"))
		if err != nil || revision != r.URL.Query().Get("pageRevision") {
			writeError(w, 409, "page revision changed")
			return
		}
		next(w, r)
	}
}

// unfinishedEdits waits for a running edit, whose record is not a problem.
func (s *Server) unfinishedEdits(r *http.Request) ([]library.UnfinishedEdit, error) {
	s.pageGate.RLock()
	defer s.pageGate.RUnlock()
	return s.Store.UnfinishedEdits(r.Context())
}

func (s *Server) editPages(w http.ResponseWriter, r *http.Request) {
	if !s.admin(r) || s.Settings.PageTrash == "" {
		writeError(w, 403, "forbidden")
		return
	}
	var body struct {
		Action  string `json:"action"`
		Version string `json:"version"`
		First   *int   `json:"first"`
		Last    *int   `json:"last"`
		Pages   []*int `json:"pages"`
	}
	// A book can contain up to 2,000 entries.
	if !decodeLimited(w, r, &body, 32<<10) {
		return
	}
	if body.First == nil || body.Last == nil || body.Version == "" {
		writeError(w, 400, "invalid range")
		return
	}
	var pages []int
	if body.Pages != nil {
		pages = make([]int, len(body.Pages))
		for i, p := range body.Pages {
			if p == nil {
				writeError(w, 400, "invalid page")
				return
			}
			pages[i] = *p
		}
	}
	if !s.scan.reservePublish() {
		writeError(w, 409, "scan running")
		return
	}
	defer s.scan.releasePublish()
	s.pageGate.Lock()
	defer s.pageGate.Unlock()
	in := library.PageAction{Action: body.Action, Version: body.Version, First: *body.First, Last: *body.Last, Pages: pages}
	if err := s.Store.EditPages(r.Context(), r.PathValue("bookId"), s.Settings.PageTrash, in); err != nil {
		s.Log.Warn("page edit failed", "err", err)
		var issue library.EditIssue
		if errors.As(err, &issue) {
			writeError(w, 409, issue.Error())
			return
		}
		writeError(w, 409, "page edit unavailable")
		return
	}
	s.chapters.Lock()
	delete(s.chapters.grants, r.PathValue("bookId"))
	s.chapters.Unlock()
	w.WriteHeader(http.StatusNoContent)
}
