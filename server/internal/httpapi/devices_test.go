package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/devices"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

const (
	devicesPath = "/api/v1/admin/devices"
	selfPath    = "/api/v1/devices/self"
	seriesPath  = "/api/v1/series"
	byName      = "https://viewer.example.com"
	byAddress   = "https://192.0.2.10"
)

type deviceLab struct {
	*harness
	dir  string
	logs *bytes.Buffer
}

func newDeviceLab(t *testing.T) *deviceLab {
	t.Helper()
	l := &deviceLab{dir: t.TempDir(), logs: &bytes.Buffer{}}
	l.harness = newHarnessWithLog(t, func(s *config.Settings) {
		s.AdminToken, s.PublicURL, s.DevicesDir = pairingUser, byName, l.dir
	}, l.logs, nil)
	if err := devices.Reset(l.dir, nil); err != nil {
		t.Fatal(err)
	}
	l.open()
	t.Cleanup(func() { l.srv.Devices.Close() })
	return l
}

// open starts the server with the list as it is on disk.
func (l *deviceLab) open() {
	if l.srv.Devices != nil {
		l.srv.Devices.Close()
	}
	l.srv.Devices = devices.Open(l.dir, 0, func() time.Time { return l.srv.Now() }, slog.New(slog.NewTextHandler(l.logs, nil)))
	l.h = l.srv.Handler()
}

// call sends a request the way a browser does from a page at `at`.
func (l *deviceLab) call(at, auth, method, path string, body any, edit ...func(*http.Request)) *httptest.ResponseRecorder {
	l.t.Helper()
	var raw io.Reader = http.NoBody
	if body != nil {
		b, _ := json.Marshal(body)
		raw = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, raw)
	_, req.Host, _ = strings.Cut(at, "://")
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != "GET" {
		req.Header.Set("Origin", at)
	}
	for _, f := range edit {
		f(req)
	}
	rec := httptest.NewRecorder()
	l.h.ServeHTTP(rec, req)
	return rec
}

func (l *deviceLab) want(code int, rec *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	l.t.Helper()
	if rec.Code != code {
		l.t.Fatalf("status %d, want %d: %s", rec.Code, code, rec.Body)
	}
	return rec
}

// add lets a device in as the number screen will, and uses its token once.
func (l *deviceLab) add(by, name string, role devices.Role) (id, token string) {
	l.t.Helper()
	token = devices.NewToken()
	if err := l.srv.Devices.With(by, func(tx *devices.Tx) error {
		d, err := tx.Add(name, role, devices.Hash(token))
		id = d.ID
		return err
	}); err != nil {
		l.t.Fatal(err)
	}
	l.want(200, l.call(byName, token, "GET", selfPath, nil))
	return id, token
}

type ownCode struct {
	issued
	Own *bool `json:"own"`
}

func (l *deviceLab) code(at, auth string) ownCode {
	l.t.Helper()
	return decodeJSON[ownCode](l.t, l.want(200, l.call(at, auth, "POST", issuePath, nil)))
}

func (l *deviceLab) redeem(at, code string, edit ...func(*http.Request)) *httptest.ResponseRecorder {
	l.t.Helper()
	return l.call(at, "", "POST", claimPath, map[string]string{"code": code}, edit...)
}

func tokenOf(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	return decodeJSON[struct{ Token string }](t, rec).Token
}

// Shared tokens let people in and no token does not, in whatever state the list is.
func (l *deviceLab) stillGuarded() {
	l.t.Helper()
	for _, at := range []string{byName, byAddress, "http://192.0.2.10:8080", "http://localhost:8080"} {
		for auth, code := range map[string]int{token: 200, pairingUser: 200, "": 401, "wrong": 401, devices.Prefix: 401} {
			got := l.call(at, auth, "GET", seriesPath, nil).Code
			if got != code && (auth != devices.Prefix || got != 503) {
				l.t.Fatalf("%q at %s: %d", auth, at, got)
			}
		}
		l.want(200, l.call(at, pairingUser, "GET", "/api/v1/admin/mounts", nil))
		l.want(403, l.call(at, token, "GET", "/api/v1/admin/mounts", nil))
	}
}

