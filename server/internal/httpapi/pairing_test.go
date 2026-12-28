package httpapi

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
)

const (
	issuePath   = "/api/v1/pairing"
	claimPath   = "/api/v1/pairing/claim"
	pairingUser = "test-admin-0123456789"
)

type issued struct {
	ID        string `json:"id"`
	Code      string `json:"code"`
	ExpiresIn int    `json:"expiresIn"`
}

func pairingHarness(t *testing.T) (*harness, *bytes.Buffer) {
	t.Helper()
	logs := &bytes.Buffer{}
	return newHarnessWithLog(t, func(s *config.Settings) { s.AdminToken = pairingUser }, logs, nil), logs
}

func (h *harness) issue() issued {
	h.t.Helper()
	rec := h.do("POST", issuePath, nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		h.t.Fatalf("issue: %d %v", rec.Code, rec.Header())
	}
	return decodeJSON[issued](h.t, rec)
}

// claim sends no credentials: the new device has none.
func (h *harness) claim(code string) *httptest.ResponseRecorder {
	h.t.Helper()
	saved := h.auth
	h.auth = ""
	defer func() { h.auth = saved }()
	return h.do("POST", claimPath, map[string]string{"code": code})
}

func (h *harness) pairingState(id string) string {
	h.t.Helper()
	return decodeJSON[map[string]string](h.t, h.do("GET", issuePath+"/"+id, nil))["status"]
}

func TestPairingGivesTheViewingTokenOnce(t *testing.T) {
	t.Parallel()
	for name, auth := range map[string]string{"viewer": token, "admin": pairingUser} {
		t.Run(name, func(t *testing.T) {
			h, logs := pairingHarness(t)
			h.auth = auth
			p := h.issue()
			if len(p.Code) < 26 || p.ExpiresIn != 300 || strings.Contains(p.ID, p.Code) {
				t.Fatalf("issued: %+v", p)
			}
			if h.pairingState(p.ID) != "waiting" {
				t.Fatal("a new code waits")
			}
			rec := h.claim(p.Code)
			if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("claim: %d", rec.Code)
			}
			if got := decodeJSON[map[string]string](t, rec); len(got) != 1 || got["token"] != token {
				t.Fatalf("a device only ever gets the viewing token: %v", got)
			}
			if h.pairingState(p.ID) != "used" {
				t.Fatal("the issuer sees that the code was used")
			}
			again := h.claim(p.Code)
			if again.Code != http.StatusForbidden || strings.Contains(again.Body.String(), p.Code) {
				t.Fatalf("second use: %d %s", again.Code, again.Body)
			}
			if out := logs.String(); strings.Contains(out, p.Code) || strings.Contains(out, token) {
				t.Fatal("the code or token was logged")
			}
		})
	}
}

func TestPairingNeedsAViewingCredential(t *testing.T) {
	t.Parallel()
	h, _ := pairingHarness(t)
	for _, auth := range []string{"", "wrong", "Bearer"} {
		h.auth = auth
		if code := h.do("POST", issuePath, nil).Code; code != http.StatusUnauthorized {
			t.Fatalf("issue as %q: %d", auth, code)
		}
	}
	h.auth = token
	p := h.issue()
	h.auth = p.Code // the code is not a credential for anything else
	for _, path := range []string{"/api/v1/series", issuePath + "/" + p.ID} {
		if code := h.do("GET", path, nil).Code; code != http.StatusUnauthorized {
			t.Fatalf("code as a token on %s: %d", path, code)
		}
	}
}

func TestPairingWithoutAViewingTokenHandsOverNothing(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(s *config.Settings) { s.APIToken, s.AdminToken = "", pairingUser })
	for _, auth := range []string{"", pairingUser} {
		h.auth = auth
		if rec := h.do("POST", issuePath, nil); rec.Code != http.StatusConflict || strings.Contains(rec.Body.String(), pairingUser) {
			t.Fatalf("issue: %d %s", rec.Code, rec.Body)
		}
	}
	if code := h.claim("").Code; code != http.StatusForbidden {
		t.Fatalf("empty code: %d", code)
	}
}

