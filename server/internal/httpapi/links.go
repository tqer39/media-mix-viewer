package httpapi

import "net/http"

func (s *Server) linkRoutes(api *http.ServeMux) {
	const sources = "/api/v1/admin/works/{workId}/sources"
	api.HandleFunc("POST "+sources, s.editSource)
	api.HandleFunc("PUT "+sources+"/{sourceId}", s.editSource)
	api.HandleFunc("DELETE "+sources+"/{sourceId}", s.editSource)
	const base = "/api/v1/works/{workId}/"
	for _, path := range []string{"links", "candidates"} {
		api.HandleFunc("GET "+base+path, func(w http.ResponseWriter, r *http.Request) {
			search := path == "candidates"
			q, kind := "", ""
			if search {
				q = r.URL.Query().Get("q")
				kind = r.URL.Query().Get("kind")
			}
			works, err := s.Store.Links(r.Context(), r.PathValue("workId"), search, q, kind)
			if err != nil {
				s.fail(w, err)
				return
			}
			admin := s.admin(r)
			if admin {
				names := make(map[string]string)
				for _, mount := range s.Store.Mounts() {
					names[mount.ID] = mount.Name
				}
				for i := range works {
					works[i].MountName = names[works[i].Root]
				}
			}
			if search {
				writeJSON(w, works)
				return
			}
			sources, err := s.Store.Sources(r.Context(), r.PathValue("workId"))
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, map[string]any{"works": works, "admin": admin, "sources": sources})
		})
	}
	for _, method := range []string{"PUT", "DELETE"} {
		api.HandleFunc(method+" "+base+"links/{targetId}", func(w http.ResponseWriter, r *http.Request) {
			if !s.admin(r) {
				writeError(w, 403, "forbidden")
				return
			}
			if err := s.Store.EditLink(r.Context(), r.PathValue("workId"), r.PathValue("targetId"), method == "PUT"); err != nil {
				s.fail(w, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
	}
}

func (s *Server) editSource(w http.ResponseWriter, r *http.Request) {
	if !s.admin(r) {
		writeError(w, 403, "forbidden")
		return
	}
	var in struct {
		URL string `json:"url"`
	}
	remove := r.Method == "DELETE"
	if !remove && !decode(w, r, &in) {
		return
	}
	if err := s.Store.EditSource(r.Context(), r.PathValue("workId"), r.PathValue("sourceId"), in.URL, remove); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
