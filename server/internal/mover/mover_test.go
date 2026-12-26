package mover

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

const testNumber = number("0123456789abcdef0123456789abcdef")

func bookID(rel string) string { return library.ID("book", library.RootLibrary, rel) }

// Every combination of the table in docs/mover.md.
func TestMountKind(t *testing.T) {
	const mounts = `22 27 0:20 / /sys rw,nosuid shared:7 - sysfs sysfs rw
41 27 8:17 /books /library rw,relatime shared:1 master:2 - ext2 /dev/sdb1 rw
42 27 8:1 / /my\040-\040ext2 rw - ext4 /dev/sda1 rw
43 27 8:2 / /cut
`
	for dev, want := range map[string]string{"8:17": "ext2", "8:1": "ext4", "0:20": "sysfs", "8:2": "", "8:7": "", "27": ""} {
		if got := mountKind(mounts, dev); got != want {
			t.Errorf("%s: %q, want %q", dev, got, want)
		}
	}
}

func TestDecide(t *testing.T) {
	all := []seen{seenAbsent, seenSame, seenOther, seenUnclear}
	for _, s := range []state{stateMoving, stateTrashed, stateRestoring, statePurging} {
		for _, inTrash := range all {
			for _, original := range all {
				want, check := s, reason("")
				switch {
				case inTrash == seenUnclear || original == seenUnclear:
					check = checkUnclear
				case inTrash == seenOther:
					check = checkDifferent
				case inTrash == seenSame && original == seenSame:
					check = checkBoth
				case inTrash == seenSame:
					want = stateTrashed
				case original == seenSame:
					want = stateRestored
				case s == statePurging:
					want = statePurged
				default:
					check = checkMissing
				}
				if got, why := decide(s, inTrash, original); got != want || why != check {
					t.Errorf("%s, trash %d, original %d: %s %q, want %s %q", s, inTrash, original, got, why, want, check)
				}
				for _, end := range []state{stateRestored, statePurged} {
					if got, why := decide(end, inTrash, original); got != end || why != "" {
						t.Errorf("%s changed to %s %q", end, got, why)
					}
				}
			}
		}
	}
}

func TestValidPath(t *testing.T) {
	for _, rel := range []string{"a.cbz", "a/b.CBZ", "本/第1巻.cbz", "\x83\x65\x83\x58\x83\x67\n.cbz", "a b/c d.cbz", strings.Repeat("a", 4091) + ".cbz"} {
		if !validPath(rel, bookID(rel)) {
			t.Errorf("refused %q", rel)
		}
	}
	for _, rel := range []string{"", "/a.cbz", "../a.cbz", "a/../b.cbz", "a//b.cbz", "a/./b.cbz", ".a.cbz", ".cbz", "a/.b/c.cbz",
		".mmv-trash/" + testNumber.book(), ".mmv-trash/a.cbz", ".mmv-owner", "a.cbz/", "a.zip", "a", "a\x00.cbz", strings.Repeat("a", 4092) + ".cbz"} {
		if validPath(rel, bookID(rel)) {
			t.Errorf("accepted %q", rel)
		}
	}
	if validPath("a.cbz", bookID("b.cbz")) {
		t.Error("accepted the ID of another book")
	}
}

