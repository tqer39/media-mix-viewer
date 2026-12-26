package library

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/fsid"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
)

func (s *Store) Mounts() []config.Mount {
	return append([]config.Mount{{ID: RootLibrary, Name: "ライブラリ", Path: s.Root}}, s.Extra...)
}

func (s *Store) Mount(id string) (config.Mount, bool) {
	for _, m := range s.Mounts() {
		if m.ID == id {
			return m, true
		}
	}
	return config.Mount{}, false
}

// ScanRoots continues with healthy mounts even if one cannot be read.
func (s *Store) ScanRoots(ctx context.Context, only string, log *slog.Logger, progress func(ScanResult), rebaseline bool) (ScanResult, error) {
	var total ScanResult
	var errs []error
	if err := s.CheckOwner(ctx); err != nil {
		return total, err
	}
	issues := config.ValidateMounts(ctx, s.Mounts())
	for _, m := range s.Mounts() {
		if only != "" && only != m.ID {
			continue
		}
		if ctx.Err() != nil {
			return total, ctx.Err()
		}
		enabled, err := s.Enabled(ctx, m.ID)
		if err != nil {
			return total, err
		}
		if !enabled {
			continue
		}
		if issue := issues[m.ID]; issue != nil {
			errs = append(errs, fmt.Errorf("mount %s: %w: %w", m.ID, ErrUnavailable, issue), s.setLinkAvailability(ctx, m.ID, false))
			continue
		}
		base := total
		result, err := fsid.Bounded(ctx, "scan:"+m.Path, 2*time.Minute, progress, func(scanCtx context.Context, pulse func(ScanResult)) (ScanResult, error) {
			if m.Kind == "audio" || m.Kind == "video" {
				return s.scanPlayback(scanCtx, m, pulse, base, rebaseline && only == m.ID)
			}
			// Reading goes on where another database has the books.
			if err := s.RecoverPublication(scanCtx, m); ownerIssue(err) {
				log.Warn("unfinished import left as it is", "mount", m.ID, "reason", err)
			} else if err != nil {
				return base, err
			}
			return scanRoot(scanCtx, s.DB, m.ID, m.Path, log.With("mount", m.ID), pulse, base, rebaseline && only == m.ID)
		})
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			err = fmt.Errorf("%w: %w", ErrUnavailable, err)
		} else {
			total = result
		}
		available := err == nil || errors.Is(err, errIncompleteOnline)
		if available || errors.Is(err, ErrUnavailable) || errors.Is(err, ErrReplacement) {
			err = errors.Join(err, s.setLinkAvailability(ctx, m.ID, available))
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("mount %s: %w", m.ID, err))
		}
	}
	return total, errors.Join(errs...)
}

// ConfigureMounts refreshes the allowlist without losing registration decisions.
// The original library is always enabled. New entries require explicit registration.
func (s *Store) ConfigureMounts() error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.Exec(`UPDATE mounts SET configured=0 WHERE id<>?`, RootLibrary); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM media_kinds"); err != nil {
		return err
	}
	for _, m := range s.Extra {
		if m.Kind == "audio" || m.Kind == "video" {
			if _, err = tx.Exec("INSERT INTO media_kinds VALUES(?,?)", m.ID, m.Kind); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(`INSERT INTO mounts VALUES (?,1,0) ON CONFLICT(id) DO UPDATE SET configured=1`, m.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) Enabled(ctx context.Context, id string) (bool, error) {
	var enabled bool
	err := s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM mounts WHERE id=? AND configured AND enabled)`, id).Scan(&enabled)
	return enabled, err
}

func (s *Store) Register(ctx context.Context, id string, enabled bool) error {
	if _, ok := s.Mount(id); !ok || id == RootLibrary {
		return ErrNotFound
	}
	if enabled {
		if err := config.ValidateMounts(ctx, s.Mounts())[id]; err != nil {
			return fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		if m, _ := s.Mount(id); m.CanImport() || m.PageEdit {
			dir, err := os.OpenRoot(m.Path)
			if err != nil {
				return ErrUnavailable
			}
			defer func() { _ = dir.Close() }()
			identity, err := fsid.RootID(dir)
			if err != nil {
				return ErrUnavailable
			}
			if _, err = s.DB.ExecContext(ctx, `INSERT INTO mount_identity(id,identity) SELECT ?,? WHERE NOT EXISTS (SELECT 1 FROM books WHERE root=?)
 ON CONFLICT(id) DO UPDATE SET identity=excluded.identity`, id, identity, id); err != nil {
				return err
			}
		}
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE mounts SET enabled=? WHERE id=? AND configured`, enabled, id)
	return err
}
