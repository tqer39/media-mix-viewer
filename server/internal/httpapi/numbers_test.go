package httpapi

import (
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/devices"
)

const (
	numbersPath   = "/api/v1/pairing/requests"
	lookupPath    = "/api/v1/admin/pairing/lookup"
	approvalsPath = "/api/v1/admin/pairing/requests/"
)

type asked struct {
	Number, Secret string
	ExpiresIn      int
}

func (l *deviceLab) ask() asked {
	l.t.Helper()
	return decodeJSON[asked](l.t, l.want(200, l.call(byName, "", "POST", numbersPath, map[string]string{"name": "書斎の PC"})))
}

func (l *deviceLab) status(secret string) string {
	l.t.Helper()
	got := decodeJSON[struct{ Status, Role string }](l.t, l.want(200, l.call(byName, "", "POST", numbersPath+"/status", numberSecret{secret})))
	return strings.TrimSpace(got.Status + " " + got.Role)
}

func (l *deviceLab) lookup(auth, number string) *httptest.ResponseRecorder {
	l.t.Helper()
	return l.call(byName, auth, "POST", lookupPath, map[string]string{"number": number})
}

func (l *deviceLab) found(number string) string {
	l.t.Helper()
	return decodeJSON[struct{ ID string }](l.t, l.want(200, l.lookup(pairingUser, number))).ID
}

func (l *deviceLab) approve(auth, id, number string, role devices.Role) *httptest.ResponseRecorder {
	l.t.Helper()
	return l.call(byName, auth, "POST", approvalsPath+id+"/approve", map[string]string{"number": number, "name": "居間", "role": string(role)})
}

func (l *deviceLab) later(d time.Duration) {
	at := l.srv.Now().Add(d)
	l.srv.Now = func() time.Time { return at }
}

func TestNumberConnectsADevice(t *testing.T) {
	t.Parallel()
	for role, admin := range map[devices.Role]int{devices.Viewer: 403, devices.Admin: 200} {
		l := newDeviceLab(t)
		a := l.ask()
		if !regexp.MustCompile(`^\d{6}$`).MatchString(a.Number) || a.ExpiresIn != 300 || !strings.HasPrefix(a.Secret, devices.Prefix) {
			t.Fatal(a)
		}
		found := decodeJSON[struct{ ID, Name string }](t, l.want(200, l.lookup(pairingUser, a.Number)))
		if found.Name != "書斎の PC" || strings.Contains(found.ID, a.Number) {
			t.Fatal(found)
		}
		// Nothing of it opens anything yet.
		for _, auth := range []string{a.Number, found.ID, a.Secret} {
			l.want(401, l.call(byName, auth, "GET", seriesPath, nil))
		}
		if got := l.status(a.Secret); got != "waiting" {
			t.Fatal(got)
		}
		l.want(200, l.approve(pairingUser, found.ID, a.Number, role))
		for range 2 {
			if got := l.status(a.Secret); got != "approved "+string(role) {
				t.Fatal(got)
			}
		}
		l.want(409, l.approve(pairingUser, found.ID, a.Number, devices.Admin))
		l.want(404, l.lookup(pairingUser, a.Number))
		// Too late to withdraw or refuse it: the device may be using it.
		l.want(204, l.call(byName, "", "POST", numbersPath+"/cancel", numberSecret{a.Secret}))
		l.want(204, l.call(byName, pairingUser, "POST", approvalsPath+found.ID+"/deny", nil))
		own := l.want(200, l.call(byName, a.Secret, "GET", selfPath, nil)).Body.String()
		if !strings.Contains(own, `"name":"居間"`) || !strings.Contains(own, `"role":"`+string(role)+`"`) {
			t.Fatal(own)
		}
		l.want(admin, l.call(byName, a.Secret, "GET", devicesPath, nil))
		l.open() // the request is gone, the device is not
		l.want(200, l.call(byName, a.Secret, "GET", seriesPath, nil))
		for _, secret := range []string{a.Secret, found.ID, a.Number} {
			if strings.Contains(l.logs.String(), secret) {
				t.Fatal("logged")
			}
		}
		l.stillGuarded()
	}
}