func TestRecords(t *testing.T) {
	r := record{summary: summary{Version: recordVersion, Number: testNumber, ID: bookID("\x83\n.cbz"), State: stateMoving, Moved: stamp{5, 6}},
		Path: []byte("\x83\n.cbz"), identity: identity{1, 2, 3}}
	raw := encode(r)
	if got, err := decodeRecord(raw, testNumber); err != nil || !bytes.Equal(encode(got), raw) {
		t.Fatal(got, err)
	}
	for name, bad := range map[string][]byte{
		"cut":           raw[:len(raw)/2],
		"empty":         nil,
		"two":           append(slices.Clone(raw), raw...),
		"later version": bytes.Replace(raw, []byte(`"v":1`), []byte(`"v":2`), 1),
		"unknown field": bytes.Replace(raw, []byte(`"v":1`), []byte(`"v":1,"x":1`), 1),
		"unknown state": bytes.Replace(raw, []byte(`"moving"`), []byte(`"gone"`), 1),
		"other path":    bytes.Replace(raw, encode([]byte("\x83\n.cbz"))[:4], encode([]byte("\x84\n.cbz"))[:4], 1),
		"no end":        bytes.Replace(raw, []byte(`"moving"`), []byte(`"restored"`), 1),
	} {
		if _, err := decodeRecord(bad, testNumber); err == nil {
			t.Error("accepted", name)
		}
	}
	if _, err := decodeRecord(raw, number(strings.Repeat("0", 32))); err == nil {
		t.Error("accepted the record under another name")
	}

	line := encode(summary{Version: recordVersion, Number: testNumber, ID: "x", State: stateRestored, Ended: &stamp{7, 8}})
	if got, err := decodeFinished(append(slices.Clone(line), line...)); err != nil || len(got) != 2 {
		t.Fatal(got, err)
	}
	for name, bad := range map[string][]byte{"cut": line[:len(line)-1], "half": line[:9], "empty line": append(slices.Clone(line), '\n'),
		"not finished": encode(r.summary)} {
		if _, err := decodeFinished(bad); err == nil {
			t.Error("accepted", name)
		}
	}
}

// A day has to pass by both clocks.
func TestWithin(t *testing.T) {
	const d = int64(24 * 60 * 60)
	s := stamp{1000, 50}
	for _, c := range []struct {
		now  stamp
		want bool
	}{
		{stamp{1000 + d, 50 + d}, false},
		{stamp{1000 + d - 1, 50 + d}, true},
		{stamp{1000 + d, 50 + d - 1}, true},
		{stamp{1000 + 400*d, 50}, true}, // the clock was put forward
		{stamp{0, 50 + 2*d}, true},      // or back
	} {
		if got := s.within(day24, c.now); got != c.want {
			t.Errorf("%v: %v", c.now, got)
		}
	}
}

const day24 = 24 * time.Hour

func TestContact(t *testing.T) {
	var c contact
	at := time.Now()
	hear := func(d time.Duration, want int64) {
		t.Helper()
		at = at.Add(d)
		if c.heard(at, true); c.elapsed() != want {
			t.Fatal(c.elapsed(), want)
		}
	}
	hear(0, 0)
	hear(time.Minute, 60)
	hear(contactGap, 180)
	hear(contactGap+1, 180)
	hear(time.Minute, 240)
	hear(-time.Hour, 240)
	c.resume(100)
	hear(time.Minute, 240) // the first after a pause says nothing
	c.resume(1000)
	hear(time.Minute, 1000)
	hear(time.Minute, 1060)
}

func TestLoad(t *testing.T) {
	good := map[string]string{"MMV_MOVER_ALLOW_UID": "65532", "MMV_MOVER_MARKER": string(testNumber)}
	load := func(name, value string) (Config, error) {
		env := maps.Clone(good)
		env[name] = value
		return Load(func(k string) (string, bool) { v, ok := env[k]; return v, ok }, true)
	}
	c, err := load("", "")
	if err != nil || c.ViewerUID != 65532 || c.Marker != testNumber || c.DayLimit != 300 || c.TotalLimit != 1000 || c.PurgeAsked {
		t.Fatalf("%+v %v", c, err)
	}
	for name, values := range map[string][]string{
		"MMV_MOVER_ALLOW_UID":   {"", "0", "-1", "x", "4294967296"},
		"MMV_MOVER_MARKER":      {"", "x", strings.ToUpper(string(testNumber)), string(testNumber[1:])},
		"MMV_MOVER_DAY_LIMIT":   {"0", "x", "100001"},
		"MMV_MOVER_TOTAL_LIMIT": {"0", "-5"},
		"MMV_MOVER_PURGE":       {"1", "yes"},
	} {
		for _, v := range values {
			if _, err := load(name, v); err == nil {
				t.Errorf("accepted %s=%q", name, v)
			}
		}
	}
	if c, err := load("MMV_MOVER_PURGE", "true"); err != nil || !c.PurgeAsked {
		t.Error(c, err)
	}
}