func TestPairingEnds(t *testing.T) {
	t.Parallel()
	h, _ := pairingHarness(t)
	now := h.srv.Now()
	h.srv.Now = func() time.Time { return now }

	if h.claim("").Code != http.StatusForbidden {
		t.Fatal("nothing was issued")
	}
	first, second := h.issue(), h.issue()
	if h.claim(first.Code).Code != http.StatusForbidden || h.pairingState(first.ID) != "ended" {
		t.Fatal("reissuing invalidates the earlier code")
	}
	h.do("DELETE", issuePath+"/"+first.ID, nil)
	if h.pairingState(second.ID) != "waiting" {
		t.Fatal("closing an old screen must not cancel the newer code")
	}
	now = now.Add(pairingLifetime)
	if h.claim(second.Code).Code != http.StatusForbidden || h.pairingState(second.ID) != "ended" {
		t.Fatal("expired")
	}
	third := h.issue()
	now = now.Add(pairingLifetime - time.Second)
	if h.do("DELETE", issuePath+"/"+third.ID, nil).Code != http.StatusNoContent || h.claim(third.Code).Code != http.StatusForbidden {
		t.Fatal("cancelled")
	}

	fourth := h.issue()
	restarted := &Server{Settings: h.srv.Settings, Store: h.srv.Store, Renderer: h.srv.Renderer, UI: h.srv.UI, Log: h.srv.Log, Now: h.srv.Now}
	h.h = restarted.Handler()
	if h.claim(fourth.Code).Code != http.StatusForbidden {
		t.Fatal("a restart invalidates the code")
	}
}

// Anyone can send wrong codes, so they must not end the one on the screen.
func TestPairingSurvivesWrongCodes(t *testing.T) {
	t.Parallel()
	h, _ := pairingHarness(t)
	p := h.issue()
	for range 50 {
		if h.claim("AAAAAAAAAAAAAAAAAAAAAAAAAA").Code != http.StatusForbidden {
			t.Fatal("wrong code")
		}
	}
	if h.pairingState(p.ID) != "waiting" {
		t.Fatal("wrong codes ended the issued one")
	}
	if h.claim(p.Code).Code != http.StatusOK || h.claim(p.Code).Code != http.StatusForbidden {
		t.Fatal("the right code works exactly once")
	}
}

func TestPairingConcurrentClaims(t *testing.T) {
	t.Parallel()
	h, _ := pairingHarness(t)
	body := `{"code":"` + h.issue().Code + `"}`
	var wg sync.WaitGroup
	codes := make(chan int, 8)
	for range cap(codes) {
		wg.Go(func() {
			rec := httptest.NewRecorder()
			h.h.ServeHTTP(rec, httptest.NewRequest("POST", claimPath, strings.NewReader(body)))
			codes <- rec.Code
		})
	}
	wg.Wait()
	close(codes)
	won := 0
	for code := range codes {
		if code == http.StatusOK {
			won++
		} else if code != http.StatusForbidden {
			t.Fatalf("loser: %d", code)
		}
	}
	if won != 1 {
		t.Fatalf("%d devices connected", won)
	}
}

// Link previews and prefetching only GET. Neither the page nor the API path may
// spend the code, and a UI on another listed origin can still claim it.
func TestPairingIsNotSpentByOpeningTheLink(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(s *config.Settings) { s.CORSOrigins = []string{"https://ui.example.test"} })
	p := h.issue()
	for _, req := range []*http.Request{
		httptest.NewRequest("GET", "/", nil), httptest.NewRequest("HEAD", "/", nil), httptest.NewRequest("GET", claimPath, nil),
	} {
		h.h.ServeHTTP(httptest.NewRecorder(), req)
	}
	pre := httptest.NewRequest("OPTIONS", claimPath, nil)
	pre.Header.Set("Origin", "https://ui.example.test")
	pre.Header.Set("Access-Control-Request-Method", "POST")
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, pre)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("preflight: %d", rec.Code)
	}
	if h.pairingState(p.ID) != "waiting" {
		t.Fatal("opening the link spent the code")
	}
	req := httptest.NewRequest("POST", claimPath, strings.NewReader(`{"code":"`+p.Code+`"}`))
	req.Header.Set("Origin", "https://ui.example.test")
	rec = httptest.NewRecorder()
	h.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Access-Control-Allow-Origin") != "https://ui.example.test" {
		t.Fatalf("cross-origin claim: %d", rec.Code)
	}
}

const optionsPath = issuePath + "/options"

func namedHarness(t *testing.T, change ...func(*config.Settings)) *harness {
	t.Helper()
	return newHarness(t, func(s *config.Settings) {
		s.PublicURL = "https://viewer.example.com"
		for _, c := range change {
			c(s)
		}
	})
}

