package httpapi

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
	"github.com/tqer39/media-mix-viewer/server/internal/owner"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

const (
	ownerURL   = "/api/v1/admin/library-owner"
	ownerAdmin = "admin-dummy-0123456789"
)

type ownerFixture struct {
	*harness
	edit, imports, book string
}

func newOwnerFixture(t *testing.T) *ownerFixture {
	t.Helper()
	f := &ownerFixture{edit: t.TempDir(), imports: t.TempDir(), book: library.ID("book", "page-edit", "dummy.cbz")}
	testcbz.Write(t, filepath.Join(f.edit, "dummy.cbz"), testcbz.Mixed())
	f.harness = newHarness(t, func(s *config.Settings) {
		s.AdminToken = ownerAdmin
		var err error
		if s.PageTrash, err = os.MkdirTemp(t.TempDir(), "private"); err != nil {
			t.Fatal(err)
		}
		s.Mounts = []config.Mount{{ID: "page-edit", Name: "Dummy", PageEdit: true, Path: f.edit}, {ID: "extra", Name: "Other", Path: f.imports, Writable: true}}
	})
	f.srv.Store.PageTrash = f.srv.Settings.PageTrash
	f.auth = ownerAdmin
	for _, id := range []string{"page-edit", "extra"} {
		if r := f.do("PUT", "/api/v1/admin/mounts/"+id, map[string]bool{"enabled": true}); r.Code != 204 {
			t.Fatal(r.Code)
		}
	}
	f.srv.scanMount(t.Context(), "", false)
	return f
}

// takenBy makes both places belong to another database.
func (f *ownerFixture) takenBy(number string) {
	f.t.Helper()
	for _, place := range []string{f.edit, f.imports} {
		dir, err := os.OpenRoot(place)
		if err != nil {
			f.t.Fatal(err)
		}
		if err = dir.Remove(owner.Name); err == nil {
			err = owner.Create(dir, owner.Tag{ID: owner.ID{File: number, Born: "1.1"}, Since: f.srv.Now()})
		}
		_ = dir.Close()
		if err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *ownerFixture) report() library.OwnerReport {
	f.t.Helper()
	return decodeJSON[library.OwnerReport](f.t, f.do("GET", ownerURL, nil))
}

func TestLibraryOwner(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	if r := f.report(); r.State != "ok" || len(r.Places) != 2 || r.Places[0].State != library.PlaceOwn || r.Token != "" {
		t.Fatalf("%+v", r)
	}
	if r := f.do("POST", ownerURL, map[string]string{"token": "x"}); r.Code != http.StatusConflict {
		t.Fatal("took over its own books", r.Code)
	}
	f.takenBy("1")
	// The import of this database stopped after its link was made.
	stage := filepath.Join(f.imports, ".mmv-x.part")
	testcbz.Write(t, stage, testcbz.Mixed())
	if err := os.Link(stage, filepath.Join(f.imports, "x.cbz")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.Store.DB.Exec("INSERT INTO pending_publications(root,directory_id,file_id,part,target) VALUES('extra',?,?,'.mmv-x.part','x.cbz')",
		identity(t, f.imports), identity(t, stage)); err != nil {
		t.Fatal(err)
	}

	r := f.report()
	if r.State != "stopped" || r.Token == "" || r.Mismatched == nil || r.UnknownTrash == nil || r.LastChanged == nil {
		t.Fatalf("%+v", r)
	}
	d := decodeJSON[library.BookDetail](t, f.do("GET", "/api/v1/books/"+f.book, nil))
	if d.PageEdit != nil || d.PageEditBlocked != library.EditOwner || !strings.Contains(d.PageEditReason, "別の DB") {
		t.Fatalf("%+v", d)
	}
	edit := func() (int, string) {
		res := f.do("POST", "/api/v1/admin/books/"+f.book+"/pages", library.PageAction{Action: "delete", Version: "x", First: 0, Last: 0})
		return res.Code, res.Body.String()
	}
	if code, text := edit(); code != http.StatusConflict || !strings.Contains(text, d.PageEditReason) {
		t.Fatal(code, text)
	}
	data := []byte("dummy")
	up := manifest{Name: "a.zip", Size: int64(len(data)), Hashes: []string{strings.Repeat("0", 64)}}
	if res := f.do("POST", recoveryURL, up); res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), "別の DB") {
		t.Fatal(res.Code, res.Body)
	}
	if entries, err := os.ReadDir(f.imports); err != nil || len(entries) != 3 {
		t.Fatal(entries, err)
	}

	f.auth = token
	for _, res := range []int{f.do("GET", ownerURL, nil).Code, f.do("POST", ownerURL, map[string]string{"token": r.Token}).Code} {
		if res != http.StatusForbidden {
			t.Fatal("a viewer may look or decide", res)
		}
	}
	if d := decodeJSON[library.BookDetail](t, f.do("GET", "/api/v1/books/"+f.book, nil)); d.PageEditBlocked != "" {
		t.Error("viewer saw the reason")
	}
	f.auth = ownerAdmin

	if res := f.do("POST", ownerURL, map[string]string{"token": ""}); res.Code != http.StatusBadRequest {
		t.Fatal(res.Code)
	}
	if !f.srv.scan.begin(f.srv.Now()) {
		t.Fatal("scan busy")
	}
	if res := f.do("POST", ownerURL, map[string]string{"token": r.Token}); res.Code != http.StatusConflict {
		t.Fatal("took over during a scan", res.Code)
	}
	f.srv.scan.end(f.srv.Now(), library.ScanResult{}, nil)
	f.takenBy("2") // after the screen was opened
	if res := f.do("POST", ownerURL, map[string]string{"token": r.Token}); res.Code != http.StatusConflict {
		t.Fatal("took over what was not shown", res.Code)
	}
	if res := f.do("POST", ownerURL, map[string]string{"token": f.report().Token}); res.Code != http.StatusNoContent {
		t.Fatal(res.Code, res.Body)
	}
	if r := f.report(); r.State != "ok" || r.Places[1].State != library.PlaceOwn {
		t.Fatalf("%+v", r)
	}
	if entries, err := os.ReadDir(f.imports); err != nil || len(entries) != 1 {
		t.Fatal("the interrupted import was not cleared up", entries, err)
	}
	if d := decodeJSON[library.BookDetail](t, f.do("GET", "/api/v1/books/"+f.book, nil)); d.PageEdit == nil || d.PageEditBlocked != "" {
		t.Fatalf("%+v", d)
	}
}

