package httpapi

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"sync"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/devices"
)

const (
	numberLifetime = 5 * time.Minute
	// How long an ended request is remembered. Its number is not given out again so
	// soon: an administrator may still be looking at it.
	numberKept     = 10 * time.Minute
	numbersWaiting = 20
	numbersMinute  = 30
)

// numberRequest is a device without a token that shows a number and waits for an
// administrator to type it. The number is no secret. The device proves that it is the
// one with its secret, which becomes its token when the request is approved and opens
// nothing before.
type numberRequest struct {
	id, number, name, hash string
	made                   time.Time
	// ended is when it was approved, denied or withdrawn; zero while it waits.
	ended    time.Time
	approved bool
}

func (q *numberRequest) waiting(now time.Time) bool {
	return q.ended.IsZero() && now.Before(q.made.Add(numberLifetime))
}

// numbers lives in memory only: a restart ends every request. For its lock the order of
// Server.forget holds: the list first, and never the list while it is held.
type numbers struct {
	sync.Mutex
	all   []*numberRequest
	asked []time.Time
}

// tidy forgets what ended long ago. The lock is held.
func (n *numbers) tidy(now time.Time) {
	keep := n.all[:0]
	for _, q := range n.all {
		end := q.made.Add(numberLifetime)
		if !q.ended.IsZero() {
			end = q.ended
		}
		if now.Before(end.Add(numberKept)) {
			keep = append(keep, q)
		}
	}
	clear(n.all[len(keep):])
	n.all = keep
}

func (n *numbers) find(match func(*numberRequest) bool) *numberRequest {
	for _, q := range n.all {
		if match(q) {
			return q
		}
	}
	return nil
}

// add starts a request, or returns nil when there are too many. The lock is held.
func (n *numbers) add(name, secret string, now time.Time) *numberRequest {
	n.tidy(now)
	recent := n.asked[:0]
	for _, t := range n.asked {
		if now.Before(t.Add(time.Minute)) {
			recent = append(recent, t)
		}
	}
	n.asked = recent
	waiting := 0
	for _, q := range n.all {
		if q.waiting(now) {
			waiting++
		}
	}
	if waiting >= numbersWaiting || len(n.asked) >= numbersMinute {
		return nil
	}
	n.asked = append(n.asked, now)
	q := &numberRequest{id: rand.Text(), name: devices.CleanName(name), hash: devices.Hash(secret), made: now}
	for q.number == "" || n.find(func(o *numberRequest) bool { return o.number == q.number }) != nil {
		v, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
		if err != nil {
			panic(err) // the system has no randomness; crypto/rand.Read ends the program too
		}
		q.number = fmt.Sprintf("%06d", v.Int64())
	}
	n.all = append(n.all, q)
	return q
}

func (s *Server) numberRoutes(api, mux *http.ServeMux) {
	if s.Devices == nil {
		return // as in earlier versions
	}
	const base = "/api/v1/pairing/requests"
	// The device has no token yet, so these skip bearerAuth, and they are for no other site.
	mux.HandleFunc("GET "+base, s.numbersAvailable)
	mux.HandleFunc("POST "+base, s.requestNumber)
	mux.HandleFunc("POST "+base+"/status", s.numberStatus)
	mux.HandleFunc("POST "+base+"/cancel", s.cancelNumber)
	const admin = "/api/v1/admin/pairing/"
	api.HandleFunc("POST "+admin+"lookup", s.lookupNumber)
	api.HandleFunc("POST "+admin+"requests/{requestId}/approve", s.approveNumber)
	api.HandleFunc("POST "+admin+"requests/{requestId}/deny", s.denyNumber)
}

// numbersAvailable tells a screen without a token whether to offer a number. It says
// nothing about the server's name.
func (s *Server) numbersAvailable(w http.ResponseWriter, r *http.Request) {
	out := map[string]bool{"available": s.safeHost(r)}
	if out["available"] && s.Devices.Stopped() != "" {
		out["available"], out["stopped"] = false, true
	}
	writeJSON(w, out)
}

// fromScreen refuses other sites and unsafe addresses, and reads the body.
func (s *Server) fromScreen(w http.ResponseWriter, r *http.Request, in any) bool {
	w.Header().Set("Cache-Control", "no-store")
	if !s.safeScreen(r) {
		writeError(w, http.StatusForbidden, "a page at the server's own address is required")
		return false
	}
	return in == nil || decodeOnlyJSON(w, r, in)
}

func (s *Server) requestNumber(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !s.fromScreen(w, r, &in) {
		return
	}
	if s.Devices.Stopped() != "" {
		s.deviceError(w, devices.ErrStopped)
		return
	}
	if in.Name == "" {
		in.Name = deviceName(r.UserAgent())
	}
	secret := devices.NewToken()
	s.numbers.Lock()
	q := s.numbers.add(in.Name, secret, s.Now())
	s.numbers.Unlock()
	if q == nil {
		writeError(w, http.StatusTooManyRequests, "too many devices are waiting")
		return
	}
	writeJSON(w, map[string]any{"number": q.number, "secret": secret, "expiresIn": int(numberLifetime / time.Second)})
}

