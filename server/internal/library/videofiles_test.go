package library

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
)

// clips is a store with one mount of made-up videos.
type clips struct {
	*Store
	t    *testing.T
	root string
}

func newClips(t *testing.T) *clips {
	t.Helper()
	dir := t.TempDir()
	s := &clips{t: t, root: filepath.Join(dir, "clips")}
	s.Store = &Store{DB: empty.New(t, filepath.Join(dir, "s.db")), Root: filepath.Join(dir, "lib"), Extra: []config.Mount{{ID: "clips", Kind: "video", Path: s.root}}}
	for _, d := range []string{s.root, s.Root} {
		s.must(os.MkdirAll(d, 0o700))
	}
	s.must(s.ConfigureMounts())
	s.must(s.Register(t.Context(), "clips", true))
	return s
}

func (s *clips) must(err error) {
	s.t.Helper()
	if err != nil {
		s.t.Fatal(err)
	}
}

func (s *clips) put(name string, content []byte) {
	s.t.Helper()
	file := filepath.Join(s.root, filepath.FromSlash(name))
	s.must(os.MkdirAll(filepath.Dir(file), 0o700))
	s.must(os.WriteFile(file, content, 0o600))
}

func (s *clips) work(folder, id string) {
	s.t.Helper()
	s.put(folder+"/"+folder+".mp4", []byte("x"))
	s.put(folder+"/movie.nfo", []byte("<movie><title>題名 "+folder+"</title><metatubeid>"+id+"</metatubeid></movie>"))
}

func (s *clips) scan() {
	s.t.Helper()
	_, err := s.ScanRoots(s.t.Context(), "clips", slog.New(slog.DiscardHandler), nil, false)
	s.must(err)
}

func (s *clips) read() VideoReading {
	s.t.Helper()
	n, err := s.ReadVideos(s.t.Context(), func(VideoReading) {})
	s.must(err)
	return n
}

func (s *clips) item(view VideoView, folder string) VideoInfoItem {
	s.t.Helper()
	p, err := s.VideoInfo(s.t.Context(), view, Window{})
	s.must(err)
	for _, i := range p.Items {
		if i.Folder == folder {
			return i
		}
	}
	s.t.Fatalf("%s is not in %s: %+v", folder, view, p.Counts)
	return VideoInfoItem{}
}

func jpegOf(t *testing.T, w, h int) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := jpeg.Encode(&out, image.NewGray(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestCoverName(t *testing.T) {
	t.Parallel()
	for want, names := range map[string][]string{
		"poster.jpg":         {"ABC-123-poster.jpg", "poster.jpg", "folder.jpg", "fanart.jpg"},
		"Folder.JPEG":        {"Folder.JPEG", "ABC-123-poster.jpg"},
		"ABC-123-poster.jpg": {"ABC-123-poster.jpg", "landscape.jpg"},
		"fanart.jpg":         {"fanart.jpg", "ABC-123-thumb.jpg"},
		"":                   {"poster.png", "ABC-123.jpg", "myposter.jpg", "movie.nfo"},
	} {
		f := &videoFolder{files: map[string]os.FileInfo{}}
		for _, n := range names {
			f.files[n] = nil
		}
		if got := f.coverName(); got != want {
			t.Errorf("%v: %q, want %q", names, got, want)
		}
	}
}

// A picture that does not fit is left out; the information is offered without it.
func TestReadVideosCoverLimits(t *testing.T) {
	t.Parallel()
	s := newClips(t)
	good := jpegOf(t, 40, 60)
	padded := func(size int) []byte { return append(bytes.Clone(good), make([]byte, size-len(good))...) }
	// The size a JPEG claims, which would be the memory to decode it.
	claims := func(w, h uint16) []byte {
		raw := bytes.Clone(good)
		at := bytes.Index(raw, []byte{0xff, 0xc0}) + 5
		binary.BigEndian.PutUint16(raw[at:], h)
		binary.BigEndian.PutUint16(raw[at+2:], w)
		return raw
	}
	bad := map[string]bool{}
	for i, c := range []struct {
		name  string
		cover []byte
		bad   bool
	}{
		{"good", good, false}, {"text", []byte("text"), true}, {"cut", good[:20], true}, {"none", []byte{}, true},
		{"largest", padded(coverBytes), false}, {"too large", padded(coverBytes + 1), true},
		{"most pixels", claims(10000, 5000), false}, {"too many pixels", claims(10000, 5001), true},
		{"png", []byte("\x89PNG\r\n\x1a\n"), true},
	} {
		folder := fmt.Sprintf("ABC-10%d", i)
		s.work(folder, "Other:"+folder)
		s.put(folder+"/poster.jpg", c.cover)
		bad[folder] = c.bad
	}
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		s.must(os.Chmod(filepath.Join(s.root, "ABC-100", "poster.jpg"), 0))
		bad["ABC-100"] = true
	}
	s.scan()
	if n := s.read(); n.Unreadable != 0 || n.Read != 9 {
		t.Fatalf("read: %+v", n)
	}
	for folder, bad := range bad {
		if i := s.item(ViewSame, folder); (i.Cover == "") != bad || i.Title == "" {
			t.Errorf("%s: %+v", folder, i)
		}
	}
}

func TestReadVideosFollowsNoLink(t *testing.T) {
	t.Parallel()
	s := newClips(t)
	outside := t.TempDir()
	s.must(os.WriteFile(filepath.Join(outside, "movie.nfo"), []byte("<movie><title>外</title></movie>"), 0o600))
	s.must(os.WriteFile(filepath.Join(outside, "ABC-124.mp4"), []byte("x"), 0o600))
	for _, f := range []string{"ABC-123", "ABC-124", "ABC-125"} {
		s.work(f, "Other:"+f)
	}
	s.scan()
	swap := func(name, to string) {
		t.Helper()
		file := filepath.Join(s.root, filepath.FromSlash(name))
		s.must(os.RemoveAll(file))
		if err := os.Symlink(to, file); err != nil {
			t.Skip("no links here:", err)
		}
	}
	swap("ABC-123/movie.nfo", filepath.Join(outside, "movie.nfo"))
	swap("ABC-124", outside)
	if n := s.read(); n.Unreadable != 2 || n.Read != 1 {
		t.Fatalf("read: %+v", n)
	}
}

// A mount that is gone keeps what is there, and is not asked for every work.
func TestReadVideosWithoutTheMount(t *testing.T) {
	t.Parallel()
	s := newClips(t)
	s.work("ABC-123", "Other:ABC-123")
	s.work("ABC-124", "Other:ABC-124")
	s.scan()
	s.read()
	s.must(os.Rename(s.root, s.root+"-away"))
	if n := s.read(); n.Unreadable != 2 {
		t.Fatalf("read: %+v", n)
	}
	i := s.item(ViewSame, "ABC-123")
	s.must(s.SetVideoScope(t.Context(), true))
	if _, err := s.AcceptVideos(t.Context(), []VideoChoice{{ID: i.ID, Version: i.Version}}, 0); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("accepted without the files: %v", err)
	}
	s.must(os.Rename(s.root+"-away", s.root))
	if n := s.read(); n.Read != 2 {
		t.Fatalf("read: %+v", n)
	}
}

