package httpapi

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

func TestGroupSelection(t *testing.T) {
	t.Parallel()
	const admin = "admin-fixture"
	h := newHarness(t, func(s *config.Settings) { s.AdminToken = admin })
	id := decodeJSON[[]library.SeriesSummary](t, h.do("GET", "/api/v1/series", nil))[0].ID
	books := decodeJSON[library.SeriesDetail](t, h.do("GET", "/api/v1/series/"+id, nil)).Books
	const path = "/api/v1/group-selection"
	items := []library.SelectedWork{{Kind: "series", ID: id}, {Kind: "book", ID: books[0].ID}}
	edit := map[string]any{"items": items, "revision": "", "action": "add", "new": map[string]string{"kind": "tag", "name": "Example"}}
	requests := map[string]any{path: map[string]any{"items": items}, path + "/edit": edit, path + "/undo": map[string]string{"undo": "x"}}

	// A phone paired by QR holds the viewer token; proposal and chapter grants
	// are not accepted by this API at all.
	h.auth = admin
	if _, err := h.srv.Store.DB.Exec(`INSERT INTO library_groups(id,kind,name) VALUES('held','tag','Undecided');
 INSERT INTO group_members(group_id,book_id,origin) VALUES('held',?1,'auto');
 INSERT INTO tag_field_review(group_id,book_id,role,reason) VALUES('held',?1,'unknown','no_evidence')`, books[0].ID); err != nil {
		t.Fatal(err)
	}
	review := decodeJSON[library.ProposalReview](t, h.do("GET", "/api/v1/admin/works/"+books[0].ID+"/metadata-proposals", nil))
	grant := decodeJSON[map[string]string](t, h.do("POST", "/api/v1/works/"+books[0].ID+"/metadata-grant", map[string]any{"terms": []string{"Undecided"}, "fields": []string{"author"}, "version": review.Version}))["token"]
	if grant == "" {
		t.Fatal("no grant")
	}
	for auth, code := range map[string]int{token: 403, grant: 401, "": 401} {
		h.auth = auth
		for p, body := range requests {
			if got := h.do("POST", p, body).Code; got != code {
				t.Fatalf("%s: %d, want %d", p, got, code)
			}
		}
	}

	h.auth = admin
	if h.do("DELETE", "/api/v1/groups/held", nil).Code != 204 {
		t.Fatal("cleanup")
	}
	state := decodeJSON[library.BulkState](t, h.do("POST", path, requests[path]))
	if state.Books != 2 || len(state.Missing) != 0 || len(state.Groups) != 0 {
		t.Fatalf("%+v", state)
	}
	if h.do("POST", path+"/edit", edit).Code != 409 {
		t.Fatal("stale revision")
	}
	edit["revision"] = state.Revision
	r := decodeJSON[library.BulkResult](t, h.do("POST", path+"/edit", edit))
	if !r.Created || r.Changed != 2 || r.Undo == "" {
		t.Fatalf("%+v", r)
	}
	if state = decodeJSON[library.BulkState](t, h.do("POST", path, requests[path])); len(state.Groups) != 1 || state.Groups[0].Attached != 2 {
		t.Fatalf("%+v", state)
	}
	if got := decodeJSON[library.BulkResult](t, h.do("POST", path+"/undo", map[string]string{"undo": r.Undo})); got.Changed != 2 {
		t.Fatalf("%+v", got)
	}
	if h.do("POST", path+"/undo", map[string]string{"undo": r.Undo}).Code != 404 {
		t.Fatal("undone twice")
	}
	if groups := decodeJSON[[]library.Group](t, h.do("GET", "/api/v1/groups", nil)); len(groups) != 0 {
		t.Fatalf("created tag left: %+v", groups)
	}
	r = decodeJSON[library.BulkResult](t, h.do("POST", path+"/edit", edit))
	if _, err := h.srv.Store.DB.Exec(`DELETE FROM bulk_watch`); err != nil {
		t.Fatal(err)
	}
	if got := h.do("POST", path+"/undo", map[string]string{"undo": r.Undo}).Code; got != 410 {
		t.Fatal("record of later changes lost", got)
	}
	if h.do("DELETE", "/api/v1/groups/"+r.GroupID, nil).Code != 204 {
		t.Fatal("cleanup")
	}
	// The confirmation said "off 0 volumes"; meanwhile another device added the tag.
	made := decodeJSON[library.Group](t, h.do("POST", "/api/v1/groups", map[string]string{"kind": "tag", "name": "Later"}))
	remove := map[string]any{"items": items, "revision": state.Revision, "action": "remove", "groupId": made.ID,
		"seen": map[string]string{"name": "Later", "tagKind": "content", "revision": ""}}
	if h.do("PUT", "/api/v1/groups/"+made.ID+"/books", map[string]string{"action": "add", "bookId": books[1].ID}).Code >= 300 {
		t.Fatal("add")
	}
	if got := h.do("POST", path+"/edit", remove).Code; got != 409 {
		t.Fatal("membership changed since", got)
	}
	state = decodeJSON[library.BulkState](t, h.do("POST", path, requests[path]))
	remove["seen"].(map[string]string)["revision"] = state.Groups[0].Revision
	if got := decodeJSON[library.BulkResult](t, h.do("POST", path+"/edit", remove)); got.Changed != 1 {
		t.Fatalf("%+v", got)
	}
	edit["items"] = append(items, library.SelectedWork{Kind: "book", ID: "nope"})
	if h.do("POST", path+"/edit", edit).Code != 404 {
		t.Fatal("missing work")
	}
	// Past the schema, so not through the conformance check.
	raw := func(body string) int {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+admin)
		rec := httptest.NewRecorder()
		h.srv.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	item := `{"kind":"book","id":"0123456789abcdef"}`
	for name, body := range map[string]string{
		"empty": `{"items":[]}`, "unknown": `{"items":[` + item + `],"x":1}`,
		"many": `{"items":[` + strings.Repeat(item+",", library.MaxBulkItems) + item + `]}`,
	} {
		if got := raw(body); got != 400 {
			t.Fatalf("%s: %d", name, got)
		}
	}
	if got := raw(`{"items":[` + strings.Repeat(item+",", library.MaxBulkItems-1) + item + `]}`); got != 200 {
		t.Fatal("full request", got)
	}
}

func TestGroupSelectionWithoutAdminToken(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(s *config.Settings) { s.APIToken = "" })
	h.auth = ""
	if h.do("POST", "/api/v1/group-selection", map[string]any{"items": []library.SelectedWork{{Kind: "book", ID: "x"}}}).Code != 403 {
		t.Fatal("open server allowed it")
	}
}