func TestWithoutDevicesNothingChanges(t *testing.T) {
	t.Parallel()
	h := namedHarness(t, func(s *config.Settings) { s.AdminToken = pairingUser })
	for _, auth := range []string{token, pairingUser} {
		h.auth = auth
		for path, method := range map[string]string{devicesPath: "GET", selfPath: "GET"} {
			if code := h.do(method, path, nil).Code; code != 404 {
				t.Fatal(path, code)
			}
		}
		if code := h.do("POST", devicesPath+"/x/revoke", map[string]string{"reason": "lost"}).Code; code != 404 {
			t.Fatal(code)
		}
		p := decodeJSON[ownCode](t, h.do("POST", issuePath, nil))
		if p.Own != nil || decodeJSON[map[string]string](t, h.claim(p.Code))["token"] != token {
			t.Fatal("codes give the shared token and say nothing new")
		}
	}
	h.auth = devices.NewToken()
	if code := h.do("GET", seriesPath, nil).Code; code != 401 {
		t.Fatal(code)
	}
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Header().Get("Content-Security-Policy") != "" {
		t.Fatal(rec.Header())
	}
}

func TestDevicesConformToOpenAPI(t *testing.T) {
	t.Parallel()
	l := newDeviceLab(t)
	h := l.harness
	inner := l.h
	h.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = strings.TrimPrefix(byName, "https://")
		r.Header.Set("Origin", byName)
		inner.ServeHTTP(w, r)
	})
	h.auth = pairingUser
	if got := h.do("GET", selfPath, nil); got.Code != 200 || strings.Contains(got.Body.String(), "id") {
		t.Fatal(got.Body)
	}
	if h.do("DELETE", selfPath, nil).Code != 409 {
		t.Fatal("a shared token has nothing to end")
	}
	p := decodeJSON[ownCode](t, h.do("POST", issuePath, nil))
	if p.Own == nil || !*p.Own {
		t.Fatal(p)
	}
	h.auth = tokenOf(t, h.claim(p.Code))
	if h.do("GET", selfPath, nil).Code != 200 || h.do("POST", issuePath, nil).Code != 403 {
		t.Fatal("a viewer")
	}
	h.auth = pairingUser
	list := decodeJSON[struct{ Devices []devices.Device }](t, h.do("GET", devicesPath, nil))
	revoke := devicesPath + "/" + list.Devices[0].ID + "/revoke"
	for _, want := range []int{200, 404} {
		if rec := h.do("POST", revoke, map[string]string{"reason": "retired"}); rec.Code != want {
			t.Fatal(rec.Code, rec.Body)
		}
	}
	_, h.auth = l.add(devices.Shared, "x", devices.Viewer)
	if h.do("DELETE", selfPath, nil).Code != 200 || h.do("GET", selfPath, nil).Code != 401 {
		t.Fatal("left")
	}
	l.srv.Devices.Close()
	if h.do("GET", selfPath, nil).Code != 503 {
		t.Fatal("told apart from a token that was cut off")
	}
	h.auth = pairingUser
	if rec := h.do("GET", devicesPath, nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), "stopped") {
		t.Fatal(rec.Body)
	}
	if h.do("POST", issuePath, nil).Code != 503 || h.do("POST", revoke, map[string]string{"reason": "lost"}).Code != 503 {
		t.Fatal("stopped")
	}
}

func TestDeviceTokenWorksAtItsOwnAddressOnly(t *testing.T) {
	t.Parallel()
	l := newDeviceLab(t)
	for role, admin := range map[devices.Role]int{devices.Viewer: 403, devices.Admin: 200} {
		_, own := l.add(devices.Shared, "x", role)
		for _, at := range []string{byName, byName + ":443", "http://localhost:8080", "http://127.0.0.1:18080", "http://[::1]:8080"} {
			l.want(200, l.call(at, own, "GET", seriesPath, nil))
			l.want(admin, l.call(at, own, "GET", "/api/v1/admin/mounts", nil))
			l.want(admin, l.call(at, own, "GET", devicesPath, nil))
		}
		for _, at := range []string{byAddress, "http://192.0.2.10:8080", byName + ":8443", byName + ".example", "https://localhost.example.com", "http://127.0.0.1.example.com", "http://x@localhost", ""} {
			l.want(401, l.call(at, own, "GET", seriesPath, nil))
			l.want(401, l.call(at, own, "GET", seriesPath, nil, func(r *http.Request) {
				r.Header.Set("X-Forwarded-Host", "viewer.example.com")
				r.Header.Set("X-Forwarded-Proto", "https")
				r.Header.Set("Forwarded", "host=viewer.example.com;proto=https")
			}))
		}
	}
	l.want(403, l.call(byAddress, pairingUser, "GET", devicesPath, nil))
	l.want(403, l.call(byName, token, "GET", devicesPath, nil))
	l.stillGuarded()
}

