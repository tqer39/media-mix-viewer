package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/devices"
	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

func (s *Server) admin(r *http.Request) bool {
	if d, ok := deviceOf(r); ok {
		return d.Role == devices.Admin
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	want := sha256.Sum256([]byte(s.Settings.AdminToken))
	got := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return ok && s.Settings.AdminToken != "" && subtle.ConstantTimeCompare(got[:], want[:]) == 1
}

func (s *Server) canScan(r *http.Request) bool {
	return s.admin(r) || (s.Settings.AdminToken == "" && len(s.Store.Extra) == 0)
}

type mountStatus struct {
	Writable  bool    `json:"writable"`
	Enabled   bool    `json:"enabled"`
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	FreeBytes *uint64 `json:"freeBytes"`
}

func (s *Server) mounts(w http.ResponseWriter, r *http.Request) {
	if !s.admin(r) {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	var out []mountStatus
	type capacity struct {
		index int
		free  *uint64
	}
	results := make(chan capacity, len(s.Store.Mounts()))
	count := 0
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	for _, m := range s.Store.Mounts() {
		enabled, err := s.Store.Enabled(r.Context(), m.ID)
		if err != nil {
			s.fail(w, err)
			return
		}
		status := mountStatus{Writable: m.CanImport(), Enabled: enabled, ID: m.ID, Name: m.Name}
		if enabled {
			count++
			index := len(out)
			go func() {
				free, _ := fsid.Bounded(ctx, "space:"+m.Path, 2*time.Second, nil, func(ctx context.Context, _ func(struct{})) (*uint64, error) {
					return s.mountSpace(ctx, m.ID, m.Path), nil
				})
				results <- capacity{index, free}
			}()
		}
		out = append(out, status)
	}
	for range count {
		r := <-results
		out[r.index].FreeBytes = r.free
	}
	writeJSON(w, out)
}

func (s *Server) scanOne(w http.ResponseWriter, r *http.Request) {
	if !s.admin(r) {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	id := r.PathValue("mountId")
	if _, ok := s.Store.Mount(id); !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	enabled, err := s.Store.Enabled(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !enabled {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if !s.enqueueScan(r.Context(), id, r.URL.Query().Get("confirmReplacement") == "true") {
		writeError(w, http.StatusConflict, "scan busy")
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	if !s.admin(r) {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Enabled == nil {
		writeError(w, http.StatusBadRequest, "enabled is required")
		return
	}
	id := r.PathValue("mountId")
	m, ok := s.Store.Mount(id)
	if !ok {
		writeError(w, 404, "not found")
		return
	}
	enabled := *in.Enabled
	busy, err := fsid.Bounded(r.Context(), "register:"+m.Path, 10*time.Second, nil, func(ctx context.Context, _ func(struct{})) (bool, error) {
		a := s.uploads.mount(id)
		if !a.mu.TryLock() {
			return true, nil
		}
		defer a.mu.Unlock()
		if s.uploads.closing.Load() {
			return false, context.Canceled
		}
		if err := s.Store.Register(ctx, id, enabled); err != nil {
			return false, err
		}
		if !enabled {
			clear(a.completed)
			if a.active != nil {
				if err := a.discard(); err != nil {
					return false, library.ErrUnavailable
				}
			}
		}
		return false, nil
	})
	if busy {
		writeError(w, 409, "mount busy")
		return
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		writeError(w, 503, "mount unavailable")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// An empty mount point may belong to the parent filesystem. Require a
// known file on the same directory before and after the capacity query.
func (s *Server) mountSpace(ctx context.Context, id, path string) *uint64 {
	var rel, expected string
	var size, mtime int64
	query := `SELECT rel_path,size,mtime_ns,identity FROM books JOIN mount_identity ON mount_identity.id=books.root WHERE root=? ORDER BY rel_path LIMIT 1`
	if m, ok := s.Store.Mount(id); ok && (m.Kind == "audio" || m.Kind == "video") {
		query = `SELECT rel_path,size,mtime_ns,identity FROM playback_probe JOIN mount_identity ON mount_identity.id=playback_probe.root WHERE root=?`
	}
	if err := s.Store.DB.QueryRowContext(ctx, query, id).Scan(&rel, &size, &mtime, &expected); err != nil {
		return nil
	}
	dir, err := os.OpenRoot(path)
	if err != nil {
		return nil
	}
	defer func() { _ = dir.Close() }()
	actual, err := fsid.RootID(dir)
	if err != nil || actual != expected {
		return nil
	}
	before, err := dir.Stat(".")
	if err != nil {
		return nil
	}
	info, err := dir.Stat(filepath.FromSlash(rel))
	if err != nil || !info.Mode().IsRegular() || info.Size() != size || info.ModTime().UnixNano() != mtime {
		return nil
	}
	free := freeBytes(path)
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) {
		return nil
	}
	return free
}
