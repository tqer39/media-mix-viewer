package httpapi

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	pairingLifetime = 5 * time.Minute
	// The code has 130 random bits, so this only bounds how long a flood of
	// guesses is even compared; it is not what makes guessing hopeless.
	pairingAttempts = 10
)

// pairing holds the one code that can connect another device. It lives in memory
// only: a restart invalidates it, and the code itself is never kept, just its hash.
type pairing struct {
	sync.Mutex
	id       string
	hash     [32]byte
	expires  time.Time
	failures int
	used     bool
}

func (s *Server) pairingRoutes(api, mux *http.ServeMux) {
	api.HandleFunc("POST /api/v1/pairing", s.issuePairing)
	api.HandleFunc("GET /api/v1/pairing/{pairingId}", s.pairingStatus)
	api.HandleFunc("DELETE /api/v1/pairing/{pairingId}", s.cancelPairing)
	// The device claiming a code has no token yet, so this skips bearerAuth.
	mux.Handle("POST /api/v1/pairing/claim", s.cors(http.HandlerFunc(s.claimPairing)))
}

// issuePairing replaces any earlier code. Whoever can read the library may issue
// one: the code is only ever worth the viewing token, which they could copy anyway.
func (s *Server) issuePairing(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.Settings.AuthEnabled() {
		// Nothing to hand over, and the administrator token must never stand in.
		writeError(w, http.StatusConflict, "no viewing token is configured")
		return
	}
	code := rand.Text()
	p := &s.pairing
	p.Lock()
	p.id = rand.Text()
	p.hash = sha256.Sum256([]byte(code))
	p.expires = s.Now().Add(pairingLifetime)
	p.failures = 0
	p.used = false
	id := p.id
	p.Unlock()
	writeJSON(w, map[string]any{"id": id, "code": code, "expiresIn": int(pairingLifetime / time.Second)})
}

// pairingStatus tells the issuing screen what became of its code. The ID is not
// the code and cannot be exchanged for anything.
func (s *Server) pairingStatus(w http.ResponseWriter, r *http.Request) {
	p := &s.pairing
	p.Lock()
	defer p.Unlock()
	status := "ended"
	if p.id != "" && p.id == r.PathValue("pairingId") {
		switch {
		case p.used:
			status = "used"
		case p.failures >= pairingAttempts:
			status = "blocked"
		case s.Now().Before(p.expires):
			status = "waiting"
		}
	}
	writeJSON(w, map[string]string{"status": status})
}

func (s *Server) cancelPairing(w http.ResponseWriter, r *http.Request) {
	p := &s.pairing
	p.Lock()
	// A screen closing late must not cancel the code another screen issued since.
	if p.id == r.PathValue("pairingId") {
		p.id, p.hash, p.expires, p.failures, p.used = "", [32]byte{}, time.Time{}, 0, false
	}
	p.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// claimPairing exchanges the code for the viewing token, once. Every refusal of a
// code reads the same, and nothing here logs or echoes what was sent.
func (s *Server) claimPairing(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var in struct {
		Code string `json:"code"`
	}
	if !decode(w, r, &in) {
		return
	}
	got := sha256.Sum256([]byte(in.Code))
	p := &s.pairing
	p.Lock()
	defer p.Unlock()
	if p.id == "" || p.used || !s.Now().Before(p.expires) {
		writeError(w, http.StatusForbidden, "code cannot be used")
		return
	}
	if p.failures >= pairingAttempts {
		writeError(w, http.StatusTooManyRequests, "too many attempts; issue a new code")
		return
	}
	if subtle.ConstantTimeCompare(got[:], p.hash[:]) != 1 {
		p.failures++
		writeError(w, http.StatusForbidden, "code cannot be used")
		return
	}
	p.used = true
	p.hash = [32]byte{}
	writeJSON(w, map[string]string{"token": strings.TrimSpace(s.Settings.APIToken)})
}