func TestRevokeNeedsAPageAtTheOwnAddress(t *testing.T) {
	t.Parallel()
	l := newDeviceLab(t)
	l.srv.Settings.CORSOrigins = []string{"https://other.example.com", "*"}
	l.h = l.srv.Handler()
	id, own := l.add(devices.Shared, "x", devices.Viewer)
	path, lost := devicesPath+"/"+id+"/revoke", map[string]string{"reason": "lost"}
	origin := func(values ...string) func(*http.Request) {
		return func(r *http.Request) { r.Header["Origin"] = values }
	}
	for _, values := range [][]string{nil, {"null"}, {""}, {"*"}, {"http://viewer.example.com"}, {byName + ":8443"}, {byName + "/"}, {"https://other.example.com"}, {"http://localhost"}, {byName, byName}} {
		l.want(403, l.call(byName, pairingUser, "POST", path, lost, origin(values...)))
	}
	l.want(403, l.call(byAddress, pairingUser, "POST", path, lost))
	l.want(403, l.call(byAddress, pairingUser, "POST", path, lost, origin(byName)))
	l.want(403, l.call("http://localhost:1", pairingUser, "POST", path, lost, origin("http://localhost:2")))
	for _, auth := range []string{token, own} {
		l.want(403, l.call(byName, auth, "POST", path, lost))
	}
	l.want(401, l.call(byName, "", "POST", path, lost))
	l.want(415, l.call(byName, pairingUser, "POST", path, lost, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }))
	for _, body := range []any{map[string]string{}, map[string]string{"reason": ""}, map[string]string{"reason": "all"}, map[string]any{"reason": "lost", "ids": []string{id}}} {
		l.want(400, l.call(byName, pairingUser, "POST", path, body))
	}
	l.want(200, l.call(byName, own, "GET", seriesPath, nil))
	l.want(200, l.call("http://localhost:8080", pairingUser, "POST", path, lost))
	l.want(401, l.call(byName, own, "GET", seriesPath, nil))
}

// What a code gives is settled when it is made. Whoever redeems it cannot turn it
// into the shared token.
func TestKindOfCode(t *testing.T) {
	t.Parallel()
	l := newDeviceLab(t)
	_, admin := l.add(devices.Shared, "pc", devices.Admin)
	_, viewer := l.add(devices.Shared, "phone", devices.Viewer)
	noOrigin := func(r *http.Request) { r.Header.Del("Origin") }
	for _, tc := range []struct {
		name, at, auth string
		own            bool
		edit           func(*http.Request)
	}{
		{"shared administrator by name", byName, pairingUser, true, nil},
		{"shared administrator on this computer", "http://localhost:8080", pairingUser, true, nil},
		{"shared administrator by address", byAddress, pairingUser, false, nil},
		{"shared administrator over http", "http://192.0.2.10:8080", pairingUser, false, nil},
		{"shared viewer by name", byName, token, false, nil},
		{"shared viewer by address", byAddress, token, false, nil},
		{"own administrator", byName, admin, true, nil},
		{"own administrator, no origin", byName, admin, true, noOrigin},
	} {
		if tc.edit == nil {
			tc.edit = func(*http.Request) {}
		}
		p := decodeJSON[ownCode](t, l.want(200, l.call(tc.at, tc.auth, "POST", issuePath, nil, tc.edit)))
		if p.Own == nil || *p.Own != tc.own {
			t.Fatalf("%s: %+v", tc.name, p)
		}
		if tc.own {
			for _, at := range []string{byAddress, "http://192.0.2.10:8080"} {
				if rec := l.want(409, l.redeem(at, p.Code)); strings.Contains(rec.Body.String(), token) {
					t.Fatal(rec.Body)
				}
			}
			for _, origin := range []string{"", "null", "https://other.example.com"} {
				l.want(409, l.redeem(byName, p.Code, func(r *http.Request) { r.Header.Set("Origin", origin) }))
			}
			l.want(409, l.redeem(byName, p.Code, noOrigin))
		}
		got := tokenOf(t, l.want(200, l.redeem(byName, p.Code)))
		if (got == token) == tc.own || strings.HasPrefix(got, devices.Prefix) != tc.own {
			t.Fatalf("%s: %q", tc.name, got)
		}
		l.want(403, l.redeem(byName, p.Code))
		// An earlier page just starts using it.
		l.want(200, l.call(byName, got, "GET", seriesPath, nil))
		l.want(403, l.call(byName, got, "GET", "/api/v1/admin/mounts", nil))
		if strings.Contains(l.logs.String(), got) && tc.own || strings.Contains(l.logs.String(), p.Code) {
			t.Fatal("logged")
		}
	}
	l.want(403, l.call(byName, viewer, "POST", issuePath, nil))
}

