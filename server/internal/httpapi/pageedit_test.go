package httpapi

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

func TestPageEditPermissionsAndVersion(t *testing.T) {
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
	first := detail()
	if first.PageEdit == nil {
		t.Fatal("admin cannot edit")
	}
	in := library.PageAction{Action: "delete", Version: first.PageEdit.Version, First: 1, Last: 2}
	h.auth = token
	for _, op := range []string{"delete", "restore", "empty"} {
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
	in.Action = "restore"
	in.Version = updated.PageRevision
	if h.do("POST", path, in).Code != 204 || detail().PageCount != 5 {
		t.Fatal("restore")
	}
}