// onlyLooking is everything that the package may use of unix and os outside
// change_linux.go. None of it changes a file. Constants are fine, except those that
// open a file for writing.
var onlyLooking = strings.Fields(`unix.Fstat unix.Fstatat unix.Stat unix.Lstat unix.Fstatfs unix.Open unix.Openat2 unix.Flock unix.Umask
 unix.GetsockoptUcred unix.Stat_t unix.Statfs_t unix.OpenHow unix.Ucred os.File os.NewFile os.Geteuid
 unix.Major unix.Minor os.Readlink os.ReadFile`)

// changes are all the places in change_linux.go that change something, as written.
var changes = map[string][]string{
	"moveBook": {"unix.Renameat2(fd(from), name, fd(to), newName, unix.RENAME_NOREPLACE)"},
	"writeOwn": {"unix.Openat(fd(trash), temp.name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)",
		"f.Write(data)", "unix.Renameat(fd(trash), temp.name, fd(trash), name.name)"},
	"removeOwn":   {"unix.Unlinkat(fd(trash), name.name, 0)"},
	"makeProbe":   {"unix.Openat(fd(trash), probeFile, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)"},
	"removeProbe": {"unix.Unlinkat(fd(dir), name, 0)"},
	"makeFolder": {"unix.Mkdirat(fd(parent), temp, 0o700)", "unix.Fchown(fd(dir), -1, int(want.Gid))", "unix.Fchmod(fd(dir), want.Mode&0o7777)",
		"unix.Renameat2(fd(parent), temp, fd(parent), name, unix.RENAME_NOREPLACE)"},
	"removeFolder": {"unix.Unlinkat(fd(parent), folderPrefix+string(n), unix.AT_REMOVEDIR)"},
	"removeSocket": {"unix.Unlink(path)"},
	"makeTrash": {"unix.Mkdirat(fd(library), temp, 0o700)", "unix.Fchmod(fd(trash), 0o700)",
		"unix.Renameat2(fd(library), temp, fd(library), trashFolder, unix.RENAME_NOREPLACE)"},
}

// ownNames are the only ways to get a name that removeOwn and writeOwn take.
var ownNames = []string{"ownName{markerFile}", "ownName{lockFile}", "ownName{stateFile}", "ownName{finishedFile}", "ownName{ownerFile}",
	"ownName{string(n) + recordSuffix}", "ownName{o.name + tempSuffix}"}

