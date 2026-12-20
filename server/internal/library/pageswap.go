package library

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
)

// The swap record is durable before the old name moves. The commit flag
// changes in the same transaction as pages, chapters, progress and undo.
func (s *Store) RecoverPageSwaps(ctx context.Context) error {
	for {
		var id string
		err := s.DB.QueryRowContext(ctx, "SELECT book FROM page_swap LIMIT 1").Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return s.recoverDiscards(ctx)
		}
		if err != nil {
			return err
		}
		if err = s.recoverSwap(id); err != nil {
			return err
		}
	}
}

func (s *Store) editDirectory(id string) (*os.Root, string, error) {
	var mount, rel, identity string
	err := s.DB.QueryRow(`SELECT b.root,b.rel_path,m.identity FROM visible_books b JOIN mount_identity m ON b.root=m.id WHERE b.id=?`, id).Scan(&mount, &rel, &identity)
	if err != nil {
		return nil, "", err
	}
	m, ok := s.Mount(mount)
	if !ok || !m.PageEdit || mount == RootLibrary || !filepath.IsLocal(rel) || filepath.ToSlash(filepath.Clean(rel)) != rel {
		return nil, "", ErrPageConflict
	}
	root, err := pageRoot(m.Path, false)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = root.Close() }()
	actual, err := fsid.RootID(root)
	if err != nil || actual != identity {
		return nil, "", ErrPageConflict
	}
	parent := filepath.Dir(filepath.FromSlash(rel))
	for p := parent; p != "."; p = filepath.Dir(p) {
		st, err := root.Lstat(p)
		if err != nil || !st.IsDir() {
			return nil, "", ErrPageConflict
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

func (s *Store) recoverSwap(id string) error {
	var witness, oldID, newID string
	var committed bool
	err := s.DB.QueryRow("SELECT witness,old_id,new_id,committed FROM page_swap WHERE book=?", id).Scan(&witness, &oldID, &newID, &committed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	dir, name, err := s.editDirectory(id)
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
	if err = syncPublication(dir, ""); err != nil {
		return err
	}
	_, err = s.DB.Exec("DELETE FROM page_swap WHERE book=?", id)
	return err
}
