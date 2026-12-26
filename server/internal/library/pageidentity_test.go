package library

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

func TestBackupIdentity(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"empty-root", "copy-root", "wrong-hash", "same-hash", "missing", "bad-second", "retry"} {
		t.Run(scenario, func(t *testing.T) {
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			ctx := t.Context()
			s, _ := setup(t)
			root := t.TempDir()
			trash, err := os.MkdirTemp(t.TempDir(), "trash")
			check(err)
			testcbz.Write(t, filepath.Join(root, "test.cbz"), testcbz.Mixed())
			s.Extra = []config.Mount{{ID: "page-edit", Name: "Dummy", Path: root, PageEdit: true}}
			check(s.ConfigureMounts())
			check(s.Register(ctx, "page-edit", true))
			_, err = s.ScanRoots(ctx, "page-edit", quiet, nil, false)
			check(err)
			id := ID("book", "page-edit", "test.cbz")
			state := func() EditState { v, e := s.PageEditState(ctx, id); check(e); return v }
			action := func(op string) PageAction { return PageAction{Action: op, Version: state().Version} }
			run := func(in PageAction) error { return s.EditPages(ctx, id, trash, in) }
			check(run(action("delete")))
			old, err := s.latestEdit(id)
			check(err)
			if scenario == "retry" {
				req := action("empty")
				check(run(req))
				check(run(req))
				check(run(action("delete")))
				check(run(req))
				if state().Depth != 1 {
					t.Fatal("replay removed later generation")
				}
				return
			}
			if scenario == "bad-second" {
				check(run(action("delete")))
			}
			item, err := s.latestEdit(id)
			check(err)
			path := filepath.Join(trash, item.token+".original")
			data, err := os.ReadFile(path)
			check(err)
			copyBackup := func() {
				dest, e := os.OpenRoot(trash)
				check(e)
				check(dest.WriteFile(item.token+".original", data, 0600))
				check(dest.Close())
			}
			switch scenario {
			case "empty-root", "copy-root":
				check(os.Rename(trash, trash+".old"))
				check(os.Mkdir(trash, 0700))
				if scenario == "copy-root" {
					copyBackup()
				}
			case "same-hash":
				check(os.Rename(path, path+".old"))
				copyBackup()
			case "wrong-hash", "bad-second":
				check(os.WriteFile(path, []byte("changed"), 0600))
			case "missing":
				check(os.Rename(path, path+".old"))
			}
			before := state()
			expected, _ := os.ReadFile(path)
			for _, op := range []string{"empty", "restore"} {
				if run(action(op)) == nil {
					t.Errorf("%s accepted wrong backup", op)
				}
				got, _ := os.ReadFile(path)
				if !bytes.Equal(got, expected) || state() != before {
					t.Errorf("%s changed file or history", op)
				}
				if _, e := os.Stat(path + ".discard"); !os.IsNotExist(e) {
					t.Error("renamed unverified file")
				}
				var n int
				check(s.DB.QueryRow("SELECT count(*) FROM page_discard").Scan(&n))
				if n != 0 {
					t.Fatal("unexpected intent")
				}
				if scenario == "bad-second" {
					if _, e := os.Stat(filepath.Join(trash, old.token+".original")); e != nil {
						t.Error("earlier backup lost")
					}
				}
			}
		})
	}
}