// A transfer that began before the place changed hands may only be cancelled.
func TestUploadStopsWhenThePlaceChangesHands(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	data := zipBytes(t)
	u := (&recoveryFixture{f.harness, f.imports}).begin("a.zip", data, 200)
	f.takenBy("1")
	before, err := os.ReadFile(filepath.Join(f.imports, ".mmv-"+u.ID+".part"))
	if err != nil {
		t.Fatal(err)
	}
	(&recoveryFixture{f.harness, f.imports}).put(u.ID, data, 409)
	after, err := os.ReadFile(filepath.Join(f.imports, ".mmv-"+u.ID+".part"))
	if err != nil || len(after) != len(before) {
		t.Fatal("wrote", len(after), err)
	}
	if res := f.do("DELETE", fmt.Sprintf("%s/%s", recoveryURL, u.ID), nil); res.Code != 204 {
		t.Fatal(res.Code)
	}
	if entries, err := os.ReadDir(f.imports); err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
}

// Nobody has to open the administrator's page or restart to see that it is over.
func TestBookFollowsTheRepairedTag(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	path := filepath.Join(f.edit, owner.Name)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.report()
	book := func() library.BookDetail {
		return decodeJSON[library.BookDetail](t, f.do("GET", "/api/v1/books/"+f.book, nil))
	}
	if d := book(); d.PageEdit != nil || d.PageEditBlocked != library.EditOwner {
		t.Fatalf("%+v", d)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if d := book(); d.PageEdit == nil || d.PageEditBlocked != "" {
		t.Fatalf("%+v", d)
	}
}

func identity(t *testing.T, path string) string {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	id, err := fsid.ID(file)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func zipBytes(t *testing.T) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a.zip")
	testcbz.WriteEntries(t, path, []testcbz.Entry{{Name: "1.png", Data: testcbz.Image(t, "1.png", 9, 12)}})
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
