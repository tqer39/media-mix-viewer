package httpapi

import (
	"net/http"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

func (s *Server) groupRoutes(api *http.ServeMux) {
	api.HandleFunc("GET /api/v1/groups", func(w http.ResponseWriter, r *http.Request) {
		v, err := s.Store.Groups(r.Context(), s.admin(r))
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, v)
	})
	api.HandleFunc("GET /api/v1/groups/{groupId}/books", func(w http.ResponseWriter, r *http.Request) {
		win, ok := window(w, r)
		if !ok {
			return
		}
		f, ok := s.filterOf(w, r)
		if !ok {
			return
		}
		v, total, err := s.Store.GroupBooks(r.Context(), r.PathValue("groupId"), f, win)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeList(w, v, total)
	})
	api.HandleFunc("GET /api/v1/books/{bookId}/groups", func(w http.ResponseWriter, r *http.Request) {
		v, err := s.Store.Memberships(r.Context(), r.PathValue("bookId"))
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, v)
	})
	api.HandleFunc("POST /api/v1/groups", s.writeGroup)
	api.HandleFunc("PUT /api/v1/groups/{groupId}", s.writeGroup)
	api.HandleFunc("DELETE /api/v1/groups/{groupId}", s.writeGroup)
	api.HandleFunc("PUT /api/v1/groups/{groupId}/books", s.editMember)
}

func (s *Server) writeGroup(w http.ResponseWriter, r *http.Request) {
	if !s.admin(r) {
		writeError(w, 403, "forbidden")
		return
	}
	id := r.PathValue("groupId")
	if r.Method == http.MethodDelete {
		if err := s.Store.DeleteGroup(r.Context(), id); err != nil {
			s.fail(w, err)
			return
		}
	} else {
		var in struct {
			Name string `json:"name"`
			Kind string `json:"kind"`
		}
		if !decode(w, r, &in) {
			return
		}
		g, err := s.Store.SaveGroup(r.Context(), library.Group{ID: id, Name: in.Name, Kind: in.Kind})
		if err != nil {
			s.fail(w, err)
			return
		}
		if id == "" {
			writeJSON(w, g)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) editMember(w http.ResponseWriter, r *http.Request) {
	if !s.admin(r) {
		writeError(w, 403, "forbidden")
		return
	}
	var in library.MemberEdit
	if !decode(w, r, &in) {
		return
	}
	if err := s.Store.EditMember(r.Context(), r.PathValue("groupId"), in); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
