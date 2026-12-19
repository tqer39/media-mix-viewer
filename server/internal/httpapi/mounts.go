package httpapi

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"os"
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
		if st, err := os.Stat(m.Path); err == nil && st.IsDir() {
			status.FreeBytes = freeBytes(m.Path)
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
	s.enqueueScan(r.Context(), id)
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
