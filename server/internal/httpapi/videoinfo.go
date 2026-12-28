package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

const videoInfoPath = "/api/v1/admin/video-info"

// VideoReadJob is the JSON shape of GET /api/v1/admin/video-info/read. It has
// numbers only.
type VideoReadJob struct {
	Running bool `json:"running"`
	// Finished says that the last run since the start went through every work.
	Finished bool `json:"finished"`
	library.VideoReading
	Error string `json:"error,omitempty"`
}

type videoInfoState struct {
	mu     sync.Mutex
	job    VideoReadJob
	cancel context.CancelFunc
	// cover lets one cover through at a time, so that pages of books come first.
	cover sync.Mutex
}

// videoIn is the body of every decision. What is missing is told from zero:
// nobody may accept without having seen the number of the last stop.
type videoIn struct {
	Items   []library.VideoChoice `json:"items"`
	Version string                `json:"version"`
	Number  *int64                `json:"number"`
	Wrong   *bool                 `json:"wrong"`
	All     *bool                 `json:"all"`
}

func (s *Server) videoInfoRoutes(api *http.ServeMux) {
	api.HandleFunc("GET "+mediaPath+"/{workId}/cover", func(w http.ResponseWriter, r *http.Request) {
		s.videoCover(w, r, r.PathValue("workId"), "", "private, no-cache")
	})
	views := []library.VideoView{library.ViewSame, library.ViewCheck, library.ViewDifferent, library.ViewNone, library.ViewAccepted}
	api.HandleFunc("GET "+videoInfoPath, s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		win, ok := window(w, r)
		if !ok {
			return
		}
		view := library.VideoView(r.URL.Query().Get("view"))
		if win.Limit == 0 {
			win.Limit = library.VideoInfoLimit
		}
		if !slices.Contains(views, view) || win.Limit > library.VideoInfoLimit {
			writeError(w, http.StatusBadRequest, "invalid view or limit")
			return
		}
		out, err := s.Store.VideoInfo(r.Context(), view, win)
		s.videoAnswer(w, out, err)
	}))
	api.HandleFunc("GET "+videoInfoPath+"/{infoId}/cover", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		s.videoCover(w, r, "", r.PathValue("infoId"), "no-store")
	}))
	api.HandleFunc("GET "+videoInfoPath+"/trial", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		out, err := s.Store.VideoTrial(r.Context())
		s.videoAnswer(w, out, err)
	}))
	api.HandleFunc("GET "+videoInfoPath+"/read", s.adminOnly(func(w http.ResponseWriter, _ *http.Request) {
		s.videoInfo.mu.Lock()
		job := s.videoInfo.job
		s.videoInfo.mu.Unlock()
		writeJSON(w, job)
	}))
	api.HandleFunc("POST "+videoInfoPath+"/read", s.adminOnly(s.startVideoRead))
	api.HandleFunc("DELETE "+videoInfoPath+"/read", s.adminOnly(func(w http.ResponseWriter, _ *http.Request) {
		s.videoInfo.mu.Lock()
		if s.videoInfo.cancel != nil {
			s.videoInfo.cancel()
		}
		s.videoInfo.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))

	post := func(route string, run func(ctx context.Context, id string, in videoIn) (any, error)) {
		api.HandleFunc(route, s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
			var in videoIn
			if !decodeLimited(w, r, &in, 16<<10) {
				return
			}
			out, err := run(r.Context(), r.PathValue("infoId"), in)
			s.videoAnswer(w, out, err)
		}))
	}
	one := "POST " + videoInfoPath + "/{infoId}/"
	post("POST "+videoInfoPath+"/accept", func(ctx context.Context, _ string, in videoIn) (any, error) {
		if in.Number == nil {
			return nil, library.ErrVideoInfoInput
		}
		return s.Store.AcceptVideos(ctx, in.Items, *in.Number)
	})
	post(one+"accept", func(ctx context.Context, id string, in videoIn) (any, error) {
		if in.Number == nil {
			return nil, library.ErrVideoInfoInput
		}
		return s.Store.AcceptVideo(ctx, id, in.Version, *in.Number)
	})
	post(one+"reject", func(ctx context.Context, id string, in videoIn) (any, error) {
		return s.Store.RejectVideo(ctx, id, in.Version)
	})
	post(one+"remove", func(ctx context.Context, id string, in videoIn) (any, error) {
		if in.Wrong == nil {
			return nil, library.ErrVideoInfoInput
		}
		return s.Store.RemoveVideo(ctx, id, in.Version, *in.Wrong)
	})
	post(one+"undo", func(ctx context.Context, id string, in videoIn) (any, error) {
		return s.Store.UndoVideo(ctx, id, in.Version)
	})
	post("POST "+videoInfoPath+"/resume", func(ctx context.Context, _ string, in videoIn) (any, error) {
		if in.Number == nil {
			return nil, library.ErrVideoInfoInput
		}
		return s.Store.ResumeVideos(ctx, *in.Number)
	})
	post("PUT "+videoInfoPath+"/trial", func(ctx context.Context, _ string, in videoIn) (any, error) {
		return nil, s.Store.ChooseTrial(ctx, in.Items)
	})
	post("PUT "+videoInfoPath+"/scope", func(ctx context.Context, _ string, in videoIn) (any, error) {
		if in.All == nil {
			return nil, library.ErrVideoInfoInput
		}
		return nil, s.Store.SetVideoScope(ctx, *in.All)
	})
}

