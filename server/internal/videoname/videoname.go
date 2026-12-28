// Package videoname reads a product number, a title and the marks of a split
// recording from the names of a folder and its video files. The names stay as
// they are: this only decides what a list shows.
//
// Where the names do not say one thing clearly it answers nothing, and the list
// shows the folder's own name. Everything here is pure: no file system, database
// or network access.
package videoname

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

// File is one video file of a folder.
type File struct {
	Name string
	// Playable says that browsers are expected to open the format.
	Playable bool
}

// What the files of one number are to each other (Result.Parts).
const (
	// Split is one recording in parts that count from 1 without a gap.
	Split = "split"
	// Gap is a recording in parts of which some seem to be missing.
	Gap = "gap"
	// Editions are several files of one number that are not its parts.
	Editions = "editions"
)

// Result is what the names say. Empty fields are undecided.
type Result struct {
	Code  string
	Title string
	// FromFile tells a title of a file name from one of the folder name.
	FromFile bool
	Parts    string
	// Order lists the files in playing order: the parts by number, or the
	// edition that plays first. Nil unless Parts is set.
	Order []int
	// FileCodes has one number per file where a folder holds several.
	FileCodes []string
}

type code struct {
	text string
	// prefix and number compare spellings: ABC123, abc-123 and abc00123.
	prefix string
	number int
	// The shop's own spelling of a number often equals the product number, but
	// not always, so it is never shown as one.
	shop       bool
	start, end int
}

func (c code) same(d code) bool { return c.prefix == d.prefix && c.number == d.number }

type name struct {
	// text and key have the same length: as written, and in capitals.
	text, key []rune
	codes     []code
}

var (
	extension = regexp.MustCompile(`(?i)\.(?:mp4|m4v|webm|mkv|avi|wmv|mov|mpe?g|flv|ts|3gp)$`)
	site      = regexp.MustCompile(`^\S*?\.(?:COM|NET|ORG|TV|CC|ME|XYZ)[@ _-]+`)
	// Picture size, compression and the like between two borders.
	noise = regexp.MustCompile(`(?:^|[^A-Z0-9])([HX][. -]?26[45]|HEVC(?:-?10)?|AVC|AAC|[0-9]{3,4}[PI]|[48]K|UHD|FHD|HD|SD|[0-9]{2,3}FPS|10BIT|WEB-?DL|BDRIP|MP4)(?:$|[^A-Z0-9])`)

	ppv = regexp.MustCompile(`^FC2[-_ ]?(?:PPV)?[-_ ]?([0-9]{5,8})(?:$|[^0-9])`)
	// H_, digits in front, letters, separator, number.
	usual  = regexp.MustCompile(`^(H_)?([0-9]{0,4})([A-Z]{2,6})([-_ ]?)([0-9]{2,5})(?:$|[^0-9])`)
	digits = regexp.MustCompile(`^([0-9]{6})[-_]([0-9]{2,3})(?:$|[^0-9])`)
	// 2024 and 202405: a date, not a number.
	year      = regexp.MustCompile(`^(?:19|20)[0-9]{2}$`)
	yearMonth = regexp.MustCompile(`^(?:19|20)[0-9]{2}(?:0[1-9]|1[0-2])$`)
)

// Words that come with a number of their own: parts, dates, cameras.
var notCode = func() map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(`MP CD DVD DISC DISK PART PT VOL EP CH CHAP NO TOP OP ED PV CM BD SP HD FHD UHD SD WEB
 HEVC AVC AAC FPS SEASON SCENE TAKE DAY TRACK CLIP MOVIE VIDEO FILE THE ROUTE
 IMG DSC DSCF DSCN MVI VID MOV MAH GOPR GP PXL REC CAM
 JAN FEB MAR APR MAY JUN JUL AUG SEP SEPT OCT NOV DEC MARCH APRIL JUNE JULY AUGUST`) {
		out[w] = true
	}
	return out
}()

