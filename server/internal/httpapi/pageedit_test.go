package httpapi

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

func TestPageEditPermissionsAndVersion(t *testing.T) {
	t.Parallel()
	const admin = "admin-dummy-0123456789"
	root := t.TempDir()
	testcbz.Write(t, filepath.Join(root, "dummy.cbz"), testcbz.Mixed())
	h := newHarness(t, func(s *config.Settings) {
		s.AdminToken = admin
		var err error
		s.PageTrash, err = os.MkdirTemp(t.TempDir(), "private")
		if err != nil {
			t.Fatal(err)
		}
		s.Mounts = []config.Mount{{ID: "page-edit", Name: "Dummy", PageEdit: true, Path: root}}
	})
	if err := h.srv.Store.Register(t.Context(), "page-edit", true); err != nil {
		t.Fatal(err)
	}
	h.srv.scanMount(t.Context(), "page-edit", false)
	id := library.ID("book", "page-edit", "dummy.cbz")
	book := "/api/v1/books/" + id
	path := "/api/v1/admin/books/" + id + "/pages"
	detail := func() library.BookDetail { return decodeJSON[library.BookDetail](t, h.do("GET", book, nil)) }
	if detail().PageEdit != nil {
		t.Fatal("viewer saw edit controls")
	}
	h.auth = admin
	save := func(path, revision, method, body string) int {
		req := httptest.NewRequest(method, book+path+revision, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+admin)
		rec := httptest.NewRecorder()
		h.h.ServeHTTP(rec, req)
		return rec.Code
	}
	progress := `{"page":2,"completed":false}`
	if code := save("/progress", "", "PUT", progress); code != 200 {
		t.Fatalf("unmodified: %d", code)
	}
	first := detail()
	if first.PageEdit == nil {
		t.Fatal("admin cannot edit")
	}
	in := library.PageAction{Action: "delete", Version: first.PageEdit.Version, First: 1, Last: 2}
	h.auth = token
	for _, op := range []string{"delete", "deleteSelected", "restore", "empty"} {
		denied := in
		denied.Action = op
		if h.do("POST", path, denied).Code != http.StatusForbidden {
			t.Fatal(op)
		}
	}
	h.auth = admin
	if h.do("POST", path, in).Code != 204 || h.do("POST", path, in).Code != 409 {
		t.Fatal("version")
	}
	updated := detail()
	if updated.PageRevision == first.PageRevision || updated.PageCount != 3 {
		t.Fatal(updated)
	}
	checkWrites := func(d library.BookDetail, old string) {
		t.Helper()
		for _, q := range []string{"", "?pageRevision=" + old} {
			for _, v := range []struct{ path, method, body string }{
				{"/progress", "PUT", progress},
				{"/settings", "PUT", `{"shift":true,"singlePages":[1]}`},
				{"/segments", "POST", `{"title":"late","startPage":0,"endPage":1}`},
				{"/segments/stale", "DELETE", ""},
			} {
				if code := save(v.path, q, v.method, v.body); code != 409 {
					t.Errorf("%s %s got %d", v.path, q, code)
				}
			}
		}
		if code := save("/progress", "?pageRevision="+d.PageRevision, "PUT", progress); code != 200 {
			t.Fatalf("current: %d", code)
		}
	}
	checkWrites(updated, first.PageRevision)
	in.Action = "restore"
	in.Version = updated.PageEdit.Version
	if h.do("POST", path, in).Code != 204 || detail().PageCount != 5 {
		t.Fatal("restore")
	}
	restored := detail()
	checkWrites(restored, updated.PageRevision)
	in.Action = "deleteSelected"
	in.Pages = []int{1, 3}
	in.Last = 3
	in.Version = restored.PageEdit.Version
	if h.do("POST", path, in).Code != 204 {
		t.Fatal("second delete")
	}
	latest := detail()
	if latest.PageCount != 3 || latest.PageEdit.Depth != 1 {
		t.Fatal("selected pages were not deleted together")
	}
	in.Pages = nil
	in.Action = "empty"
	in.Version = latest.PageEdit.Version
	for attempt := range 2 {
		if code := h.do("POST", path, in).Code; code != 204 {
			t.Fatalf("empty attempt %d: %d", attempt+1, code)
		}
	}
	emptied := detail()
	if emptied.PageRevision != latest.PageRevision || emptied.PageEdit.Depth != 0 {
		t.Fatal("empty changed generation")
	}
	checkWrites(emptied, restored.PageRevision)
	if code := save("/settings", "?pageRevision="+emptied.PageRevision, "PUT", `{"shift":true,"singlePages":[1]}`); code != 204 {
		t.Fatal("current settings", code)
	}
	if code := save("/segments", "?pageRevision="+emptied.PageRevision, "POST", `{"title":"current","startPage":0,"endPage":1}`); code != 201 {
		t.Fatal("current chapter", code)
	}
}

