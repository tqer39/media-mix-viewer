package library

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
)

func TestLinkCandidates(t *testing.T) {
	t.Parallel()
	s, _ := setup(t)
	scan(t, s)
	ctx := t.Context()
	a := ID("book", RootLibrary, "loose.cbz")
	b := ID("book", RootLibrary, "series-a/vol 2.cbz")
	tag, err := s.SaveGroup(ctx, Group{Kind: "tag", Name: "Sample"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{a, b} {
		if err := s.EditMember(ctx, tag.ID, MemberEdit{BookID: id, Action: "add"}); err != nil {
			t.Fatal(err)
		}
	}
	for q, n := range map[string]int{"": 2, "SAMP": 1} {
		candidates, err := s.Links(ctx, a, true, q, "manga")
		if err != nil || len(candidates) != n || candidates[0].ID != b {
			t.Fatal(candidates, err)
		}
	}
	if err := s.EditLink(ctx, a, b, true); err != nil {
		t.Fatal(err)
	}
	if candidates, err := s.Links(ctx, a, true, "sample", ""); err != nil || len(candidates) != 0 {
		t.Fatal(candidates, err)
	}
}

func TestLinkVisibility(t *testing.T) {
	t.Parallel()
	s, _ := setup(t)
	scan(t, s)
	ctx := t.Context()
	root := filepath.Join(t.TempDir(), "audio")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "example.wav"), []byte{1}, 0600); err != nil {
		t.Fatal(err)
	}
	s.Extra = []config.Mount{{ID: "test", Name: "Sample", Kind: "audio", Path: root}}
	if err := s.ConfigureMounts(); err != nil {
		t.Fatal(err)
	}
	if err := s.Register(ctx, "test", true); err != nil {
		t.Fatal(err)
	}
	refresh := func() error { _, err := s.ScanRoots(ctx, "test", quiet, func(ScanResult) {}, false); return err }
	if err := refresh(); err != nil {
		t.Fatal(err)
	}
	book := ID("book", RootLibrary, "loose.cbz")
	if hidden, err := s.Links(ctx, book, true, "amp", "audio"); err != nil || len(hidden) != 0 {
		t.Fatal(hidden, err)
	}
	candidates, err := s.Links(ctx, book, true, "直下", "audio")
	if err != nil || len(candidates) != 1 {
		t.Fatal(candidates, err)
	}
	media := candidates[0].ID
	if err := s.EditSource(ctx, media, "", "https://example.org/", false); err != nil {
		t.Fatal(err)
	}
	if err := s.EditLink(ctx, book, media, true); err != nil {
		t.Fatal(err)
	}
	check := func(want int) {
		t.Helper()
		sources, err := s.Sources(ctx, media)
		if err != nil || len(sources) != want {
			t.Fatal(sources, err)
		}
		if want == 0 && !errors.Is(s.EditSource(ctx, media, "", "https://example.org/b", false), ErrNotFound) {
			t.Fatal("hidden source edit")
		}
		works, err := s.Links(ctx, book, false, "", "")
		if err != nil || len(works) != want {
			t.Fatal(works, err)
		}
		b, err := s.GetBook(ctx, book)
		if err != nil || b.Linked != (want > 0) {
			t.Fatal("marker", err)
		}
		playback, err := s.Playback(ctx, media)
		if err != nil || len(playback) != 1 || playback[0].Linked != (want > 0) {
			t.Fatal("playback marker", err)
		}
	}
	check(1)
	if err := os.Rename(root, root+"-away"); err != nil {
		t.Fatal(err)
	}
	if refresh() == nil {
		t.Fatal("missing root")
	}
	check(0)
	if err := os.Rename(root+"-away", root); err != nil {
		t.Fatal(err)
	}
	if err := refresh(); err != nil {
		t.Fatal(err)
	}
	check(1)
	if _, err := s.DB.Exec("DELETE FROM playback WHERE id=?", media); err != nil {
		t.Fatal(err)
	}
	if err := refresh(); err != nil {
		t.Fatal(err)
	}
	check(1)
}

func TestReconnectedRootWithBrokenArchive(t *testing.T) {
	t.Parallel()
	s, root := setup(t)
	ctx := t.Context()
	refresh := func() error { _, err := s.ScanRoots(ctx, RootLibrary, quiet, nil, false); return err }
	if err := refresh(); err != nil {
		t.Fatal(err)
	}
	a, b := ID("book", RootLibrary, "loose.cbz"), ID("book", RootLibrary, "series-a/vol 2.cbz")
	if err := s.EditLink(ctx, a, b, true); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "broken.cbz"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(root, root+"-away"); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(refresh(), ErrUnavailable) {
		t.Fatal("expected offline root")
	}
	if _, err := s.Links(ctx, a, false, "", ""); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := os.Rename(root+"-away", root); err != nil {
		t.Fatal(err)
	}
	if err := refresh(); !errors.Is(err, ErrIncomplete) {
		t.Fatal(err)
	}
	if works, err := s.Links(ctx, a, false, "", ""); err != nil || len(works) != 1 {
		t.Fatal(works, err)
	}
	if book, err := s.GetBook(ctx, a); err != nil || !book.Linked {
		t.Fatal("missing link mark", err)
	}
}

