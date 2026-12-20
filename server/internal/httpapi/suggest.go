package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

// Suggested tags are for administrators: they are proposals about the
// library, and their reasons name other works' tags and people.
func (s *Server) suggestionRoutes(api *http.ServeMux) {
	api.HandleFunc("GET /api/v1/admin/works/{workId}/suggestions", func(w http.ResponseWriter, r *http.Request) {
		if !s.admin(r) {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		v, err := s.Store.SuggestTags(r.Context(), r.PathValue("workId"), r.URL.Query().Get("segmentId"))
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, v)
	})
	api.HandleFunc("POST /api/v1/admin/works/{workId}/suggestions", func(w http.ResponseWriter, r *http.Request) {
		if !s.admin(r) {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		var in struct {
			Action string                     `json:"action"`
			Items  []library.SuggestionAction `json:"items"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&in) != nil || len(in.Items) == 0 || len(in.Items) > 100 {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
		work := r.PathValue("workId")
		var err error
		switch in.Action {
		case "accept":
			err = s.Store.AcceptSuggestions(r.Context(), work, in.Items)
		case "undo", "hide", "show":
			for _, a := range in.Items {
				switch in.Action {
				case "undo":
					err = s.Store.UndoSuggestion(r.Context(), work, a)
				default:
					err = s.Store.HideSuggestion(r.Context(), work, a, in.Action == "hide")
				}
				if err != nil {
					break
				}
			}
		default:
			err = library.ErrSuggestion
		}
		if err != nil {
			s.fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
