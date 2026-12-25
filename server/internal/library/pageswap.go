package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
)

// EditIssue says why one book's unfinished edit cannot be cleaned up yet. It
// is shown to administrators and logged, so it never names a file or path.
type EditIssue string

func (e EditIssue) Error() string { return string(e) }

func (e EditIssue) Is(target error) bool { return target == ErrPageConflict }

const (
	issueRow    EditIssue = "本の記録が一覧にありません"
	issueConfig EditIssue = "置き場が設定にないか、ページ編集用ではありません"
	issueMount  EditIssue = "置き場のフォルダーを確認できません"
	issueFiles  EditIssue = "ファイルが編集の記録と合いません"
	issueIO     EditIssue = "ファイルを読み書きできません"
	issueTrash  EditIssue = "ゴミ箱に退避したファイルを片付けられません"
)

// BlockedEdits maps the ID of each book left as it was to the reason. Only
// these books are affected; any other error is a fault of the database.
type BlockedEdits map[string]EditIssue

func (b BlockedEdits) Error() string { return fmt.Sprintf("%d unfinished page edits", len(b)) }

// UnfinishedEdit is one book whose page edits stay off until it is cleaned up.
type UnfinishedEdit struct {
	BookID string    `json:"bookId"`
	Title  string    `json:"title"`
	Mount  string    `json:"mount"`
	Reason EditIssue `json:"reason"`
}

