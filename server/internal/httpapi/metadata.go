package httpapi

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

func (s *Server) metadataRoutes(api *http.ServeMux) {
	api.HandleFunc("POST /api/v1/reading-frequency/forget", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Field string `json:"field"`
			Value string `json:"value"`
		}
		if !decode(w, r, &in) {
			return
		}
		if err := s.Store.ForgetFrequency(r.Context(), s.reader(r), in.Field, in.Value); err != nil {
			s.fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	api.HandleFunc("DELETE /api/v1/reading-frequency", func(w http.ResponseWriter, r *http.Request) {
		if err := s.Store.ClearFrequency(r.Context(), s.reader(r)); err != nil {
			s.fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	api.HandleFunc("GET /api/v1/facets", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		win, ok := window(w, r)
		if !ok {
			return
		}
		values, err := s.Store.ReaderFacets(r.Context(), q.Get("field"), q.Get("q"), win, s.reader(r), q.Get("rank"), s.Now().Unix())
		if err != nil {
			s.fail(w, err)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, values)
	})
	api.HandleFunc("GET /api/v1/search-suggestions", s.searchSuggestions)
	api.HandleFunc("GET /api/v1/books", func(w http.ResponseWriter, r *http.Request) {
		win, ok := window(w, r)
		if !ok {
			return
		}
		f, ok := s.filterOf(w, r)
		if !ok {
			return
		}
		v, total, err := s.Store.SearchBooks(r.Context(), f, win)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeList(w, v, total)
	})
	api.HandleFunc("GET /api/v1/people", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		v, err := s.Store.People(r.Context(), q.Get("role"), q.Get("q"))
		if err != nil {
			s.fail(w, err)
			return
		}
		s.writePeople(w, r, q.Get("role"), v)
	})
	api.HandleFunc("GET /api/v1/works/{workId}/metadata", func(w http.ResponseWriter, r *http.Request) {
		v, err := s.Store.WorkMetadata(r.Context(), r.PathValue("workId"))
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, v)
	})
	api.HandleFunc("GET /api/v1/works/{workId}/groups", func(w http.ResponseWriter, r *http.Request) {
		v, err := s.Store.Memberships(r.Context(), r.PathValue("workId"))
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, v)
	})
	api.HandleFunc("PUT /api/v1/admin/works/{workId}/metadata", s.editMetadata)
	api.HandleFunc("/api/v1/admin/metadata/comicinfo", s.comicInfoJob)
}

// filterOf reads the search and sort parameters shared by the list endpoints.
func (s *Server) filterOf(w http.ResponseWriter, r *http.Request) (library.Filter, bool) {
	q := r.URL.Query()
	// tag names a tag (or collection) like the group lists do; one builder serves both.
	f := library.Filter{Admin: s.admin(r), Q: q.Get("q"), Target: q.Get("target"), Group: q.Get("tag"), Sort: q.Get("sort"), Read: q.Get("read"), Missing: q["missing"], Exact: map[string][]string{}}
	for _, field := range library.MetadataFields() {
		if values := q[field]; len(values) > 0 {
			f.Exact[field] = values
		}
	}
	switch q.Get("order") {
	case "", "asc":
	case "desc":
		f.Desc = true
	default:
		writeError(w, http.StatusBadRequest, "order must be asc or desc")
		return f, false
	}
	return f, true
}

func (s *Server) editMetadata(w http.ResponseWriter, r *http.Request) {
	if !s.admin(r) {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	var in map[string]json.RawMessage
	// Thirty names of up to 200 characters exceed the usual body limit.
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in) != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	var e library.MetaEdit
	for key, raw := range in {
		null := string(raw) == "null"
		var err error
		switch key {
		case "title":
			e.ResetTitle = null
			if !null {
				err = json.Unmarshal(raw, &e.Title)
			}
		case "authors":
			e.ResetAuthors = null
			if !null {
				err = json.Unmarshal(raw, &e.Authors)
			}
		case "circles":
			e.ResetCircles = null
			if !null {
				err = json.Unmarshal(raw, &e.Circles)
			}
		default:
			err = library.ErrInvalidMeta
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
	}
	v, err := s.Store.EditMetadata(r.Context(), r.PathValue("workId"), e)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, v)
}

// ComicInfoJob is the JSON shape of GET /api/v1/admin/metadata/comicinfo.
type ComicInfoJob struct {
	Running    bool    `json:"running"`
	Total      int     `json:"total"`
	Pending    int     `json:"pending"`
	Done       int     `json:"done"`
	Failed     int     `json:"failed"`
	Unreadable int     `json:"unreadable"`
	StartedAt  *string `json:"startedAt"`
	FinishedAt *string `json:"finishedAt"`
	Error      *string `json:"error"`
}

