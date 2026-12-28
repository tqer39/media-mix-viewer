package library

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/tqer39/media-mix-viewer/server/internal/archive"
	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

const playbackSchema = `
CREATE TABLE IF NOT EXISTS playback(id TEXT PRIMARY KEY,root TEXT NOT NULL,folder TEXT NOT NULL,title TEXT NOT NULL,tracks TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS playback_probe(root TEXT PRIMARY KEY,rel_path TEXT NOT NULL,size INTEGER NOT NULL,mtime_ns INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS playback_root ON playback(root);
CREATE TABLE IF NOT EXISTS playback_position(work TEXT PRIMARY KEY,track TEXT NOT NULL,seconds REAL NOT NULL);
`

type Track struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Mime string `json:"mime"`
	// Code is only filled in answers, never stored: the number of this file in
	// a folder that holds several.
	Code string `json:"code,omitempty"`
}

// VideoParts says how the video files of one work belong together.
type VideoParts struct {
	State string `json:"state"`
	Count int    `json:"count"`
}

// WorkTag is a tag of an audio or video work as the list shows it.
type WorkTag struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Work struct {
	Linked bool   `json:"linked"`
	ID     string `json:"id"`
	// Title is the folder's own name, as it is.
	Title string `json:"title"`
	workName
	Parts  *VideoParts `json:"parts,omitempty"`
	Info   *VideoInfo  `json:"info,omitempty"`
	Tags   []WorkTag   `json:"tags,omitempty"`
	Tracks []Track     `json:"tracks"`
	// Meta is derived from the work folder's own name only.
	Meta                   *WorkMeta `json:"meta,omitempty"`
	root, folder, identity string
}

var formats = map[string]string{
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".aac": "audio/aac", ".flac": "audio/flac", ".ogg": "audio/ogg", ".opus": "audio/ogg", ".wav": "audio/wav",
	".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm",
	".avi": "", ".wmv": "", ".mkv": "", ".mov": "", ".wma": "", ".mpg": "", ".mpeg": "", ".aiff": "", ".alac": "", ".ape": "", ".mka": "", ".flv": "", ".ts": "", ".3gp": "", ".m4b": "",
}

func playbackID(root, rel string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(root+"\x00"+rel)))
}

func (s *Store) scanPlayback(ctx context.Context, m config.Mount, pulse func(ScanResult), res ScanResult, reset bool) (ScanResult, error) {
	dir, err := os.OpenRoot(m.Path)
	if err != nil {
		return res, ErrUnavailable
	}
	defer func() { _ = dir.Close() }()
	before, err := dir.Stat(".")
	if err != nil {
		return res, ErrUnavailable
	}
	identity, err := fsid.RootID(dir)
	if err != nil {
		return res, ErrUnavailable
	}
	var prior string
	err = s.DB.QueryRowContext(ctx, "SELECT identity FROM mount_identity WHERE id=?", m.ID).Scan(&prior)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return res, err
	}
	if !reset && prior != "" && prior != identity {
		return res, ErrReplacement
	}
	folders := map[string][]Track{}
	videos := map[string][]videoFile{}
	var probe string
	var info fs.FileInfo
	err = fs.WalkDir(dir.FS(), ".", func(rel string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		pulse(res)
		if strings.HasPrefix(d.Name(), ".") && rel != "." {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		mime, ok := formats[strings.ToLower(path.Ext(rel))]
		if !ok {
			return nil
		}
		if probe == "" {
			info, e = d.Info()
			if e != nil {
				return e
			}
			probe = rel
		}
		folder := path.Dir(rel)
		track := Track{ID: playbackID(m.ID, rel), Name: d.Name(), Mime: mime}
		folders[folder] = append(folders[folder], track)
		if isVideo(track) {
			seen, e := d.Info()
			if e != nil {
				return e
			}
			videos[folder] = append(videos[folder], videoFile{track.Name, seen.Size(), seen.ModTime().Unix()})
		}
		return nil
	})
	walkErr := err
	// The open handle can outlive a disconnected or replaced mount.
	after, err := os.Stat(m.Path)
	if err != nil || !os.SameFile(before, after) {
		return res, ErrUnavailable
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, "SELECT folder,tracks FROM playback WHERE root=?", m.ID)
	if err != nil {
		return res, err
	}
	known := map[string]string{}
	overlap := false
	for rows.Next() {
		var folder, tracks string
		if err = rows.Scan(&folder, &tracks); err != nil {
			rows.Close()
			return res, err
		}
		known[folder] = tracks
		overlap = overlap || folders[folder] != nil
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return res, err
	}
	if walkErr != nil {
		// A partial walk can confirm the mount but must never reconcile the catalogue.
		if prior != "" && prior == identity && overlap {
			return res, errIncompleteOnline
		}
		return res, ErrIncomplete
	}
	// Do not pin an empty placeholder or reconcile against one, even on reset.
	if len(folders) == 0 {
		if len(known) > 0 {
			return res, ErrReplacement
		}
		return res, nil
	}
	if _, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO playback_probe VALUES(?,?,?,?)", m.ID, probe, info.Size(), info.ModTime().UnixNano()); err != nil {
		return res, err
	}
	if !reset && len(known) > 0 && !overlap {
		return res, ErrReplacement
	}
	if _, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO mount_identity VALUES(?,?)", m.ID, identity); err != nil {
		return res, err
	}
	for folder, tracks := range folders {
		slices.SortStableFunc(tracks, func(a, b Track) int { return archive.NaturalCompare(a.Name, b.Name) })
		raw, err := json.Marshal(tracks)
		if err != nil {
			return res, err
		}
		title := publicPlaybackTitle(folder)
		switch known[folder] {
		case "":
			res.Added++
		case string(raw):
			res.Unchanged++
		default:
			res.Updated++
		}
		delete(known, folder)
		if _, err = tx.ExecContext(ctx, "INSERT INTO playback VALUES(?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET title=excluded.title,tracks=excluded.tracks", playbackID(m.ID, folder), m.ID, folder, title, string(raw)); err != nil {
			return res, err
		}
		if files := videos[folder]; files != nil {
			err = saveVideoMark(ctx, tx, playbackID(m.ID, folder), videoMark(files))
		} else {
			err = clearVideoMark(ctx, tx, playbackID(m.ID, folder))
		}
		if err != nil {
			return res, err
		}
	}
	for folder := range known {
		if _, err = tx.ExecContext(ctx, "DELETE FROM playback WHERE root=? AND folder=?", m.ID, folder); err != nil {
			return res, err
		}
		res.Removed++
	}
	return res, tx.Commit()
}

