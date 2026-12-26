package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

// A full request of library.MaxBulkItems works stays well below this.
const bulkBodyLimit = 256 << 10

func (s *Server) bulkRoutes(api *http.ServeMux) {
	api.HandleFunc("POST /api/v1/group-selection", bulk(s, func(ctx context.Context, in struct {
		Items []library.SelectedWork `json:"items"`
	}) (library.BulkState, error) {
		return s.Store.BulkState(ctx, in.Items)
	}))
	api.HandleFunc("POST /api/v1/group-selection/edit", bulk(s, s.Store.EditBulk))
	api.HandleFunc("POST /api/v1/group-selection/undo", bulk(s, func(ctx context.Context, in struct {
		Undo string `json:"undo"`
	}) (library.BulkResult, error) {
		return s.Store.UndoBulk(ctx, in.Undo)
	}))
}

// bulk runs an administrator's request on the chosen works.
func bulk[In, Out any](s *Server, run func(context.Context, In) (Out, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.admin(r) {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		var in In
		if !decodeLimited(w, r, &in, bulkBodyLimit) {
			return
		}
		out, err := run(r.Context(), in)
		switch {
		case writeHideConflict(w, err), writeTrashConflict(w, err):
		case errors.Is(err, library.ErrBulkLimit):
			writeError(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, library.ErrBulkChanged):
			writeError(w, http.StatusConflict, err.Error())
		case errors.Is(err, library.ErrBulkUnwatched):
			writeError(w, http.StatusGone, err.Error())
		case err != nil:
			s.fail(w, err)
		default:
			writeJSON(w, out)
		}
	}
}
