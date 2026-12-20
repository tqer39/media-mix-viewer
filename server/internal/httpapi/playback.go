package httpapi

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

const mediaPath = "/api/v1/playback"

func (s *Server) playbackRoutes(api, mux *http.ServeMux) {
	// A restart invalidates outstanding grants. Only the stream route accepts them.
	key := make([]byte, 32)
	rand.Read(key)
	sign := func(path, expiry string) string {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(path + "\n" + expiry))
		return expiry + "." + hex.EncodeToString(mac.Sum(nil))
	}
	api.HandleFunc("GET "+mediaPath, s.playback)
	api.HandleFunc("GET "+mediaPath+"/{workId}", s.playback)
	api.HandleFunc("GET "+mediaPath+"/{workId}/position", s.position)
	api.HandleFunc("PUT "+mediaPath+"/{workId}/position", s.position)
	api.HandleFunc("POST "+mediaPath+"/{workId}/{trackId}/ticket", func(w http.ResponseWriter, r *http.Request) {
		work, t, ok := s.track(w, r)
		if !ok {
			return
		}
		path := mediaPath + "/" + work.ID + "/" + t.ID + "/stream"
		expiry := strconv.FormatInt(s.Now().Add(10*time.Minute).Unix(), 10)
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, map[string]string{"url": path + "?ticket=" + sign(path, expiry)})
	})
	mux.Handle("GET "+mediaPath+"/{workId}/{trackId}/stream", s.cors(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ticket := r.URL.Query().Get("ticket")
		expiry, _, _ := strings.Cut(ticket, ".")
		until, err := strconv.ParseInt(expiry, 10, 64)
		if err != nil || until <= s.Now().Unix() || !hmac.Equal([]byte(ticket), []byte(sign(r.URL.Path, expiry))) {
			writeError(w, 401, "invalid ticket")
			return
		}
		work, t, ok := s.track(w, r)
		if !ok {
			return
		}
		f, err := s.Store.OpenTrack(work, t)
		if err != nil {
			writeError(w, 404, "unavailable")
			return
		}
		defer func() { _ = f.Close() }()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			writeError(w, 404, "unavailable")
			return
		}
		w.Header().Set("Content-Type", t.Mime)
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, t.Name, info.ModTime(), f)
	})))
}
func (s *Server) playback(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("workId")
	var win library.Window
	if id == "" {
		var ok bool
		if win, ok = window(w, r); !ok {
			return
		}
	}
	works, err := s.Store.Playback(r.Context(), id)
	if err != nil {
		writeError(w, 500, "catalogue unavailable")
		return
	}
	if id == "" {
		writeList(w, library.Slice(works, win), len(works))
		return
	}
	if len(works) == 0 {
		writeError(w, 404, "unknown work")
		return
	}
	writeJSON(w, works[0])
}
func (s *Server) track(w http.ResponseWriter, r *http.Request) (library.Work, library.Track, bool) {
	works, err := s.Store.Playback(r.Context(), r.PathValue("workId"))
	if err != nil {
		writeError(w, 500, "catalogue unavailable")
	} else {
		for _, work := range works {
			for _, t := range work.Tracks {
				if t.ID == r.PathValue("trackId") && t.Mime != "" {
					return work, t, true
				}
			}
		}
		writeError(w, 404, "unknown track")
	}
	return library.Work{}, library.Track{}, false
}

var positionRevision = regexp.MustCompile(`^[0-9a-f]{32}:[0-9]{12}$`)

func (s *Server) position(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Track    string   `json:"trackId"`
		Seconds  *float64 `json:"seconds"`
		Revision string   `json:"revision"`
		Base     *string  `json:"base,omitempty"`
	}
	ctx := r.Context()
	id := r.PathValue("workId")
	if r.Method == http.MethodPut {
		if !decode(w, r, &p) {
			return
		}
		if p.Base == nil || (*p.Base != "" && !positionRevision.MatchString(*p.Base)) || !positionRevision.MatchString(p.Revision) || p.Seconds == nil || *p.Seconds < 0 || *p.Seconds > 1e9 {
			writeError(w, 400, "invalid position")
			return
		}
		r.SetPathValue("trackId", p.Track)
		if _, _, ok := s.track(w, r); !ok {
			return
		}
		// Compare and write in one statement. The fixed-width suffix sorts in
		// operation order even if an older keepalive arrives after recovery.
		if _, err := s.Store.DB.ExecContext(ctx, `
    INSERT INTO playback_position(work,track,seconds,revision)
    SELECT ?1,?2,?3,?4 WHERE ?5='' OR EXISTS(SELECT 1 FROM playback_position WHERE work=?1)
    ON CONFLICT(work) DO UPDATE SET track=excluded.track,seconds=excluded.seconds,revision=excluded.revision
    WHERE CASE WHEN substr(playback_position.revision,1,32)=substr(excluded.revision,1,32)
      THEN playback_position.revision < excluded.revision
      ELSE playback_position.revision=?5 END`, id, p.Track, *p.Seconds, p.Revision, *p.Base); err != nil {
			writeError(w, 500, "save failed")
			return
		}
	} else {
		works, err := s.Store.Playback(ctx, id)
		if err != nil {
			writeError(w, 500, "catalogue unavailable")
			return
		}
		if len(works) == 0 {
			writeError(w, 404, "unknown work")
			return
		}
	}
	p.Base = nil
	p.Track, p.Revision = "", ""
	p.Seconds = new(float64)
	err := s.Store.DB.QueryRowContext(ctx, "SELECT track,seconds,revision FROM playback_position WHERE work=?", id).Scan(&p.Track, p.Seconds, &p.Revision)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		writeError(w, 500, "read failed")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, p)
}
