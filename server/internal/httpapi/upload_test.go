package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
	"github.com/tqer39/media-mix-viewer/server/internal/owner"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

func TestUpload(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	const admin = "admin-test-0123456789"
	h := newHarness(t, func(s *config.Settings) {
		s.AdminToken = admin
		s.Mounts = []config.Mount{{ID: "extra", Name: "Other", Path: root, Writable: true}}
	})
	const url = "/api/v1/admin/mounts/extra/uploads"
	src := filepath.Join(t.TempDir(), "a.zip")
	testcbz.WriteEntries(t, src, []testcbz.Entry{{Name: "1.png", Data: testcbz.Image(t, "1.png", 30, 40)}})
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	start := func(name string, b []byte, status int) uploadResult {
		var hashes []string
		for i := 0; i < len(b); i += chunkSize {
			hashes = append(hashes, fmt.Sprintf("%x", sha256.Sum256(b[i:min(len(b), i+chunkSize)])))
		}
		r := h.do("POST", url, manifest{Name: name, Size: int64(len(b)), Hashes: hashes})
		if r.Code != status {
			t.Fatal(r.Code, r.Body)
		}
		if status == 200 {
			return decodeJSON[uploadResult](t, r)
		}
		return uploadResult{}
	}
	start("a.zip", data, 403)
	h.auth = admin
	start("a.zip", data, 403)
	if h.do("PUT", "/api/v1/admin/mounts/extra", map[string]bool{"enabled": true}).Code != 204 {
		t.Fatal("register")
	}
	if h.do("POST", "/api/v1/admin/mounts/library/uploads", manifest{Name: "a.zip", Size: 1, Hashes: []string{"invalid"}}).Code != 403 {
		t.Fatal("read-only root")
	}
	start("../a.zip", data, 400)
	other := h.srv.uploads.mount("other")
	other.mu.Lock()
	u := start("a.zip", data, 200)
	other.mu.Unlock()
	if !h.srv.scan.reservePublish() {
		t.Fatal("reserve")
	}
	if h.srv.scan.begin(h.srv.Now()) {
		t.Fatal("scan started during publish")
	}
	if h.do("GET", "/api/v1/scan", nil).Code != 200 {
		t.Fatal("snapshot during publish")
	}
	h.srv.scan.releasePublish()
	if start("a.zip", data, 200).ID != u.ID {
		t.Fatal("resume")
	}
	send := func(id string, offset int, b []byte, status int) *httptest.ResponseRecorder {
		r := httptest.NewRequest("PUT", fmt.Sprintf("%s/%s?offset=%d", url, id, offset), bytes.NewReader(b))
		r.Header.Set("Authorization", "Bearer "+admin)
		w := httptest.NewRecorder()
		h.h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatal(w.Code, w.Body)
		}
		return w
	}
	send(u.ID, 1, data, 409)
	send(u.ID, 0, make([]byte, len(data)), 400)
	if !h.srv.scan.begin(h.srv.Now()) {
		t.Fatal("scan busy")
	}
	send(u.ID, 0, data, 409)
	if st, e := os.Stat(filepath.Join(root, ".mmv-"+u.ID+".part")); e != nil || st.Size() != 0 {
		t.Fatal("wrote final chunk during scan")
	}
	h.srv.scan.end(h.srv.Now(), library.ScanResult{}, nil)
	done := decodeJSON[uploadResult](t, send(u.ID, 0, data, 200))
	if h.do("GET", "/api/v1/books/"+done.BookID, nil).Code != 200 {
		t.Fatal("not indexed")
	}
	// Metadata is computed before the import reports success.
	if b := decodeJSON[library.BookDetail](t, h.do("GET", "/api/v1/books/"+done.BookID, nil)); b.Meta == nil || b.Meta.TitleSource != "filename" {
		t.Fatalf("metadata not computed: %+v", b.Meta)
	}
	pending := start("pending.zip", data, 200)
	if result := start("a.zip", data, 200); result != done {
		t.Fatal("lost completion", result)
	}
	if h.do("DELETE", url+"/"+pending.ID, nil).Code != 204 {
		t.Fatal("cancel pending")
	}
	start("a.zip", append(bytes.Clone(data), 1), 409)
	var entriesForZip []testcbz.Entry
	page := testcbz.Image(t, "x.jpg", 1024, 1024)
	for i := 0; i*len(page) <= chunkSize; i++ {
		entriesForZip = append(entriesForZip, testcbz.Entry{Name: fmt.Sprintf("%d.jpg", i), Data: page})
	}
	testcbz.WriteEntries(t, src, entriesForZip)
	large, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	u = start("large.zip", large, 200)
	send(u.ID, 0, large[:chunkSize], 200)
	if next := start("large.zip", large, 200); next.ID != u.ID || next.Offset != chunkSize {
		t.Fatal(next)
	}
	large[0] ^= 1
	start("large.zip", large, 409)
	if _, err := h.srv.Store.DB.Exec("CREATE TRIGGER reject_upload BEFORE INSERT ON books BEGIN SELECT RAISE(ABORT,'retry'); END"); err != nil {
		t.Fatal(err)
	}
	send(u.ID, chunkSize, large[chunkSize:], 409)
	large[0] ^= 1
	if retry := start("large.zip", large, 200); retry.ID != u.ID || retry.Offset != chunkSize {
		t.Fatal("lost stage", retry)
	}
	if _, err := h.srv.Store.DB.Exec("DROP TRIGGER reject_upload"); err != nil {
		t.Fatal(err)
	}
	send(u.ID, chunkSize, large[chunkSize:], 200)
	// Neither a matching mount identity nor a staged replacement proves
	// that a previously indexed book is still present.
	u = start("next.zip", data, 200)
	away := t.TempDir()
	move := func(name string, from, to string) {
		t.Helper()
		if err := os.Rename(filepath.Join(from, name), filepath.Join(to, name)); err != nil {
			t.Fatal(err)
		}
	}
	move("a.cbz", root, away)
	move("large.cbz", root, away)
	send(u.ID, 0, data, 412)
	if _, err := os.Stat(filepath.Join(root, "next.cbz")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected publication", err)
	}
	var n int
	if err := h.srv.Store.DB.QueryRow("SELECT count(*) FROM books WHERE root='extra'").Scan(&n); err != nil || n != 2 {
		t.Fatal("catalogue changed", err, n)
	}
	if retry := start("next.zip", data, 200); retry.ID != u.ID {
		t.Fatal("lost stage", retry)
	}
	move("large.cbz", away, root)
	send(u.ID, 0, data, 200)
	move("a.cbz", away, root)
	for _, name := range []string{"../page.jpg", "page.txt", "bad.png"} {
		testcbz.WriteEntries(t, src, []testcbz.Entry{{Name: name, Data: []byte("fake")}})
		invalid, e := os.ReadFile(src)
		if e != nil {
			t.Fatal(e)
		}
		send(start("bad.zip", invalid, 200).ID, 0, invalid, 422)
	}
	bad := []byte("broken")
	send(start("bad.cbz", bad, 200).ID, 0, bad, 422)
	u = start("linked.zip", data, 200)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Link(filepath.Join(root, ".mmv-"+u.ID+".part"), alias); err != nil {
		t.Fatal(err)
	}
	send(u.ID, 0, data, 409)
	if st, err := os.Stat(alias); err != nil || st.Size() != 0 {
		t.Fatal("wrote through hard link")
	}
	if h.do("DELETE", url+"/"+u.ID, nil).Code != 204 {
		t.Fatal("cancel linked")
	}
	u = start("cancel.zip", data, 200)
	if h.do("DELETE", url+"/"+u.ID, nil).Code != 204 {
		t.Fatal("cancel")
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 4 || entries[0].Name() != owner.Name || entries[1].Name() != "a.cbz" {
		t.Fatal(entries)
	}
}

