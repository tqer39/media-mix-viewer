package library

import (
	"context"
	"database/sql"
	"errors"
	"os"

	"modernc.org/sqlite"

	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
)

type discardTarget struct {
	token, book, digest, directory, file string
	unlinking                            bool
}

// Missing identity records (including backups from an older build) must
// fail closed. Never infer ownership from a matching name or digest.
func discardTargets(rows *sql.Rows) ([]discardTarget, error) {
	defer rows.Close()
	var targets []discardTarget
	for rows.Next() {
		var d discardTarget
		if err := rows.Scan(&d.token, &d.book, &d.digest, &d.directory, &d.file, &d.unlinking); err != nil {
			return nil, err
		}
		targets = append(targets, d)
	}
	return targets, rows.Err()
}

func (d discardTarget) verify(dir *os.Root, name string) error {
	f, id, err := pageFile(dir, name)
	if err != nil {
		return err
	}
	sum, err := fileDigest(f)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if id != d.file || sum != d.digest {
		return ErrPageConflict
	}
	return nil
}

// Only the durable unlink phase permits both names to be absent. An
// interrupted rename may leave either name, but never both.
func (d discardTarget) locate(dir *os.Root, recovering bool) (string, error) {
	identity, err := fsid.RootID(dir)
	if err != nil || identity != d.directory {
		return "", ErrPageConflict
	}
	original := d.token + ".original"
	discard := original + ".discard"
	a, err := entryID(dir, original)
	if err != nil {
		return "", err
	}
	b, err := entryID(dir, discard)
	if err != nil {
		return "", err
	}
	switch {
	case a == d.file && b == "" && !d.unlinking:
		return original, d.verify(dir, original)
	case recovering && a == "" && b == d.file:
		return discard, d.verify(dir, discard)
	case recovering && d.unlinking && a == "" && b == "":
		return "", nil
	default:
		return "", ErrPageConflict
	}
}

