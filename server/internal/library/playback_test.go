package library

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
)

func TestPlaybackScan(t *testing.T) {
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
	for _, n := range []string{"10.mp4", "2.wav", "3.mkv", "ignore.txt"} {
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
	if err = s.Register(ctx, "mix", false); err != nil {
		t.Fatal(err)
	}
	if works, err = s.Playback(ctx, ""); err != nil || len(works) != 0 {
		t.Fatal(works, err)
	}
}