func TestUploadConfiguredAlias(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skip(err)
	}
	const admin = "admin-test-0123456789"
	h := newHarness(t, func(s *config.Settings) {
		s.AdminToken = admin
		s.Mounts = []config.Mount{{ID: "alias", Name: "Alias", Path: alias, Writable: true}}
	})
	h.auth = admin
	const url = "/api/v1/admin/mounts/alias"
	if h.do("PUT", url, map[string]bool{"enabled": true}).Code != 204 {
		t.Fatal("register alias")
	}
	in := manifest{Name: "demo.zip", Size: 1, Hashes: []string{fmt.Sprintf("%x", sha256.Sum256([]byte{1}))}}
	if h.do("POST", url+"/uploads", in).Code != 200 {
		t.Fatal("alias unavailable")
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), alias); err != nil {
		t.Fatal(err)
	}
	if h.do("POST", url+"/uploads", in).Code != 409 {
		t.Fatal("accepted changed mount")
	}
}

func TestCloseUploadsWaitsForWorker(t *testing.T) {
	t.Parallel()
	s := &Server{}
	root := t.TempDir()
	dir, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	file, err := dir.OpenFile("test.part", os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	a := s.uploads.mount("test")
	a.active = &transfer{dir: dir, file: file, part: "test.part"}
	a.mu.Lock()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err = s.CloseUploads(ctx)
	a.mu.Unlock()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("shutdown reported success with a worker active", err)
	}
	if err = s.CloseUploads(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(root, "test.part")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stage not cleaned up")
	}
}
