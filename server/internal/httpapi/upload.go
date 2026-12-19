package httpapi

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

const chunkSize = 4 << 20

type manifest struct {
	Name   string   `json:"name"`
	Size   int64    `json:"size"`
	Hashes []string `json:"hashes"`
}
type uploadResult struct {
	ID     string `json:"id"`
	Offset int64  `json:"offset"`
	BookID string `json:"bookId,omitempty"`
}
type uploadState struct {
	mu     sync.Mutex
	active map[string]*transfer
}
type transfer struct {
	manifest
	uploadResult
	dir          *os.Root
	file         *os.File
	part, target string
	timer        *time.Timer
	expires      time.Time
}

func (m manifest) target() string {
	ext := filepath.Ext(m.Name)
	stem := strings.TrimSuffix(m.Name, ext)
	if !strings.EqualFold(ext, ".cbz") && !strings.EqualFold(ext, ".zip") {
		return ""
	}
	if len(m.Name) > 200 || strings.Trim(stem, " .") == "" || strings.HasPrefix(stem, ".") || !filepath.IsLocal(m.Name) ||
		strings.ContainsAny(m.Name, "/\\:<>\"|?*") || strings.IndexFunc(m.Name, func(r rune) bool { return r < 32 }) >= 0 {
		return ""
	}
	if m.Size <= 0 {
		return ""
	}
	if m.Size > 224<<20 || int64(len(m.Hashes)) != (m.Size+chunkSize-1)/chunkSize {
		return ""
	}
	for _, h := range m.Hashes {
		if b, err := hex.DecodeString(h); err != nil || len(b) != 32 || strings.ToLower(h) != h {
			return ""
		}
	}
	return stem + ".cbz"
}

// CloseUploads removes incomplete files on orderly shutdown.
func (s *Server) CloseUploads() {
	a := &s.uploads
	a.mu.Lock()
	defer a.mu.Unlock()
	for id := range a.active {
		a.discard(id)
	}
}

func (u *transfer) verified() bool {
	buf := make([]byte, chunkSize)
	for i, want := range u.Hashes {
		offset := int64(i) * chunkSize
		data := buf[:min(chunkSize, u.Size-offset)]
		if _, err := u.file.ReadAt(data, offset); err != nil {
			return false
		}
		h := sha256.Sum256(data)
		if hex.EncodeToString(h[:]) != want {
			return false
		}
	}
	return true
}

