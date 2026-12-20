package httpapi

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

// window reads the optional offset and limit query parameters of a list. Without
// limit the whole list is returned, as before paging existed. On bad input it
// answers 400 and returns false.
func window(w http.ResponseWriter, r *http.Request) (library.Window, bool) {
	var win library.Window
	// URL.Query drops pairs it cannot decode, which would turn "limit=%ZZ" into
	// "no limit" (the whole list); a malformed query is rejected instead.
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "malformed query")
		return win, false
	}
	parse := func(name string, minimum, maximum int) (int, bool) {
		if !q.Has(name) {
			return 0, true
		}
		raw := q.Get(name) // present but empty ("limit=") is invalid, not "everything"
		n, err := strconv.Atoi(raw)
		return n, err == nil && n >= minimum && n <= maximum
	}
	offset, okOffset := parse("offset", 0, 1<<31-1)
	limit, okLimit := parse("limit", 1, library.MaxPageSize)
	if !okOffset || !okLimit {
		writeError(w, http.StatusBadRequest, "offset must be a non-negative integer and limit between 1 and "+strconv.Itoa(library.MaxPageSize))
		return win, false
	}
	win.Offset, win.Limit = offset, limit
	return win, true
}

// writeList sends one window of a list with the size of the whole list.
func writeList(w http.ResponseWriter, items any, total int) {
	w.Header().Set("X-Total-Count", strconv.Itoa(total))
	writeJSON(w, items)
}