// A book is deleted by unlinking it, by renaming something over it, or by writing
// into it. This reads the program and fails if there is a way to do any of these
// that is not listed above, so that whoever adds one has to explain it.
func TestOnlyOwnFilesAreRemoved(t *testing.T) {
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	text := func(n ast.Node) string {
		var b strings.Builder
		if err := printer.Fprint(&b, fset, n); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	allowed := strings.Fields("context crypto/sha256 encoding/hex encoding/json errors fmt io log/slog net net/http os path path/filepath slices strconv strings sync time bytes " +
		"golang.org/x/sys/unix github.com/tqer39/media-mix-viewer/server/internal/library github.com/tqer39/media-mix-viewer/server/internal/owner")
	found, names := map[string][]string{}, []string{}
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range file.Imports {
			if name := strings.Trim(i.Path.Value, `"`); !slices.Contains(allowed, name) || i.Name != nil {
				t.Errorf("%s imports %s", path, name)
			}
		}
		called, named := map[ast.Expr]bool{}, map[ast.Expr]bool{}
		for _, d := range file.Decls {
			in := ""
			if f, ok := d.(*ast.FuncDecl); ok {
				in = f.Name.Name
			}
			ast.Inspect(d, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CompositeLit:
					if n.Type != nil && text(n.Type) == "ownName" {
						names = append(names, text(n))
					}
					if n.Type != nil && text(n.Type) == "unix.OpenHow" && !strings.Contains(text(n), "Flags:") {
						t.Errorf("%s: %s opens with %s", path, in, text(n))
					}
				case *ast.AssignStmt:
					for _, to := range n.Lhs {
						if s, ok := to.(*ast.SelectorExpr); ok && (s.Sel.Name == "name" || s.Sel.Name == "Flags") {
							t.Errorf("%s: %s sets %s", path, in, text(to))
						}
					}
				case *ast.RangeStmt:
					for _, to := range []ast.Expr{n.Key, n.Value} {
						if _, ok := to.(*ast.SelectorExpr); ok {
							t.Errorf("%s: %s sets %s", path, in, text(to))
						}
					}
				case *ast.UnaryExpr:
					if s, ok := n.X.(*ast.SelectorExpr); ok && n.Op == token.AND && (s.Sel.Name == "name" || s.Sel.Name == "Flags") {
						t.Errorf("%s: %s takes %s", path, in, text(n))
					}
				case *ast.StructType:
					// Such a value could become an ownName without saying so.
					if f := n.Fields.List; len(f) == 1 && len(f[0].Names) == 1 && f[0].Names[0].Name == "name" && !named[n] {
						t.Errorf("%s: %s has a struct like ownName without a type of its own", path, in)
					}
				case *ast.TypeSpec:
					named[n.Type] = !n.Assign.IsValid() // an alias is no type of its own
					if text(n.Type) == "ownName" {
						t.Errorf("%s: %s is another name for ownName", path, n.Name.Name)
					}
				case *ast.ArrayType:
					if text(n.Elt) == "ownName" {
						t.Errorf("%s: %s has a list of ownName, which could be written without saying so", path, in)
					}
				case *ast.MapType:
					if text(n.Key) == "ownName" || text(n.Value) == "ownName" {
						t.Errorf("%s: %s has a map of ownName, which could be written without saying so", path, in)
					}
				case *ast.KeyValueExpr:
					if text(n.Key) == "Flags" && !readingFlags(n.Value, in, text) {
						t.Errorf("%s: %s opens with %s", path, in, text(n.Value))
					}
				case *ast.Ident:
					if n.Name == "openInside" && in != "openInside" && !called[n] {
						t.Errorf("%s: %s uses openInside without calling it", path, in)
					}
				case *ast.CallExpr:
					called[n.Fun] = true
					if at, ok := map[string]int{"unix.Open": 1, "openInside": 2}[text(n.Fun)]; ok && !readingFlags(n.Args[at], in, text) {
						t.Errorf("%s: %s opens with %s", path, in, text(n.Args[at]))
					}
					if text(n.Fun) == "ownName" {
						t.Errorf("%s: %s makes an ownName by %s", path, in, text(n))
					}
					// A number becomes part of file names, so every one is checked first.
					if text(n.Fun) == "number" && in != "parseNumber" {
						t.Errorf("%s: %s makes a number without parseNumber", path, in)
					}
					if path == "change_linux.go" && changing(text(n.Fun)) {
						found[in] = append(found[in], text(n))
					}
				case *ast.SelectorExpr:
					s := text(n)
					pkg, name, _ := strings.Cut(s, ".")
					// In a variable, a function would be called by another name.
					if !called[n] && strings.ToUpper(name) != name && !slices.Contains(types, s) && (pkg == "unix" || pkg == "os" || path == "change_linux.go" && changing(s)) {
						t.Errorf("%s: %s uses %s without calling it", path, in, s)
					}
					switch {
					case pkg == "owner" && !slices.Contains(comparing, s): // the rest of it writes tags
						t.Errorf("%s: %s uses %s", path, in, s)
					case pkg == "library" && s != "library.ID" && s != "library.RootLibrary":
						if id, ok := n.X.(*ast.Ident); ok && id.Obj == nil {
							t.Errorf("%s: %s uses %s", path, in, s)
						}
					case path == "change_linux.go" || (pkg != "unix" && pkg != "os"):
						if path != "change_linux.go" && slices.Contains([]string{"Write", "WriteAt", "WriteString", "ReadFrom", "Truncate", "Chmod", "Chown", "Chdir"}, name) {
							t.Errorf("%s: %s uses %s", path, in, s)
						}
					case strings.HasPrefix(name, "O_"):
						if !slices.Contains([]string{"O_RDONLY", "O_DIRECTORY", "O_CLOEXEC", "O_PATH", "O_NONBLOCK"}, name) {
							t.Errorf("%s: %s opens with %s", path, in, s)
						}
					case strings.ToUpper(name) == name: // a constant
					case !slices.Contains(onlyLooking, s):
						t.Errorf("%s: %s uses %s: only change_linux.go may change files", path, in, s)
					}
				}
				return true
			})
		}
	}
	for _, in := range slices.Collect(maps.Keys(found)) {
		if !slices.Equal(found[in], changes[in]) {
			t.Errorf("%s changes files by\n%s\nknown are\n%s", in, strings.Join(found[in], "\n"), strings.Join(changes[in], "\n"))
		}
	}
	for in := range changes {
		if found[in] == nil {
			t.Errorf("%s no longer changes files", in)
		}
	}
	slices.Sort(names)
	want := slices.Sorted(slices.Values(ownNames))
	if !slices.Equal(names, want) {
		t.Errorf("own names are %q, known are %q", names, want)
	}
	for _, own := range []string{markerFile, lockFile, stateFile, finishedFile, ownerFile, recordSuffix, tempSuffix, probeFile, probeOutside} {
		if strings.HasSuffix(own, bookSuffix) || strings.HasSuffix(strings.ToLower(own), ".cbz") {
			t.Errorf("%s could be a book", own)
		}
	}
}

