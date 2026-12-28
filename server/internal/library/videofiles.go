package library

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
	"github.com/tqer39/media-mix-viewer/server/internal/nfo"
	"github.com/tqer39/media-mix-viewer/server/internal/videomatch"
)

const (
	infoFile = "movie.nfo"

	coverBytes  = 20 << 20
	coverPixels = 50_000_000
)

// errVideoUnreadable is about the files of one work. What was read before stays.
var errVideoUnreadable = errors.New("the information next to a video cannot be read")

// errVideoPicture is a file that is no cover, whenever it is read. The title is of
// use without it. One that changes meanwhile, or a disk that fails, is not that.
var errVideoPicture = fmt.Errorf("%w: not a cover", errVideoUnreadable)

// videoPayload is what is kept of one work, and nothing else of the file.
type videoPayload struct {
	Title     string           `json:"title,omitempty"`
	Studio    string           `json:"studio,omitempty"`
	Premiered string           `json:"premiered,omitempty"`
	Actors    []string         `json:"actors,omitempty"`
	Tags      []videomatch.Tag `json:"tags,omitempty"`
	// MoreInfo says that there are other information files, which are not opened.
	MoreInfo bool        `json:"moreInfo,omitempty"`
	Cover    *videoCover `json:"cover,omitempty"`
}

type videoCover struct {
	Name string `json:"name"`
	// Hash is of the content: a picture that was exchanged is never shown.
	Hash string `json:"hash"`
}

// videoFolder is the open folder of one work.
type videoFolder struct {
	dir   *os.Root
	files map[string]fs.FileInfo
}

// openVideoFolder goes down one step at a time and follows no link.
func (s *Store) openVideoFolder(w videoWork) (*videoFolder, error) {
	m, ok := s.Mount(w.root)
	if !ok {
		return nil, ErrUnavailable
	}
	dir, err := os.OpenRoot(m.Path)
	if err != nil {
		return nil, ErrUnavailable
	}
	keep := false
	defer func() {
		if !keep {
			_ = dir.Close()
		}
	}()
	if identity, err := fsid.RootID(dir); err != nil || identity != w.identity {
		return nil, ErrUnavailable
	}
	if w.folder != "." {
		for _, step := range strings.Split(w.folder, "/") {
			seen, err := dir.Lstat(step)
			if err != nil || !seen.IsDir() {
				return nil, errVideoUnreadable
			}
			next, err := dir.OpenRoot(step)
			if err != nil {
				return nil, errVideoUnreadable
			}
			_ = dir.Close()
			dir = next
			if opened, err := dir.Stat("."); err != nil || !os.SameFile(seen, opened) {
				return nil, errVideoUnreadable
			}
		}
	}
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return nil, errVideoUnreadable
	}
	f := &videoFolder{dir, map[string]fs.FileInfo{}}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, errVideoUnreadable
		}
		f.files[e.Name()] = info
	}
	keep = true
	return f, nil
}

func (f *videoFolder) close() { _ = f.dir.Close() }

// mark is what a scan at this moment would store.
func (f *videoFolder) mark() string {
	var videos []videoFile
	for name, info := range f.files {
		if isVideo(Track{Name: name}) {
			videos = append(videos, videoFile{name, info.Size(), info.ModTime().Unix()})
		}
	}
	return videoMark(videos)
}

// read opens the file that was listed, once, and refuses one that changes.
func (f *videoFolder) read(name string, limit int64) ([]byte, error) {
	listed, ok := f.files[name]
	if !ok || listed.Size() > limit {
		return nil, errVideoUnreadable
	}
	file, err := f.dir.Open(name)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errVideoUnreadable, err)
	}
	defer func() { _ = file.Close() }()
	same := func() bool {
		now, err := file.Stat()
		return err == nil && now.Mode().IsRegular() && os.SameFile(listed, now) && now.Size() == listed.Size() && now.ModTime().Equal(listed.ModTime())
	}
	if !same() {
		return nil, errVideoUnreadable
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) != listed.Size() || !same() {
		return nil, errVideoUnreadable
	}
	return data, nil
}

