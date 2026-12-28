package library

import (
	"context"
	"path"
	"slices"
	"strings"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
	"github.com/tqer39/media-mix-viewer/server/internal/videoname"
)

// workName is how a list shows an audio or video work. It is worked out from
// the stored folder and file names for every answer and never stored, so better
// rules need no new scan. The names of files and folders do not change.
type workName struct {
	DisplayTitle string `json:"displayTitle,omitempty"`
	// DisplaySource says where DisplayTitle comes from; path is the folder name
	// as it is.
	DisplaySource metadata.Source `json:"displaySource,omitempty"`
	Code          string          `json:"code,omitempty"`
}

// correct puts the title an administrator wrote first.
func (n *workName) correct(title string) {
	n.DisplayTitle, n.DisplaySource = title, metadata.Manual
}

// inform puts the title of accepted information before those of the names.
func (n *workName) inform(title string) {
	if title != "" {
		n.DisplayTitle, n.DisplaySource = title, metadata.VideoInfo
	}
}

// The other extensions of formats hold sound.
var videoExtensions = []string{".mp4", ".m4v", ".webm", ".avi", ".wmv", ".mkv", ".mov", ".mpg", ".mpeg", ".flv", ".ts", ".3gp"}

func isVideo(t Track) bool {
	return slices.Contains(videoExtensions, strings.ToLower(path.Ext(t.Name)))
}

// nameWork reads the names of a stored folder and its tracks. The folder's own
// name is used only, never its parents. Works without video keep the folder name.
func nameWork(folder string, tracks []Track) (workName, videoname.Result) {
	shown := publicPlaybackTitle(folder)
	name := workName{DisplayTitle: shown, DisplaySource: metadata.Path}
	var files []videoname.File
	for _, t := range tracks {
		if isVideo(t) {
			files = append(files, videoname.File{Name: t.Name, Playable: t.Mime != ""})
		}
	}
	if len(files) == 0 {
		return name, videoname.Result{}
	}
	if folder == "." {
		shown = ""
	}
	read := videoname.Read(shown, files)
	name.Code = read.Code
	switch {
	case read.Title != "" && read.FromFile:
		name.DisplayTitle, name.DisplaySource = read.Title, metadata.FileName
	case read.Title != "":
		name.DisplayTitle, name.DisplaySource = read.Title, metadata.Folder
	case read.Code != "":
		name.DisplayTitle, name.DisplaySource = read.Code, metadata.FileName
	}
	return name, read
}

// readNames fills what the names of the folder and the files say.
func (w *Work) readNames() {
	var read videoname.Result
	w.workName, read = nameWork(w.folder, w.Tracks)
	var videos []int
	for i, t := range w.Tracks {
		if isVideo(t) {
			videos = append(videos, i)
		}
	}
	for i, code := range read.FileCodes {
		w.Tracks[videos[i]].Code = code
	}
	if read.Parts == "" {
		return
	}
	w.Parts = &VideoParts{State: read.Parts, Count: len(videos)}
	// Put the parts in order. With sound in between, the files keep their order.
	if len(videos) == len(w.Tracks) {
		ordered := make([]Track, len(videos))
		for i, at := range read.Order {
			ordered[i] = w.Tracks[at]
		}
		w.Tracks = ordered
	}
}

// searchKey drops the differences between ABC123, abc-123 and ABC 123.
func searchKey(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || r == '_' || r == ' ' {
			return -1
		}
		return r
	}, foldName(s))
}

// matches reports whether q is in the shown title, the number or a video file name.
func (n workName) matches(q string, tracks []Track) bool {
	key := searchKey(q)
	if key == "" {
		return false
	}
	return strings.Contains(searchKey(n.DisplayTitle), key) || strings.Contains(searchKey(n.Code), key) ||
		slices.ContainsFunc(tracks, func(t Track) bool { return isVideo(t) && strings.Contains(searchKey(t.Name), key) })
}

// playbackTags lists the tags of one audio or video work, or of all of them.
// Only Playback uses it, for works the caller may see.
func (s *Store) playbackTags(ctx context.Context, id string) (map[string][]WorkTag, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT m.book_id,g.id,g.name FROM group_members m
 JOIN library_groups g ON g.id=m.group_id AND g.kind='tag'
 JOIN playback p ON p.id=m.book_id WHERE ?1='' OR p.id=?1 ORDER BY g.name,g.id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]WorkTag{}
	for rows.Next() {
		var work string
		var t WorkTag
		if err := rows.Scan(&work, &t.ID, &t.Name); err != nil {
			return nil, err
		}
		out[work] = append(out[work], t)
	}
	return out, rows.Err()
}
