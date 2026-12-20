package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

// Called only behind bearerAuth. Never attribute chapter grants or
// arbitrary Authorization headers on an open server to anonymous readers.
func (s *Server) reader(r *http.Request) string {
	role, token := "reader:", s.Settings.APIToken
	if s.admin(r) {
		role, token = "admin:", s.Settings.AdminToken
	} else if token == "" {
		if r.Header.Get("Authorization") != "" {
			return ""
		}
		return "anonymous"
	}
	digest := sha256.Sum256([]byte(token))
	return role + hex.EncodeToString(digest[:])
}

func (s *Server) writePeople(w http.ResponseWriter, r *http.Request, field string, list []library.Person) {
	freq, err := s.Store.Frequencies(r.Context(), s.reader(r), field, s.Now())
	if err != nil {
		s.fail(w, err)
		return
	}
	for i, p := range list {
		if f, ok := freq[p.Name]; ok && p.Books > 0 {
			list[i].Frequency = &f
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, list)
}
