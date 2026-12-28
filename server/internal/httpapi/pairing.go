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
	// The shortest life a caller may ask for.
	pairingShortest = 10 * time.Second
)

// pairing holds the one code that can connect another device. It lives in memory
// only: a restart invalidates it, and the code itself is never kept, just its hash.
type pairing struct {
	sync.Mutex
	id      string
	hash    [32]byte
	expires time.Time
	used    bool
}

func (s *Server) pairingRoutes(api, mux *http.ServeMux) {
	api.HandleFunc("POST /api/v1/pairing", s.issuePairing)
	// Earlier servers answer this path as the status of an unknown code.
	check, answer := rand.Text(), rand.Text()
	api.HandleFunc("GET /api/v1/pairing/options", func(w http.ResponseWriter, _ *http.Request) {
		out := map[string]string{}
		// Without a viewing token anyone gets here, and there is no code to issue.
		if s.Settings.PublicURL != "" && s.Settings.AuthEnabled() {
			out["publicUrl"], out["check"], out["answer"] = s.Settings.PublicURL, check, answer
		}
		writeJSON(w, out)
	})
	// Asked by the UI at one address before it moves to the other. Only this very
	// server knows the answer: the question does not contain it, so a site that
	// accepts or repeats everything gives itself away. Neither value opens anything,
	// and any site may read the reply.
	mux.HandleFunc("GET /api/v1/pairing/check/{check}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "no-store")
		if s.Settings.PublicURL == "" || subtle.ConstantTimeCompare([]byte(r.PathValue("check")), []byte(check)) != 1 {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		writeJSON(w, map[string]string{"answer": answer})
	})
	api.HandleFunc("GET /api/v1/pairing/{pairingId}", s.pairingStatus)
	api.HandleFunc("DELETE /api/v1/pairing/{pairingId}", s.cancelPairing)
	// The device claiming a code has no token yet, so this skips bearerAuth.
	mux.Handle("POST /api/v1/pairing/claim", s.cors(http.HandlerFunc(s.claimPairing)))
}

// issuePairing replaces any earlier code. Whoever can read the library may issue
// one: the code is only ever worth the viewing token, which they could copy anyway.
func (s *Server) issuePairing(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	lifetime := pairingLifetime
	if r.ContentLength != 0 {
		var in struct {
			ExpiresIn int `json:"expiresIn"`
		}
		if !decode(w, r, &in) {
			return
		}
		if in.ExpiresIn < int(pairingShortest/time.Second) || in.ExpiresIn > int(pairingLifetime/time.Second) {
			writeError(w, http.StatusBadRequest, "expiresIn must be between 10 and 300")
			return
		}
		lifetime = time.Duration(in.ExpiresIn) * time.Second
	}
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
	p.expires = s.Now().Add(lifetime)
	p.used = false
	id := p.id
	p.Unlock()
	writeJSON(w, map[string]any{"id": id, "code": code, "expiresIn": int(lifetime / time.Second)})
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
		p.id, p.hash, p.expires, p.used = "", [32]byte{}, time.Time{}, false
	}
	p.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// claimPairing exchanges the code for the viewing token, once. Every refusal of a
// code reads the same, and nothing here logs or echoes what was sent.
//
// Wrong codes are deliberately not counted: 130 random bits cannot be guessed in
// five minutes, while a limit would let anyone without a token end every code.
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
	if subtle.ConstantTimeCompare(got[:], p.hash[:]) != 1 {
		writeError(w, http.StatusForbidden, "code cannot be used")
		return
	}
	p.used = true
	p.hash = [32]byte{}
	writeJSON(w, map[string]string{"token": strings.TrimSpace(s.Settings.APIToken)})
}
