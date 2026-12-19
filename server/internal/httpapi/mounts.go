package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func (s *Server) admin(r *http.Request) bool {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	want := sha256.Sum256([]byte(s.Settings.AdminToken))
	got := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return ok && s.Settings.AdminToken != "" && subtle.ConstantTimeCompare(got[:], want[:]) == 1
}

func (s *Server) canScan(r *http.Request) bool {
	return s.admin(r) || (s.Settings.AdminToken == "" && len(s.Store.Extra) == 0)
}

type mountStatus struct {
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
	for _, m := range s.Store.Mounts() {
		enabled, err := s.Store.Enabled(r.Context(), m.ID)
		if err != nil {
			s.fail(w, err)
			return
		}
		status := mountStatus{Enabled: enabled, ID: m.ID, Name: m.Name}
		if enabled {
			status.FreeBytes = s.mountSpace(r.Context(), m.ID, m.Path)
		}
		out = append(out, status)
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
	s.enqueueScan(r.Context(), id, r.URL.Query().Get("confirmReplacement") == "true")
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
	if err := s.Store.Register(r.Context(), r.PathValue("mountId"), *in.Enabled); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// An empty mount point may belong to the parent filesystem. Require a
// known archive on the same directory before and after the capacity query.
func (s *Server) mountSpace(ctx context.Context, id, path string) *uint64 {
	var rel string
	var size, mtime int64
	if err := s.Store.DB.QueryRowContext(ctx, `SELECT rel_path,size,mtime_ns FROM books WHERE root=? ORDER BY rel_path LIMIT 1`, id).Scan(&rel, &size, &mtime); err != nil {
		return nil
	}
	dir, err := os.OpenRoot(path)
	if err != nil {
		return nil
	}
	defer func() { _ = dir.Close() }()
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
