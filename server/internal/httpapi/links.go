package httpapi

import "net/http"

func (s *Server) linkRoutes(api *http.ServeMux) {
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
			if search {
				writeJSON(w, works)
				return
			}
			writeJSON(w, map[string]any{"works": works, "admin": s.admin(r)})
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
