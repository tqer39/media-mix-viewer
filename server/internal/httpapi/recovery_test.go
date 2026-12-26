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
	"runtime"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
	"github.com/tqer39/media-mix-viewer/server/internal/owner"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

const recoveryMount = "/api/v1/admin/mounts/extra"
const recoveryURL = recoveryMount + "/uploads"

type recoveryFixture struct {
	*harness
	root string
}

func newRecoveryFixture(t *testing.T) *recoveryFixture {
	root := t.TempDir()
	const admin = "upload-admin-0123456789"
	h := newHarness(t, func(s *config.Settings) {
		s.AdminToken = admin
		s.Mounts = []config.Mount{{ID: "extra", Name: "Other", Path: root, Writable: true}}
	})
	h.auth = admin
	if r := h.do("PUT", recoveryMount, map[string]bool{"enabled": true}); r.Code != 204 {
		t.Fatal(r.Code)
	}
	return &recoveryFixture{h, root}
}
func (f *recoveryFixture) begin(name string, data []byte, status int) uploadResult {
	f.t.Helper()
	r := f.do("POST", recoveryURL, manifest{Name: name, Size: int64(len(data)), Hashes: []string{fmt.Sprintf("%x", sha256.Sum256(data))}})
	if r.Code != status {
		f.t.Fatal(r.Code, r.Body)
	}
	if status != 200 {
		return uploadResult{}
	}
	return decodeJSON[uploadResult](f.t, r)
}
func (f *recoveryFixture) put(id string, data []byte, status int) uploadResult {
	f.t.Helper()
	req := httptest.NewRequest("PUT", recoveryURL+"/"+id+"?offset=0", bytes.NewReader(data))
	req.Header.Set("Authorization", "Bearer "+f.auth)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	if w.Code != status {
		f.t.Fatal(w.Code, w.Body)
	}
	if status != 200 {
		return uploadResult{}
	}
	return decodeJSON[uploadResult](f.t, w)
}
func TestMissingBookPathReserved(t *testing.T) {
	t.Parallel()
	f := newRecoveryFixture(t)
	archive := func(width int) []byte {
		p := filepath.Join(t.TempDir(), "test.zip")
		testcbz.WriteEntries(t, p, []testcbz.Entry{{Name: "p.png", Data: testcbz.Image(t, "p.png", width, 30)}})
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	old, next := archive(20), archive(40)
	a := f.put(f.begin("a.zip", old, 200).ID, old, 200)
	f.put(f.begin("b.zip", old, 200).ID, old, 200)
	store := f.srv.Store
	if err := store.SaveProgress(t.Context(), a.BookID, 0, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(f.root, "a.cbz"), filepath.Join(t.TempDir(), "a.cbz")); err != nil {
		t.Fatal(err)
	}
	f.begin("a.zip", next, 409)
	// A scan can also register the target between POST and the last PUT.
	u := f.begin("c.zip", next, 200)
	if _, err := store.DB.Exec("UPDATE books SET rel_path='c.cbz' WHERE id=?", a.BookID); err != nil {
		t.Fatal(err)
	}
	f.put(u.ID, next, 409)
	if _, err := os.Stat(filepath.Join(f.root, "c.cbz")); !os.IsNotExist(err) {
		t.Fatal("published reserved path")
	}
	var width int
	var complete bool
	if err := store.DB.QueryRow("SELECT width,completed FROM pages JOIN progress USING(book_id) WHERE book_id=?", a.BookID).Scan(&width, &complete); err != nil || width != 20 || !complete {
		t.Fatal(err, width, complete)
	}
	if _, err := store.DB.Exec("UPDATE books SET rel_path='a.cbz' WHERE id=?", a.BookID); err != nil {
		t.Fatal(err)
	}
	if f.begin("c.zip", next, 200).ID != u.ID {
		t.Fatal("lost retry")
	}
	f.put(u.ID, next, 200)
}
func TestExpiredBeforeTimer(t *testing.T) {
	t.Parallel()
	f := newRecoveryFixture(t)
	data := []byte("test")
	expire := func() {
		a := f.srv.uploads.mount("extra")
		a.mu.Lock()
		defer a.mu.Unlock()
		a.active.timer.Stop()
		a.active.expires = time.Now().Add(-time.Minute)
	}
	u := f.begin("a.zip", data, 200)
	expire()
	next := f.begin("a.zip", data, 200)
	if next.ID == u.ID {
		t.Fatal("expired session revived")
	}
	expire()
	f.put(next.ID, data, 404)
	if parts, err := os.ReadDir(f.root); err != nil || len(parts) != 1 || parts[0].Name() != owner.Name {
		t.Fatal("expired stage retained", parts, err)
	}
}
func TestLockedStageRetry(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "windows" {
		t.Skip("Windows open handles prevent removal")
	}
	for _, op := range []string{"delete", "unregister", "expiry"} {
		t.Run(op, func(t *testing.T) {
			f := newRecoveryFixture(t)
			data := []byte("test")
			u := f.begin("a.zip", data, 200)
			path := filepath.Join(f.root, ".mmv-"+u.ID+".part")
			lock, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = lock.Close() })
			attempt := func() int {
				switch op {
				case "unregister":
					return f.do("PUT", recoveryMount, map[string]bool{"enabled": false}).Code
				case "expiry":
					return f.do("POST", recoveryURL, manifest{Name: "b.zip", Size: 4, Hashes: []string{fmt.Sprintf("%x", sha256.Sum256(data))}}).Code
				default:
					return f.do("DELETE", recoveryURL+"/"+u.ID, nil).Code
				}
			}
			a := f.srv.uploads.mount("extra")
			if op == "expiry" {
				a.mu.Lock()
				a.active.timer.Stop()
				a.active.expires = time.Now().Add(-time.Minute)
				a.mu.Unlock()
			}
			if code := attempt(); code != 503 {
				t.Fatalf("cleanup returned %d", code)
			}
			a.mu.Lock()
			retained := a.active != nil && a.active.ID == u.ID && a.active.cleanup
			a.mu.Unlock()
			if !retained {
				t.Fatal("cleanup state lost")
			}
			if op == "delete" {
				f.put(u.ID, data, 503)
			}
			if err := lock.Close(); err != nil {
				t.Fatal(err)
			}
			if op == "expiry" {
				a.mu.Lock()
				a.schedule(a.active, time.Millisecond)
				a.mu.Unlock()
				deadline := time.Now().Add(hang)
				for {
					a.mu.Lock()
					removed := a.active == nil
					a.mu.Unlock()
					if removed {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("timer did not retry cleanup")
					}
					time.Sleep(5 * time.Millisecond)
				}
			}
			if code := attempt(); (op == "expiry" && code != 200) || (op != "expiry" && code != 204) {
				t.Fatal(code)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("stage remains", err)
			}
		})
	}
}

