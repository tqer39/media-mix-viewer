package library

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
)

func TestPlaybackRootChangedDuringWalk(t *testing.T) {
	t.Parallel()
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	root := filepath.Join(t.TempDir(), "share")
	if err = os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "demo.wav"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	s := Store{DB: db}
	m := config.Mount{ID: "mix", Name: "Mix", Path: root, Kind: "audio"}
	pulses := 0
	_, err = s.scanPlayback(context.Background(), m, func(ScanResult) {
		pulses++
		if pulses != 2 {
			return
		}
		if err := os.Rename(root, root+"-old"); err != nil {
			t.Skipf("cannot rename open directory: %v", err)
		}
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
	}, ScanResult{}, true)
	if !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	var count int
	if err = db.QueryRow("SELECT COUNT(*) FROM playback").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}

func TestPlaybackNestedTitles(t *testing.T) {
	t.Parallel()
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	root := t.TempDir()
	s := Store{DB: db, Root: t.TempDir(), Extra: []config.Mount{{ID: "mix", Name: "Mix", Path: root, Kind: "video"}}}
	if err = s.ConfigureMounts(); err != nil {
		t.Fatal(err)
	}
	if err = s.Register(t.Context(), "mix", true); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"A/Disc", "B/Disc", "."} {
		if err = os.MkdirAll(filepath.Join(root, folder), 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(root, folder, "track.wav"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.ScanRoots(t.Context(), "mix", slog.Default(), nil, false); err != nil {
		t.Fatal(err)
	}
	works, err := s.Playback(t.Context(), "")
	if err != nil || len(works) != 3 || works[0].Title != "Disc" || works[1].Title != "Disc" || works[0].ID == works[1].ID || works[2].Title != "直下の作品" {
		t.Fatal(works, err)
	}
}
func TestPlaybackScan(t *testing.T) {
	t.Parallel()
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	root := t.TempDir()
	ctx := context.Background()
	s := Store{DB: db, Root: t.TempDir(), Extra: []config.Mount{{ID: "mix", Name: "Mix", Path: root, Kind: "audio"}}}
	if err = s.ConfigureMounts(); err != nil {
		t.Fatal(err)
	}
	if err = s.Register(ctx, "mix", true); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "notes.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	pulses := 0
	if _, err = s.scanPlayback(ctx, s.Extra[0], func(ScanResult) { pulses++ }, ScanResult{}, false); err != nil {
		t.Fatal(err)
	}
	var identities int
	if err = db.QueryRow("SELECT COUNT(*) FROM mount_identity WHERE id='mix'").Scan(&identities); err != nil || identities != 0 || pulses != 2 {
		t.Fatal(identities, pulses, err)
	}
	for _, n := range []string{"１０.mp4", "2.wav", "３.mkv", "ignore.txt"} {
		if err = os.WriteFile(filepath.Join(root, n), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.ScanRoots(ctx, "mix", slog.Default(), nil, false); err != nil {
		t.Fatal(err)
	}
	works, err := s.Playback(ctx, "")
	if err != nil || len(works) != 1 {
		t.Fatal(works, err)
	}
	tracks := works[0].Tracks
	if len(tracks) != 3 || tracks[0].Name != "2.wav" || tracks[1].Mime != "" || tracks[2].Mime != "video/mp4" {
		t.Fatal(tracks)
	}
	for _, track := range tracks {
		if err = os.Remove(filepath.Join(root, track.Name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, reset := range []bool{false, true} {
		if _, err = s.ScanRoots(ctx, "mix", slog.Default(), nil, reset); !errors.Is(err, ErrReplacement) {
			t.Fatalf("empty scan reset=%v: %v", reset, err)
		}
		if works, err = s.Playback(ctx, ""); err != nil || len(works) != 1 || len(works[0].Tracks) != 3 {
			t.Fatal(works, err)
		}
	}
	if err = s.Register(ctx, "mix", false); err != nil {
		t.Fatal(err)
	}
	if works, err = s.Playback(ctx, ""); err != nil || len(works) != 0 {
		t.Fatal(works, err)
	}
}