// Validate the entire confirmed set before persisting any deletion intent.
func (s *Store) emptyTrash(dir *os.Root, id, version string) error {
	rows, err := s.DB.Query(`SELECT t.token,t.book,t.before_hash,b.directory_id,b.file_id,b.unlinking
 FROM page_trash t LEFT JOIN page_backup b ON b.token=t.token WHERE t.book=? ORDER BY t.seq`, id)
	if err != nil {
		return err
	}
	targets, err := discardTargets(rows)
	if err != nil || len(targets) == 0 {
		return ErrPageConflict
	}
	for _, d := range targets {
		if _, err = d.locate(dir, false); err != nil {
			return err
		}
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, d := range targets {
		if _, err = tx.Exec("INSERT INTO page_discard(token,book,digest,directory_id) VALUES(?,?,?,?)", d.token, id, d.digest, d.directory); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("INSERT OR REPLACE INTO page_empty(book,version,done) VALUES(?,?,0)", id, version); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return s.finishDiscards(context.Background(), id)
}

// finishDiscards reports only what concerns the given book.
func (s *Store) finishDiscards(ctx context.Context, id string) error {
	blocked, err := s.recoverDiscards(ctx)
	if issue, ok := blocked[id]; ok {
		return issue
	}
	return err
}

// recoverDiscards leaves every backup of a book in place if any of them is in
// doubt, or while the swap that would replace them is still unfinished. The trash
// has no tag: the one of the place the book is in stands for its backups too.
func (s *Store) recoverDiscards(ctx context.Context) (BlockedEdits, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT d.token,d.book,d.digest,d.directory_id,COALESCE(b.file_id,''),COALESCE(b.unlinking,0)
 FROM page_discard d LEFT JOIN page_backup b ON b.token=d.token AND b.directory_id=d.directory_id
 WHERE d.book NOT IN (SELECT book FROM page_swap)`)
	if err != nil {
		return nil, err
	}
	targets, err := discardTargets(rows)
	if err != nil || len(targets) == 0 {
		return nil, err
	}
	blocked := BlockedEdits{}
	dir, err := pageRoot(s.PageTrash, true)
	if err != nil {
		for _, d := range targets {
			blocked[d.book] = issueTrash
			s.editIssues.Store(d.book, issueTrash)
		}
		return blocked, nil
	}
	defer func() { _ = dir.Close() }()
	claims := map[string]writeClaim{}
	for _, d := range targets {
		if _, asked := claims[d.book]; !asked {
			claim, err := s.allowBook(ctx, d.book)
			var issue EditIssue
			if errors.As(err, &issue) {
				blocked[d.book] = issue
			} else if err != nil {
				return nil, err
			}
			claims[d.book] = claim
		}
		if _, ok := blocked[d.book]; ok {
			continue
		}
		name, err := d.locate(dir, true)
		if err != nil {
			blocked[d.book] = issueTrash
		} else if name != "" {
			if err = s.confirmRestored(d); isDatabaseFault(err) {
				return nil, err
			} else if err != nil {
				blocked[d.book] = issueOf(err)
			}
		}
	}
	for _, d := range targets {
		if _, ok := blocked[d.book]; ok {
			continue
		}
		if err = s.recheck(ctx, claims[d.book]); err == nil {
			err = s.removeDiscard(ctx, dir, d)
		}
		if err != nil {
			if isDatabaseFault(err) {
				return nil, err
			}
			blocked[d.book] = issueTrash
			if ownerIssue(err) {
				blocked[d.book] = issueOf(err)
			}
		}
	}
	for _, d := range targets {
		if issue, ok := blocked[d.book]; ok {
			s.editIssues.Store(d.book, issue)
		} else {
			s.editIssues.Delete(d.book)
		}
	}
	return blocked, ctx.Err()
}

func isDatabaseFault(err error) bool {
	var fault *sqlite.Error
	return errors.As(err, &fault)
}

// confirmRestored checks that the book itself still holds what the backup
// does. Backups the user chose to delete keep their page_trash row until they
// are gone, and need no such check.
func (s *Store) confirmRestored(d discardTarget) error {
	var mount, rel, identity sql.NullString
	err := s.DB.QueryRow(`SELECT b.root,b.rel_path,m.identity FROM page_discard d
 LEFT JOIN books b ON b.id=d.book LEFT JOIN mount_identity m ON m.id=b.root
 WHERE d.token=? AND d.token NOT IN (SELECT token FROM page_trash)`, d.token).Scan(&mount, &rel, &identity)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !rel.Valid {
		return issueRow
	}
	dir, name, err := s.openEdit(mount.String, rel.String, identity.String)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	return checkContent(dir, name, d.digest)
}

func (s *Store) removeDiscard(ctx context.Context, dir *os.Root, d discardTarget) error {
	name, err := d.locate(dir, true)
	if err != nil {
		return err
	}
	discard := d.token + ".original.discard"
	if name != "" {
		if name != discard {
			if err = dir.Rename(name, discard); err != nil {
				return err
			}
			if err = syncPublication(dir, ""); err != nil {
				return err
			}
			if err = d.verify(dir, discard); err != nil {
				return err
			}
		}
		if _, err = s.DB.ExecContext(ctx, "UPDATE page_backup SET unlinking=1 WHERE token=?", d.token); err != nil {
			return err
		}
		if actual, e := entryID(dir, discard); e != nil || actual != d.file {
			return ErrPageConflict
		}
		if err = dir.Remove(discard); err != nil {
			return err
		}
	}
	if err = syncPublication(dir, ""); err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []string{"DELETE FROM page_trash WHERE token=?", "DELETE FROM page_discard WHERE token=?", "DELETE FROM page_backup WHERE token=?"} {
		if _, err = tx.Exec(q, d.token); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("UPDATE page_empty SET done=1 WHERE book=?1 AND NOT EXISTS(SELECT 1 FROM page_discard WHERE book=?1)", d.book); err != nil {
		return err
	}
	return tx.Commit()
}
