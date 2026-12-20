package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

type PageAction struct {
	Action  string `json:"action"`
	Version string `json:"version"`
	First   int    `json:"first"`
	Last    int    `json:"last"`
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

func (s *Store) PageEditState(ctx context.Context, id string) (EditState, error) {
	var state EditState
	var mount, top string
	var size, mtime int64
	err := s.DB.QueryRowContext(ctx, `SELECT root,size,mtime_ns,page_count,
 (SELECT count(*) FROM page_trash WHERE book=?1),
 COALESCE((SELECT token FROM page_trash WHERE book=?1 ORDER BY seq DESC LIMIT 1),'')
 FROM visible_books WHERE id=?1`, id).Scan(&mount, &size, &mtime, &state.Count, &state.Depth, &top)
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
	state.Version = fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%s/%s/%d/%d/%s", id, identity, size, mtime, top)))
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

func (s *Store) emptyTrash(dir *os.Root, id string) error {
	for {
		var item trashItem
		err := s.DB.QueryRow("SELECT token,before_hash FROM page_trash WHERE book=? ORDER BY seq LIMIT 1", id).Scan(&item.token, &item.before)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		name := item.token + ".original"
		file, _, err := pageFile(dir, name)
		if err == nil {
			sum, e := fileDigest(file)
			_ = file.Close()
			if e != nil || sum != item.before {
				return ErrPageConflict
			}
			if err = dir.Rename(name, name+".discard"); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		// A previous empty operation may have stopped after the rename.
		discard, _, err := pageFile(dir, name+".discard")
		if err != nil {
			return err
		}
		sum, err := fileDigest(discard)
		_ = discard.Close()
		if err != nil || sum != item.before {
			return ErrPageConflict
		}
		if err = syncPublication(dir, ""); err != nil {
			return err
		}
		if _, err = s.DB.Exec("DELETE FROM page_trash WHERE book=? AND token=?", id, item.token); err != nil {
			return err
		}
		if err = dir.Remove(name + ".discard"); err != nil {
			return err
		}
		if err = syncPublication(dir, ""); err != nil {
			return err
		}
	}
}

func (s *Store) EditPages(ctx context.Context, id, trashPath string, in PageAction) (err error) {
	if !s.editMu.TryLock() {
		return ErrPageConflict
	}
	defer s.editMu.Unlock()
	if err = s.RecoverPageSwaps(ctx); err != nil {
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
	var restore *trashItem
	switch in.Action {
	case "delete":
		if in.First < 0 || in.Last < in.First || in.Last >= state.Count || in.Last-in.First+1 >= state.Count {
			return ErrPageConflict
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
		return s.emptyTrash(trash, id)
	}
	token := newSegmentID() + newSegmentID()
	temp, witness := token+".part", token+".old"
	var writer func(*os.File) error
	if restore == nil {
		if state.Depth > 0 {
			top, err := s.latestEdit(id)
			if err != nil || top.after != before {
				return ErrPageConflict
			}
		}
		backup := token + ".original"
		sum, _, err := stageFile(trash, backup, duplicate(src))
		if err != nil || sum != before {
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
		writer = func(dst *os.File) error { return omitPages(src, dst, names, in.First, in.Last) }
	} else {
		if before != restore.after {
			return ErrPageConflict
		}
		backup, _, err := pageFile(trash, restore.token+".original")
		if err != nil {
			return err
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
	if err = applyPages(tx, id, original, in.First, in.Last, state.Count, restore); err != nil {
		return err
	}
	if restore == nil {
		edited, e := snapshotPages(tx, id)
		if e != nil {
			return e
		}
		a, e := json.Marshal(original)
		if e != nil {
			return e
		}
		b, e := json.Marshal(edited)
		if e != nil {
			return e
		}
		_, err = tx.Exec(`INSERT INTO page_trash(book,token,before_hash,after_hash,first_idx,last_idx,snapshot,edited) VALUES(?,?,?,?,?,?,?,?)`, id, token, before, after, in.First, in.Last, string(a), string(b))
	} else {
		_, err = tx.Exec("DELETE FROM page_trash WHERE token=?", restore.token)
	}
	if err != nil {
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
		if err = trash.Remove(restore.token + ".original"); err != nil {
			return err
		}
		return syncPublication(trash, "")
	}
	return nil
}