func TestNumberEnds(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(l *deviceLab, a asked, id string){
		"denied": func(l *deviceLab, _ asked, id string) {
			l.want(204, l.call(byName, pairingUser, "POST", approvalsPath+id+"/deny", nil))
		},
		"withdrawn": func(l *deviceLab, a asked, _ string) {
			l.want(204, l.call(byName, "", "POST", numbersPath+"/cancel", numberSecret{a.Secret}))
		},
		"late":    func(l *deviceLab, _ asked, _ string) { l.later(numberLifetime) },
		"restart": func(l *deviceLab, _ asked, _ string) { l.srv.numbers = numbers{} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newDeviceLab(t)
			a := l.ask()
			id := l.found(a.Number)
			l.later(numberLifetime - time.Second)
			if got := l.status(a.Secret); got != "waiting" { // asking does not extend it
				t.Fatal(got)
			}
			end(l, a, id)
			if got := l.status(a.Secret); got != "ended" && name != "late" {
				t.Fatal(got)
			}
			l.later(time.Second)
			if got := l.status(a.Secret); got != "ended" {
				t.Fatal(got)
			}
			l.want(404, l.lookup(pairingUser, a.Number))
			l.want(409, l.approve(pairingUser, id, a.Number, devices.Viewer))
			l.want(401, l.call(byName, a.Secret, "GET", seriesPath, nil))
		})
	}
}

// What was on the administrator's screen is connected, or nothing.
func TestApprovalNamesOneRequest(t *testing.T) {
	t.Parallel()
	l := newDeviceLab(t)
	a, b := l.ask(), l.ask()
	first, second := l.found(a.Number), l.found(b.Number)
	l.want(409, l.approve(pairingUser, first, b.Number, devices.Viewer))
	l.want(409, l.approve(pairingUser, second, a.Number, devices.Viewer))
	l.want(409, l.approve(pairingUser, "x", a.Number, devices.Viewer))
	l.want(400, l.approve(pairingUser, first, a.Number, "owner"))
	l.want(400, l.approve(pairingUser, first, a.Number, ""))
	if l.status(a.Secret) != "waiting" || l.status(b.Secret) != "waiting" || l.status("x") != "ended" {
		t.Fatal("untouched")
	}
}

func TestNumbersNeedAPageAtTheOwnAddress(t *testing.T) {
	t.Parallel()
	l := newDeviceLab(t)
	l.srv.Settings.CORSOrigins = []string{"https://app.example.org"}
	l.h = l.srv.Handler()
	a := l.ask()
	id := l.found(a.Number)
	calls := map[string]any{
		numbersPath:                     map[string]string{},
		numbersPath + "/status":         numberSecret{a.Secret},
		numbersPath + "/cancel":         numberSecret{a.Secret},
		lookupPath:                      map[string]string{"number": a.Number},
		approvalsPath + id + "/approve": map[string]string{"number": a.Number, "role": "admin"},
		approvalsPath + id + "/deny":    nil,
	}
	for path, body := range calls {
		for _, origin := range []string{"", "null", byAddress, "http://viewer.example.com", byName + ":8443", "https://app.example.org", "http://localhost:8080"} {
			l.want(403, l.call(byName, pairingUser, "POST", path, body, func(r *http.Request) {
				r.Header.Del("Origin")
				if origin != "" {
					r.Header.Set("Origin", origin)
				}
				r.Header.Set("X-Forwarded-Host", "viewer.example.com")
			}))
		}
		l.want(403, l.call(byAddress, pairingUser, "POST", path, body))
		if body != nil {
			l.want(415, l.call(byName, pairingUser, "POST", path, body, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }))
		}
		if strings.Contains(path, "/admin/") {
			l.want(403, l.call(byName, token, "POST", path, body))
			l.want(401, l.call(byName, "", "POST", path, body))
		}
	}
	if l.status(a.Secret) != "waiting" {
		t.Fatal("touched")
	}
	l.want(400, l.call(byName, "", "POST", numbersPath, map[string]string{"name": strings.Repeat("x", 5000)}))
	for at, want := range map[string]bool{byName: true, "http://localhost:8080": true, byAddress: false, "http://192.0.2.10": false} {
		body := l.want(200, l.call(at, "", "GET", numbersPath, nil)).Body.String()
		if strings.Contains(body, "true") != want || strings.Contains(body, "viewer.example.com") {
			t.Fatal(at, body)
		}
	}
	l.want(200, l.call("http://localhost:8080", "", "POST", numbersPath, map[string]string{}))
}