func TestPendingRollback(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"resume", "cancel", "replacement", "locked"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "locked" && runtime.GOOS != "windows" {
				t.Skip("Windows sharing violation")
			}
			f := newRecoveryFixture(t)
			data := []byte("staged")
			u := f.begin("pending.zip", data, 200)
			a := f.srv.uploads.mount("extra")
			target := filepath.Join(f.root, "pending.cbz")
			// Reproduce the two names left by an unsuccessful index and unlink.
			if err := os.Link(filepath.Join(f.root, ".mmv-"+u.ID+".part"), target); err != nil {
				t.Fatal(err)
			}
			if !f.srv.scan.reservePublish() {
				t.Fatal("reserve")
			}
			a.mu.Lock()
			a.active.rollback = &f.srv.scan
			a.mu.Unlock()
			if mode == "locked" {
				lock, err := os.Open(target)
				if err != nil {
					t.Fatal(err)
				}
				f.begin("pending.zip", data, 503)
				if a.active.file != nil {
					t.Fatal("writer still held while rollback pending")
				}
				if err = lock.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "replacement" {
				if err := os.Rename(target, filepath.Join(t.TempDir(), "moved")); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(target, []byte("unrelated"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "resume" || mode == "locked" {
				if retry := f.begin("pending.zip", data, 200); retry.ID != u.ID {
					t.Fatal("lost retry")
				}
				if a.active.file == nil || !a.active.intact() {
					t.Fatal("writer not restored")
				}
			}
			if r := f.do("DELETE", recoveryURL+"/"+u.ID, nil); r.Code != 204 {
				t.Fatal(r.Code)
			}
			if mode == "replacement" {
				if got, err := os.ReadFile(target); err != nil || string(got) != "unrelated" {
					t.Fatal("removed unrelated file", err)
				}
			} else if _, err := os.Stat(target); !os.IsNotExist(err) {
				t.Fatal("orphan target", err)
			}
			if !f.srv.scan.begin(time.Now()) {
				t.Fatal("scan reservation retained")
			}
		})
	}
}

func TestPublishedUploadCannotBeCancelled(t *testing.T) {
	t.Parallel()
	for _, locked := range []bool{false, true} {
		t.Run(fmt.Sprintf("locked=%v", locked), func(t *testing.T) {
			if locked && runtime.GOOS != "windows" {
				t.Skip("Windows sharing violation")
			}
			f := newRecoveryFixture(t)
			src := filepath.Join(t.TempDir(), "demo.zip")
			testcbz.WriteEntries(t, src, []testcbz.Entry{{Name: "1.png", Data: testcbz.Image(t, "1.png", 20, 30)}})
			data, err := os.ReadFile(src)
			if err != nil {
				t.Fatal(err)
			}
			u := f.begin("demo.zip", data, 200)
			part := filepath.Join(f.root, ".mmv-"+u.ID+".part")
			var lock *os.File
			if locked {
				lock, err = os.Open(part)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = lock.Close() }()
			}
			done := f.put(u.ID, data, 200)
			if done.BookID == "" {
				t.Fatal("missing book")
			}
			if locked {
				if _, err := os.Stat(part); err != nil {
					t.Fatal("expected pending cleanup", err)
				}
			}
			// The client lost the final response. Recovery must not depend on unlinking the part.
			if got := f.begin("demo.zip", data, 200); got != done {
				t.Fatal("lost receipt", got)
			}
			rejectCancel := func() {
				t.Helper()
				r := f.do("DELETE", recoveryURL+"/"+u.ID, nil)
				if r.Code != 409 || decodeJSON[uploadResult](t, r) != done {
					t.Fatal(r.Code, r.Body)
				}
			}
			if locked {
				rejectCancel()
				if err = lock.Close(); err != nil {
					t.Fatal(err)
				}
			}
			rejectCancel()
			if _, err := os.Stat(part); !os.IsNotExist(err) {
				t.Fatal("stage not cleaned", err)
			}
			if got := f.begin("demo.zip", data, 200); got != done {
				t.Fatal("lost book", got)
			}
			next := f.begin("next.zip", data, 200)
			rejectCancel()
			if r := f.do("DELETE", recoveryURL+"/"+next.ID, nil); r.Code != 204 {
				t.Fatal("unfinished cancel", r.Code)
			}
			if r := f.do("GET", "/api/v1/books/"+done.BookID, nil); r.Code != 200 {
				t.Fatal("book inaccessible", r.Code)
			}
			if b, err := os.ReadFile(filepath.Join(f.root, "demo.cbz")); err != nil || !bytes.Equal(data, b) {
				t.Fatal("book changed", err)
			}
		})
	}
}

