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
	text   string
	prefix string
	// digits keeps every zero: ABC-123 and ABC-0123 are two numbers. short is
	// without the 00 the shop's own form (abc00123) fills up with, else the same.
	digits, short string
	// The shop's own spelling of a number often equals the product number, but
	// not always, so it is never shown as one.
	shop bool
	// plain is a number without letters, 123456-789.
	plain      bool
	start, end int
}

func (c code) same(d code) bool {
	return c.prefix == d.prefix && (c.digits == d.digits || c.short == d.digits || c.digits == d.short)
}

type name struct {
	// text and key have the same length: as written, and in capitals.
	text, key []rune
	codes     []code
	// maybe holds what looks like a number but may be words: SUNSET 100,
	// ABC123XYZ. It is never shown, and speaks against another number.
	maybe []code
	// written holds all of them as they stand there, also those that codes joins.
	written []Written
}

// Whether a copy has subtitles or another voice.
const subtitles = `(?:(?:中文|中国語|日本語|英語)?(?:字幕|吹替|吹き替え)(?:版|付き|つき|あり|有り|入り|なし|無し)?|無字幕)`

var (
	extension = regexp.MustCompile(`(?i)\.(?:mp4|m4v|webm|mkv|avi|wmv|mov|mpe?g|flv|ts|3gp)$`)
	site      = regexp.MustCompile(`^\S*?\.(?:COM|NET|ORG|TV|CC|ME|XYZ)[@ _-]+`)
	// Picture size, compression and the like between two borders.
	noise = regexp.MustCompile(`(?:^|[^A-Z0-9])([HX][. -]?26[45]|HEVC(?:-?10)?|AVC|AAC|[0-9]{3,4}[PI]|[48]K|UHD|FHD|HD|SD|[0-9]{2,3}FPS|10BIT|WEB-?DL|BDRIP|MP4)(?:$|[^A-Z0-9])`)
	// The same, dropped only after the numbers were read, which it must not change.
	size = regexp.MustCompile(`(?:^|[^A-Z0-9])((?:FULL|ULTRA)[-_ ]?HD|[0-9]{3,4}[X×][0-9]{3,4})(?:$|[^A-Z0-9])`)
	// What is known to decorate a name in brackets: nothing left in them, a site,
	// the count of a copy, subtitles, picture quality. Other words stay in the title.
	decoration = regexp.MustCompile(`^(?:[^\pL\pN]*|(?:HTTPS?://)?[A-Z0-9.-]+\.(?:COM|NET|ORG|TV|CC|ME|XYZ)/?|[0-9]{1,2}|(?:FULL|ULTRA)(?:[-_ ]?HD)?|[0-9]{3,4}[X×][0-9]{3,4}|SUB(?:S|BED)?|` + subtitles + `|高画質(?:版)?)$`)
	// The same right behind the number: ABC-123-UC, ABC-123HD. With a space it may
	// begin a title (Sub Zero), unless nothing or another script follows.
	behind = regexp.MustCompile(`^(?:[-_]?(?:UC|CH|SUB|UHD|FHD|HD|SD|4K)(?:$|[^A-Z0-9])|[-_ ]+(?:UC|CH|SUB)(?:$|[-_ .]+(?:$|[^-_ .A-Z0-9])))`)
	known  = regexp.MustCompile(`UHD|FHD|HD|SD|4K|UC|CH|SUB`)
	// Nothing but such marks is no title.
	marksOnly = regexp.MustCompile(`^(?:(?:UC|U|C|CH|SUB(?:S|BED)?|` + subtitles + `|高画質(?:版)?)(?:$|[^\pL\pN]+))+$`)

	ppv = regexp.MustCompile(`^FC2[-_ ]?(?:PPV)?[-_ ]?([0-9]{5,8})(?:$|[^0-9])`)
	// H_, digits in front, letters, separator, number.
	usual  = regexp.MustCompile(`^(H_)?([0-9]{0,4})([A-Z]{2,6})([-_ ]?)([0-9]{2,8})(?:$|[^0-9])`)
	digits = regexp.MustCompile(`^([0-9]{6})[-_]([0-9]{2,3})(?:$|[^0-9])`)
	// Letters may follow a number only as a known mark: ABC-123A, ABC-123cd1.
	tail = regexp.MustCompile(`^(?:$|[^A-Z0-9]|(?:[A-D]|UC|CH|SUB|UHD|FHD|HD|SD|4K|(?:CD|DVD|DISC|DISK|PART|PT)[-_ .]?[0-9]{1,2})(?:$|[^A-Z0-9]))`)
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

// Words that name no recording: ABC-123/video.mp4, IMG_1234.mp4, movie 01.mp4.
var generic = func() map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(`VIDEO VIDEOS MOVIE MOVIES MOV VID FILE CLIP MAIN SAMPLE TRACK TITLE UNTITLED OUTPUT NEW
 IMG DSC DSCF DSCN MVI MAH GOPR GP PXL REC CAM VTS TS DVD CD DISC DISK PART PT VOL EP CH SCENE
 動画 映像 本編 無題 ビデオ ムービー ファイル 名称未設定`) {
		out[w] = true
	}
	return out
}()

