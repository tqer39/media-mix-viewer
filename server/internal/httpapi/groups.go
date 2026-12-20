package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

func (s *Server) groupRoutes(api *http.ServeMux) {
	api.HandleFunc("GET /api/v1/groups", func(w http.ResponseWriter, r *http.Request) {
		v, err := s.Store.Groups(r.Context(), r.URL.Query().Get("tagKind"), s.admin(r))
		if err != nil {
			s.fail(w, err)
			return
		}
		freq, err := s.Store.Frequencies(r.Context(), s.reader(r), "tag", s.Now())
		if err != nil {
			s.fail(w, err)
			return
		}
		for i, g := range v {
			if f, ok := freq[g.ID]; ok && g.Kind == "tag" && g.Count > 0 {
				v[i].Frequency = &f
			}
		}
		w.Header().Set("Cache-Control", "private, no-store")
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
	api.HandleFunc("GET /api/v1/tag-kinds", func(w http.ResponseWriter, r *http.Request) {
		v, err := s.Store.TagKinds(r.Context())
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, v)
	})
	api.HandleFunc("GET /api/v1/groups/{groupId}/playback", func(w http.ResponseWriter, r *http.Request) {
		v, err := s.Store.GroupPlayback(r.Context(), r.PathValue("groupId"), s.admin(r))
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, v)
	})
	api.HandleFunc("PUT /api/v1/groups/{groupId}/aliases", s.tagEdit(func(r *http.Request, in tagEditInput) error {
		return s.Store.SetAliases(r.Context(), r.PathValue("groupId"), in.Aliases)
	}))
	api.HandleFunc("PUT /api/v1/groups/{groupId}/originals", s.tagEdit(func(r *http.Request, in tagEditInput) error {
		return s.Store.SetOriginals(r.Context(), r.PathValue("groupId"), in.Originals)
	}))
	api.HandleFunc("POST /api/v1/groups/{groupId}/merge", s.tagEdit(func(r *http.Request, in tagEditInput) error {
		return s.Store.MergeTags(r.Context(), r.PathValue("groupId"), in.Into)
	}))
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
			Name    string `json:"name"`
			Kind    string `json:"kind"`
			TagKind string `json:"tagKind"`
		}
		if !decode(w, r, &in) {
			return
		}
		g, err := s.Store.SaveGroup(r.Context(), library.Group{ID: id, Name: in.Name, Kind: in.Kind, TagKind: in.TagKind})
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

type tagEditInput struct {
	Aliases   []string `json:"aliases"`
	Originals []string `json:"originals"`
	Into      string   `json:"into"`
}

// tagEdit runs an administrator's change to a tag.
func (s *Server) tagEdit(fn func(*http.Request, tagEditInput) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.admin(r) {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		var in tagEditInput
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in) != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
		if err := fn(r, in); err != nil {
			s.fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
