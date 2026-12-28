package httpapi

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/devices"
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
	// With a list of devices, own says that the code gives a token of the device's own.
	// That is settled when the code is made: whoever redeems it must not be able to
	// choose the shared token, which cannot be taken back from one device.
	own    bool
	issuer string // the device, or empty for a shared token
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

// issuePairing replaces any earlier code. Whoever has a shared token may issue one:
// the code is only ever worth the viewing token, which they could copy anyway. With
// a list of devices, a device with a token of its own needs to be an administrator.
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
	device, individual := deviceOf(r)
	if individual && device.Role != devices.Admin {
		writeError(w, http.StatusForbidden, "only an administrator can connect devices")
		return
	}
	own := individual || (s.Devices != nil && s.admin(r) && s.safeScreen(r))
	code, id := rand.Text(), rand.Text()
	if !s.issue(w, r, func(issuer string) {
		p := &s.pairing
		p.Lock()
		p.id, p.hash, p.expires, p.used = id, sha256.Sum256([]byte(code)), s.Now().Add(lifetime), false
		p.own, p.issuer = own, issuer
		p.Unlock()
	}) {
		return
	}
	out := map[string]any{"id": id, "code": code, "expiresIn": int(lifetime / time.Second)}
	if s.Devices != nil {
		out["own"] = own
	}
	writeJSON(w, out)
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
	s.withList(func() {
		p := &s.pairing
		p.Lock()
		defer p.Unlock()
		// A screen closing late must not cancel the code another screen issued since.
		if p.id == r.PathValue("pairingId") {
			p.clear()
		}
	})
	w.WriteHeader(http.StatusNoContent)
}

// clear ends the code. The lock is held.
func (p *pairing) clear() {
	p.id, p.hash, p.expires, p.used, p.own, p.issuer = "", [32]byte{}, time.Time{}, false, false, ""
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
	good := p.good(got, s.Now())
	own, issuer := p.own, p.issuer
	if good && !own {
		p.used, p.hash = true, [32]byte{}
	}
	p.Unlock()
	switch {
	case !good:
		writeError(w, http.StatusForbidden, "code cannot be used")
	case !own:
		writeJSON(w, map[string]string{"token": strings.TrimSpace(s.Settings.APIToken)})
	case !s.safeScreen(r):
		// Never the shared token instead. The code stays good for the right address.
		writeError(w, http.StatusConflict, "open the server at its own address")
	default:
		s.claimOwn(w, r, got, issuer)
	}
}

// good tells whether the code can still be used. The lock is held.
func (p *pairing) good(hash [32]byte, now time.Time) bool {
	return p.id != "" && !p.used && now.Before(p.expires) && subtle.ConstantTimeCompare(hash[:], p.hash[:]) == 1
}

// claimOwn adds the device and spends the code in one step, under the lock of the
// list: the issuer may be cut off, or another device faster, until the last moment.
func (s *Server) claimOwn(w http.ResponseWriter, r *http.Request, hash [32]byte, issuer string) {
	token := devices.NewToken()
	err := s.Devices.With(issuer, func(tx *devices.Tx) error {
		p := &s.pairing
		p.Lock()
		good := p.good(hash, s.Now())
		p.Unlock()
		if !good {
			return devices.ErrUnknown
		}
		// Not while p is locked, see Server.forget. Whatever issues, redeems or cancels a
		// code of this kind waits for the list, so nothing comes between.
		if _, err := tx.Add(deviceName(r.UserAgent()), devices.Viewer, devices.Hash(token)); err != nil {
			return err
		}
		p.Lock()
		p.used, p.hash = true, [32]byte{}
		p.Unlock()
		return nil
	})
	if errors.Is(err, devices.ErrUnknown) {
		writeError(w, http.StatusForbidden, "code cannot be used")
		return
	}
	if s.deviceError(w, err) {
		return
	}
	writeJSON(w, map[string]string{"token": token})
}