func TestNumbersRunOut(t *testing.T) {
	t.Parallel()
	l := newDeviceLab(t)
	seen := map[string]bool{}
	var first asked
	for i := range numbersWaiting {
		a := l.ask()
		if seen[a.Number] {
			t.Fatal("twice")
		}
		if seen[a.Number] = true; i == 0 {
			first = a
		}
	}
	l.want(429, l.call(byName, "", "POST", numbersPath, map[string]string{}))
	// The other ways do not depend on it.
	l.want(200, l.redeem(byName, l.code(byName, pairingUser).Code))
	l.want(204, l.call(byName, "", "POST", numbersPath+"/cancel", numberSecret{first.Secret}))
	for range numbersMinute - numbersWaiting {
		a := l.ask()
		l.want(204, l.call(byName, "", "POST", numbersPath+"/cancel", numberSecret{a.Secret}))
	}
	l.want(429, l.call(byName, "", "POST", numbersPath, map[string]string{}))
	l.later(time.Minute)
	l.ask()
	l.later(numberLifetime + numberKept)
	l.ask()
	if n := len(l.srv.numbers.all); n != 1 {
		t.Fatal(n, "kept")
	}
}

// An approval that meets the end of the approver leaves nothing behind.
func TestApprovalAgainstLost(t *testing.T) {
	t.Parallel()
	l := newDeviceLab(t)
	for range 25 {
		l.later(time.Minute)
		by, admin := l.add(devices.Shared, "pc", devices.Admin)
		a := l.ask()
		id := l.found(a.Number)
		var got *httptest.ResponseRecorder
		var wg sync.WaitGroup
		wg.Go(func() { got = l.approve(admin, id, a.Number, devices.Admin) })
		wg.Go(func() {
			l.call(byName, pairingUser, "POST", devicesPath+"/"+by+"/revoke", map[string]string{"reason": "lost"})
		})
		wg.Wait()
		if !slices.Contains([]int{200, 401}, got.Code) {
			t.Fatal(got.Code, got.Body)
		}
		l.want(401, l.call(byName, a.Secret, "GET", selfPath, nil))
		if s := l.status(a.Secret); strings.HasPrefix(s, "approved") {
			t.Fatal(s)
		}
	}
}

// Approving may also cut others off, or stop the list, see TestClaimWhileTheListChanges.
func TestApprovalWhileTheListChanges(t *testing.T) {
	t.Parallel()
	for name, code := range map[string]int{"unused device ran out": 200, "list gone": 503} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newDeviceLab(t)
			l.linkList()
			l.redeem(byName, l.code(byName, pairingUser).Code)
			l.later(devices.Unused + time.Second)
			a := l.ask()
			id := l.found(a.Number)
			if code == 503 {
				if err := os.Remove(l.dir); err != nil {
					t.Fatal(err)
				}
			}
			var got *httptest.ResponseRecorder
			l.soon("approve", func() { got = l.approve(pairingUser, id, a.Number, devices.Viewer) })
			l.want(code, got)
			l.soon("use", func() { got = l.call(byName, a.Secret, "GET", seriesPath, nil) })
			l.want(code, got)
			l.soon("list", func() { got = l.call(byName, pairingUser, "GET", devicesPath, nil) })
			l.want(200, got)
			l.stillGuarded()
		})
	}
}

