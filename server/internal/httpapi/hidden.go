package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

func (s *Server) hiddenRoutes(api *http.ServeMux) {
	api.HandleFunc("GET /api/v1/admin/hidden", s.listHidden)
	api.HandleFunc("POST /api/v1/admin/hidden/preview", bulk(s, func(ctx context.Context, in struct {
		Items []library.SelectedWork `json:"items"`
	}) (library.HidePreview, error) {
		// A running edit has a record too, which is no reason to refuse.
		s.pageGate.RLock()
		defer s.pageGate.RUnlock()
		return s.Store.PreviewHide(ctx, in.Items)
	}))
	api.HandleFunc("POST /api/v1/admin/hidden", bulk(s, func(ctx context.Context, in struct {
		Items    []library.SelectedWork `json:"items"`
		Revision string                 `json:"revision"`
	}) (library.HideResult, error) {
		s.pageGate.RLock()
		out, err := s.Store.Hide(ctx, in.Items, in.Revision, s.Now())
		s.pageGate.RUnlock()
		if err == nil {
			s.hiddenChanged(ctx, out.Books, out.Unsettled)
		}
		return out, err
	}))
	api.HandleFunc("POST /api/v1/admin/hidden/restore", bulk(s, func(ctx context.Context, in struct {
		Batch string   `json:"batch"`
		Books []string `json:"books"`
	}) (struct {
		Restored int `json:"restored"`
	}, error) {
		var out struct {
			Restored int `json:"restored"`
		}
		var err error
		if out.Restored, err = s.Store.RestoreHidden(ctx, in.Batch, in.Books); err == nil && out.Restored > 0 {
			s.hiddenChanged(ctx, out.Restored, 0)
		}
		return out, err
	}))
}

// hiddenChanged ends a change that is already stored: a failure here is
// logged and does not undo it. The log has numbers only, never a title or path.
func (s *Server) hiddenChanged(ctx context.Context, books, unsettled int) {
	s.Log.Info("hidden books changed", "books", books)
	s.reportUnsettled(unsettled)
	s.RefreshMetadata(context.WithoutCancel(ctx))
}

func (s *Server) reportUnsettled(series int) {
	if series > 0 {
		s.Log.Warn("hidden series cleanup failed", "series", series)
	}
}

// SettleHidden runs before the first request; see library.Store.SettleHidden.
// Whatever goes wrong, the server starts.
func (s *Server) SettleHidden(ctx context.Context) {
	unsettled, err := s.Store.SettleHidden(ctx)
	if err != nil {
		unsettled = max(unsettled, 1)
	}
	s.reportUnsettled(unsettled)
}

func (s *Server) listHidden(w http.ResponseWriter, r *http.Request) {
	if !s.admin(r) {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	win, ok := window(w, r)
	if !ok {
		return
	}
	v, total, err := s.Store.HiddenBooks(r.Context(), r.URL.Query().Get("q"), win)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeList(w, v, total)
}

// writeHideConflict tells the one conflict that choosing again does not solve.
func writeHideConflict(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, library.ErrHideEditing) {
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusConflict)
	writeJSONBody(w, map[string]string{"error": err.Error(), "code": "editing"})
	return true
}