func TestIncompleteScanKeepsLinks(t *testing.T) {
	t.Parallel()
	s, root := setup(t)
	scan(t, s)
	ctx := t.Context()
	a, b := ID("book", RootLibrary, "loose.cbz"), ID("book", RootLibrary, "series-a/vol 2.cbz")
	if err := s.EditLink(ctx, a, b, true); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "broken.cbz"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ScanRoots(ctx, RootLibrary, quiet, nil, false); !errors.Is(err, ErrIncomplete) {
		t.Fatal(err)
	}
	if works, err := s.Links(ctx, a, false, "", ""); err != nil || len(works) != 1 {
		t.Fatal(works, err)
	}
}

func TestPlaybackWalkFailure(t *testing.T) {
	t.Parallel()
	for _, disconnect := range []bool{false, true} {
		t.Run(fmt.Sprint(disconnect), func(t *testing.T) {
			s, _ := setup(t)
			parent := filepath.Join(t.TempDir(), "mount")
			root := filepath.Join(parent, "media")
			sub := filepath.Join(root, "sub")
			if err := os.MkdirAll(sub, 0700); err != nil {
				t.Fatal(err)
			}
			m := config.Mount{ID: "test", Kind: "audio", Name: "Sample", Path: root}
			pulses := 0
			_, err := s.scanPlayback(t.Context(), m, func(ScanResult) {
				pulses++
				if pulses != 2 {
					return
				}
				// Fail descent after enumeration, optionally disconnecting the whole mount.
				if err := os.Remove(sub); err != nil {
					t.Fatal(err)
				}
				if disconnect {
					if err := os.Rename(parent, parent+"-away"); err != nil {
						t.Skipf("cannot rename open mount: %v", err)
					}
				}
			}, ScanResult{}, false)
			want := ErrIncomplete
			if disconnect {
				want = ErrUnavailable
			}
			if !errors.Is(err, want) {
				t.Fatalf("got %v, want %v", err, want)
			}
		})
	}
}

func TestCandidateKinds(t *testing.T) {
	t.Parallel()
	s, _ := setup(t)
	scan(t, s)
	root := t.TempDir()
	ctx := t.Context()
	s.Extra = []config.Mount{{ID: "test", Kind: "video", Path: root, Name: "Demo"}}
	if err := s.ConfigureMounts(); err != nil {
		t.Fatal(err)
	}
	if err := s.Register(ctx, "test", true); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"A/a.wav", "B/b.webm", "C/c.wav", "C/c.webm"} {
		path := filepath.Join(root, file)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.ScanRoots(ctx, "test", quiet, nil, false); err != nil {
		t.Fatal(err)
	}
	book := ID("book", RootLibrary, "loose.cbz")
	for kind, first := range map[string]string{"audio": "A", "video": "B"} {
		works, err := s.Links(ctx, book, true, "", kind)
		if err != nil || len(works) != 2 || works[0].Title != first || works[0].Kind != kind || works[1].Title != "C" {
			t.Error(kind, works, err)
		}
	}
	if err := s.EditLink(ctx, book, playbackID("test", "C"), true); err != nil {
		t.Fatal(err)
	}
	if works, err := s.Links(ctx, book, false, "", ""); err != nil || len(works) != 1 || works[0].Kind != "video" {
		t.Fatal(works, err)
	}
}

func TestCandidateLimitAfterRanking(t *testing.T) {
	t.Parallel()
	s, _ := setup(t)
	scan(t, s)
	ctx := t.Context()
	book := ID("book", RootLibrary, "loose.cbz")
	for i := range 51 {
		id := fmt.Sprintf("dummy-%02d", i)
		title := id
		if i == 50 {
			title = "loose match"
		}
		if _, err := s.DB.Exec("INSERT INTO books SELECT ?,series_id,root,?,?,size,mtime_ns,page_count FROM books WHERE id=?", id, id, title, book); err != nil {
			t.Fatal(err)
		}
	}
	works, err := s.Links(ctx, book, true, "", "")
	if err != nil || len(works) != 50 || works[0].Title != "loose match" {
		t.Fatal(len(works), err)
	}
	for i := range 51 {
		if err := s.EditLink(ctx, book, fmt.Sprintf("dummy-%02d", i), true); err != nil {
			t.Fatal(err)
		}
	}
	if links, err := s.Links(ctx, book, false, "", ""); err != nil || len(links) != 51 {
		t.Fatal(len(links), err)
	}
}

