// Package httpapi serves the JSON API described in api/openapi.yaml, the page
// images, and the embedded browser UI.
//
// The API sits under /api/v1 and, when a token is configured, requires
// "Authorization: Bearer <token>". The UI files and /healthz are public: they hold no
// library data, and the browser cannot attach a header to the initial page load.
package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/archive"
	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/devices"
	"github.com/tqer39/media-mix-viewer/server/internal/imaging"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

// Server wires the API handlers together.
type Server struct {
	Settings config.Settings
	Store    *library.Store
	Renderer *imaging.Renderer
	UI       fs.FS
	Log      *slog.Logger
	Now      func() time.Time
	// Devices is nil when only the shared tokens are used.
	Devices *devices.Store

	pageGate       sync.RWMutex
	chapters       chapterState
	metadataGrants metadataGrants
	numbers        numbers
	pairing        pairing
	uploads        uploadState
	scan           scanState
	comicInfo      comicInfoState
	trash          trashState
	videoInfo      videoInfoState
}

// Scan rescans the library unless a scan is already running. It blocks, and first
// waits for what keeps scans away, such as a look at the trash after the start.
func (s *Server) Scan(ctx context.Context) {
	for !s.scan.begin(s.Now()) {
		if s.scan.isRunning() || ctx.Err() != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.scanMount(ctx, "", false)
}

// Publish running status before returning 202, so the first poll cannot miss it.
func (s *Server) enqueueScan(ctx context.Context, id string, rebaseline bool) bool {
	if s.trash.begin(ctx, func() bool { return s.scan.begin(s.Now()) }) {
		go s.scanMount(context.WithoutCancel(ctx), id, rebaseline)
		return true
	}
	return false
}

func (s *Server) scanMount(ctx context.Context, id string, rebaseline bool) {
	start := time.Now()
	s.Log.Info("scan started", "mount", id)
	res, err := s.Store.ScanRoots(ctx, id, s.Log, s.scan.progress, rebaseline)
	var publicErr error
	if err != nil {
		switch {
		case errors.Is(err, library.ErrUnavailable):
			publicErr = errors.New("置き場の接続を確認してください")
		case errors.Is(err, library.ErrIncomplete):
			publicErr = errors.New("読み取れない作品があります。権限やファイルを確認してください")
		case errors.Is(err, library.ErrReplacement):
			publicErr = errors.New("以前の作品または置き場を確認できません。接続先を確認し、移動した場合は一覧を作り直してください")
		default:
			publicErr = errors.New("走査に失敗しました")
		}
	}
	// New and changed books carry their ComicInfo.xml extract; resolve
	// their titles and people before reporting the scan as finished.
	s.RefreshMetadata(ctx)
	s.scan.end(s.Now(), res, publicErr)
	if err != nil {
		s.Log.Error("scan failed", "err", err, "seen", res.Seen(), "took", time.Since(start).Round(time.Millisecond))
		return
	}
	s.Log.Info("scan finished", "books", res.Seen(), "added", res.Added, "updated", res.Updated, "unchanged", res.Unchanged,
		"removed", res.Removed, "failed", res.Failed, "took", time.Since(start).Round(time.Millisecond))
	s.trash.ask() // the library is there, and people may have put books back by hand
}

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok"))
	})

	api := http.NewServeMux()
	api.HandleFunc("POST /api/v1/admin/books/{bookId}/pages", s.editPages)
	api.HandleFunc("GET /api/v1/series", s.listSeries)
	api.HandleFunc("GET /api/v1/series/{seriesId}", s.getSeries)
	api.HandleFunc("GET /api/v1/books/{bookId}", s.getBook)
	api.HandleFunc("GET /api/v1/books/{bookId}/pages/{pageIndex}", s.getPage)
	api.HandleFunc("GET /api/v1/books/{bookId}/thumbnail", s.getThumbnail)
	api.HandleFunc("GET /api/v1/books/{bookId}/pages/{pageIndex}/thumbnail", s.getPageThumbnail)
	api.HandleFunc("PUT /api/v1/books/{bookId}/progress", s.pageWrite(s.putProgress))
	api.HandleFunc("PUT /api/v1/books/{bookId}/settings", s.pageWrite(s.putSettings))
	s.groupRoutes(api)
	s.bulkRoutes(api)
	s.hiddenRoutes(api)
	s.trashRoutes(api)
	s.shelfRoutes(api)
	s.metadataRoutes(api)
	s.proposalRoutes(api, mux)
	s.suggestionRoutes(api)
	s.linkRoutes(api)
	s.playbackRoutes(api, mux)
	s.videoInfoRoutes(api)
	s.pairingRoutes(api, mux)
	s.deviceRoutes(api)
	s.numberRoutes(api, mux)
	api.HandleFunc("GET /api/v1/books/{bookId}/chapter-suggestion/{pageIndex}", s.chapterSuggestion)
	api.HandleFunc("POST /api/v1/books/{bookId}/chapter-grant", s.grantChapter)
	mux.HandleFunc("GET /api/v1/books/{bookId}/chapter-agent/pages/{pageIndex}", s.chapterAgent)
	mux.HandleFunc("POST /api/v1/books/{bookId}/chapter-agent", s.chapterAgent)
	api.HandleFunc("GET /api/v1/books/{bookId}/segments", s.listSegments)
	api.HandleFunc("POST /api/v1/books/{bookId}/segments", s.pageWrite(s.createSegment))
	api.HandleFunc("POST /api/v1/books/{bookId}/segments/{segmentId}/split", s.pageWrite(s.splitSegment))
	api.HandleFunc("PUT /api/v1/books/{bookId}/segments/{segmentId}", s.pageWrite(s.updateSegment))
	api.HandleFunc("DELETE /api/v1/books/{bookId}/segments/{segmentId}", s.pageWrite(s.deleteSegment))
	api.HandleFunc("GET /api/v1/continue", s.listContinue)
	api.HandleFunc("PUT /api/v1/admin/mounts/{mountId}", s.register)
	api.HandleFunc("GET /api/v1/admin/mounts", s.mounts)
	api.HandleFunc("GET /api/v1/admin/library-owner", s.libraryOwner)
	api.HandleFunc("POST /api/v1/admin/library-owner", s.takeOverLibrary)
	api.HandleFunc("POST /api/v1/admin/mounts/{mountId}/uploads", s.upload)
	api.HandleFunc("PUT /api/v1/admin/mounts/{mountId}/uploads/{uploadId}", s.upload)
	api.HandleFunc("DELETE /api/v1/admin/mounts/{mountId}/uploads/{uploadId}", s.upload)
	api.HandleFunc("POST /api/v1/admin/mounts/{mountId}/scan", s.scanOne)
	api.HandleFunc("POST /api/v1/scan", s.startScan)
	api.HandleFunc("GET /api/v1/scan", func(w http.ResponseWriter, r *http.Request) {
		st := s.scan.snapshot(s.Now())
		st.CanScan = s.canScan(r)
		st.Admin = s.admin(r)
		if st.Admin {
			st.CanDelete = s.Store.Mover != nil
			var err error
			if st.PageEditIssues, err = s.unfinishedEdits(r); err != nil {
				s.fail(w, err)
				return
			}
		} else {
			// Less the visible books, the numbers would tell how many are hidden.
			// Without an administrator the user who scans needs them.
			hidden := true
			if st.CanScan {
				var err error
				if hidden, err = s.Store.AnyHidden(r.Context()); err != nil {
					s.fail(w, err)
					return
				}
			}
			if hidden {
				st.ScanCounts = nil
			}
		}
		writeJSON(w, st)
	})
	api.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
	mux.Handle("/api/", s.cors(s.bearerAuth(s.guardPageEdit(api))))
	mux.Handle("/", s.ui())
	return mux
}

