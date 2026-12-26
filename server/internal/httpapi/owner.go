package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

func (s *Server) libraryOwner(w http.ResponseWriter, r *http.Request) {
	if !s.admin(r) {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	report, err := s.Store.OwnerReport(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, report)
}

// takeOverLibrary is the only way to rewrite a tag of another database.
func (s *Server) takeOverLibrary(w http.ResponseWriter, r *http.Request) {
	if !s.admin(r) {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Token == "" {
		writeError(w, http.StatusBadRequest, "token is required")
		return
	}
	// The same order as a page edit: what waited is finished right away.
	if !s.scan.reservePublish() {
		writeError(w, http.StatusConflict, "scan running")
		return
	}
	defer s.scan.releasePublish()
	s.pageGate.Lock()
	defer s.pageGate.Unlock()
	err := s.Store.TakeOver(r.Context(), in.Token)
	var issue library.EditIssue
	switch {
	case errors.As(err, &issue):
		writeError(w, http.StatusConflict, issue.Text)
		return
	case errors.Is(err, library.ErrOwnerChanged), errors.Is(err, library.ErrPageConflict):
		writeError(w, http.StatusConflict, "library tags changed")
		return
	case err != nil:
		s.fail(w, err)
		return
	}
	s.recoverUploads(context.WithoutCancel(r.Context()))
	w.WriteHeader(http.StatusNoContent)
}

// recoverUploads completes interrupted imports. What is in use now recovers by
// itself with the next upload or scan.
func (s *Server) recoverUploads(ctx context.Context) {
	for _, m := range s.Store.Extra {
		if !m.CanImport() {
			continue
		}
		a := s.uploads.mount(m.ID)
		if !a.mu.TryLock() {
			continue
		}
		if a.active == nil {
			if release, ok := fsid.TryReserve("scan:" + m.Path); ok {
				if err := s.Store.RecoverPublication(ctx, m); err != nil {
					s.Log.Warn("import unfinished", "mount", m.ID, "err", err)
				}
				release()
			}
		}
		a.mu.Unlock()
	}
}
