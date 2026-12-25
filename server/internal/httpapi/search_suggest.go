package httpapi

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

// searchSuggestions answers while someone types. The text is private, so it
// goes neither into the log nor into an error message.
func (s *Server) searchSuggestions(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "malformed query")
		return
	}
	limit := library.MaxSearchSuggestions
	if q.Has("limit") {
		limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil || limit < 1 || limit > library.MaxSearchSuggestions {
			writeError(w, http.StatusBadRequest, "limit must be between 1 and "+strconv.Itoa(library.MaxSearchSuggestions))
			return
		}
	}
	v, err := s.Store.SearchSuggestions(r.Context(), q.Get("q"), q.Get("target"), limit, s.Now())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, v)
}