func alnum(r rune) bool { return r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' }

func blank(n name, from, to int) {
	for i := from; i < to; i++ {
		n.text[i], n.key[i] = ' ', ' '
	}
}

// parse drops everything around the number and the title.
func parse(raw string) name {
	var n name
	for _, r := range metadata.Clean(extension.ReplaceAllString(strings.TrimSpace(raw), "")) {
		if r >= '‐' && r <= '―' || r == '−' {
			r = '-'
		}
		n.text = append(n.text, r)
		if r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		n.key = append(n.key, r)
	}
	if m := site.FindString(string(n.key)); m != "" {
		if end := utf8.RuneCountInString(m); len(findCodes(n, 0, end)) == 0 {
			blank(n, 0, end)
		}
	}
	for i := 0; i < len(n.key); i++ {
		if !strings.ContainsRune("[(【", n.key[i]) {
			continue
		}
		size := slices.IndexFunc(n.key[i:], func(r rune) bool { return strings.ContainsRune("])】", r) })
		if size < 0 {
			break
		}
		end := i + size
		// Decoration, unless it holds the number and nothing else.
		if c := findCodes(n, i+1, end); len(c) == 1 && strings.TrimSpace(string(n.key[i+1:c[0].start])+string(n.key[c[0].end:end])) == "" {
			blank(n, i, i+1)
			blank(n, end, end+1)
		} else {
			blank(n, i, end+1)
		}
		i = end
	}
	// The border behind one word can be the one in front of the next.
	key := string(n.key)
	for from, at := 0, 0; ; {
		m := noise.FindStringSubmatchIndex(key[from:])
		if m == nil {
			break
		}
		at += utf8.RuneCountInString(key[from : from+m[2]])
		blank(n, at, at+m[3]-m[2])
		at += m[3] - m[2]
		from += m[3]
	}
	n.codes = findCodes(n, 0, len(n.key))
	return n
}

func findCodes(n name, from, to int) []code {
	var out []code
	add := func(c code) {
		if !slices.ContainsFunc(out, c.same) {
			out = append(out, c)
			return
		}
		// The same number twice: keep the spelling that is sure.
		if i := slices.IndexFunc(out, c.same); out[i].shop && !c.shop {
			out[i] = c
		}
	}
	scan := func(find func(string, int) (code, bool)) {
		for i := from; i < to; i++ {
			if !alnum(n.key[i]) || i > from && alnum(n.key[i-1]) {
				continue
			}
			if c, ok := find(string(n.key[i:to]), i); ok {
				add(c)
				i = c.end - 1
			}
		}
	}
	scan(func(s string, at int) (code, bool) {
		if m := ppv.FindStringSubmatchIndex(s); m != nil {
			number, _ := strconv.Atoi(s[m[2]:m[3]])
			return code{text: "FC2-PPV-" + s[m[2]:m[3]], prefix: "FC2-PPV", number: number, start: at, end: at + m[3]}, true
		}
		m := usual.FindStringSubmatchIndex(s)
		if m == nil {
			return code{}, false
		}
		group := func(i int) string { return s[m[2*i]:m[2*i+1]] }
		front, letters, gap, num := group(2), group(3), group(4), group(5)
		if notCode[letters] || year.MatchString(num) {
			return code{}, false
		}
		if gap == " " {
			// Words and numbers stand next to each other in ordinary titles, too.
			written := string(n.text[at+m[6] : at+m[7]])
			if len(num) < 3 || written != letters && written != strings.ToLower(letters) {
				return code{}, false
			}
		}
		c := code{prefix: front + letters, start: at, end: at + m[11]}
		c.shop = m[2] >= 0 || gap == "" && len(num) == 5 && strings.HasPrefix(num, "00") || len(front) == 1 || len(front) == 2
		if c.shop {
			c.prefix = letters
		}
		c.number, _ = strconv.Atoi(num)
		c.text = c.prefix + "-" + num
		return c, true
	})
	if len(out) == 0 {
		scan(func(s string, at int) (code, bool) {
			m := digits.FindStringSubmatchIndex(s)
			if m == nil || yearMonth.MatchString(s[m[2]:m[3]]) {
				return code{}, false
			}
			number, _ := strconv.Atoi(s[m[4]:m[5]])
			front := s[m[2]:m[3]]
			return code{text: front + "-" + s[m[4]:m[5]], prefix: front, number: number, start: at, end: at + m[5]}, true
		})
	}
	return out
}

const (
	// A letter needs a separator: PTA is a word.
	markWord  = `(?:CD|DVD|DISC|DISK|PART|PT)(?:[-_ .]?([0-9]{1,2})|[-_ .]([A-D]))`
	markHalf  = `(前編|中編|後編|上巻|中巻|下巻)`
	markSpace = `[-_ .]*`
)

var (
	markFirst = regexp.MustCompile(`^` + markSpace + `(?:` + markWord + `(?:$|[^A-Z0-9])|` + markHalf + `(?:$|[^\pL\pN]))`)
	markLast  = regexp.MustCompile(markSpace + `(?:[-_ .]` + markWord + `|` + markHalf + `)[-_ .]*$`)
	// A bare number or letter counts only right behind the number, or alone.
	markBare = regexp.MustCompile(`^(?:[-_]([0-9]{1,2})(?:$|[-_ .])|[-_]?([A-D])(?:$|[-_ .])| ([0-9]{1,2}|[A-D])[-_ .]*$)`)
)

type mark struct {
	n int
	// word marks (cd2, 後編) are clear on their own; a bare one may mean another thing.
	word, middle, last bool
	subtitle           bool
}

func readMark(value string) (m mark) {
	switch value {
	case "前編", "上巻":
		m.n = 1
	case "中編", "中巻":
		m.n, m.middle = 2, true
	case "後編", "下巻":
		m.n, m.last = 2, true
	case "A", "B", "C", "D":
		m.n = int(value[0]-'A') + 1
	default:
		m.n, _ = strconv.Atoi(value)
	}
	return m
}

// rest splits what follows the number into the mark of a part and the title.
// Marks at the end are left in the title and reported by the rune they begin at.
func rest(n name, from int) (m mark, start, end int) {
	s := string(n.key[from:])
	start, end = from, len(n.key)
	at := func(i int) int { return from + utf8.RuneCountInString(s[:i]) }
	pick := func(re *regexp.Regexp) ([]int, string) {
		g := re.FindStringSubmatchIndex(s)
		for i := 2; i < len(g); i += 2 {
			if g[i] >= 0 {
				return g[i : i+2], s[g[i]:g[i+1]]
			}
		}
		return nil, ""
	}
	if g, v := pick(markFirst); g != nil {
		m = readMark(v)
		m.word = true
		return m, at(g[1]), end
	}
	if g, v := pick(markBare); g != nil {
		m = readMark(v)
		// -C is also how a subtitled copy is marked.
		m.subtitle = v == "C"
		return m, at(g[1]), end
	}
	if g, v := pick(markLast); g != nil {
		m = readMark(v)
		m.word = true
		return m, start, at(markLast.FindStringIndex(s)[0])
	}
	return m, start, end
}

func clean(text []rune) string {
	s := strings.Trim(strings.Join(strings.Fields(string(text)), " "), " -_.,、。・~@+&)]】")
	letters := 0
	for _, r := range s {
		if r >= utf8.RuneSelf && unicode.IsLetter(r) {
			return s
		}
		if unicode.IsLetter(r) {
			letters++
		}
	}
	// "UC" or "sub" is left over from a mark, not a title.
	if letters < 4 {
		return ""
	}
	return s
}

// title is the text behind the number, or else in front of it.
func title(n name, c code, dropLast bool) string {
	_, start, end := rest(n, c.end)
	if !dropLast {
		end = len(n.key)
	}
	if t := clean(n.text[start:max(start, end)]); t != "" {
		return t
	}
	return clean(n.text[:c.start])
}

// Read decides what to show for the video files of one folder. The folder name
// is empty for files that lie directly in a mount.
func Read(folder string, files []File) Result {
	var out Result
	dir := parse(folder)
	names := make([]name, len(files))
	var all []code
	several := false
	for i, f := range files {
		names[i] = parse(f.Name)
		all = append(all, names[i].codes...)
		several = several || len(names[i].codes) > 1
	}
	differ := func(codes []code) bool {
		return slices.ContainsFunc(codes, func(c code) bool { return !c.same(codes[0]) })
	}
	if differ(all) && !several {
		out.FileCodes = make([]string, len(files))
		for i, n := range names {
			if len(n.codes) == 1 && !n.codes[0].shop {
				out.FileCodes[i] = n.codes[0].text
			}
		}
	}
	all = append(all, dir.codes...)
	if len(all) == 0 || differ(all) {
		return out
	}
	out.Parts, out.Order = parts(names, files)
	sure := slices.IndexFunc(all, func(c code) bool { return !c.shop })
	if sure < 0 {
		return out
	}
	out.Code = all[sure].text
	joined := len(files) > 1 && (out.Parts == Split || out.Parts == Gap)
	for _, playable := range []bool{true, false} {
		for i, f := range files {
			if n := names[i]; out.Title == "" && f.Playable == playable && len(n.codes) == 1 {
				out.Title = title(n, n.codes[0], joined)
			}
		}
	}
	out.FromFile = out.Title != ""
	if !out.FromFile && len(dir.codes) == 1 {
		out.Title = title(dir, dir.codes[0], false)
	}
	return out
}

// parts tells how the files of one number belong together.
func parts(names []name, files []File) (string, []int) {
	marks := make([]mark, len(names))
	middle, unknown := false, false
	have := map[int]int{}
	for i, n := range names {
		if len(n.codes) == 1 {
			marks[i], _, _ = rest(n, n.codes[0].end)
		} else {
			// Only the folder has the number: cd1.mp4, 1.mp4.
			alone := name{key: append([]rune{' '}, n.key...)}
			marks[i], _, _ = rest(alone, 0)
			unknown = unknown || marks[i].n == 0
		}
		middle = middle || marks[i].middle
	}
	for i := range marks {
		if marks[i].last && middle {
			marks[i].n = 3
		}
		have[marks[i].n]++
	}
	order := make([]int, len(names))
	for i := range order {
		order[i] = i
	}
	if len(names) == 1 {
		if marks[0].word && marks[0].n > 1 {
			return Gap, order
		}
		return "", nil
	}
	if unknown || len(names) == 0 {
		return "", nil
	}
	highest := 0
	parted := true
	for _, m := range marks {
		highest = max(highest, m.n)
		parted = parted && m.n > 0 && have[m.n] == 1 && (!m.subtitle || have[1] > 0 && have[2] > 0)
	}
	if !parted {
		slices.SortStableFunc(order, func(a, b int) int {
			switch {
			case files[a].Playable == files[b].Playable:
				return 0
			case files[a].Playable:
				return -1
			default:
				return 1
			}
		})
		return Editions, order
	}
	slices.SortStableFunc(order, func(a, b int) int { return marks[a].n - marks[b].n })
	if highest > len(names) {
		return Gap, order
	}
	return Split, order
}