func TestCutDeviceLeavesNothingBehind(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"lost", "retired", "left"} {
		t.Run(reason, func(t *testing.T) {
			t.Parallel()
			l := newDeviceLab(t)
			id, admin := l.add(devices.Shared, "pc", devices.Admin)
			child := tokenOf(t, l.redeem(byName, l.code(byName, admin).Code))
			l.want(200, l.call(byName, child, "GET", seriesPath, nil))
			series := decodeJSON[[]library.SeriesSummary](t, l.call(byName, admin, "GET", seriesPath, nil))[0]
			grant := func(auth string) string {
				return tokenOf(t, l.want(200, l.call(byName, auth, "POST", "/api/v1/books/"+series.CoverBookID+"/chapter-grant", nil)))
			}
			page := "/api/v1/books/" + series.CoverBookID + "/chapter-agent/pages/0"
			chapter := grant(admin)
			l.want(200, l.call(byName, chapter, "GET", page, nil))
			review := decodeJSON[struct {
				Version string
				Missing []string
			}](t, l.want(200, l.call(byName, admin, "GET", "/api/v1/admin/works/"+series.CoverBookID+"/metadata-proposals", nil)))
			scope := map[string]any{"terms": []string{"x"}, "fields": review.Missing[:1], "version": review.Version}
			meta := tokenOf(t, l.want(200, l.call(byName, admin, "POST", "/api/v1/works/"+series.CoverBookID+"/metadata-grant", scope)))
			agent := "/api/v1/works/" + series.CoverBookID + "/metadata-agent"
			l.want(200, l.call(byName, meta, "GET", agent, nil))
			p := l.code(byName, admin)

			if reason == "left" {
				l.want(200, l.call(byName, admin, "DELETE", selfPath, nil))
			} else {
				l.want(200, l.call(byName, pairingUser, "POST", devicesPath+"/"+id+"/revoke", map[string]string{"reason": reason}))
			}
			l.want(401, l.call(byName, admin, "GET", seriesPath, nil))
			l.want(401, l.call(byName, admin, "POST", issuePath, nil))
			l.want(403, l.redeem(byName, p.Code))
			l.want(403, l.call(byName, chapter, "GET", page, nil))
			l.want(403, l.call(byName, meta, "GET", agent, nil))
			stays := map[string]int{"lost": 401, "retired": 200, "left": 200}[reason]
			l.want(stays, l.call(byName, child, "GET", seriesPath, nil))
			// What the shared token has issued stays.
			shared, chapter := l.code(byName, pairingUser), grant(pairingUser)
			other, _ := l.add(devices.Shared, "other", devices.Admin)
			l.want(200, l.call(byName, pairingUser, "POST", devicesPath+"/"+other+"/revoke", map[string]string{"reason": "lost"}))
			l.want(200, l.call(byName, chapter, "GET", page, nil))
			l.want(200, l.redeem(byName, shared.Code))
			l.open()
			l.want(401, l.call(byName, admin, "GET", seriesPath, nil))
			l.want(stays, l.call(byName, child, "GET", seriesPath, nil))
			l.stillGuarded()
		})
	}
}

