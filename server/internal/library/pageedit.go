package library

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
)

type PageAction struct {
	Action  string `json:"action"`
	Version string `json:"version"`
	First   int    `json:"first"`
	Last    int    `json:"last"`
	Pages   []int  `json:"pages,omitempty"`
}

type EditState struct {
	Version string `json:"version"`
	Depth   int    `json:"depth"`
	Count   int    `json:"count"`
}

type trashItem struct {
	token, before, after string
	first, last          int
	original, edited     pageSnapshot
}

// PageRevision survives emptying the trash and undoing the final edit.
func (s *Store) PageRevision(ctx context.Context, id string) (string, error) {
	var revision string
	err := s.DB.QueryRowContext(ctx, "SELECT COALESCE((SELECT revision FROM page_revisions WHERE book=?),'')", id).Scan(&revision)
	return revision, err
}

func (s *Store) PageEditState(ctx context.Context, id string) (EditState, error) {
	var state EditState
	var mount, top string
	var size, mtime int64
	err := s.DB.QueryRowContext(ctx, `SELECT root,size,mtime_ns,page_count,
 (SELECT count(*) FROM page_trash WHERE book=?1),
 COALESCE((SELECT token FROM page_trash WHERE book=?1 ORDER BY seq DESC LIMIT 1),'')
 FROM visible_books WHERE id=?1 AND id NOT IN (SELECT book FROM page_swap)`, id).Scan(&mount, &size, &mtime, &state.Count, &state.Depth, &top)
	if err != nil {
		return state, err
	}
	m, ok := s.Mount(mount)
	if !ok || !m.PageEdit {
		return state, ErrPageConflict
	}
	dir, name, err := s.editDirectory(id)
	if err != nil {
		return state, err
	}
	defer func() { _ = dir.Close() }()
	if !matchesBook(dir, name, size, mtime) {
		return state, ErrPageConflict
	}
	identity, err := entryID(dir, name)
	if err != nil || identity == "" {
		return state, ErrPageConflict
	}
	rev, err := s.PageRevision(ctx, id)
	if err != nil {
		return state, err
	}
	state.Version = fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%s/%s/%d/%d/%s/%s", id, identity, size, mtime, top, rev)))
	return state, nil
}

func (s *Store) latestEdit(id string) (*trashItem, error) {
	var item trashItem
	var before, after string
	err := s.DB.QueryRow(`SELECT token,before_hash,after_hash,first_idx,last_idx,snapshot,edited FROM page_trash WHERE book=? ORDER BY seq DESC LIMIT 1`, id).Scan(&item.token, &item.before, &item.after, &item.first, &item.last, &before, &after)
	if err != nil {
		return nil, err
	}
	return &item, errors.Join(json.Unmarshal([]byte(before), &item.original), json.Unmarshal([]byte(after), &item.edited))
}