// UnfinishedEdits lists what is still recorded. An edit in progress has a
// record too, so callers must exclude edits while reading.
func (s *Store) UnfinishedEdits(ctx context.Context) ([]UnfinishedEdit, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT x.book,COALESCE(b.title,''),COALESCE(b.root,''),x.swap FROM (
 SELECT book,1 AS swap FROM page_swap UNION ALL
 SELECT DISTINCT book,0 FROM page_discard WHERE book NOT IN (SELECT book FROM page_swap)
) x LEFT JOIN books b ON b.id=x.book ORDER BY b.title,x.book`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UnfinishedEdit
	for rows.Next() {
		var e UnfinishedEdit
		var swap bool
		if err = rows.Scan(&e.BookID, &e.Title, &e.Mount, &swap); err != nil {
			return nil, err
		}
		if m, ok := s.Mount(e.Mount); ok {
			e.Mount = m.Name
		}
		e.Reason = issueTrash
		if swap {
			e.Reason = issueFiles
			if reason, ok := s.swapIssues.Load(e.BookID); ok {
				e.Reason = reason.(EditIssue)
			}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// The swap record is durable before the old name moves. The commit flag
// changes in the same transaction as pages, chapters, progress and undo.
// Books that cannot be cleaned up are left untouched and returned together as
// BlockedEdits, after every other book has been handled.
func (s *Store) RecoverPageSwaps(ctx context.Context) error {
	var raw string
	if err := s.DB.QueryRowContext(ctx, "SELECT json_group_array(book) FROM page_swap").Scan(&raw); err != nil {
		return err
	}
	var ids []string
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return err
	}
	blocked := BlockedEdits{}
	for _, id := range ids {
		err := s.recoverSwap(id)
		var issue EditIssue
		if errors.As(err, &issue) {
			blocked[id] = issue
		} else if err != nil {
			return err
		}
	}
	discards, err := s.recoverDiscards(ctx)
	if err != nil {
		return err
	}
	maps.Copy(blocked, discards)
	if len(blocked) > 0 {
		return blocked
	}
	return nil
}

func (s *Store) editDirectory(id string) (*os.Root, string, error) {
	var mount, rel, identity string
	err := s.DB.QueryRow(`SELECT b.root,b.rel_path,m.identity FROM visible_books b JOIN mount_identity m ON b.root=m.id WHERE b.id=?`, id).Scan(&mount, &rel, &identity)
	if err != nil {
		return nil, "", err
	}
	return s.openEdit(mount, rel, identity)
}

func (s *Store) openEdit(mount, rel, identity string) (*os.Root, string, error) {
	m, ok := s.Mount(mount)
	if !ok || !m.PageEdit || mount == RootLibrary {
		return nil, "", issueConfig
	}
	if !filepath.IsLocal(rel) || filepath.ToSlash(filepath.Clean(rel)) != rel {
		return nil, "", issueFiles
	}
	root, err := pageRoot(m.Path, false)
	if err != nil {
		return nil, "", issueMount
	}
	defer func() { _ = root.Close() }()
	actual, err := fsid.RootID(root)
	if err != nil || actual != identity {
		return nil, "", issueMount
	}
	parent := filepath.Dir(filepath.FromSlash(rel))
	for p := parent; p != "."; p = filepath.Dir(p) {
		st, err := root.Lstat(p)
		if err != nil || !st.IsDir() {
			return nil, "", issueFiles
		}
	}
	dir, err := root.OpenRoot(parent)
	return dir, filepath.Base(rel), err
}

func entryID(dir *os.Root, name string) (string, error) {
	f, id, err := pageFile(dir, name)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return id, f.Close()
}

// recoverSwap returns an EditIssue when only this book is affected.
func (s *Store) recoverSwap(id string) error {
	var witness, oldID, newID string
	var mount, rel, identity sql.NullString
	var committed bool
	// Read the row itself: a mount that is turned off can still be repaired.
	err := s.DB.QueryRow(`SELECT p.witness,p.old_id,p.new_id,p.committed,b.root,b.rel_path,m.identity FROM page_swap p
 LEFT JOIN books b ON b.id=p.book LEFT JOIN mount_identity m ON m.id=b.root WHERE p.book=?`, id).Scan(&witness, &oldID, &newID, &committed, &mount, &rel, &identity)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = s.settleSwap(mount, rel, identity, witness, oldID, newID, committed); err != nil {
		var issue EditIssue
		if !errors.As(err, &issue) {
			issue = issueIO
			if errors.Is(err, ErrPageConflict) {
				issue = issueFiles
			}
		}
		s.swapIssues.Store(id, issue)
		return issue
	}
	s.swapIssues.Delete(id)
	_, err = s.DB.Exec("DELETE FROM page_swap WHERE book=?", id)
	return err
}

// settleSwap only touches files, and only after their identities match.
func (s *Store) settleSwap(mount, rel, identity sql.NullString, witness, oldID, newID string, committed bool) error {
	if !rel.Valid {
		return issueRow
	}
	dir, name, err := s.openEdit(mount.String, rel.String, identity.String)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	// An interruption between Link and Remove leaves two names for the
	// new file. Only remove our own staging link, never an unrelated file.
	temp := strings.TrimSuffix(witness, ".old") + ".part"
	if !committed {
		stage, stageErr := dir.Lstat(temp)
		dst, dstErr := dir.Lstat(name)
		if stageErr == nil && dstErr == nil && stage.Mode().IsRegular() && dst.Mode().IsRegular() && os.SameFile(stage, dst) {
			f, e := dir.Open(temp)
			if e != nil {
				return e
			}
			actual, e := fsid.ID(f)
			_ = f.Close()
			if e != nil || actual != newID {
				return ErrPageConflict
			}
			if err = dir.Remove(temp); err != nil {
				return err
			}
		}
	}
	current, err := entryID(dir, name)
	if err != nil {
		return err
	}
	held, err := entryID(dir, witness)
	if err != nil {
		return err
	}
	if held != "" && held != oldID {
		return ErrPageConflict
	}
	if committed {
		if current != newID {
			return ErrPageConflict
		}
		if held != "" {
			if err = dir.Remove(witness); err != nil {
				return err
			}
		}
	} else if current != oldID {
		if held != oldID || (current != "" && current != newID) {
			return ErrPageConflict
		}
		if err = dir.Rename(witness, name); err != nil {
			return err
		}
	}
	return syncPublication(dir, "")
}
