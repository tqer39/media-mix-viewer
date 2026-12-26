package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

func (s *Server) libraryOwner(w http.ResponseWriter, r *http.Request) {
	if !s.admin(r) {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	report, err := s.Store.OwnerReport(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, report)
}

// takeOverLibrary is the only way to rewrite a tag of another database.
func (s *Server) takeOverLibrary(w http.ResponseWriter, r *http.Request) {
	if !s.admin(r) {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Token == "" {
		writeError(w, http.StatusBadRequest, "token is required")
		return
	}
	trash, err := s.Store.TrashOwner(r.Context())
	tags := false
	if err == nil {
		tags, err = s.takeOverTags(r.Context(), in.Token, trash)
	}
	if err == nil {
		// Nothing waits for this one: the mover may be slow.
		if err = s.Store.ClaimTrash(r.Context(), trash); tags {
			err = nil // the screen reads the state again, and tells what is left
		}
	}
	var issue library.EditIssue
	var kept library.TrashKeptError
	switch {
	case errors.Is(err, errScanning):
		writeError(w, http.StatusConflict, "scan running")
	case errors.As(err, &issue):
		writeError(w, http.StatusConflict, issue.Text)
	case errors.As(err, &kept):
		writeError(w, http.StatusConflict, kept.Text)
	case errors.Is(err, library.ErrOwnerChanged), errors.Is(err, library.ErrPageConflict):
		writeError(w, http.StatusConflict, "library tags changed")
	case err != nil:
		s.fail(w, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

var errScanning = errors.New("scan running")

// takeOverTags tells whether there were tags to rewrite.
func (s *Server) takeOverTags(ctx context.Context, token string, trash *library.OwnerTrash) (bool, error) {
	// The same order as a page edit: what waited is finished right away.
	if !s.scan.reservePublish() {
		return false, errScanning
	}
	defer s.scan.releasePublish()
	s.pageGate.Lock()
	defer s.pageGate.Unlock()
	tags, err := s.Store.TakeOver(ctx, token, trash)
	if tags && err == nil {
		s.recoverUploads(context.WithoutCancel(ctx))
	}
	return tags, err
}

// How often the mover hears that this server is at work, and how soon it does after it
// did not answer. It takes a server for gone after two minutes, so that one lost
// greeting must not leave a longer gap.
var (
	greetEvery = time.Minute
	greetAgain = 10 * time.Second
	greetLimit = 10 * time.Second // for comparing the tags first
)

// GreetMover blocks until ctx ends.
func (s *Server) GreetMover(ctx context.Context) {
	var before library.TrashState
	for {
		begun := time.Now()
		t := s.Store.Greet(ctx, greetLimit)
		if ctx.Err() != nil {
			return
		}
		if t.State != before {
			s.Log.Info("trash for the library", "state", t.State)
			before = t.State
			s.trash.ask() // it answers again, or says something else than before
		}
		next := greetEvery - time.Since(begun)
		if t.State == library.TrashStopped {
			next = greetAgain
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(next):
		}
	}
}

// recoverUploads completes interrupted imports. What is in use now recovers by
// itself with the next upload or scan.
func (s *Server) recoverUploads(ctx context.Context) {
	for _, m := range s.Store.Extra {
		if !m.CanImport() {
			continue
		}
		a := s.uploads.mount(m.ID)
		if !a.mu.TryLock() {
			continue
		}
		if a.active == nil {
			if release, ok := fsid.TryReserve("scan:" + m.Path); ok {
				if err := s.Store.RecoverPublication(ctx, m); err != nil {
					s.Log.Warn("import unfinished", "mount", m.ID, "err", err)
				}
				release()
			}
		}
		a.mu.Unlock()
	}
}