// types are what the package uses of unix and os that is no function.
var types = strings.Fields("unix.Stat_t unix.Statfs_t unix.OpenHow unix.Ucred os.File")

// comparing is what the package uses of owner. None of it changes a file.
var comparing = strings.Fields("owner.ID owner.Compare owner.Own owner.Unsure")

// readingFlags is true for flags that are written out by name. The names are checked
// where they are used. Only openInside passes on what it was given.
func readingFlags(e ast.Expr, in string, text func(ast.Node) string) bool {
	switch e := e.(type) {
	case *ast.BinaryExpr:
		return e.Op == token.OR && readingFlags(e.X, in, text) && readingFlags(e.Y, in, text)
	case *ast.CallExpr:
		return text(e.Fun) == "uint64" && readingFlags(e.Args[0], in, text)
	case *ast.SelectorExpr:
		return strings.HasPrefix(text(e), "unix.O_")
	case *ast.Ident:
		return in == "openInside" && e.Name == "flags"
	}
	return false
}

// changing is true for every call into unix or os that is not known to only look,
// and for writes to an open file.
func changing(call string) bool {
	pkg, name, _ := strings.Cut(call, ".")
	switch pkg {
	case "unix", "os":
		return !slices.Contains(onlyLooking, call) && call != "unix.Close" && call != "unix.Faccessat"
	default:
		return slices.Contains([]string{"Write", "WriteAt", "WriteString", "ReadFrom", "Truncate", "Chmod", "Chown"}, name)
	}
}

func TestEveryReasonHasAText(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "mover.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	ast.Inspect(file, func(node ast.Node) bool {
		if v, ok := node.(*ast.ValueSpec); ok && v.Type != nil {
			if id, ok := v.Type.(*ast.Ident); ok && id.Name == "reason" {
				n++
			}
		}
		return true
	})
	if n == 0 || n != len(reasonTexts) {
		t.Errorf("%d reasons, %d texts", n, len(reasonTexts))
	}
}