// letters and digits as computers name files.
var hash = regexp.MustCompile(`^[0-9A-F-]*[0-9][0-9A-F-]*$`)

func alnum(r rune) bool { return r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' }

func blank(n name, from, to int) {
	for i := from; i < to; i++ {
		n.text[i], n.key[i] = ' ', ' '
	}
}

// drop blanks what re finds in key, the text of n.key at some time.
func drop(n name, key string, re *regexp.Regexp) {
	// The border behind one word can be the one in front of the next.
	for from, at := 0, 0; ; {
		m := re.FindStringSubmatchIndex(key[from:])
		if m == nil {
			return
		}
		at += utf8.RuneCountInString(key[from : from+m[2]])
		length := utf8.RuneCountInString(key[from+m[2] : from+m[3]])
		blank(n, at, at+length)
		at += length
		from += m[3]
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
		if end := utf8.RuneCountInString(m); !holdsCode(n, 0, end) {
			blank(n, 0, end)
		}
	}
	written := string(n.key)
	drop(n, written, noise)
	for i := 0; i < len(n.key); i++ {
		if !strings.ContainsRune("[(【", n.key[i]) {
			continue
		}
		length := slices.IndexFunc(n.key[i:], func(r rune) bool { return strings.ContainsRune("])】", r) })
		if length < 0 {
			break
		}
		end := i + length
		inside := strings.TrimSpace(string(n.key[i+1 : end]))
		switch {
		case decoration.MatchString(inside):
			blank(n, i, end+1)
		case markWhole.MatchString(inside) || onlyCode(n, i+1, end):
			blank(n, i, i+1)
			blank(n, end, end+1)
		}
		i = end
	}
	n.codes, n.maybe, n.written = findCodes(n, 0, len(n.key))
	drop(n, written, size)
	for _, c := range n.codes {
		s := string(n.key[c.end:])
		if behind.MatchString(s) {
			at := known.FindStringIndex(s)
			blank(n, c.end, c.end+at[1])
		}
	}
	return n
}

func holdsCode(n name, from, to int) bool {
	_, _, written := findCodes(n, from, to)
	return len(written) > 0
}

func onlyCode(n name, from, to int) bool {
	c, _, _ := findCodes(n, from, to)
	return len(c) == 1 && strings.TrimSpace(string(n.key[from:c[0].start])+string(n.key[c[0].end:to])) == ""
}

// The patterns below look at fewer runes than this.
const window = 48

// findCodes lists the different numbers, what only may be one, and all of both.
func findCodes(n name, from, to int) (sure, maybe []code, written []Written) {
	var taken []code
	add := func(c code, clear bool) {
		taken = append(taken, c)
		written = append(written, Written{c.text, certainty(c, clear)})
		if !clear {
			maybe = append(maybe, c)
			return
		}
		i := slices.IndexFunc(sure, c.same)
		switch {
		case i < 0:
			sure = append(sure, c)
		case sure[i].shop && !c.shop:
			// The same number twice: keep the spelling that is sure.
			sure[i] = c
		}
	}
	scan := func(find func(string, int) (code, bool, bool)) {
		for i := from; i < to; i++ {
			if !alnum(n.key[i]) || i > from && alnum(n.key[i-1]) {
				continue
			}
			c, clear, ok := find(string(n.key[i:min(to, i+window)]), i)
			if !ok || slices.ContainsFunc(taken, func(t code) bool { return c.start < t.end && t.start < c.end }) {
				continue
			}
			add(c, clear && tail.MatchString(string(n.key[c.end:min(to, c.end+window)])))
			i = c.end - 1
		}
	}
	scan(func(s string, at int) (code, bool, bool) {
		if m := ppv.FindStringSubmatchIndex(s); m != nil {
			num := s[m[2]:m[3]]
			return code{text: "FC2-PPV-" + num, prefix: "FC2-PPV", digits: num, short: num, start: at, end: at + m[3]}, true, true
		}
		m := usual.FindStringSubmatchIndex(s)
		if m == nil {
			return code{}, false, false
		}
		group := func(i int) string { return s[m[2*i]:m[2*i+1]] }
		front, letters, gap, num := group(2), group(3), group(4), group(5)
		if notCode[letters] || year.MatchString(num) {
			return code{}, false, false
		}
		clear := len(num) <= 5
		if gap == " " {
			// Words and numbers stand next to each other in ordinary titles, too.
			written := string(n.text[at+m[6] : at+m[7]])
			if len(num) < 3 || written != letters && written != strings.ToLower(letters) {
				return code{}, false, false
			}
			clear = clear && len(letters) <= 4
		}
		c := code{prefix: front + letters, digits: num, short: num, start: at, end: at + m[11]}
		filled := gap == "" && len(num) == 5 && strings.HasPrefix(num, "00")
		if filled {
			c.short = num[2:]
		}
		c.shop = m[2] >= 0 || filled || len(front) == 1 || len(front) == 2
		if c.shop {
			c.prefix = letters
		}
		c.text = c.prefix + "-" + num
		return c, clear, true
	})
	scan(func(s string, at int) (code, bool, bool) {
		m := digits.FindStringSubmatchIndex(s)
		if m == nil || yearMonth.MatchString(s[m[2]:m[3]]) {
			return code{}, false, false
		}
		front, num := s[m[2]:m[3]], s[m[4]:m[5]]
		return code{text: front + "-" + num, prefix: front, digits: num, short: num, plain: true, start: at, end: at + m[5]}, true, true
	})
	return sure, maybe, written
}

const (
	// The word, then its number. A letter needs a separator: PTA is a word.
	markWord  = `(CD|DVD|DISC|DISK|PART|PT)(?:[-_ .]?([0-9]{1,2})|[-_ .]([A-D]))`
	markHalf  = `(前編|中編|後編|上巻|中巻|下巻)`
	markSpace = `[-_ .]*`
)

var (
	markWhole = regexp.MustCompile(`^(?:` + markWord + `|` + markHalf + `)$`)
	markFirst = regexp.MustCompile(`^` + markSpace + `(?:` + markWord + `(?:$|[^A-Z0-9])|` + markHalf + `(?:$|[^\pL\pN]))`)
	markLast  = regexp.MustCompile(markSpace + `(?:[-_ .]` + markWord + `|` + markHalf + `)[-_ .]*$`)
	// A bare number or letter counts only right behind the number, or alone.
	markBare = regexp.MustCompile(`^()(?:[-_]([0-9]{1,2})(?:$|[-_ .])|[-_]?([A-D])(?:$|[-_ .])| ([0-9]{1,2}|[A-D])[-_ .]*$)`)
)

type mark struct {
	n int
	// series is how the mark counts. Marks of two series do not count together.
	series string
	// word marks (cd2, 後編) are clear on their own; a bare one may mean another thing.
	word bool
	// 前編 and 中編 say that more follows; nothing says how many cds there are.
	open, middle, last bool
	subtitle           bool
}

func readMark(word, value string) (m mark) {
	m.word = true
	switch value {
	case "前編", "上巻":
		m.n, m.open = 1, true
	case "中編", "中巻":
		m.n, m.open, m.middle = 2, true, true
	case "後編", "下巻":
		m.n, m.last = 2, true
	case "A", "B", "C", "D":
		m.n, m.series, m.word = int(value[0]-'A')+1, word+" letter", word != ""
		// -C is also how a subtitled copy is marked.
		m.subtitle = value == "C" && word == ""
		return m
	default:
		m.n, _ = strconv.Atoi(value)
		m.series, m.word = word+" number", word != ""
		return m
	}
	m.series = "編"
	if strings.HasSuffix(value, "巻") {
		m.series = "巻"
	}
	return m
}

// rest splits what follows the number into the mark of a part and the title.
func rest(n name, from int) (m mark, start, end int) {
	s := string(n.key[from:])
	start, end = from, len(n.key)
	at := func(i int) int { return from + utf8.RuneCountInString(s[:i]) }
	for _, re := range []*regexp.Regexp{markFirst, markBare, markLast} {
		g := re.FindStringSubmatchIndex(s)
		if g == nil {
			continue
		}
		word := ""
		if g[2] >= 0 {
			word = s[g[2]:g[3]]
		}
		for i := 4; i < len(g); i += 2 {
			if g[i] < 0 {
				continue
			}
			m = readMark(word, s[g[i]:g[i+1]])
			if re == markLast {
				return m, start, at(g[0])
			}
			return m, at(g[i+1]), end
		}
	}
	return m, start, end
}

const (
	edges   = " -_.,、。・~@+&"
	openers = "[(【"
	closers = "])】"
)

// tidy drops separators and brackets without a partner from both ends.
func tidy(text []rune) string {
	s := strings.Join(strings.Fields(string(text)), " ")
	for {
		before := s
		s = strings.TrimRight(strings.TrimLeft(strings.Trim(s, edges), closers), openers)
		open, shut := strings.IndexAny(s, openers), strings.IndexAny(s, closers)
		switch {
		case open == 0 && shut < 0:
			_, size := utf8.DecodeRuneInString(s)
			s = s[size:]
		case shut >= 0 && open < 0 || open == 0 && shut == strings.LastIndexAny(s, closers) && strings.LastIndexAny(s, openers) == 0:
			// A lone closing bracket at the end, or one pair around everything.
			_, size := utf8.DecodeRuneInString(s[shut:])
			if shut+size == len(s) {
				s = s[:shut]
			}
		}
		if s == before {
			return s
		}
	}
}

// named gives back a title that says something.
func named(title string) string {
	key := strings.ToUpper(title)
	if marksOnly.MatchString(key) {
		return ""
	}
	words := strings.FieldsFunc(key, func(r rune) bool { return !unicode.IsLetter(r) })
	// 1984 can be a title, 001 counts files.
	if len(words) == 0 && !strings.HasPrefix(key, "0") || slices.ContainsFunc(words, func(w string) bool { return !generic[w] }) {
		return title
	}
	return ""
}

// titleBehind is the text behind the number.
func titleBehind(n name, dropLast bool) string {
	if len(n.codes) != 1 {
		return ""
	}
	_, start, end := rest(n, n.codes[0].end)
	if !dropLast {
		end = len(n.key)
	}
	return named(tidy(n.text[start:max(start, end)]))
}

// titleInFront is the text in front of the number, often about who made the copy.
func titleInFront(n name) string {
	if len(n.codes) != 1 {
		return ""
	}
	t := named(tidy(n.text[:n.codes[0].start]))
	// 01 in front of a number counts files.
	if len(t) <= 3 && strings.Trim(t, "0123456789") == "" {
		return ""
	}
	return t
}

// alone reads a file name without a number like the text behind one.
func alone(n name) name {
	return name{key: append([]rune{' '}, n.key...), text: append([]rune{' '}, n.text...)}
}

// titleAlone is the title in a file name without a number: the folder has it.
// Digits, single letters and what computers name files say nothing here.
func titleAlone(n name, dropLast bool) string {
	n = alone(n)
	_, start, end := rest(n, 0)
	t := tidy(n.text[start:max(start, end)])
	letters := strings.IndexFunc(t, unicode.IsLetter) >= 0
	if len(t) < 2 || !letters || len(t) >= 8 && hash.MatchString(strings.ToUpper(t)) || named(t) == "" {
		return ""
	}
	if !dropLast {
		return tidy(n.text[start:])
	}
	return t
}

// Read decides what to show for the video files of one folder. The folder name
// is empty for files that lie directly in a mount.
func Read(folder string, files []File) Result {
	var out Result
	dir := parse(folder)
	names := make([]name, len(files))
	var all, maybe []code
	several, letters := false, false
	for i, f := range files {
		names[i] = parse(f.Name)
		all = append(all, names[i].codes...)
		maybe = append(maybe, names[i].maybe...)
		several = several || len(names[i].codes)+len(names[i].maybe) > 1
		letters = letters || slices.ContainsFunc(names[i].codes, func(c code) bool { return !c.plain })
	}
	if differ(append(slices.Clone(all), maybe...)) && !several {
		out.FileCodes = make([]string, len(files))
		for i, n := range names {
			// A number without letters is shown only where no other kind is.
			if len(n.codes) == 1 && !n.codes[0].shop && (!n.codes[0].plain || !letters) {
				out.FileCodes[i] = n.codes[0].text
			}
		}
	}
	all = append(all, dir.codes...)
	if len(all) == 0 || differ(slices.Concat(all, maybe, dir.maybe)) {
		return out
	}
	out.Parts, out.Order = parts(names, files)
	sure := slices.IndexFunc(all, func(c code) bool { return !c.shop })
	if sure < 0 {
		return out
	}
	out.Code = all[sure].text
	joined := len(files) > 1 && (out.Parts == Split || out.Parts == Gap)
	// ask gives the title the files agree on; those of one recording always do.
	ask := func(title func(name) string) string {
		var titles []string
		for _, playable := range []bool{true, false} {
			for i, f := range files {
				if t := title(names[i]); f.Playable == playable && t != "" && !slices.Contains(titles, t) {
					titles = append(titles, t)
				}
			}
		}
		if len(titles) == 1 || len(titles) > 1 && out.Parts != "" {
			return titles[0]
		}
		return ""
	}
	// What stands behind a number is most likely the title, and the folder's is
	// surer than a file name without the number.
	for _, from := range []struct {
		file  bool
		title func() string
	}{
		{true, func() string { return ask(func(n name) string { return titleBehind(n, joined) }) }},
		{false, func() string { return titleBehind(dir, false) }},
		{false, func() string { return titleInFront(dir) }},
		{true, func() string { return ask(titleInFront) }},
		{true, func() string {
			// Files without a number name the work only if none has one and all agree.
			if slices.ContainsFunc(names, func(n name) bool {
				return len(n.codes)+len(n.maybe) > 0 || titleAlone(n, joined) == ""
			}) {
				return ""
			}
			return ask(func(n name) string { return titleAlone(n, joined) })
		}},
	} {
		if t := from.title(); t != "" {
			out.Title, out.FromFile = t, from.file
			break
		}
	}
	return out
}

func differ(codes []code) bool {
	for i, c := range codes {
		if slices.ContainsFunc(codes[i+1:], func(d code) bool { return !c.same(d) }) {
			return true
		}
	}
	return false
}

// base is a file name without its mark and known decoration, in one spelling.
// The number stays as written, digits in front included: the parts of one
// recording differ in nothing but the mark.
func base(n name, c code, start, end int) string {
	split := func(r rune) bool { return strings.ContainsRune(" -_.", r) }
	number := strings.Join(strings.FieldsFunc(string(n.key[c.start:c.end]), split), "")
	behind := strings.Join(strings.FieldsFunc(string(n.key[start:max(start, end)]), split), " ")
	if marksOnly.MatchString(behind) {
		behind = ""
	}
	before := strings.Join(strings.FieldsFunc(string(n.key[:c.start]), split), " ")
	return before + "/" + number + "/" + behind
}

// parts tells how the files of one number belong together.
func parts(names []name, files []File) (string, []int) {
	marks := make([]mark, len(names))
	bases := make([]string, len(names))
	middle, last, open, unknown := false, false, false, false
	for i, n := range names {
		var start, end int
		if len(n.codes) == 1 {
			c := n.codes[0]
			marks[i], start, end = rest(n, c.end)
			bases[i] = base(n, c, start, end)
		} else {
			// Only the folder has the number: cd1.mp4, 1.mp4.
			n = alone(n)
			marks[i], start, end = rest(n, 0)
			bases[i] = base(n, code{}, start, end)
			unknown = unknown || marks[i].n == 0
		}
		middle, last, open = middle || marks[i].middle, last || marks[i].last, open || marks[i].open
	}
	order := make([]int, len(names))
	for i := range order {
		order[i] = i
	}
	if len(names) == 1 {
		if marks[0].word && marks[0].n > 1 || open {
			return Gap, order
		}
		return "", nil
	}
	if unknown || len(names) == 0 {
		return "", nil
	}
	have := map[int]int{}
	highest, parted, words := 0, true, false
	first := slices.IndexFunc(marks, func(m mark) bool { return m.n > 0 })
	for i := range marks {
		m := &marks[i]
		if m.last && middle {
			m.n = 3
		}
		have[m.n]++
		highest = max(highest, m.n)
		words = words || m.word
		// Marks that do not count together, or names that differ in more: undecided.
		if m.n > 0 && (m.series != marks[first].series || bases[i] != bases[first]) {
			return "", nil
		}
	}
	if words && have[0] > 0 {
		return "", nil
	}
	for _, m := range marks {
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
	if highest > len(names) || open && !last {
		return Gap, order
	}
	return Split, order
}