func TestCaseAndStaleReceipt(t *testing.T) {
	t.Parallel()
	for _, op := range []string{"post", "delete", "case"} {
		t.Run(op, func(t *testing.T) {
			f := newRecoveryFixture(t)
			src := filepath.Join(t.TempDir(), "image.zip")
			testcbz.WriteEntries(t, src, []testcbz.Entry{{Name: "1.png", Data: testcbz.Image(t, "1.png", 9, 12)}})
			data, err := os.ReadFile(src)
			if err != nil {
				t.Fatal(err)
			}
			done := f.put(f.begin("Book.zip", data, 200).ID, data, 200)
			f.put(f.begin("other.zip", data, 200).ID, data, 200)
			_, caseErr := os.Stat(filepath.Join(f.root, "book.cbz"))
			original := filepath.Join(f.root, "Book.cbz")
			away := filepath.Join(t.TempDir(), "away.cbz")
			if err := os.Rename(original, away); err != nil {
				t.Fatal(err)
			}
			if op == "case" {
				if caseErr == nil {
					f.begin("book.zip", data, 409)
				} else if os.IsNotExist(caseErr) {
					f.begin("book.zip", data, 200)
				} else {
					t.Fatal(caseErr)
				}
				return
			}
			// Reproduce the post-scan catalogue without walking any filesystem.
			if _, err := f.srv.Store.DB.Exec("DELETE FROM books WHERE id=?", done.BookID); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(away, original); err != nil {
				t.Fatal(err)
			}
			if op == "delete" {
				if r := f.do("DELETE", recoveryURL+"/"+done.ID, nil); r.Code != 404 {
					t.Fatal(r.Code, r.Body)
				}
			} else {
				f.begin("Book.zip", data, 409)
			}
			a := f.srv.uploads.mount("extra")
			a.mu.Lock()
			defer a.mu.Unlock()
			if _, ok := a.completed["Book.cbz"]; ok {
				t.Fatal("retained stale receipt")
			}
		})
	}
}

