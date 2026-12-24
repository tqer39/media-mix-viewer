package httpapi

import (
	"net/http"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

// Shelves follow the rule for tags and collections: everyone who can read the
// catalogue sees them, only administrators change them.
func (s *Server) shelfRoutes(api *http.ServeMux) {
	api.HandleFunc("GET /api/v1/shelves", func(w http.ResponseWriter, r *http.Request) {
		v, err := s.Store.Shelves(r.Context(), s.admin(r))
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, v)
	})
	api.HandleFunc("POST /api/v1/shelves", s.saveShelf)
	api.HandleFunc("PUT /api/v1/shelves/{shelfId}", s.saveShelf)
	api.HandleFunc("DELETE /api/v1/shelves/{shelfId}", func(w http.ResponseWriter, r *http.Request) {
		if !s.admin(r) {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		if err := s.Store.DeleteShelf(r.Context(), r.PathValue("shelfId")); err != nil {
			s.fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	api.HandleFunc("PUT /api/v1/shelf-order", func(w http.ResponseWriter, r *http.Request) {
		if !s.admin(r) {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		var in struct {
			IDs []string `json:"ids"`
		}
		if !decode(w, r, &in) {
			return
		}
		if err := s.Store.OrderShelves(r.Context(), in.IDs); err != nil {
			s.fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (s *Server) saveShelf(w http.ResponseWriter, r *http.Request) {
	if !s.admin(r) {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	var in struct {
		Name   *string              `json:"name"`
		Filter *library.ShelfFilter `json:"filter"`
	}
	// Thirty names per field exceed the usual body limit.
	if !decodeLimited(w, r, &in, 64<<10) {
		return
	}
	v, err := s.Store.SaveShelf(r.Context(), r.PathValue("shelfId"), in.Name, in.Filter)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, v)
}