// Whoever is first, the device and the administrator are told the same.
func TestApprovalAgainstRefusal(t *testing.T) {
	t.Parallel()
	l := newDeviceLab(t)
	for range 25 {
		l.later(time.Minute)
		a := l.ask()
		id := l.found(a.Number)
		var got *httptest.ResponseRecorder
		var wg sync.WaitGroup
		wg.Go(func() { got = l.approve(pairingUser, id, a.Number, devices.Viewer) })
		wg.Go(func() { l.call(byName, pairingUser, "POST", approvalsPath+id+"/deny", nil) })
		wg.Wait()
		want := map[int]string{200: "approved viewer", 409: "ended"}[got.Code]
		if s := l.status(a.Secret); want == "" || s != want {
			t.Fatal(got.Code, s)
		}
		l.want(map[int]int{200: 200, 409: 401}[got.Code], l.call(byName, a.Secret, "GET", selfPath, nil))
		l.call(byName, a.Secret, "DELETE", selfPath, nil)
	}
}

func TestStoppedListGivesNoNumbers(t *testing.T) {
	t.Parallel()
	l := newDeviceLab(t)
	a, b := l.ask(), l.ask()
	id, other := l.found(a.Number), l.found(b.Number)
	l.want(200, l.approve(pairingUser, id, a.Number, devices.Viewer))
	l.srv.Devices.Close()
	l.want(503, l.call(byName, "", "POST", numbersPath, map[string]string{}))
	l.want(503, l.call(byName, "", "POST", numbersPath+"/status", numberSecret{a.Secret}))
	l.want(503, l.approve(pairingUser, other, b.Number, devices.Viewer))
	if body := l.call(byName, "", "GET", numbersPath, nil).Body.String(); !strings.Contains(body, "false") {
		t.Fatal(body)
	}
	l.stillGuarded()
}

func TestNumbersConformToOpenAPI(t *testing.T) {
	t.Parallel()
	l := newDeviceLab(t)
	h, inner := l.harness, l.h
	h.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = strings.TrimPrefix(byName, "https://")
		r.Header.Set("Origin", byName)
		inner.ServeHTTP(w, r)
	})
	h.auth = pairingUser
	is := func(code int, method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		rec := h.do(method, path, body)
		if rec.Code != code {
			t.Fatal(rec.Code, rec.Body)
		}
		return rec
	}
	is(200, "GET", numbersPath, nil)
	a := decodeJSON[asked](t, is(200, "POST", numbersPath, map[string]string{}))
	is(200, "POST", numbersPath+"/status", numberSecret{a.Secret})
	found := decodeJSON[struct{ ID string }](t, is(200, "POST", lookupPath, map[string]string{"number": a.Number}))
	other := "000000"
	if a.Number == other {
		other = "000001"
	}
	is(404, "POST", lookupPath, map[string]string{"number": other})
	is(409, "POST", approvalsPath+found.ID+"/approve", map[string]string{"number": other, "role": "viewer"})
	is(200, "POST", approvalsPath+found.ID+"/approve", map[string]string{"number": a.Number, "role": "viewer"})
	is(200, "POST", numbersPath+"/status", numberSecret{a.Secret})
	is(204, "POST", numbersPath+"/cancel", numberSecret{a.Secret})
	is(204, "POST", approvalsPath+found.ID+"/deny", nil)
}

func TestWithoutDevicesNoNumbers(t *testing.T) {
	t.Parallel()
	h := namedHarness(t, func(s *config.Settings) { s.AdminToken = pairingUser })
	// Not by way of do: this server does not follow the description of these paths.
	raw := func(auth, method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		rec := httptest.NewRecorder()
		h.h.ServeHTTP(rec, req)
		return rec
	}
	for _, auth := range []string{"", token, pairingUser} {
		for _, path := range []string{numbersPath, numbersPath + "/status", numbersPath + "/cancel", lookupPath, approvalsPath + "x/approve", approvalsPath + "x/deny"} {
			rec := raw(auth, "POST", path)
			if want := map[bool]int{true: 401, false: 404}[auth == ""]; rec.Code != want {
				t.Fatal(path, rec.Code, want)
			}
		}
		if strings.Contains(raw(auth, "GET", numbersPath).Body.String(), "available") {
			t.Fatal("offered")
		}
	}
}