// A code redeemed, or issued, while its issuer is being cut off gives nothing that stays.
func TestClaimAgainstLost(t *testing.T) {
	t.Parallel()
	l := newDeviceLab(t)
	for range 25 {
		id, admin := l.add(devices.Shared, "pc", devices.Admin)
		p := l.code(byName, admin)
		var got, late *httptest.ResponseRecorder
		var wg sync.WaitGroup
		wg.Go(func() { got = l.redeem(byName, p.Code) })
		wg.Go(func() { late = l.call(byName, admin, "POST", issuePath, nil) })
		wg.Go(func() {
			l.call(byName, pairingUser, "POST", devicesPath+"/"+id+"/revoke", map[string]string{"reason": "lost"})
		})
		wg.Wait()
		if got.Code == 200 {
			l.want(401, l.call(byName, tokenOf(t, got), "GET", seriesPath, nil))
		}
		if late.Code == 200 {
			l.want(403, l.redeem(byName, decodeJSON[ownCode](t, late).Code))
		}
	}
}

func TestClaimIsSpentOnce(t *testing.T) {
	t.Parallel()
	l := newDeviceLab(t)
	p := l.code(byName, pairingUser)
	codes := make([]int, 8)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Go(func() { codes[i] = l.redeem(byName, p.Code).Code })
	}
	wg.Wait()
	slices.Sort(codes)
	if codes[0] != 200 || codes[1] != 403 {
		t.Fatal(codes)
	}
	for range devices.Limit - 1 {
		l.add(devices.Shared, "x", devices.Viewer)
	}
	p = l.code(byName, pairingUser)
	l.want(429, l.redeem(byName, p.Code)) // and the code is good once there is room
	if _, _, err := l.srv.Devices.Leave(decodeJSON[struct{ Devices []devices.Device }](t, l.call(byName, pairingUser, "GET", devicesPath, nil)).Devices[0].ID); err != nil {
		t.Fatal(err)
	}
	l.want(200, l.redeem(byName, p.Code))
}

func TestUnusableListStopsOnlyDeviceTokens(t *testing.T) {
	t.Parallel()
	l := newDeviceLab(t)
	_, own := l.add(devices.Shared, "pc", devices.Admin)
	file := filepath.Join(l.dir, "devices.db")
	for name, spoil := range map[string]func() error{
		"broken":  func() error { return os.WriteFile(file, []byte("broken"), 0o600) },
		"missing": func() error { return os.Remove(file) },
	} {
		l.srv.Devices.Close()
		if err := spoil(); err != nil {
			t.Fatal(err)
		}
		l.open()
		l.want(503, l.call(byName, own, "GET", seriesPath, nil))
		for _, at := range []string{byName, byAddress} {
			l.want(503, l.call(at, pairingUser, "POST", issuePath, nil))
		}
		if body := l.want(200, l.call(byName, pairingUser, "GET", devicesPath, nil)).Body.String(); !strings.Contains(body, `"stopped":"端末の一覧`) {
			t.Fatal(name, body)
		}
		series := decodeJSON[[]library.SeriesSummary](t, l.call(byName, pairingUser, "GET", seriesPath, nil))[0]
		l.want(200, l.call(byName, pairingUser, "POST", "/api/v1/books/"+series.CoverBookID+"/chapter-grant", nil))
		l.stillGuarded()
		if err := os.WriteFile(file, []byte("broken"), 0o600); err != nil { // for the next one
			t.Fatal(err)
		}
	}
}

func TestNoFrames(t *testing.T) {
	t.Parallel()
	l := newDeviceLab(t)
	for _, path := range []string{"/", "/index.html", "/assets/app.js", "/some/where"} {
		if got := l.call(byName, "", "GET", path, nil).Header().Get("Content-Security-Policy"); got != "frame-ancestors 'none'" {
			t.Fatalf("%s: %q", path, got)
		}
	}
}