func TestUnfinishedPageEditIsExplained(t *testing.T) {
	t.Parallel()
	const admin = "admin-dummy-0123456789"
	root := t.TempDir()
	testcbz.Write(t, filepath.Join(root, "dummy.cbz"), testcbz.Mixed())
	h := newHarness(t, func(s *config.Settings) {
		s.AdminToken = admin
		var err error
		s.PageTrash, err = os.MkdirTemp(t.TempDir(), "private")
		if err != nil {
			t.Fatal(err)
		}
		s.Mounts = []config.Mount{{ID: "page-edit", Name: "Dummy", PageEdit: true, Path: root}}
	})
	if err := h.srv.Store.Register(t.Context(), "page-edit", true); err != nil {
		t.Fatal(err)
	}
	h.srv.scanMount(t.Context(), "page-edit", false)
	id := library.ID("book", "page-edit", "dummy.cbz")
	// The file that is there is neither of the recorded ones.
	if _, err := h.srv.Store.DB.Exec("INSERT INTO page_swap VALUES(?,'w.old','x','y',0)", id); err != nil {
		t.Fatal(err)
	}
	detail := func() library.BookDetail {
		return decodeJSON[library.BookDetail](t, h.do("GET", "/api/v1/books/"+id, nil))
	}
	if d := detail(); d.PageEditBlocked != "" || d.PageEditReason != "" {
		t.Error("viewer saw the reason")
	}
	h.auth = admin
	d := detail()
	if d.PageEdit != nil || d.PageEditBlocked != "unfinished" || d.PageEditReason == "" {
		t.Fatalf("edit %v, blocked %q, reason %q", d.PageEdit, d.PageEditBlocked, d.PageEditReason)
	}
	res := h.do("POST", "/api/v1/admin/books/"+id+"/pages", library.PageAction{Action: "delete", Version: "v", First: 0, Last: 0})
	if res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), d.PageEditReason) {
		t.Fatal(res.Code, res.Body)
	}
}

func TestReadOnlyPlaceIsExplained(t *testing.T) {
	t.Parallel()
	const admin = "admin-dummy-0123456789"
	places := map[string]config.Mount{}
	for _, m := range []config.Mount{
		{ID: "old", Name: "Old"},
		{ID: "imports", Name: "Imports", Kind: "manga", Writable: true},
		{ID: "page-edit", Name: "Editable", PageEdit: true},
	} {
		m.Path = t.TempDir()
		testcbz.Write(t, filepath.Join(m.Path, "dummy.cbz"), testcbz.Mixed())
		places[m.ID] = m
	}
	for _, trash := range []bool{true, false} {
		h := newHarness(t, func(s *config.Settings) {
			s.AdminToken = admin
			if trash {
				var err error
				if s.PageTrash, err = os.MkdirTemp(t.TempDir(), "private"); err != nil {
					t.Fatal(err)
				}
			}
			for _, m := range places {
				s.Mounts = append(s.Mounts, m)
			}
		})
		for id := range places {
			if err := h.srv.Store.Register(t.Context(), id, true); err != nil {
				t.Fatal(err)
			}
			h.srv.scanMount(t.Context(), id, false)
		}
		for id := range places {
			want := ""
			if trash && id == "old" {
				want = library.EditReadOnly
			}
			url := "/api/v1/books/" + library.ID("book", id, "dummy.cbz")
			h.auth = admin
			d := decodeJSON[library.BookDetail](t, h.do("GET", url, nil))
			if d.PageEditBlocked != want || d.PageEditReason != "" || (d.PageEdit != nil) != (trash && id == "page-edit") {
				t.Errorf("trash %v, %s: edit %v, blocked %q", trash, id, d.PageEdit, d.PageEditBlocked)
			}
			h.auth = token
			if d := decodeJSON[library.BookDetail](t, h.do("GET", url, nil)); d.PageEditBlocked != "" {
				t.Errorf("a viewer sees %q", d.PageEditBlocked)
			}
		}
	}
}
