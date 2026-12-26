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

// EditIssue says why one book's unfinished edit cannot be cleaned up yet. Kind
// is for programs. Text is shown to administrators and logged, so it never
// names a file or path.
type EditIssue struct{ Kind, Text string }

func (e EditIssue) Error() string { return e.Text }

func (e EditIssue) Is(target error) bool { return target == ErrPageConflict }

var (
	issueRow     = EditIssue{"row", "本の記録が一覧にありません"}
	issueConfig  = EditIssue{"config", "置き場が設定にないか、ページ編集用ではありません"}
	issueMount   = EditIssue{"mount", "置き場のフォルダーを確認できません"}
	issueFiles   = EditIssue{"files", "ファイルが編集の記録と合いません"}
	issueContent = EditIssue{"content", "ファイルの中身が編集の記録と合いません"}
	issueIO      = EditIssue{"io", "ファイルを読み書きできません"}
	issueTrash   = EditIssue{"trash", "ゴミ箱に退避したファイルを片付けられません"}
	issueLeft    = EditIssue{"left", "置き場の印は直りましたが、途中だった編集の片付けが残っています。サーバーを再起動するか、別の本のページを編集すると、続きを片付けます"}
)

// EditUnfinished is the BookDetail.PageEditBlocked of a book in BlockedEdits.
const EditUnfinished = "unfinished"

// issueOf keeps a known reason and otherwise names the kind of file error.
func issueOf(err error) EditIssue {
	var issue EditIssue
	switch {
	case errors.As(err, &issue):
		return issue
	case errors.Is(err, ErrPageConflict):
		return issueFiles
	default:
		return issueIO
	}
}

// BlockedEdits maps the ID of each book left as it was to the reason. Only
// these books are affected; any other error is a fault of the database.
type BlockedEdits map[string]EditIssue

func (b BlockedEdits) Error() string { return fmt.Sprintf("%d unfinished page edits", len(b)) }

// UnfinishedEdit is one book whose page edits stay off until it is cleaned up.
type UnfinishedEdit struct {
	BookID string `json:"bookId"`
	Title  string `json:"title"`
	Mount  string `json:"mount"`
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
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
		root := e.Mount
		if m, ok := s.Mount(e.Mount); ok {
			e.Mount = m.Name
		}
		issue := issueTrash
		if swap {
			issue = issueFiles
		}
		if last, ok := s.editIssues.Load(e.BookID); ok {
			// The tag may be in order again, and nobody tried since.
			if issue = last.(EditIssue); ownerIssue(issue) && s.allowedNow(root) {
				issue = issueLeft
			}
		}
		e.Kind, e.Reason = issue.Kind, issue.Text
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
		_, err := s.allowBook(ctx, id)
		if err == nil {
			err = s.recoverSwap(id)
		}
		var issue EditIssue
		if errors.As(err, &issue) {
			blocked[id] = issue
			s.editIssues.Store(id, issue)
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

// recoverSwap returns an EditIssue when only this book is affected. Only the edit
// that made the record may call it without allowBook, to complete what it began.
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
		issue := issueOf(err)
		s.editIssues.Store(id, issue)
		return issue
	}
	s.editIssues.Delete(id)
	_, err = s.DB.Exec("DELETE FROM page_swap WHERE book=?", id)
	return err
}

// swapName is the common part of the staging and witness names. It carries the
// start of both digests, so that recovery can tell the edit's own files from
// later contents written into them. Versions before that used the token alone.
func swapName(token, before, after string) string {
	return token + "-" + before[:32] + "-" + after[:32]
}

// checkContent reports issueContent unless the file still has the digest.
func checkContent(dir *os.Root, name, digest string) error {
	f, _, err := pageFile(dir, name)
	if err != nil {
		return err
	}
	sum, err := fileDigest(f)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if !strings.HasPrefix(sum, digest) {
		return issueContent
	}
	return nil
}

// settleSwap only touches files whose identities match. It removes or replaces
// one only if both contents are confirmed. Without digests it keeps every file.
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
	parts := strings.Split(strings.TrimSuffix(witness, ".old"), "-")
	known := len(parts) == 3
	if known && current == newID && held != "" {
		if err = errors.Join(checkContent(dir, witness, parts[1]), checkContent(dir, name, parts[2])); err != nil {
			return err
		}
	}
	if committed {
		if current != newID {
			return ErrPageConflict
		}
		if held != "" && known {
			if err = dir.Remove(witness); err != nil {
				return err
			}
		}
	} else if current != oldID {
		if held != oldID || (current != "" && current != newID) {
			return ErrPageConflict
		}
		if current != "" && !known {
			if _, err = dir.Lstat(temp); !errors.Is(err, os.ErrNotExist) {
				return ErrPageConflict
			}
			if err = dir.Rename(name, temp); err != nil {
				return err
			}
		}
		if err = dir.Rename(witness, name); err != nil {
			return err
		}
	}
	return syncPublication(dir, "")
}