// Accepting reads the files first. What another person decides meanwhile counts.
func TestAcceptVideosWaitsForNoDisk(t *testing.T) {
	t.Parallel()
	for name, meanwhile := range map[string]struct {
		do   func(*clips, VideoInfoItem) error
		want error
	}{
		"nothing": {func(*clips, VideoInfoItem) error { return nil }, nil},
		"a wrong work": {func(s *clips, i VideoInfoItem) error {
			_, err := s.RemoveVideo(s.t.Context(), i.ID, i.Version, true)
			return err
		}, ErrVideoInfoStopped},
		"a wrong work, and on again": {func(s *clips, i VideoInfoItem) error {
			if _, err := s.RemoveVideo(s.t.Context(), i.ID, i.Version, true); err != nil {
				return err
			}
			_, err := s.ResumeVideos(s.t.Context(), 1)
			return err
		}, ErrVideoInfoChanged},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newClips(t)
			s.work("ABC-123", "Other:ABC-123")
			s.work("ABC-124", "Other:ABC-124")
			s.scan()
			s.read()
			s.must(s.SetVideoScope(t.Context(), true))
			accept := func(i VideoInfoItem) error {
				_, err := s.AcceptVideos(t.Context(), []VideoChoice{{ID: i.ID, Version: i.Version}}, 0)
				return err
			}
			s.must(accept(s.item(ViewSame, "ABC-123")))
			shown, waits := s.item(ViewAccepted, "ABC-123"), s.item(ViewSame, "ABC-124")

			s.videoGate.Lock() // the disk is busy
			done := make(chan error, 1)
			go func() { done <- accept(waits) }()
			select {
			case err := <-done:
				t.Fatalf("accepted without reading: %v", err)
			case <-time.After(50 * time.Millisecond):
			}
			err := meanwhile.do(s, shown)
			s.videoGate.Unlock()
			s.must(err)
			if err := <-done; !errors.Is(err, meanwhile.want) {
				t.Fatalf("%v, want %v", err, meanwhile.want)
			}
		})
	}
}

// The screens stay quick with many works, whose letters are all the same.
func TestVideoInfoManyWorks(t *testing.T) {
	t.Parallel()
	s := newClips(t)
	s.work("ABC-00001", "Other:ABC-00001")
	s.scan()
	const works = 3000
	tx, err := s.DB.BeginTx(t.Context(), nil)
	s.must(err)
	for i := range works {
		id, folder := fmt.Sprintf("w%d", i), fmt.Sprintf("ABC-%05d", i+10000)
		payload := fmt.Sprintf(`{"title":"題名","tags":[{"text":"fanza:300abc%05d"}]}`, i+10000)
		_, err := tx.Exec("INSERT INTO playback(id,root,folder,title,tracks) VALUES(?,'clips',?,?,?)", id, folder, folder, `[{"id":"t","name":"`+folder+`.mp4","mime":"video/mp4"}]`)
		s.must(err)
		s.must(saveVideoMark(t.Context(), tx, id, "A"))
		s.must(putInfo(t.Context(), tx, id, "A", payload))
	}
	s.must(tx.Commit())
	begun := time.Now()
	p, err := s.VideoInfo(t.Context(), ViewSame, Window{Limit: 20})
	s.must(err)
	t.Logf("%d works: %v", works, time.Since(begun))
	if p.Total != works || len(p.Items) != 20 {
		t.Fatalf("%d of %d: %+v", len(p.Items), p.Total, p.Counts)
	}
}
