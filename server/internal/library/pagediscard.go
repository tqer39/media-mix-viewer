package library

import (
	"context"
	"database/sql"
	"errors"
	"os"

	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
)

// Record the exact set confirmed by the administrator before moving any
// file. Later backups for the same book must never join an earlier purge.
func (s *Store) emptyTrash(dir *os.Root, id string) error {
	identity, err := fsid.RootID(dir)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(`INSERT INTO page_discard(token,book,digest,directory_id)
 SELECT token,book,before_hash,? FROM page_trash WHERE book=?`, identity, id)
	if err != nil {
		return err
	}
	return s.recoverDiscards(context.Background())
}

func (s *Store) recoverDiscards(ctx context.Context) error {
	for {
		var token, book, digest, identity string
		err := s.DB.QueryRowContext(ctx, "SELECT token,book,digest,directory_id FROM page_discard LIMIT 1").Scan(&token, &book, &digest, &identity)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err = removeDiscard(s.PageTrash, identity, token, digest); err != nil {
			return err
		}
		if err = s.finishDiscard(ctx, token, book); err != nil {
			return err
		}
	}
}

func (s *Store) finishDiscard(ctx context.Context, token, book string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.Exec("DELETE FROM page_trash WHERE book=? AND token=?", book, token); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM page_discard WHERE book=? AND token=?", book, token); err != nil {
		return err
	}
	return tx.Commit()
}

func removeDiscard(path, identity, token, digest string) error {
	dir, err := pageRoot(path, true)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	actual, err := fsid.RootID(dir)
	if err != nil || actual != identity {
		return ErrPageConflict
	}
	original := token + ".original"
	discard := original + ".discard"
	a, err := entryID(dir, original)
	if err != nil {
		return err
	}
	b, err := entryID(dir, discard)
	if err != nil {
		return err
	}
	if a != "" && b != "" {
		return ErrPageConflict
	}
	if a == "" && b == "" {
		// Unlink succeeded before a crash. Sync again before forgetting the intent.
		return syncPublication(dir, "")
	}
	if a != "" {
		if err = dir.Rename(original, discard); err != nil {
			return err
		}
		if err = syncPublication(dir, ""); err != nil {
			return err
		}
		b = a
	}
	f, id, err := pageFile(dir, discard)
	if err != nil {
		return err
	}
	sum, err := fileDigest(f)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if id != b || sum != digest {
		return ErrPageConflict
	}
	if err = dir.Remove(discard); err != nil {
		return err
	}
	return syncPublication(dir, "")
}
