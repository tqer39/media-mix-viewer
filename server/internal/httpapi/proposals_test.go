package httpapi

import (
	"reflect"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

func TestProposalWorkflow(t *testing.T) {
	t.Parallel()
	const admin = "admin-fixture-0123456789"
	h := newHarness(t, func(s *config.Settings) { s.AdminToken = admin })
	books := decodeJSON[[]library.BookSummary](t, h.do("GET", "/api/v1/books", nil))
	id := books[0].ID
	base := "/api/v1/works/" + id + "/metadata-"
	review := "/api/v1/admin/works/" + id + "/metadata-proposals"
	if h.do("GET", review, nil).Code != 403 {
		t.Fatal("viewer read private review")
	}
	const targets = "/api/v1/admin/metadata-targets"
	if h.do("GET", targets, nil).Code != 403 {
		t.Fatal("viewer listed targets")
	}
	h.auth = admin
	db := h.srv.Store.DB
	if _, err := db.Exec(`INSERT INTO work_fanza(work_id,number) VALUES (?1,'d_000001'),(?2,'d_000002'),(?2,'d_000003')`, id, books[1].ID); err != nil {
		t.Fatal(err)
	}
	page := decodeJSON[library.TargetPage](t, h.do("GET", targets+"?limit=1", nil))
	if len(page.Items) != 1 || page.Items[0].WorkID != id || !page.Items[0].SingleNumber || !page.More {
		t.Fatal(page)
	}
	if _, err := db.Exec(`INSERT INTO library_groups(id,kind,name) VALUES('held','tag','Example');
 INSERT INTO group_members(group_id,book_id,origin) VALUES('held',?1,'auto');
 INSERT INTO tag_field_review(group_id,book_id,role,reason) VALUES('held',?1,'unknown','no_evidence')`, id); err != nil {
		t.Fatal(err)
	}
	list := func() library.ProposalReview { return decodeJSON[library.ProposalReview](t, h.do("GET", review, nil)) }
	r := list()
	authorGrant := decodeJSON[map[string]string](t, h.do("POST", base+"grant", map[string]any{"terms": []string{"Example"}, "fields": []string{"author"}, "version": r.Version}))
	h.auth = authorGrant["token"]
	if h.do("GET", "/api/v1/works/"+books[1].ID+"/metadata-agent", nil).Code != 403 {
		t.Fatal("author grant accessed another volume")
	}
	got := decodeJSON[map[string]any](t, h.do("GET", base+"agent", nil))
	want := map[string]any{"terms": []any{"Example"}, "fields": []any{"author"}, "remaining": []any{"author"}, "version": r.Version}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected author grant response: %v", got)
	}
	h.auth = admin
	grant := decodeJSON[map[string]string](t, h.do("POST", base+"grant", map[string]any{"terms": []string{"Example"}, "fields": []string{"author", "genre", "circle"}, "version": r.Version}))
	if h.do("GET", base+"agent", nil).Code != 403 {
		t.Fatal("admin used agent route")
	}
	h.auth = grant["token"]
	if h.do("GET", review, nil).Code != 401 || h.do("GET", "/api/v1/works/"+books[1].ID+"/metadata-agent", nil).Code != 403 {
		t.Fatal("grant escaped scope")
	}
	if h.do("GET", base+"agent", nil).Code != 200 {
		t.Fatal("grant rejected")
	}
	submit := func(field, url string) int {
		return h.do("POST", base+"agent", map[string]any{"field": field, "value": "Example", "url": url, "reason": "Volume and edition match", "observedAt": h.srv.Now().Format(time.RFC3339), "version": r.Version}).Code
	}
	if submit("author", "https://localhost/info") != 400 || submit("author", "https://example.org/item") != 204 || submit("genre", "https://example.org/item") != 204 {
		t.Fatal("validation")
	}
	if h.do("GET", targets, nil).Code != 401 {
		t.Fatal("grant listed library")
	}
	remaining := decodeJSON[struct {
		Remaining []string
	}](t, h.do("GET", base+"agent", nil))
	if len(remaining.Remaining) != 1 || remaining.Remaining[0] != "circle" {
		t.Fatal(remaining)
	}
	h.auth = admin
	// Simulate a row saved before strict hostname validation. It must still
	// survive GET and allow rejection, without authorizing adoption.
	for _, raw := range []string{"https://example：bad.org/item", "https://example.org/%", "https://example.org/%zz"} {
		if _, err := db.Exec("UPDATE metadata_proposals SET url=? WHERE field='genre'", raw); err != nil {
			t.Fatal(err)
		}
		for _, item := range list().Items {
			if item.EvidenceValid != (item.Field == "author") {
				t.Fatalf("wrong evidence verdict for %q", item.URL)
			}
		}
	}
	current := list()
	if len(current.Held) != 1 || len(current.Items) != 2 {
		t.Fatal(current)
	}
	for _, p := range current.Items {
		if p.Field == "genre" {
			if h.do("POST", review+"/"+p.ID+"/accept", map[string]string{"version": current.Version}).Code != 400 {
				t.Fatal("invalid legacy evidence accepted")
			}
			if h.do("POST", review+"/"+p.ID+"/reject", map[string]string{"version": current.Version}).Code != 204 {
				t.Fatal("reject")
			}
			h.auth = grant["token"]
			if submit("genre", "https://example.org/new") != 409 {
				t.Fatal("repeated rejection")
			}
			h.auth = admin
		}
	}
	current = list()
	path := review + "/" + current.Items[0].ID + "/accept"
	if h.do("POST", path, map[string]string{"version": current.Version, "groupId": "other"}).Code != 409 {
		t.Fatal("unrelated group")
	}
	if h.do("POST", path, map[string]string{"version": current.Version, "groupId": "held"}).Code != 204 {
		t.Fatal("accept")
	}
	m := decodeJSON[library.WorkMeta](t, h.do("GET", base[:len(base)-1], nil))
	if len(m.Authors) != 1 || m.Authors[0].Name != "Example" || len(list().Held) != 0 {
		t.Fatal(m)
	}
	h.srv.Now = func() time.Time { return time.Date(2026, 1, 2, 4, 0, 0, 0, time.UTC) }
	h.auth = grant["token"]
	if h.do("GET", base+"agent", nil).Code != 403 {
		t.Fatal("expired grant")
	}
	h.auth = admin
	scope := map[string]any{"terms": []string{"Example"}, "fields": []string{"content"}, "version": list().Version}
	// An explicitly detached content tag is protected by the suppression.
	if h.do("POST", base+"grant", scope).Code != 409 {
		t.Fatal("suppression ignored")
	}
	scope["fields"] = []string{"circle"}
	fresh := decodeJSON[map[string]string](t, h.do("POST", base+"grant", scope))
	if h.do("DELETE", base+"grant", nil).Code != 204 {
		t.Fatal("revoke")
	}
	h.auth = fresh["token"]
	if h.do("GET", base+"agent", nil).Code != 403 {
		t.Fatal("revoked grant")
	}
}