func (s *Store) EditPages(ctx context.Context, id, trashPath string, in PageAction) (err error) {
	if !s.editMu.TryLock() {
		return ErrPageConflict
	}
	defer s.editMu.Unlock()
	if s.PageTrash != "" && s.PageTrash != trashPath {
		return ErrPageConflict
	}
	claim, err := s.allowBook(ctx, id)
	if err != nil {
		return err
	}
	if in.Action == "empty" {
		var pending, done bool
		err = s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM page_empty WHERE book=?1 AND version=?2 AND NOT done),EXISTS(SELECT 1 FROM page_empty WHERE book=?1 AND version=?2 AND done)`, id, in.Version).Scan(&pending, &done)
		if err != nil || done {
			return err
		}
		if pending {
			return s.finishDiscards(ctx, id)
		}
	}
	// Another book's unfinished edit is no reason to refuse this one.
	var blocked BlockedEdits
	if err = s.RecoverPageSwaps(ctx); errors.As(err, &blocked) {
		if issue, ok := blocked[id]; ok {
			return issue
		}
	} else if err != nil {
		return err
	}
	state, err := s.PageEditState(ctx, id)
	if err != nil || in.Version != state.Version {
		return ErrPageConflict
	}
	trash, err := pageRoot(trashPath, true)
	if err != nil {
		return err
	}
	defer func() { _ = trash.Close() }()
	if s.PageTrash == "" {
		s.PageTrash = trashPath
	}
	var restore *trashItem
	if in.Action != "deleteSelected" && in.Pages != nil {
		return ErrPageConflict
	}
	switch in.Action {
	case "delete":
		if in.First < 0 || in.Last < in.First || in.Last >= state.Count || in.Last-in.First+1 >= state.Count {
			return ErrPageConflict
		}
	case "deleteSelected":
		if len(in.Pages) == 0 || len(in.Pages) >= state.Count || in.Pages[0] != in.First || in.Pages[len(in.Pages)-1] != in.Last {
			return ErrPageConflict
		}
		for i, p := range in.Pages {
			if p < 0 || p >= state.Count || (i > 0 && p <= in.Pages[i-1]) {
				return ErrPageConflict
			}
		}
	case "restore", "empty":
		restore, err = s.latestEdit(id)
		if err != nil {
			return err
		}
		in.First, in.Last = restore.first, restore.last
	default:
		return ErrPageConflict
	}
	dir, name, err := s.editDirectory(id)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	src, oldID, err := pageFile(dir, name)
	if err != nil {
		return err
	}
	defer src.Close()
	before, err := fileDigest(src)
	if err != nil {
		return err
	}
	if in.Action == "empty" {
		if restore == nil || before != restore.after {
			return ErrPageConflict
		}
		return s.emptyTrash(trash, id, in.Version)
	}
	token := newSegmentID() + newSegmentID()
	temp := token + ".part"
	directoryID, err := fsid.RootID(trash)
	if err != nil {
		return err
	}
	var fileID string
	var writer func(*os.File) error
	if restore == nil {
		if state.Depth > 0 {
			top, err := s.latestEdit(id)
			if err != nil || top.after != before {
				return ErrPageConflict
			}
			var prior string
			if err = s.DB.QueryRowContext(ctx, "SELECT directory_id FROM page_backup WHERE token=?", top.token).Scan(&prior); err != nil || prior != directoryID {
				return ErrPageConflict
			}
		}
		backup := token + ".original"
		// Not err: the cleanup below must see the one this function returns.
		sum, savedID, failed := stageFile(trash, backup, duplicate(src))
		fileID = savedID
		if failed != nil || sum != before {
			return ErrPageConflict
		}
		defer func() {
			// If a failed write never reached publication, discard only this
			// attempt's unreferenced staging copy. Keep it on uncertain DB state.
			if err != nil {
				var safe bool
				if e := s.DB.QueryRow("SELECT NOT EXISTS(SELECT 1 FROM page_trash WHERE token=?) AND NOT EXISTS(SELECT 1 FROM page_swap WHERE book=?)", token, id).Scan(&safe); e == nil && safe {
					_ = trash.Remove(backup)
				}
			}
		}()
		var raw string
		if err = s.DB.QueryRowContext(ctx, `SELECT json_group_array(name ORDER BY idx) FROM pages WHERE book_id=?`, id).Scan(&raw); err != nil {
			return err
		}
		var names []string
		if err = json.Unmarshal([]byte(raw), &names); err != nil || len(names) != state.Count {
			return ErrPageConflict
		}
		writer = func(dst *os.File) error { return omitPages(src, dst, names, in) }
	} else {
		if before != restore.after {
			return ErrPageConflict
		}
		var expectedDir string
		if err = s.DB.QueryRowContext(ctx, "SELECT directory_id,file_id FROM page_backup WHERE token=?", restore.token).Scan(&expectedDir, &fileID); err != nil || directoryID != expectedDir {
			return ErrPageConflict
		}
		backup, actualID, err := pageFile(trash, restore.token+".original")
		if err != nil {
			return err
		}
		if actualID != fileID {
			_ = backup.Close()
			return ErrPageConflict
		}
		writer = func(out *os.File) error { return errors.Join(duplicate(backup)(out), backup.Close()) }
		defer backup.Close()
	}
	after, newID, err := stageFile(dir, temp, writer)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Remove(temp) }()
	if restore != nil && after != restore.before {
		return ErrPageConflict
	}
	staged := swapName(token, before, after)
	if err = dir.Rename(temp, staged+".part"); err != nil {
		return err
	}
	temp, witness := staged+".part", staged+".old"
	sum, err := fileDigest(src)
	if err != nil || sum != before {
		return ErrPageConflict
	}
	if err = src.Close(); err != nil {
		return err
	}
	current, err := s.PageEditState(ctx, id)
	if err != nil || current != state {
		return ErrPageConflict
	}
	if err = s.recheck(ctx, claim); err != nil {
		return err
	}
	if _, err = s.DB.ExecContext(ctx, "INSERT INTO page_swap VALUES(?,?,?,?,0)", id, witness, oldID, newID); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.recoverSwap(id)) }()
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	original, err := snapshotPages(tx, id)
	if err != nil {
		return err
	}
	if err = applyPages(tx, id, original, in, state.Count, restore); err != nil {
		return err
	}
	if restore == nil {
		if _, e := tx.Exec("INSERT INTO page_backup(token,directory_id,file_id) VALUES(?,?,?)", token, directoryID, fileID); e != nil {
			return e
		}
		edited, e := snapshotPages(tx, id)
		if e != nil {
			return e
		}
		a, e := json.Marshal(original)
		if e != nil {
			return e
		}
		edited.Removed = in.Pages
		b, e := json.Marshal(edited)
		if e != nil {
			return e
		}
		_, err = tx.Exec(`INSERT INTO page_trash(book,token,before_hash,after_hash,first_idx,last_idx,snapshot,edited) VALUES(?,?,?,?,?,?,?,?)`, id, token, before, after, in.First, in.Last, string(a), string(b))
	} else {
		if _, e := tx.Exec("INSERT INTO page_discard(token,book,digest,directory_id) VALUES(?,?,?,?)", restore.token, id, restore.before, directoryID); e != nil {
			return e
		}
		_, err = tx.Exec("DELETE FROM page_trash WHERE token=?", restore.token)
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT OR REPLACE INTO page_revisions(book,revision) VALUES(?,?)", id, newSegmentID()+newSegmentID()); err != nil {
		return err
	}
	st, err := dir.Stat(temp)
	if err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE books SET size=?,mtime_ns=?,page_count=(SELECT count(*) FROM pages WHERE book_id=?) WHERE id=?", st.Size(), st.ModTime().UnixNano(), id, id); err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE page_swap SET committed=1 WHERE book=?", id); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = dir.Rename(name, witness); err != nil {
		return err
	}
	held, err := entryID(dir, witness)
	if err != nil || held != oldID {
		return ErrPageConflict
	}
	if err = syncPublication(dir, ""); err != nil {
		return err
	}
	// Publish without replacing a file created concurrently at the original path.
	if staged, e := entryID(dir, temp); e != nil || staged != newID {
		return ErrPageConflict
	}
	if err = dir.Link(temp, name); err != nil {
		return err
	}
	if err = dir.Remove(temp); err != nil {
		return err
	}
	if err = syncPublication(dir, name); err != nil {
		return err
	}
	if published, e := entryID(dir, name); e != nil || published != newID {
		return ErrPageConflict
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if restore != nil {
		// The backup may go only once the restored file is confirmed.
		if err = s.recoverSwap(id); err != nil {
			return err
		}
		return s.finishDiscards(context.Background(), id)
	}
	return nil
}

// EditReadOnly is the BookDetail.PageEditBlocked of a book in a place this
// server never changes.
const EditReadOnly = "readOnly"

func (s *Store) InReadOnlyPlace(ctx context.Context, book string) (bool, error) {
	var mount string
	if err := s.DB.QueryRowContext(ctx, "SELECT root FROM books WHERE id=?", book).Scan(&mount); err != nil {
		return false, err
	}
	m, ok := s.Mount(mount)
	return ok && !m.PageEdit && !m.CanImport(), nil
}
