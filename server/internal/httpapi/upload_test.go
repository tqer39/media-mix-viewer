package httpapi

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

func TestUpload(t *testing.T) {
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
	u := start("a.zip", data, 200)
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
	done := decodeJSON[uploadResult](t, send(u.ID, 0, data, 200))
	if h.do("GET", "/api/v1/books/"+done.BookID, nil).Code != 200 {
		t.Fatal("not indexed")
	}
	start("a.zip", data, 409)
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
	send(u.ID, chunkSize, large[chunkSize:], 200)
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
	if len(entries) != 2 || entries[0].Name() != "a.cbz" {
		t.Fatal(entries)
	}
}