// Older databases store a mount name or relative path in playback.title.
// Derive the public name from the folder even before the next scan.
func publicPlaybackTitle(folder string) string {
	name := path.Base(strings.ReplaceAll(folder, "\\", "/"))
	if name == "." || name == "/" {
		return "直下の作品"
	}
	return name
}

func (s *Store) Playback(ctx context.Context, id string) ([]Work, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT p.id,p.tracks,p.root,p.folder,i.identity, EXISTS(SELECT 1 FROM visible_links WHERE source=p.id) FROM playback p JOIN mounts m ON m.id=p.root JOIN mount_identity i ON i.id=p.root WHERE m.enabled AND m.configured AND (?='' OR p.id=?)`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Work{}
	for rows.Next() {
		var w Work
		var raw string
		if err = rows.Scan(&w.ID, &raw, &w.root, &w.folder, &w.identity, &w.Linked); err != nil {
			return nil, err
		}
		m, ok := s.Mount(w.root)
		if !ok || (m.Kind != "audio" && m.Kind != "video") {
			continue
		}
		if err = json.Unmarshal([]byte(raw), &w.Tracks); err != nil {
			return nil, err
		}
		w.Title = publicPlaybackTitle(w.folder)
		w.readNames()
		out = append(out, w)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b Work) int {
		return cmp.Or(archive.NaturalCompare(a.Title, b.Title), strings.Compare(a.ID, b.ID))
	})
	fallback := make(map[string]string, len(out))
	for _, w := range out {
		fallback[w.ID] = w.Title
	}
	meta, err := s.loadMeta(ctx, fallback)
	if err != nil {
		return nil, err
	}
	tags, err := s.playbackTags(ctx, id)
	if err != nil {
		return nil, err
	}
	infos, err := s.acceptedVideos(ctx, id)
	if err != nil {
		return nil, err
	}
	for i := range out {
		w := &out[i]
		if p, ok := infos[w.ID]; ok && slices.ContainsFunc(w.Tracks, isVideo) {
			w.Info = &VideoInfo{Studio: p.Studio, Premiered: p.Premiered, Actors: p.Actors}
			if p.Cover != nil {
				w.Info.Cover = p.Cover.Hash[:16]
			}
			w.inform(p.Title)
		}
		w.Meta, w.Tags = meta[w.ID], tags[w.ID]
		if w.Meta != nil && w.Meta.TitleSource == metadata.Manual {
			w.correct(w.Meta.Title)
		}
	}
	return out, nil
}

func (s *Store) OpenTrack(w Work, t Track) (*os.File, error) {
	m, ok := s.Mount(w.root)
	if !ok || t.Mime == "" {
		return nil, ErrUnavailable
	}
	dir, err := os.OpenRoot(m.Path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	identity, err := fsid.RootID(dir)
	if err != nil || identity != w.identity {
		return nil, ErrReplacement
	}
	rel := path.Join(w.folder, t.Name)
	info, err := dir.Lstat(rel)
	if err != nil || !info.Mode().IsRegular() {
		return nil, ErrUnavailable
	}
	return dir.Open(rel)
}