// adminOnly also keeps every answer, refusals too, out of the caches.
func (s *Server) adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !s.admin(r) {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		next(w, r)
	}
}

var (
	errReading = errors.New("already reading")

	// videoConflicts tells the screens what to say about a refusal.
	videoConflicts = []struct {
		err  error
		code string
	}{
		{library.ErrVideoInfoChanged, "changed"}, {library.ErrVideoInfoStopped, "stopped"}, {library.ErrVideoInfoLocked, "locked"},
		{library.ErrVideoInfoUnscanned, "scan"}, {errScanning, "scanning"}, {errReading, "reading"},
	}
)

func (s *Server) videoAnswer(w http.ResponseWriter, out any, err error) {
	for _, c := range videoConflicts {
		if errors.Is(err, c.err) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			writeJSONBody(w, map[string]string{"error": c.err.Error(), "code": c.code})
			return
		}
	}
	switch {
	case errors.Is(err, library.ErrVideoInfoInput):
		writeError(w, http.StatusBadRequest, err.Error())
	case err != nil:
		s.fail(w, err)
	case out == nil:
		w.WriteHeader(http.StatusNoContent)
	default:
		writeJSON(w, out)
	}
}

// startVideoRead reads next to every video in the background. Scans wait: they
// and the reading must not see different videos.
func (s *Server) startVideoRead(w http.ResponseWriter, r *http.Request) {
	st := &s.videoInfo
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.job.Running {
		s.videoAnswer(w, nil, errReading)
		return
	}
	if !s.scan.reservePublish() {
		s.videoAnswer(w, nil, errScanning)
		return
	}
	if err := s.Store.VideosScanned(r.Context()); err != nil {
		s.scan.releasePublish()
		s.videoAnswer(w, nil, err)
		return
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	st.job, st.cancel = VideoReadJob{Running: true}, cancel
	go s.runVideoRead(ctx, cancel)
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) runVideoRead(ctx context.Context, cancel context.CancelFunc) {
	defer cancel()
	st := &s.videoInfo
	start := time.Now()
	n, err := s.Store.ReadVideos(ctx, func(n library.VideoReading) {
		st.mu.Lock()
		st.job.VideoReading = n
		st.mu.Unlock()
	})
	s.scan.releasePublish()
	st.mu.Lock()
	st.job.Running, st.job.Finished = false, err == nil
	switch {
	case err == nil:
	case ctx.Err() != nil:
		st.job.Error = "停止しました"
	default:
		st.job.Error = "処理に失敗しました"
	}
	st.mu.Unlock()
	if err != nil && ctx.Err() == nil {
		s.Log.Error("video information failed", "err", err)
	}
	s.Log.Info("video information read", "total", n.Total, "read", n.Read, "missing", n.Missing, "unreadable", n.Unreadable,
		"took", time.Since(start).Round(time.Millisecond))
}

// videoCover answers 304 only after the picture itself was looked at again.
func (s *Server) videoCover(w http.ResponseWriter, r *http.Request, work, id, cache string) {
	s.videoInfo.cover.Lock()
	defer s.videoInfo.cover.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	raw, hash, err := s.Store.VideoCover(r.Context(), work, id)
	if err != nil {
		s.fail(w, err)
		return
	}
	etag := `"` + hash[:32] + `"`
	if cache != "no-store" {
		w.Header().Set("Cache-Control", cache)
		w.Header().Set("ETag", etag)
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	data, err := s.Renderer.Shrink(raw, s.Settings.ThumbMaxEdge)
	if err != nil {
		w.Header().Del("ETag")
		w.Header().Set("Cache-Control", "no-store")
		writeError(w, http.StatusNotFound, "cover cannot be shown")
		return
	}
	w.Header().Set("Content-Type", s.Settings.ImageFormat.MediaType())
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}
