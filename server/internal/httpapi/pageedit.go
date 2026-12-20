package httpapi

import (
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
			if version := r.URL.Query().Get("pageRevision"); version != "" && r.Method != http.MethodGet {
				parts := strings.Split(r.URL.Path, "/")
				if len(parts) < 5 {
					writeError(w, 400, "invalid path")
					return
				}
				state, err := s.Store.PageEditState(r.Context(), parts[4])
				if err != nil || state.Version != version {
					writeError(w, 409, "page revision changed")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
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
	}
	if !decode(w, r, &body) {
		return
	}
	if body.First == nil || body.Last == nil || body.Version == "" {
		writeError(w, 400, "invalid range")
		return
	}
	if !s.scan.reservePublish() {
		writeError(w, 409, "scan running")
		return
	}
	defer s.scan.releasePublish()
	s.pageGate.Lock()
	defer s.pageGate.Unlock()
	in := library.PageAction{Action: body.Action, Version: body.Version, First: *body.First, Last: *body.Last}
	if err := s.Store.EditPages(r.Context(), r.PathValue("bookId"), s.Settings.PageTrash, in); err != nil {
		s.Log.Warn("page edit failed", "err", err)
		writeError(w, 409, "page edit unavailable")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