// comicInfoState runs at most one ComicInfo.xml job.
type comicInfoState struct {
	mu                sync.Mutex
	running           bool
	cancel            context.CancelFunc
	started, finished time.Time
	done, failed      int
	err               string
	// after is where the last limited run ended, and unread are the books no
	// run since the server started could read. Both only order the work and
	// report on it: a restart loses nothing but the place.
	after  string
	unread map[string]bool
}

// comicInfoBatch is how many archives one step opens. Small batches keep
// stopping quick and transactions short.
const comicInfoBatch = 50

func (s *Server) comicInfoJob(w http.ResponseWriter, r *http.Request) {
	if !s.admin(r) {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	st := &s.comicInfo
	switch r.Method {
	case http.MethodGet:
		pending, total, err := s.Store.PendingComicInfo(r.Context())
		if err != nil {
			s.fail(w, err)
			return
		}
		st.mu.Lock()
		unread := slices.Collect(maps.Keys(st.unread))
		st.mu.Unlock()
		if unread, err = s.Store.StillPending(r.Context(), unread); err != nil {
			s.fail(w, err)
			return
		}
		st.mu.Lock()
		out := ComicInfoJob{Running: st.running, Total: total, Pending: pending, Done: st.done, Failed: st.failed, Unreadable: len(unread)}
		ts := func(t time.Time) *string {
			if t.IsZero() {
				return nil
			}
			v := t.UTC().Format(time.RFC3339)
			return &v
		}
		out.StartedAt, out.FinishedAt = ts(st.started), ts(st.finished)
		if st.err != "" {
			msg := st.err
			out.Error = &msg
		}
		st.mu.Unlock()
		writeJSON(w, out)
	case http.MethodPost:
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid query")
			return
		}
		batch := comicInfoBatch
		values, limited := query["limit"]
		if limited {
			batch, err = strconv.Atoi(values[0])
			if len(values) != 1 || err != nil || batch < 1 || batch > comicInfoBatch {
				writeError(w, http.StatusBadRequest, "invalid limit")
				return
			}
		}
		st.mu.Lock()
		if st.running {
			st.mu.Unlock()
			writeError(w, http.StatusConflict, "already running")
			return
		}
		ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
		st.running, st.cancel, st.started, st.finished, st.done, st.failed, st.err = true, cancel, s.Now(), time.Time{}, 0, 0, ""
		st.mu.Unlock()
		go s.runComicInfo(ctx, batch, limited)
		w.WriteHeader(http.StatusAccepted)
	case http.MethodDelete:
		st.mu.Lock()
		if st.cancel != nil {
			st.cancel()
		}
		st.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) runComicInfo(ctx context.Context, batch int, limited bool) {
	st := &s.comicInfo
	reader := s.Store.NewComicInfoReader()
	defer reader.Close()
	st.mu.Lock()
	after := st.after
	st.mu.Unlock()
	start := time.Now()
	s.Log.Info("comicinfo job started")
	var err error
	for more := true; more && err == nil; {
		var done, failed int
		if limited {
			// One batch, including unreadable books.
			done, failed, after, err = reader.Limited(ctx, batch, after)
			more = false
		} else {
			done, failed, more, err = reader.Next(ctx, batch)
		}
		st.mu.Lock()
		st.done += done
		st.failed += failed
		if st.unread == nil {
			st.unread = map[string]bool{}
		}
		for _, id := range reader.Unread() {
			st.unread[id] = true
		}
		st.mu.Unlock()
		if done > 0 && err == nil {
			_, err = s.Store.RefreshMetadata(ctx)
		}
	}
	stopped := ctx.Err() != nil
	// Books recorded before a stop or failure are recomputed even if no
	// batch is left for the next run. This only reads the database.
	if _, refreshErr := s.Store.RefreshMetadata(context.WithoutCancel(ctx)); refreshErr != nil && err == nil {
		err = refreshErr
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.running, st.finished = false, s.Now()
	st.after = after
	st.cancel()
	switch {
	case err == nil:
	case stopped:
		st.err = "停止しました。もう一度開始すると続きから処理します"
	default:
		st.err = "処理に失敗しました。もう一度開始すると続きから処理します"
		s.Log.Error("comicinfo job failed", "err", err)
	}
	s.Log.Info("comicinfo job finished", "done", st.done, "failed", st.failed, "invalid", reader.Invalid, "took", time.Since(start).Round(time.Millisecond))
}

// RefreshMetadata recomputes stale automatic values; it only reads the
// database and is safe to run at startup without scanning.
func (s *Server) RefreshMetadata(ctx context.Context) {
	start := time.Now()
	n, err := s.Store.RefreshMetadata(ctx)
	if err != nil && ctx.Err() != nil {
		// Not a failure: the server is stopping, and the next start goes on.
		s.Log.Info("metadata refresh stopped", "err", err, "works", n)
		return
	}
	if err != nil {
		s.Log.Error("metadata refresh failed", "err", err, "works", n)
		return
	}
	if n > 0 {
		s.Log.Info("metadata refreshed", "works", n, "took", time.Since(start).Round(time.Millisecond))
	}
}
