package library

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
)

// Reopen SQLite as at process startup, with the intent present at each
// interruption boundary. Neither an unconfirmed generation nor another
// mounted directory is a valid target.
func TestRestartPendingDiscard(t *testing.T) {
	t.Parallel()
	for _, phase := range []string{"before-rename", "after-rename", "after-remove"} {
		t.Run(phase, func(t *testing.T) {
			ctx := t.Context()
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(t.TempDir(), "library.db")
			db, err := Open(path)
			check(err)
			trash, err := os.MkdirTemp(t.TempDir(), "trash")
			check(err)
			dir, err := pageRoot(trash, true)
			check(err)
			identity, err := fsid.RootID(dir)
			check(err)
			sum, fileID, err := stageFile(dir, "old.original", func(f *os.File) error { _, err := f.WriteString("old"); return err })
			check(err)
			check(dir.WriteFile("keep.original", []byte("keep"), 0600))
			_, err = db.Exec(`INSERT INTO page_trash(book,token,before_hash,after_hash,first_idx,last_idx,snapshot,edited) VALUES('book','old',?,'',0,0,'{}','{}'),('book','keep','','',0,0,'{}','{}')`, sum)
			check(err)
			_, err = db.Exec("INSERT INTO page_backup VALUES('old',?,?,?)", identity, fileID, phase == "after-remove")
			check(err)
			_, err = db.Exec("INSERT INTO page_discard VALUES('old','book',?,?)", sum, identity)
			check(err)
			if phase != "before-rename" {
				check(dir.Rename("old.original", "old.original.discard"))
			}
			if phase == "after-remove" {
				check(dir.Remove("old.original.discard"))
			}
			check(dir.Close())
			check(db.Close())
			db, err = Open(path)
			check(err)
			defer db.Close()
			wrong, err := os.MkdirTemp(t.TempDir(), "other")
			check(err)
			// The book says which place must be ours before its backups go.
			s := &Store{DB: db, PageTrash: wrong, Extra: []config.Mount{{ID: "page-edit", Name: "Dummy", Path: t.TempDir(), PageEdit: true}}}
			check(s.ConfigureMounts())
			check(s.Register(ctx, "page-edit", true))
			_, err = db.Exec(`INSERT INTO series(id,root,rel_path,title) VALUES('series','page-edit','.','Dummy');
 INSERT INTO books(id,series_id,title,root,rel_path,size,mtime_ns,page_count) VALUES('book','series','Dummy','page-edit','dummy.cbz',1,1,1)`)
			check(err)
			if s.RecoverPageSwaps(ctx) == nil {
				t.Fatal("wrong mount accepted")
			}
			s.PageTrash = trash
			if phase != "after-remove" {
				name := filepath.Join(trash, "old.original")
				if phase == "after-rename" {
					name += ".discard"
				}
				check(os.Rename(name, name+".held"))
				if s.RecoverPageSwaps(ctx) == nil {
					t.Fatal("missing pending file accepted")
				}
				check(os.WriteFile(name, []byte("old"), 0600))
				if s.RecoverPageSwaps(ctx) == nil {
					t.Fatal("same-hash replacement accepted")
				}
				check(os.Remove(name))
				check(os.Rename(name+".held", name))
				check(os.WriteFile(name, []byte("bad"), 0600))
				if s.RecoverPageSwaps(ctx) == nil {
					t.Fatal("changed pending file accepted")
				}
				check(os.WriteFile(name, []byte("old"), 0600))
			}
			check(s.RecoverPageSwaps(ctx))
			check(s.RecoverPageSwaps(ctx))
			entries, err := os.ReadDir(trash)
			check(err)
			if len(entries) != 1 || entries[0].Name() != "keep.original" {
				t.Fatalf("wrong files %v", entries)
			}
			var pending, remaining int
			check(db.QueryRow("SELECT (SELECT count(*) FROM page_discard),(SELECT count(*) FROM page_trash WHERE token='keep')").Scan(&pending, &remaining))
			if pending != 0 || remaining != 1 {
				t.Fatal(pending, remaining)
			}
		})
	}
}