// Reading habits are counted by role, so they go on when a device gets its own token.
func TestDeviceCountsAsItsRole(t *testing.T) {
	t.Parallel()
	l := newDeviceLab(t)
	reader := func(auth string) (who string) {
		h := l.srv.bearerAuth(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { who = l.srv.reader(r) }))
		req := httptest.NewRequest("GET", byName+seriesPath, nil)
		req.Header.Set("Authorization", "Bearer "+auth)
		h.ServeHTTP(httptest.NewRecorder(), req)
		return who
	}
	_, admin := l.add(devices.Shared, "a", devices.Admin)
	_, viewer := l.add(devices.Shared, "v", devices.Viewer)
	if reader(admin) != reader(pairingUser) || reader(viewer) != reader(token) || reader(viewer) == "" {
		t.Fatal(reader(admin), reader(viewer))
	}
}

func TestDeviceName(t *testing.T) {
	t.Parallel()
	for agent, want := range map[string]string{
		"Mozilla/5.0 (iPhone; CPU iPhone OS 26_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Mobile/15E148 Safari/604.1": "iPhone（Safari）",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36":                         "Windows（Chrome）",
		"Mozilla/5.0 (Linux; Android 16; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Mobile Safari/537.36":                         "Android（Chrome）",
		"curl/8": "",
	} {
		if got := deviceName(agent); got != want {
			t.Errorf("%s: %q", agent, got)
		}
	}
}

// Adding a device may also cut others off, or stop the whole list. Neither may wait
// for the code that is just being redeemed.
func TestClaimWhileTheListChanges(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		change func(l *deviceLab)
		code   int
	}{
		"unused device ran out": {func(*deviceLab) {}, 200},
		"list gone": {func(l *deviceLab) {
			if err := os.Remove(l.dir); err != nil {
				l.t.Fatal(err)
			}
		}, 503},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newDeviceLab(t)
			l.linkList()
			id, own := l.add(devices.Shared, "pc", devices.Admin)
			unused := l.redeem(byName, l.code(byName, pairingUser).Code) // its reply got lost
			at := l.srv.Now().Add(devices.Unused + time.Second)
			l.srv.Now = func() time.Time { return at }
			p := l.code(byName, pairingUser)
			tc.change(l)
			var got *httptest.ResponseRecorder
			l.soon("claim", func() { got = l.redeem(byName, p.Code) })
			if got.Code != tc.code {
				t.Fatal(got.Code, got.Body)
			}
			after := map[int]int{200: 200, 503: 503}[tc.code]
			l.soon("authentication", func() { got = l.call(byName, own, "GET", seriesPath, nil) })
			l.want(after, got)
			l.soon("list", func() { got = l.call(byName, pairingUser, "GET", devicesPath, nil) })
			l.want(200, got)
			l.soon("second claim", func() { got = l.redeem(byName, p.Code) })
			l.want(map[int]int{200: 403, 503: 503}[tc.code], got)
			l.soon("revoke", func() {
				got = l.call(byName, pairingUser, "POST", devicesPath+"/"+id+"/revoke", map[string]string{"reason": "lost"})
			})
			l.want(after, got)
			l.soon("cancel", func() { got = l.call(byName, pairingUser, "DELETE", issuePath+"/"+p.ID, nil) })
			l.want(204, got)
			l.soon("next code", func() { got = l.call(byName, pairingUser, "POST", issuePath, nil) })
			l.want(after, got)
			if code := l.call(byName, tokenOf(t, unused), "GET", seriesPath, nil).Code; code != map[int]int{200: 401, 503: 503}[tc.code] {
				t.Fatal(code)
			}
			l.stillGuarded()
		})
	}
}

// linkList reopens the list by way of a link to its folder. Without the link the file is
// gone for the server; Windows would not let anyone move the open file itself.
func (l *deviceLab) linkList() {
	l.t.Helper()
	link := filepath.Join(l.t.TempDir(), "link")
	err := os.Symlink(l.dir, link)
	if runtime.GOOS == "windows" { // needs no privilege, unlike a symbolic link
		err = exec.Command("cmd", "/c", "mklink", "/J", link, l.dir).Run() //nolint:gosec // folders of this test
	}
	if err != nil {
		l.t.Fatal(err)
	}
	l.dir = link
	l.open()
}

// soon ends the tests when f hangs.
func (l *deviceLab) soon(what string, f func()) {
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		// Not Fatal: the cleanup would wait for the same lock for good.
		fmt.Fprintln(os.Stderr, l.t.Name(), "no answer:", what)
		os.Exit(1)
	}
}
