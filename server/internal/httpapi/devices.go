package httpapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/tqer39/media-mix-viewer/server/internal/devices"
)

type deviceKey struct{}

// deviceOf returns the device whose own token let this request in.
func deviceOf(r *http.Request) (devices.Device, bool) {
	d, ok := r.Context().Value(deviceKey{}).(devices.Device)
	return d, ok
}

// deviceAuth lets a device in with a token of its own, at the server's name or on
// this computer only: at any other address the token may have travelled in the clear.
func (s *Server) deviceAuth(w http.ResponseWriter, r *http.Request, token string, next http.Handler) {
	d, err := devices.Device{}, devices.ErrUnknown
	if s.safeHost(r) {
		d, err = s.Devices.Authenticate(token)
	}
	if errors.Is(err, devices.ErrUnknown) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="media-mix-viewer"`)
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if s.deviceError(w, err) {
		return
	}
	next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), deviceKey{}, d)))
}

// deviceError answers for an error of the list and tells whether there was one.
func (s *Server) deviceError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, devices.ErrStopped), errors.Is(err, devices.ErrWrite):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, devices.ErrUnknown):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, devices.ErrFull):
		writeError(w, http.StatusTooManyRequests, err.Error())
	default:
		s.fail(w, err)
	}
	return true
}

// issue runs add, which hands out a temporary credential, for the caller of r. With a
// list of devices it does so under the list's lock, so that a device that is being
// cut off hands out nothing that outlives it.
func (s *Server) issue(w http.ResponseWriter, r *http.Request, add func(issuer string)) bool {
	if s.Devices == nil {
		add(devices.Shared)
		return true
	}
	d, _ := deviceOf(r)
	err := s.Devices.With(d.ID, func(*devices.Tx) error {
		add(d.ID)
		return nil
	})
	if errors.Is(err, devices.ErrStopped) && d.ID == devices.Shared && !strings.HasPrefix(r.URL.Path, "/api/v1/pairing") {
		add(devices.Shared) // no part of connecting devices
		return true
	}
	if errors.Is(err, devices.ErrUnknown) {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return false
	}
	return !s.deviceError(w, err)
}

// withList runs f while nobody else changes the list or hands anything out.
func (s *Server) withList(f func()) {
	if s.Devices == nil {
		f()
		return
	}
	s.Devices.Locked(f)
}

// forget drops what the devices have handed out. The list calls it under its lock, from
// within any change.
//
// The order of locks: first the list, then one of those taken here. Nobody may hold one
// of those while calling the list, or a method of devices.Tx.
func (s *Server) forget(ids map[string]bool) {
	p := &s.pairing
	p.Lock()
	if ids[p.issuer] {
		p.clear()
	}
	p.Unlock()
	m := &s.metadataGrants
	m.Lock()
	for work, g := range m.byWork {
		if ids[g.issuer] {
			delete(m.byWork, work)
		}
	}
	m.Unlock()
	c := &s.chapters
	c.Lock()
	for book, g := range c.grants {
		if ids[g.issuer] {
			delete(c.grants, book)
		}
	}
	c.Unlock()
}

func loopback(host string) bool {
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return strings.EqualFold(host, "localhost") || host == "127.0.0.1" || (ip != nil && ip.Equal(net.IPv6loopback))
}

// safeHost tells whether the request was sent to the configured name, which the
// proxy in front serves over HTTPS only, or to this computer itself. Forwarding
// headers are not looked at: nobody has to be trusted to set them.
func (s *Server) safeHost(r *http.Request) bool {
	host := strings.ToLower(r.Host)
	if s.Settings.PublicURL != "" && "https://"+strings.TrimSuffix(host, ":443") == s.Settings.PublicURL {
		return true
	}
	u, err := url.Parse("http://" + host)
	return err == nil && u.Host == host && loopback(u.Hostname())
}

// safeScreen tells whether the request also comes from a page at that very address.
// Browsers add Origin to every request that is not a plain read, and no page can
// change it.
func (s *Server) safeScreen(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if !s.safeHost(r) || len(r.Header.Values("Origin")) != 1 {
		return false
	}
	if s.Settings.PublicURL != "" && origin == s.Settings.PublicURL {
		return "https://"+strings.TrimSuffix(strings.ToLower(r.Host), ":443") == origin
	}
	u, err := url.Parse(origin)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && loopback(u.Hostname()) && origin == u.Scheme+"://"+strings.ToLower(r.Host)
}

func (s *Server) deviceRoutes(api *http.ServeMux) {
	if s.Devices == nil {
		return // the paths stay unknown, as in earlier versions
	}
	s.Devices.OnCut(s.forget)
	api.HandleFunc("GET /api/v1/admin/devices", s.listDevices)
	api.HandleFunc("POST /api/v1/admin/devices/{deviceId}/revoke", s.revokeDevice)
	api.HandleFunc("GET /api/v1/devices/self", s.ownDevice)
	api.HandleFunc("DELETE /api/v1/devices/self", s.leaveDevice)
}

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) {
	if !s.admin(r) || !s.safeHost(r) {
		writeError(w, http.StatusForbidden, "an administrator at the server's own address is required")
		return
	}
	out := struct {
		Devices []devices.Device `json:"devices"`
		Self    string           `json:"self,omitempty"`
		Stopped string           `json:"stopped,omitempty"`
	}{Devices: []devices.Device{}}
	list, err := s.Devices.List()
	if errors.Is(err, devices.ErrStopped) {
		out.Stopped = s.Devices.Stopped()
	} else if s.deviceError(w, err) {
		return
	}
	out.Devices = append(out.Devices, list...)
	d, _ := deviceOf(r)
	out.Self = d.ID
	writeJSON(w, out)
}

type cutDevices struct {
	Cut  []devices.Device `json:"cut"`
	Kept []devices.Device `json:"kept"`
}

func (s *Server) revokeDevice(w http.ResponseWriter, r *http.Request) {
	if !s.admin(r) || !s.safeScreen(r) {
		writeError(w, http.StatusForbidden, "an administrator at the server's own address is required")
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if !decodeOnlyJSON(w, r, &in) {
		return
	}
	// Never guessed: one cuts off too little for a stolen device, the other too much.
	if in.Reason != "lost" && in.Reason != "retired" {
		writeError(w, http.StatusBadRequest, "reason must be lost or retired")
		return
	}
	by, _ := deviceOf(r)
	var cut, kept []devices.Device
	gone := false
	err := s.Devices.With(by.ID, func(tx *devices.Tx) (err error) {
		if in.Reason == "lost" {
			cut, kept, err = tx.Lose(r.PathValue("deviceId"))
		} else {
			cut, kept, err = tx.Retire(r.PathValue("deviceId"))
		}
		gone = errors.Is(err, devices.ErrUnknown)
		return err
	})
	if errors.Is(err, devices.ErrUnknown) && !gone {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if s.deviceError(w, err) {
		return
	}
	writeCut(w, cut, kept)
}

func writeCut(w http.ResponseWriter, cut, kept []devices.Device) {
	writeJSON(w, cutDevices{append([]devices.Device{}, cut...), append([]devices.Device{}, kept...)})
}

// ownDevice tells a connection what it is. For a new token this is also the first
// use, which confirms it.
func (s *Server) ownDevice(w http.ResponseWriter, r *http.Request) {
	out := map[string]string{"role": string(devices.Viewer)}
	if s.admin(r) {
		out["role"] = string(devices.Admin)
	}
	if d, ok := deviceOf(r); ok {
		out["id"], out["name"] = d.ID, d.Name
	}
	writeJSON(w, out)
}

// leaveDevice ends the caller's own connection. Those it let in stay, and stay known
// as let in by it: a stolen device cannot hide them by leaving first.
func (s *Server) leaveDevice(w http.ResponseWriter, r *http.Request) {
	d, ok := deviceOf(r)
	if !ok {
		writeError(w, http.StatusConflict, "this connection uses a shared token")
		return
	}
	cut, kept, err := s.Devices.Leave(d.ID)
	if s.deviceError(w, err) {
		return
	}
	writeCut(w, cut, kept)
}

// decodeOnlyJSON also refuses what a plain form of another site could send.
func decodeOnlyJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if kind, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";"); !strings.EqualFold(strings.TrimSpace(kind), "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "application/json is required")
		return false
	}
	return decode(w, r, v)
}

// deviceName describes a device by its browser. People can tell their devices apart
// by it; nothing depends on its being true.
func deviceName(agent string) string {
	find := func(def string, pairs ...string) string {
		for i := 0; i < len(pairs); i += 2 {
			if strings.Contains(agent, pairs[i]) {
				return pairs[i+1]
			}
		}
		return def
	}
	system := find("", "iPhone", "iPhone", "iPad", "iPad", "Android", "Android", "Windows", "Windows", "Macintosh", "Mac", "CrOS", "Chromebook", "Linux", "Linux")
	browser := find("", "Edg", "Edge", "Firefox", "Firefox", "FxiOS", "Firefox", "SamsungBrowser", "Samsung Internet", "CriOS", "Chrome", "Chrome", "Chrome", "Safari", "Safari")
	if system == "" || browser == "" {
		return system + browser
	}
	return system + "（" + browser + "）"
}
