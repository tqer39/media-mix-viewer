package library

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
)

// Persist intent before linking. The book transaction removes this row
// atomically with registration. No SQLite lock spans filesystem operations.
func (s *Store) recordPublication(ctx context.Context, dir *os.Root, id, part, target string, file *os.File) error {
	rootID, err := fsid.RootID(dir)
	if err != nil {
		return err
	}
	fileID, err := fsid.ID(file)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, "INSERT INTO pending_publications(root,directory_id,file_id,part,target) VALUES (?,?,?,?,?)", id, rootID, fileID, part, target)
	return err
}

// ClearPublication only acknowledges cleanup for the particular staging name.
func (s *Store) ClearPublication(ctx context.Context, dir *os.Root, id, part string) error {
	if err := syncPublication(dir, part); err != nil {
		return err
	}
	return s.clearIntent(ctx, id, part)
}

func (s *Store) clearIntent(ctx context.Context, id, part string) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM pending_publications WHERE root=? AND part=?", id, part)
	return err
}

// RecoverPublication runs before walking a mount or starting a new upload.
// A missing or changed mount must never cause cleanup on another volume.
func (s *Store) RecoverPublication(ctx context.Context, m config.Mount) error {
	var rootID, fileID, part, target string
	var registered bool
	err := s.DB.QueryRowContext(ctx, `SELECT directory_id,file_id,part,target,
 EXISTS(SELECT 1 FROM books WHERE root=p.root AND rel_path=p.target)
 FROM pending_publications p WHERE root=?`, m.ID).Scan(&rootID, &fileID, &part, &target, &registered)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !m.CanImport() || !strings.HasPrefix(part, ".mmv-") || !strings.HasSuffix(part, ".part") ||
		!strings.HasSuffix(target, ".cbz") || strings.ContainsAny(part+target, "/\\:") ||
		!filepath.IsLocal(part) || !filepath.IsLocal(target) {
		return ErrUnavailable
	}
	if _, err = s.allowImport(ctx, m.ID); err != nil {
		return err
	}
	dir, err := os.OpenRoot(m.Path)
	if err != nil {
		return ErrUnavailable
	}
	defer func() { _ = dir.Close() }()
	if actual, e := fsid.RootID(dir); e != nil || actual != rootID {
		return ErrUnavailable
	}
	stage, err := dir.Lstat(part)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return ErrUnavailable
	}
	if stage != nil {
		if !stage.Mode().IsRegular() {
			return ErrUnavailable
		}
		f, e := dir.Open(part)
		if e != nil {
			return ErrUnavailable
		}
		actual, e := fsid.ID(f)
		_ = f.Close()
		if e != nil || actual != fileID {
			return ErrUnavailable
		}
	}
	if !registered {
		final, e := dir.Lstat(target)
		if e == nil {
			if stage == nil {
				// Cleanup may have removed the stage before clearing intent.
				// Never unlink a target without the original staging witness.
				if !final.Mode().IsRegular() {
					return ErrUnavailable
				}
				f, err := dir.Open(target)
				if err != nil {
					return ErrUnavailable
				}
				actual, err := fsid.ID(f)
				_ = f.Close()
				if err != nil || actual == fileID {
					return ErrUnavailable
				}
			} else if os.SameFile(stage, final) {
				if err := dir.Remove(target); err != nil {
					return ErrUnavailable
				}
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return ErrUnavailable
		}
	}
	if stage != nil {
		// Persist any target unlink before dropping its staging witness.
		if err := syncPublication(dir, part); err != nil {
			return err
		}
		if err := dir.Remove(part); err != nil {
			return ErrUnavailable
		}
	}
	if err := syncPublication(dir, ""); err != nil {
		return err
	}
	return s.clearIntent(ctx, m.ID, part)
}
