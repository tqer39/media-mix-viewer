package owner

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
	"time"
)

// Name is the tag's file in a folder of books. Scans of this and of earlier
// versions skip names that begin with a dot.
const Name = ".mmv-owner"

const (
	version = 1
	// No version may write a longer tag: a cut one would pass for broken, and could
	// be replaced.
	limit = 4 << 10
)

var (
	// ErrBroken means that the file is there but is no tag anyone wrote whole.
	ErrBroken = errors.New("置き場の印が壊れています")
	// ErrNewer means that a later version of this program wrote the tag.
	ErrNewer = errors.New("置き場の印は、新しい版が書いたものです")
	// ErrChanged means that the tag is not the one the caller has seen.
	ErrChanged = errors.New("置き場の印が、見た後に変わりました")
)

// Tag says which database may change the books of a folder, and since when. It
// names no work, path or computer.
type Tag struct {
	ID
	Since time.Time
}

type record struct {
	Version int    `json:"v"`
	File    string `json:"file"`
	Born    string `json:"born"`
	Since   string `json:"since"`
	Sum     string `json:"sum"`
}

func (r record) sum() string {
	r.Sum = ""
	raw, _ := json.Marshal(r) // strings and a number cannot fail
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func encode(t Tag) []byte {
	r := record{Version: version, File: t.File, Born: t.Born, Since: t.Since.UTC().Format(time.RFC3339)}
	r.Sum = r.sum()
	raw, _ := json.Marshal(r)
	return append(raw, '\n')
}

func decode(raw []byte) (Tag, error) {
	// Only the version keeps its form in later ones.
	var form struct {
		Version int `json:"v"`
	}
	if json.Unmarshal(raw, &form) == nil && form.Version > version {
		return Tag{}, ErrNewer
	}
	var r record
	if err := json.Unmarshal(raw, &r); err != nil {
		return Tag{}, ErrBroken
	}
	since, err := time.Parse(time.RFC3339, r.Since)
	if err != nil || r.Version != version || r.File == "" || r.Sum != r.sum() {
		return Tag{}, ErrBroken
	}
	return Tag{ID{r.File, r.Born}, since}, nil
}

// Read returns the tag of a folder. The second value stands for exactly what is
// there, whole or not, and is what Replace asks for. The error is os.ErrNotExist
// if there is no tag, ErrBroken or ErrNewer, or a failure to read. No error of this
// package names a path.
func Read(dir *os.Root) (Tag, string, error) {
	t, seen, err := read(dir)
	return t, seen, pathless(err)
}

func read(dir *os.Root) (Tag, string, error) {
	st, err := dir.Lstat(Name)
	if err != nil {
		return Tag{}, "", err
	}
	if !st.Mode().IsRegular() {
		return Tag{}, "", ErrBroken
	}
	f, err := dir.Open(Name)
	if err != nil {
		return Tag{}, "", err
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err = errors.Join(err, f.Close()); err != nil {
		return Tag{}, "", err
	}
	sum := sha256.Sum256(raw)
	seen := hex.EncodeToString(sum[:])
	if len(raw) > limit {
		return Tag{}, seen, ErrBroken
	}
	t, err := decode(bytes.TrimSpace(raw))
	return t, seen, err
}

// Create writes the first tag of a folder. The error is os.ErrExist if another
// one is there, also if it came at the same moment. After any error the tag may be
// there all the same, if only the clearing up failed: read it again to know.
func Create(dir *os.Root, t Tag) error {
	return pathless(put(dir, t, func(temp string) error { return dir.Link(temp, Name) }))
}

// Replace changes the owner. It refuses if the tag is no longer the one that Read
// returned seen for. Of two at the same moment both may pass that test; the one that
// lost then nearly always gets ErrChanged too, and certainly finds out by the next
// comparison. After an error read the tag again, as for Create.
func Replace(dir *os.Root, t Tag, seen string) error {
	err := put(dir, t, func(temp string) error {
		_, now, err := Read(dir)
		if err != nil && !errors.Is(err, ErrBroken) && !errors.Is(err, ErrNewer) {
			return err
		}
		if now != seen {
			return ErrChanged
		}
		if errors.Is(err, ErrNewer) {
			return err
		}
		return dir.Rename(temp, Name)
	})
	if err == nil {
		err = holds(dir, t)
	}
	return pathless(err)
}

// holds tells whether the tag is still the one just written.
func holds(dir *os.Root, t Tag) error {
	_, now, err := read(dir)
	if sum := sha256.Sum256(encode(t)); err == nil && now != hex.EncodeToString(sum[:]) {
		return ErrChanged
	}
	return err
}

// put has the whole tag on the disk before it gets its name, so that an
// interruption leaves the earlier state or the new one, never a part.
func put(dir *os.Root, t Tag, publish func(temp string) error) (err error) {
	temp := Name + "-" + strings.ToLower(rand.Text()) + ".tmp"
	f, err := dir.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		if e := dir.Remove(temp); e != nil && !errors.Is(e, os.ErrNotExist) {
			err = errors.Join(err, e)
		}
	}()
	// Whatever the umask: it holds nothing private, and a server that later runs
	// as another user must be able to read it.
	_ = f.Chmod(0o644)
	_, err = f.Write(encode(t))
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err = publish(temp); err != nil {
		return err
	}
	return syncNames(dir)
}

// Windows has no portable way to flush a folder.
func syncNames(dir *os.Root) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	f, err := dir.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}