func (u *transfer) intact() bool {
	a, err := u.file.Stat()
	if err != nil {
		return false
	}
	b, err := u.dir.Lstat(u.part)
	return err == nil && b.Mode().IsRegular() && os.SameFile(a, b)
}
func (a *uploadState) discard(id string) {
	u := a.active[id]
	delete(a.active, id)
	if u.timer != nil {
		u.timer.Stop()
	}
	same := u.intact()
	_ = u.file.Close()
	if same {
		_ = u.dir.Remove(u.part)
	}
	_ = u.dir.Close()
}
func (a *uploadState) touch(id string, u *transfer) {
	u.expires = time.Now().Add(24 * time.Hour)
	if u.timer != nil {
		u.timer.Stop()
	}
	u.timer = time.AfterFunc(24*time.Hour, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.active[id] == u && !time.Now().Before(u.expires) {
			a.discard(id)
		}
	})
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("mountId")
	m, ok := s.Store.Mount(id)
	if !s.admin(r) || !ok || !m.Writable {
		writeError(w, 403, "forbidden")
		return
	}
	var in manifest
	var data []byte
	var offset int64
	var err error
	switch r.Method {
	case "POST":
		data, err = io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
		if err != nil || json.Unmarshal(data, &in) != nil || in.target() == "" {
			writeError(w, 400, "invalid manifest")
			return
		}
	case "PUT":
		offset, err = strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
		if err != nil || offset < 0 {
			writeError(w, 400, "invalid offset")
			return
		}
		data, err = io.ReadAll(http.MaxBytesReader(w, r.Body, chunkSize))
		if err != nil {
			writeError(w, 400, "invalid chunk")
			return
		}
	}
	a := &s.uploads
	a.mu.Lock()
	defer a.mu.Unlock()
	ctx := r.Context()
	if enabled, err := s.Store.Enabled(ctx, id); err != nil || !enabled {
		writeError(w, 403, "not registered")
		return
	}
	u := a.active[id]
	if r.Method != "POST" && (u == nil || u.ID != r.PathValue("uploadId")) {
		writeError(w, 404, "unknown upload")
		return
	}
	if r.Method == "DELETE" {
		a.discard(id)
		w.WriteHeader(204)
		return
	}
	path, err := filepath.EvalSymlinks(m.Path)
	if err != nil || filepath.Clean(m.Path) != path {
		writeError(w, 409, "invalid mount")
		return
	}
	dir, err := os.OpenRoot(path)
	if err != nil {
		writeError(w, 409, "offline")
		return
	}
	keep := false
	defer func() {
		if !keep {
			_ = dir.Close()
		}
	}()
	actual, err := fsid.RootID(dir)
	var expected string
	if err != nil || s.Store.DB.QueryRowContext(ctx, "SELECT identity FROM mount_identity WHERE id=?", id).Scan(&expected) != nil || actual != expected {
		writeError(w, 409, "mount changed")
		return
	}
	if u != nil {
		original, err := fsid.RootID(u.dir)
		if err != nil || original != actual || !u.intact() || !fsid.SingleLink(u.file) {
			writeError(w, 409, "staging changed")
			return
		}
		if r.Method == "POST" && (in.Name != u.Name || in.Size != u.Size || !slices.Equal(in.Hashes, u.Hashes)) {
			writeError(w, 409, "another upload active")
			return
		}
	}
	remaining := in.Size
	if u != nil {
		remaining = u.Size - u.Offset
	}
	if free := freeBytes(path); free == nil || *free < uint64(remaining)+(16<<20) {
		writeError(w, 507, "insufficient storage")
		return
	}
	if u == nil {
		if _, err := dir.Lstat(in.target()); !errors.Is(err, os.ErrNotExist) {
			writeError(w, 409, "name exists")
			return
		}
		key := rand.Text()
		part := ".mmv-" + key + ".part"
		file, err := dir.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if err != nil {
			writeError(w, 507, "cannot stage")
			return
		}
		keep = true
		u = &transfer{manifest: in, uploadResult: uploadResult{ID: key}, part: part, target: in.target(), dir: dir, file: file}
		if a.active == nil {
			a.active = map[string]*transfer{}
		}
		a.active[id] = u
	}
	a.touch(id, u)
	if r.Method == "POST" {
		writeJSON(w, u.uploadResult)
		return
	}
	if offset != u.Offset {
		writeError(w, 409, "offset mismatch")
		return
	}
	hash := sha256.Sum256(data)
	if int64(len(data)) != min(remaining, chunkSize) || hex.EncodeToString(hash[:]) != u.Hashes[offset/chunkSize] {
		writeError(w, 400, "chunk mismatch")
		return
	}
	if _, err = u.file.WriteAt(data, offset); err != nil {
		writeError(w, 507, "write failed")
		return
	}
	if int64(len(data)) == remaining {
		s.scan.mu.Lock()
		defer s.scan.mu.Unlock()
		if s.scan.running {
			writeError(w, 409, "scan busy")
			return
		}
		defer a.discard(id)
		if u.file.Sync() != nil || !u.intact() || !fsid.SingleLink(u.file) || !u.verified() {
			writeError(w, 507, "staging failed")
			return
		}
		if err = s.Store.Publish(ctx, dir, id, u.part, u.target, u.file, u.Size); err != nil {
			if errors.Is(err, library.ErrInvalidArchive) {
				writeError(w, 422, "invalid archive")
			} else {
				writeError(w, 409, "cannot publish")
			}
			return
		}
		u.BookID = library.ID("book", id, u.target)
	}
	u.Offset += int64(len(data))
	writeJSON(w, u.uploadResult)
}