// Names of a cover, upright ones first.
var coverNames = [][]string{{"poster", "folder", "cover", "default", "movie"}, {"landscape", "thumb", "fanart", "backdrop"}}

// coverName picks the picture that shows the whole work: by its name alone
// before one that adds it to another name (ABC-123-poster.jpg).
func (f *videoFolder) coverName() string {
	names := make([]string, 0, len(f.files))
	for name := range f.files {
		if ext := strings.ToLower(path.Ext(name)); ext == ".jpg" || ext == ".jpeg" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, group := range coverNames {
		for _, fits := range []func(stem, word string) bool{
			func(stem, word string) bool { return stem == word },
			func(stem, word string) bool { return strings.HasSuffix(stem, "-"+word) },
		} {
			for _, word := range group {
				for _, name := range names {
					if fits(strings.ToLower(strings.TrimSuffix(name, path.Ext(name))), word) {
						return name
					}
				}
			}
		}
	}
	return ""
}

// cover reads a picture and gives the hash of exactly what it read.
func (f *videoFolder) cover(name string) ([]byte, string, error) {
	if info := f.files[name]; info != nil && info.Size() > coverBytes {
		return nil, "", errVideoPicture
	}
	data, err := f.read(name, coverBytes)
	if errors.Is(err, fs.ErrPermission) {
		return nil, "", errVideoPicture
	}
	if err != nil {
		return nil, "", err
	}
	size, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || size.Width <= 0 || size.Height <= 0 || size.Width > coverPixels/size.Height {
		return nil, "", errVideoPicture
	}
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:]), nil
}

// payload is empty for a folder without the information file.
func (f *videoFolder) payload() (string, error) {
	var p videoPayload
	found := false
	for name := range f.files {
		if name == infoFile {
			found = true
		} else if strings.EqualFold(path.Ext(name), ".nfo") {
			p.MoreInfo = true
		}
	}
	if !found {
		// A link or a folder of that name is not followed, but it is not nothing.
		if _, err := f.dir.Lstat(infoFile); !errors.Is(err, fs.ErrNotExist) {
			return "", errVideoUnreadable
		}
		return "", nil
	}
	data, err := f.read(infoFile, nfo.Max)
	if err != nil {
		return "", err
	}
	info, err := nfo.Parse(data)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errVideoUnreadable, err)
	}
	p.Title, p.Studio, p.Premiered, p.Actors, p.Tags = info.Title, info.Studio, info.Premiered, info.Actors, info.Tags
	if name := f.coverName(); name != "" {
		_, hash, err := f.cover(name)
		if err == nil {
			p.Cover = &videoCover{name, hash}
		} else if !errors.Is(err, errVideoPicture) {
			return "", err
		}
	}
	raw, err := json.Marshal(p)
	return string(raw), err
}

// A folder must answer within this time.
const videoPatience = 30 * time.Second

// inVideoFolder runs f in the folder of a work. One at a time, so that covers and
// information never keep a disk from the pages people read.
func inVideoFolder[T any](ctx context.Context, s *Store, w videoWork, f func(*videoFolder) (T, error)) (T, error) {
	var zero T
	s.videoGate.Lock()
	defer s.videoGate.Unlock()
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	out, err := fsid.Bounded(ctx, "video-info:"+w.identity, videoPatience, nil, func(context.Context, func(struct{})) (T, error) {
		folder, err := s.openVideoFolder(w)
		if err != nil {
			return zero, err
		}
		defer folder.close()
		return f(folder)
	})
	if errors.Is(err, context.DeadlineExceeded) {
		err = ErrUnavailable
	}
	return out, err
}

type videoRead struct{ mark, payload string }

func (r videoRead) now() videoNow { return videoNow{r.mark, infoDigest(r.mark, r.payload)} }

// readVideo reads what lies next to a video now. The mark comes from the same
// listing, so the two belong together.
func (s *Store) readVideo(ctx context.Context, w videoWork) (videoRead, error) {
	return inVideoFolder(ctx, s, w, func(f *videoFolder) (videoRead, error) {
		payload, err := f.payload()
		return videoRead{f.mark(), payload}, err
	})
}