func TestPublicURLIsOnlyForConnectedDevices(t *testing.T) {
	t.Parallel()
	h := namedHarness(t, func(s *config.Settings) { s.AdminToken = pairingUser })
	var check, answer string
	for _, auth := range []string{token, pairingUser} {
		h.auth = auth
		rec := h.do("GET", optionsPath, nil)
		got := decodeJSON[map[string]string](t, rec)
		if got["publicUrl"] != "https://viewer.example.com" || len(got["check"]) < 26 || len(got["answer"]) < 26 || got["check"] == got["answer"] || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("options: %v %v", got, rec.Header())
		}
		check, answer = got["check"], got["answer"]
	}
	for _, h.auth = range []string{check, answer} { // not credentials
		if code := h.do("GET", optionsPath, nil).Code; code != http.StatusUnauthorized {
			t.Fatalf("check as a token: %d", code)
		}
	}
	for _, path := range []string{optionsPath, "/", "/healthz", issuePath + "/check/x", issuePath + "/check/" + check, "/api/v1/series"} {
		h.auth = ""
		rec := httptest.NewRecorder()
		h.h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if out := rec.Body.String(); strings.Contains(out, "viewer.example.com") || strings.Contains(strings.Join(rec.Header()["Location"], ""), "example") {
			t.Fatalf("%s names the server to anyone: %s", path, out)
		}
	}
	if code := h.do("GET", optionsPath, nil).Code; code != http.StatusUnauthorized {
		t.Fatalf("options without a token: %d", code)
	}
}

func TestPublicURLStaysBackWithoutSettingOrToken(t *testing.T) {
	t.Parallel()
	for name, h := range map[string]*harness{
		"not configured": newHarness(t, nil),
		"open server":    namedHarness(t, func(s *config.Settings) { s.APIToken = "" }),
	} {
		if got := decodeJSON[map[string]string](t, h.do("GET", optionsPath, nil)); len(got) != 0 {
			t.Fatalf("%s: %v", name, got)
		}
	}
}

func TestPairingCheckTellsThisServerFromAnother(t *testing.T) {
	t.Parallel()
	h, other := namedHarness(t), namedHarness(t)
	options := decodeJSON[map[string]string](t, h.do("GET", optionsPath, nil))
	check, answer := options["check"], options["answer"]
	for name, tc := range map[string]struct {
		h     *harness
		check string
		want  int
	}{
		"this one": {h, check, http.StatusOK}, "another": {other, check, http.StatusNotFound}, "wrong": {h, "x", http.StatusNotFound},
		"not configured": {newHarness(t, nil), check, http.StatusNotFound},
	} {
		tc.h.auth = ""
		rec := tc.h.do("GET", issuePath+"/check/"+tc.check, nil)
		if rec.Code != tc.want || rec.Header().Get("Access-Control-Allow-Origin") != "*" {
			t.Fatalf("%s: %d %v", name, rec.Code, rec.Header())
		}
		// Only the right question gets the answer, and a refusal does not give it away.
		if strings.Contains(rec.Body.String(), answer) != (tc.want == http.StatusOK) {
			t.Fatalf("%s: %s", name, rec.Body)
		}
	}
}

func TestPairingWithAShorterLife(t *testing.T) {
	t.Parallel()
	h := namedHarness(t)
	now := h.srv.Now()
	h.srv.Now = func() time.Time { return now }
	issue := func() issued {
		t.Helper()
		p := decodeJSON[issued](t, h.do("POST", issuePath, map[string]int{"expiresIn": 60}))
		if p.ExpiresIn != 60 {
			t.Fatalf("issued: %+v", p)
		}
		return p
	}
	p := issue()
	now = now.Add(59 * time.Second)
	if h.claim(p.Code).Code != http.StatusOK || h.claim(p.Code).Code != http.StatusForbidden {
		t.Fatal("works once until its end")
	}
	p = issue()
	now = now.Add(time.Minute)
	if h.claim(p.Code).Code != http.StatusForbidden || h.pairingState(p.ID) != "ended" {
		t.Fatal("expired")
	}
	p = h.issue()

	for _, body := range []string{`{}`, `{"expiresIn":9}`, `{"expiresIn":301}`, `{"expiresIn":-1}`, `{"role":"admin"}`, `x`} {
		req := httptest.NewRequest("POST", issuePath, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", body, rec.Code)
		}
	}
	if h.srv.pairing.id != p.ID {
		t.Fatal("a refused request replaced the code")
	}
}