func TestRecoverBeforeCapacityCheck(t *testing.T) {
	t.Parallel()
	f := newRecoveryFixture(t)
	db := f.srv.Store.DB
	// Simulate a crash after unlinking both names but before clearing intent.
	if _, err := db.Exec(`INSERT INTO pending_publications(root,directory_id,file_id,part,target)
 SELECT id,identity,'gone','.mmv-gone.part','gone.cbz' FROM mount_identity WHERE id='extra'`); err != nil {
		t.Fatal(err)
	}
	// Exercise the internal capacity guard without filling the test volume.
	r := f.srv.processUpload(t.Context(), config.Mount{ID: "extra", Path: f.root, Writable: true}, "POST", "", manifest{Name: "next.zip", Size: 1 << 62}, nil, 0)
	if r.status != 507 {
		t.Fatal(r.status)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM pending_publications").Scan(&count); err != nil || count != 0 {
		t.Fatalf("pending after capacity check: %d, %v", count, err)
	}
}

func TestScanWorkerRetainsPublicationSlot(t *testing.T) {
	t.Parallel()
	for _, final := range []bool{false, true} {
		t.Run(fmt.Sprintf("final=%v", final), func(t *testing.T) {
			f := newRecoveryFixture(t)
			src := filepath.Join(t.TempDir(), "demo.zip")
			testcbz.WriteEntries(t, src, []testcbz.Entry{{Name: "1.png", Data: testcbz.Image(t, "1.png", 20, 30)}})
			data, err := os.ReadFile(src)
			if err != nil {
				t.Fatal(err)
			}
			var u uploadResult
			if final {
				u = f.begin("demo.zip", data, 200)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			release := make(chan struct{})
			defer close(release)
			// The caller has left, but the scan worker is still inside a filesystem call.
			_, err = fsid.Bounded(ctx, "scan:"+f.root, time.Minute, nil, func(context.Context, func(struct{})) (struct{}, error) {
				cancel()
				<-release
				return struct{}{}, nil
			})
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if final {
				f.put(u.ID, data, 409)
			} else {
				f.begin("demo.zip", data, 409)
			}
		})
	}
}
