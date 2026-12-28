package httpapi

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

type proposalScope struct {
	Terms   []string `json:"terms"`
	Fields  []string `json:"fields"`
	Version string   `json:"version"`
}
type metadataGrant struct {
	scope    proposalScope
	hash     [32]byte
	expires  time.Time
	attempts int
	issuer   string // the device, or empty for the shared token
}
type metadataGrants struct {
	sync.Mutex
	byWork map[string]*metadataGrant
}

func (s *Server) proposalRoutes(api, mux *http.ServeMux) {
	api.HandleFunc("GET /api/v1/admin/metadata-targets", s.proposalAdmin)
	const review = "/api/v1/admin/works/{workId}/metadata-proposals"
	const base = "/api/v1/works/{workId}/metadata-"
	for _, route := range []string{"GET " + review, "POST " + review + "/{id}/accept", "POST " + review + "/{id}/reject", "POST " + base + "grant", "DELETE " + base + "grant"} {
		api.HandleFunc(route, s.proposalAdmin)
	}
	mux.HandleFunc("GET "+base+"agent", s.metadataAgent)
	mux.HandleFunc("POST "+base+"agent", s.metadataAgent)
}

func (s *Server) proposalError(w http.ResponseWriter, err error) {
	if errors.Is(err, library.ErrProposalConflict) {
		writeError(w, 409, "proposal conflict")
		return
	}
	s.fail(w, err)
}
func (s *Server) proposalAdmin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.admin(r) || !s.Settings.AuthEnabled() {
		writeError(w, 403, "authenticated admin required")
		return
	}
	work := r.PathValue("workId")
	if work == "" {
		win, ok := window(w, r)
		if !ok {
			return
		}
		if win.Limit == 0 {
			win.Limit = 25
		}
		page, err := s.Store.ProposalTargets(r.Context(), win)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, page)
		return
	}
	if id := r.PathValue("id"); id != "" {
		var in struct {
			Version string `json:"version"`
			GroupID string `json:"groupId"`
		}
		if !decode(w, r, &in) {
			return
		}
		if err := s.Store.DecideProposal(r.Context(), work, id, in.Version, in.GroupID, strings.HasSuffix(r.Pattern, "/accept"), s.Now()); err != nil {
			s.proposalError(w, err)
			return
		}
		w.WriteHeader(204)
		return
	}
	grants := &s.metadataGrants
	if r.Method == http.MethodDelete {
		grants.Lock()
		delete(grants.byWork, work)
		grants.Unlock()
		w.WriteHeader(204)
		return
	}
	review, err := s.Store.ReviewProposals(r.Context(), work)
	if err != nil {
		s.proposalError(w, err)
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, review)
		return
	}
	var scope proposalScope
	if !decode(w, r, &scope) {
		return
	}
	if review.Version != scope.Version {
		writeError(w, 409, "reload")
		return
	}
	if len(scope.Terms) == 0 || len(scope.Terms) > 5 || len(scope.Fields) == 0 || len(scope.Fields) > len(review.Missing) {
		writeError(w, 400, "invalid scope")
		return
	}
	for i, t := range scope.Terms {
		t = strings.TrimSpace(t)
		if t == "" || len([]rune(t)) > 120 || strings.ContainsAny(t, "/\\") || strings.IndexFunc(t, unicode.IsControl) >= 0 {
			writeError(w, 400, "invalid term")
			return
		}
		scope.Terms[i] = t
	}
	for _, field := range scope.Fields {
		if !slices.Contains(review.Missing, field) {
			writeError(w, 409, "field unavailable")
			return
		}
	}
	token := rand.Text()
	now := s.Now()
	if !s.issue(w, r, func(issuer string) {
		grants.add(work, &metadataGrant{scope: scope, hash: sha256.Sum256([]byte(token)), expires: now.Add(15 * time.Minute), issuer: issuer}, now)
	}) {
		return
	}
	writeJSON(w, map[string]string{"token": token})
}

func (grants *metadataGrants) add(work string, grant *metadataGrant, now time.Time) {
	grants.Lock()
	defer grants.Unlock()
	if grants.byWork == nil {
		grants.byWork = map[string]*metadataGrant{}
	}
	for id, g := range grants.byWork {
		if !now.Before(g.expires) {
			delete(grants.byWork, id)
		}
	}
	grants.byWork[work] = grant
}

func (s *Server) metadataAgent(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	work := r.PathValue("workId")
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	var p library.ProposalInput
	if r.Method == http.MethodPost && !decode(w, r, &p) {
		return
	}
	grants := &s.metadataGrants
	grants.Lock()
	defer grants.Unlock()
	g := grants.byWork[work]
	if !ok || g == nil || g.hash != sha256.Sum256([]byte(token)) || !s.Now().Before(g.expires) {
		writeError(w, 403, "grant required")
		return
	}
	if r.Method == http.MethodGet {
		review, err := s.Store.ReviewProposals(r.Context(), work)
		if err != nil {
			s.proposalError(w, err)
			return
		}
		if review.Version != g.scope.Version {
			writeError(w, 409, "scope changed")
			return
		}
		remaining := []string{}
		for _, field := range review.Missing {
			if slices.Contains(g.scope.Fields, field) {
				remaining = append(remaining, field)
			}
		}
		writeJSON(w, struct {
			proposalScope
			Remaining []string `json:"remaining"`
		}{g.scope, remaining})
		return
	}
	if !slices.Contains(g.scope.Fields, p.Field) || p.Version != g.scope.Version {
		writeError(w, 403, "outside grant")
		return
	}
	if g.attempts >= 20 {
		writeError(w, 429, "grant limit")
		return
	}
	g.attempts++
	if err := s.Store.SubmitProposal(r.Context(), work, p, s.Now()); err != nil {
		s.proposalError(w, err)
		return
	}
	w.WriteHeader(204)
}