func (s *Server) bearerAuth(next http.Handler) http.Handler {
	if !s.Settings.AuthEnabled() {
		return next
	}
	want := sha256.Sum256([]byte(s.Settings.APIToken))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		got := sha256.Sum256([]byte(strings.TrimSpace(token)))
		if (!ok || subtle.ConstantTimeCompare(got[:], want[:]) != 1) && !s.admin(r) {
			if token = strings.TrimSpace(token); ok && s.Devices != nil && strings.HasPrefix(token, devices.Prefix) {
				s.deviceAuth(w, r, token, next)
				return
			}
			w.Header().Set("WWW-Authenticate", `Bearer realm="media-mix-viewer"`)
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// cors lets the listed origins call the API from another site (for example a UI
// served elsewhere, or a desktop wrapper). With no origins configured nothing is
// added and browsers only allow same-origin calls. Preflight requests are answered
// before authentication because browsers never send credentials on them.
func (s *Server) cors(next http.Handler) http.Handler {
	if len(s.Settings.CORSOrigins) == 0 {
		return next
	}
	allowed := map[string]bool{}
	for _, o := range s.Settings.CORSOrigins {
		allowed[o] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && (allowed[origin] || allowed["*"]) {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Add("Vary", "Origin")
			h.Set("Access-Control-Expose-Headers", "ETag, X-Total-Count")
			if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
				h.Set("Access-Control-Allow-Methods", "GET, PUT, POST, DELETE")
				h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
				h.Set("Access-Control-Max-Age", "600")
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

// writeJSONBody writes v after the caller has set the status code.
func writeJSONBody(w http.ResponseWriter, v any) {
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, library.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, "mount unavailable")
	case errors.Is(err, library.ErrNotFound), errors.Is(err, archive.ErrNoEntry):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, library.ErrPageOutOfRange):
		writeError(w, http.StatusBadRequest, "page out of range")
	case errors.Is(err, library.ErrLink), errors.Is(err, library.ErrGroup), errors.Is(err, library.ErrFilter), errors.Is(err, library.ErrInvalidMeta), errors.Is(err, library.ErrTagKind), errors.Is(err, library.ErrSuggestion), errors.Is(err, library.ErrShelf):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, library.ErrInvalidSettings):
		writeError(w, http.StatusBadRequest, "give at least one setting; singlePages must list pages of the book, modes must be auto, double or single")
	case errors.Is(err, library.ErrInvalidSegment):
		writeError(w, http.StatusBadRequest, "title must not be empty and pages must lie within the book")
	case errors.Is(err, library.ErrSegmentChanged):
		writeError(w, http.StatusConflict, "segment changed; reload before splitting")
	case errors.Is(err, library.ErrShelfConflict):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, library.ErrSegmentOverlap):
		writeError(w, http.StatusConflict, "the page range overlaps another segment")
	case errors.Is(err, context.Canceled):
		// The browser dropped the request, as it does with every key typed into
		// the search box. Nobody reads this answer.
		writeError(w, http.StatusServiceUnavailable, "request cancelled")
	default:
		s.Log.Error("request failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

func (s *Server) listSeries(w http.ResponseWriter, r *http.Request) {
	win, ok := window(w, r)
	if !ok {
		return
	}
	f, ok := s.filterOf(w, r)
	if !ok {
		return
	}
	v, total, err := s.Store.SearchSeries(r.Context(), f, win)
	if err != nil {
		s.fail(w, err)
		return
	}
	// Mount names are for administrators, as on linked works.
	if !s.admin(r) {
		for i := range v {
			v[i].MountName = ""
		}
	}
	writeList(w, v, total)
}

func (s *Server) getSeries(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.GetSeries(r.Context(), r.PathValue("seriesId"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, v)
}

func (s *Server) getBook(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.GetBook(r.Context(), r.PathValue("bookId"))
	if err == nil {
		v.PageRevision, err = s.Store.PageRevision(r.Context(), v.ID)
	}
	if err == nil && s.Settings.PageTrash != "" && s.admin(r) {
		if state, e := s.Store.PageEditState(r.Context(), v.ID); e == nil {
			v.PageEdit = &state
		}
		var stopped string
		if stopped, err = s.Store.EditStopped(r.Context(), v.ID); stopped != "" {
			v.PageEdit, v.PageEditBlocked, v.PageEditReason = nil, library.EditOwner, stopped
		} else if err == nil {
			var issues []library.UnfinishedEdit
			issues, err = s.Store.UnfinishedEdits(r.Context())
			for _, issue := range issues {
				if issue.BookID == v.ID {
					v.PageEditBlocked, v.PageEditReason = library.EditUnfinished, issue.Reason
				}
			}
			if err == nil && v.PageEditBlocked == "" {
				var readOnly bool
				if readOnly, err = s.Store.InReadOnlyPlace(r.Context(), v.ID); readOnly {
					v.PageEditBlocked = library.EditReadOnly
				}
			}
		}
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, v)
}

func (s *Server) listContinue(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.ListContinue(r.Context(), 20)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, v)
}

func (s *Server) image(w http.ResponseWriter, r *http.Request, index, maxEdge int) {
	file, rel, name, err := s.Store.OpenPage(r.Context(), r.PathValue("bookId"), index)
	if err != nil {
		s.fail(w, err)
		return
	}
	defer file.Close()
	data, key, err := s.Renderer.RenderFile(file, name, maxEdge)
	if err != nil {
		if errors.Is(err, archive.ErrNoEntry) {
			s.fail(w, err)
			return
		}
		s.Log.Warn("cannot render page", "path", rel, "page", index, "entry", name, "err", err)
		writeError(w, http.StatusNotFound, "page cannot be rendered")
		return
	}
	etag := `"` + key[:32] + `"`
	w.Header().Set("ETag", etag)
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "private, no-cache")
	}
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", s.Settings.ImageFormat.MediaType())
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

func (s *Server) getPage(w http.ResponseWriter, r *http.Request) {
	index, err := strconv.Atoi(r.PathValue("pageIndex"))
	if err != nil || index < 0 {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	s.image(w, r, index, s.Settings.DisplayMaxEdge)
}

func (s *Server) getThumbnail(w http.ResponseWriter, r *http.Request) {
	s.image(w, r, 0, s.Settings.ThumbMaxEdge)
}

// getPageThumbnail serves one page at thumbnail size, for overviews such as the
// spread check screen.
func (s *Server) getPageThumbnail(w http.ResponseWriter, r *http.Request) {
	index, err := strconv.Atoi(r.PathValue("pageIndex"))
	if err != nil || index < 0 {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	s.image(w, r, index, s.Settings.ThumbMaxEdge)
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeLimited(w, r, v, 4096)
}

func decodeLimited(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

func (s *Server) putProgress(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Page      *int  `json:"page"`
		Completed *bool `json:"completed"`
		Guide     bool  `json:"guide"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Page == nil || in.Completed == nil {
		writeError(w, http.StatusBadRequest, "page and completed are required")
		return
	}
	// Queueing the next volume changes Continue, but is not a reading event.
	id := r.PathValue("bookId")
	var saved library.Progress
	var err error
	if in.Guide {
		if *in.Page != 0 || *in.Completed {
			writeError(w, http.StatusBadRequest, "guide requires the first unread page")
			return
		}
		saved, err = s.Store.QueueGuide(r.Context(), id, s.Now())
	} else {
		saved, err = s.Store.SaveReading(r.Context(), id, *in.Page, *in.Completed, s.Now(), s.reader(r))
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	// Its time tells the device later on whether another one saved since.
	writeJSON(w, saved)
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var in library.SettingsChange
	if !decode(w, r, &in) {
		return
	}
	if err := s.Store.SaveSettings(r.Context(), r.PathValue("bookId"), in); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) startScan(w http.ResponseWriter, r *http.Request) {
	if !s.canScan(r) {
		writeError(w, 403, "forbidden")
		return
	}
	id := ""
	confirm := r.URL.Query().Get("confirmReplacement") == "true"
	if confirm {
		if len(s.Store.Extra) > 0 || s.Settings.AdminToken != "" {
			writeError(w, http.StatusForbidden, "use a single mount")
			return
		}
		id = library.RootLibrary
	}
	if !s.enqueueScan(r.Context(), id, confirm) {
		writeError(w, http.StatusConflict, "scan busy")
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// ui serves the single-page app. Unknown paths fall back to index.html so that
// client-side routes survive a reload.
func (s *Server) ui() http.Handler {
	files := http.FileServerFS(s.UI)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.Devices != nil {
			w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		}
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if st, err := fs.Stat(s.UI, p); err == nil && !st.IsDir() {
				if strings.HasPrefix(p, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		index, err := fs.ReadFile(s.UI, "index.html")
		if err != nil {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write([]byte("media-mix-viewer: the web UI is not built into this binary.\n"))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	})
}
