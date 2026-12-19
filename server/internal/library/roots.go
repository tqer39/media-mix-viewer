package library

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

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
		total, err = scanRoot(ctx, s.DB, m.ID, m.Path, log.With("mount", m.ID), progress, total, rebaseline && only == m.ID)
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
	for _, m := range s.Extra {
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
	_, err := s.DB.ExecContext(ctx, `UPDATE mounts SET enabled=? WHERE id=? AND configured`, enabled, id)
	return err
}