func TestPlaybackPartialRecovery(t *testing.T) {
	t.Parallel()
	s, _ := setup(t)
	scan(t, s)
	root := t.TempDir()
	m := config.Mount{ID: "test", Kind: "audio", Name: "Shelf", Path: root}
	s.Extra = []config.Mount{m}
	ctx := t.Context()
	if err := s.ConfigureMounts(); err != nil {
		t.Fatal(err)
	}
	if err := s.Register(ctx, m.ID, true); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "z"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name, "demo.wav"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.ScanRoots(ctx, m.ID, quiet, nil, false); err != nil {
		t.Fatal(err)
	}
	book := ID("book", RootLibrary, "loose.cbz")
	if err := s.EditLink(ctx, book, playbackID(m.ID, "a"), true); err != nil {
		t.Fatal(err)
	}
	if err := s.setLinkAvailability(ctx, m.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "z", "demo.wav")); err != nil {
		t.Fatal(err)
	}
	pulses := 0
	_, err := s.scanPlayback(ctx, m, func(ScanResult) {
		pulses++
		if pulses == 4 {
			if err := os.Remove(filepath.Join(root, "z")); err != nil {
				t.Fatal(err)
			}
		}
	}, ScanResult{}, false)
	if !errors.Is(err, errIncompleteOnline) {
		t.Fatalf("partial recovery: %v", err)
	}
	if all, err := s.Playback(ctx, ""); err != nil || len(all) != 2 {
		t.Fatal("catalogue changed", err)
	}
}

func TestRetainLinksAcrossScans(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"manga", "audio", "video"} {
		t.Run(kind, func(t *testing.T) {
			s, root := setup(t)
			scan(t, s)
			ctx := t.Context()
			source := ID("book", RootLibrary, "series-a/vol 2.cbz")
			from, to := "loose.cbz", "other.cbz"
			target := ID("book", RootLibrary, from)
			other := ID("book", RootLibrary, to)
			refresh := func() { scan(t, s) }
			if kind != "manga" {
				root = t.TempDir()
				from, to = "original", "other"
				target, other = playbackID("fixture", from), playbackID("fixture", to)
				ext := map[string]string{"audio": ".wav", "video": ".webm"}[kind]
				for _, folder := range []string{from, "keep"} {
					if err := os.Mkdir(filepath.Join(root, folder), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(root, folder, "clip"+ext), nil, 0600); err != nil {
						t.Fatal(err)
					}
				}
				s.Extra = []config.Mount{{ID: "fixture", Name: "Fixture", Kind: kind, Path: root}}
				if err := s.ConfigureMounts(); err != nil {
					t.Fatal(err)
				}
				if err := s.Register(ctx, "fixture", true); err != nil {
					t.Fatal(err)
				}
				refresh = func() {
					if _, err := s.ScanRoots(ctx, "fixture", quiet, nil, false); err != nil {
						t.Fatal(err)
					}
				}
				refresh()
			}
			check := func(id, want string) {
				t.Helper()
				got, err := s.Links(ctx, id, false, "", "")
				if err != nil || (want == "" && len(got) != 0) || (want != "" && (len(got) != 1 || got[0].ID != want)) {
					t.Fatal(id, got, err)
				}
			}
			move := func(a, b string) {
				t.Helper()
				if err := os.Rename(filepath.Join(root, a), filepath.Join(root, b)); err != nil {
					t.Fatal(err)
				}
				refresh()
			}
			if err := s.EditLink(ctx, source, target, true); err != nil {
				t.Fatal(err)
			}
			move(from, to)
			check(source, "")
			check(other, "")
			move(to, from)
			check(source, target)
			check(target, source)
			if err := s.EditLink(ctx, target, source, false); err != nil {
				t.Fatal(err)
			}
			move(from, to)
			move(to, from)
			check(source, "")
		})
	}
}

func TestRetireLinkTriggers(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "links.db")
	for pass := 0; pass < 3; pass++ {
		db, err := Open(file)
		if err != nil {
			t.Fatal(err)
		}
		var triggers, links int
		err = db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='trigger' AND name IN ('unlink_book','unlink_playback')").Scan(&triggers)
		if err != nil || triggers != 0 {
			t.Fatal(pass, triggers, err)
		}
		if pass == 0 {
			_, err = db.Exec(`INSERT INTO work_links VALUES('a','b');
 CREATE TRIGGER unlink_book AFTER DELETE ON books BEGIN DELETE FROM work_links WHERE a=OLD.id OR b=OLD.id; END;
 CREATE TRIGGER unlink_playback AFTER DELETE ON playback BEGIN DELETE FROM work_links WHERE a=OLD.id OR b=OLD.id; END;`)
		} else {
			err = db.QueryRow("SELECT count(*) FROM work_links WHERE a='a' AND b='b'").Scan(&links)
			if links != 1 {
				t.Fatal(pass, links, err)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSourceMigration(t *testing.T) {
	t.Parallel()
	s, root := setup(t)
	scan(t, s)
	ctx := t.Context()
	a, b := ID("book", RootLibrary, "loose.cbz"), ID("book", RootLibrary, "series-a/vol 2.cbz")
	if err := s.EditLink(ctx, a, b, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec("DROP TABLE work_sources"); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		db, err := Open(filepath.Join(filepath.Dir(root), "state", "test.db"))
		if err != nil {
			t.Fatal(err)
		}
		s.DB = db
		if links, err := s.Links(ctx, a, false, "", ""); err != nil || len(links) != 1 {
			t.Fatal(links, err)
		}
		if sources, err := s.Sources(ctx, a); err != nil || len(sources) != i {
			t.Fatal(sources, err)
		}
		if i == 0 {
			if err := s.EditSource(ctx, a, "", "https://example.org/", false); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