type numberSecret struct {
	Secret string `json:"secret"`
}

// numberStatus tells a device what became of its request. It does not count as a use of
// the token, and does not tell a refusal from a time that ran out.
func (s *Server) numberStatus(w http.ResponseWriter, r *http.Request) {
	var in numberSecret
	if !s.fromScreen(w, r, &in) {
		return
	}
	hash, now := devices.Hash(in.Secret), s.Now()
	out := map[string]string{"status": "ended"}
	s.numbers.Lock()
	q := s.numbers.find(func(q *numberRequest) bool { return q.hash == hash })
	approved := q != nil && q.approved
	if q != nil && q.waiting(now) {
		out["status"] = "waiting"
	}
	s.numbers.Unlock()
	if approved {
		// The list knows better: the device may have been cut off since.
		role, err := s.Devices.Connected(hash)
		if err == nil {
			out["status"], out["role"] = "approved", string(role)
		} else if !errors.Is(err, devices.ErrUnknown) {
			s.deviceError(w, err)
			return
		}
	}
	writeJSON(w, out)
}

// cancelNumber withdraws a waiting request. One that arrives after the approval changes
// nothing: the device may already be using its token.
func (s *Server) cancelNumber(w http.ResponseWriter, r *http.Request) {
	var in numberSecret
	if !s.fromScreen(w, r, &in) {
		return
	}
	hash := devices.Hash(in.Secret)
	s.endNumber(func(q *numberRequest) bool { return q.hash == hash })
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) endNumber(match func(*numberRequest) bool) {
	s.withList(func() {
		now := s.Now()
		s.numbers.Lock()
		defer s.numbers.Unlock()
		if q := s.numbers.find(match); q != nil && q.waiting(now) {
			q.ended = now
		}
	})
}

func (s *Server) adminScreen(w http.ResponseWriter, r *http.Request, in any) bool {
	if !s.admin(r) {
		writeError(w, http.StatusForbidden, "an administrator at the server's own address is required")
		return false
	}
	return s.fromScreen(w, r, in)
}

// lookupNumber finds the request with this number. There is no way to list them: an
// administrator is to connect the device at hand, not whichever is waiting.
func (s *Server) lookupNumber(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Number string `json:"number"`
	}
	if !s.adminScreen(w, r, &in) {
		return
	}
	now := s.Now()
	s.numbers.Lock()
	defer s.numbers.Unlock()
	q := s.numbers.find(func(q *numberRequest) bool { return q.number == in.Number && q.waiting(now) })
	if q == nil {
		writeError(w, http.StatusNotFound, "no device shows this number")
		return
	}
	writeJSON(w, map[string]any{"id": q.id, "name": q.name, "age": int(now.Sub(q.made) / time.Second)})
}

var errOtherNumber = errors.New("the number is no longer valid")

// approveNumber connects the device. The number is needed with the ID: what was on the
// screen when the button was pressed is what gets connected, or nothing.
func (s *Server) approveNumber(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Number string       `json:"number"`
		Name   string       `json:"name"`
		Role   devices.Role `json:"role"`
	}
	if !s.adminScreen(w, r, &in) {
		return
	}
	if in.Role != devices.Viewer && in.Role != devices.Admin {
		writeError(w, http.StatusBadRequest, "role must be viewer or admin")
		return
	}
	by, _ := deviceOf(r)
	var added devices.Device
	err := s.Devices.With(by.ID, func(tx *devices.Tx) error {
		n, now := &s.numbers, s.Now()
		n.Lock()
		q := n.find(func(q *numberRequest) bool { return q.id == r.PathValue("requestId") })
		good := q != nil && q.number == in.Number && q.waiting(now)
		n.Unlock()
		if !good {
			return errOtherNumber
		}
		// Approving, refusing and withdrawing wait for the list, so nothing comes between.
		// The name and the hash never change.
		name := in.Name
		if name == "" {
			name = q.name
		}
		var err error
		if added, err = tx.Add(name, in.Role, q.hash); err != nil {
			return err
		}
		n.Lock()
		q.ended, q.approved = now, true
		n.Unlock()
		return nil
	})
	switch {
	case errors.Is(err, errOtherNumber):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, devices.ErrUnknown):
		writeError(w, http.StatusUnauthorized, "unauthorized")
	case !s.deviceError(w, err):
		writeJSON(w, added)
	}
}

func (s *Server) denyNumber(w http.ResponseWriter, r *http.Request) {
	if !s.adminScreen(w, r, nil) {
		return
	}
	s.endNumber(func(q *numberRequest) bool { return q.id == r.PathValue("requestId") })
	w.WriteHeader(http.StatusNoContent)
}
