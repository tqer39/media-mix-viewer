// Package videomatch decides whether the information next to a video speaks
// about that video. It compares the number in the folder name with the
// identifier that the program which wrote the information recorded, and sorts
// works into those that can be accepted together, one by one, or only after a
// closer look. A person always decides; nothing here accepts anything.
//
// Everything here is pure: no file system, database or network access.
package videomatch

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tqer39/media-mix-viewer/server/internal/videoname"
)

// Tag is the text of one identifier element ("source:ID").
type Tag struct {
	Text string `json:"text,omitempty"`
	// Odd is an element that cannot be read: too long, or with other elements in it.
	Odd bool `json:"odd,omitempty"`
}

// Result is how an identifier compares with the number of a folder.
type Result string

const (
	Same Result = "same"
	// Head, Pad and Both are the same number once digits in front, the 00 that
	// fills up five digits, or both are left out.
	Head Result = "head"
	Pad  Result = "pad"
	Both Result = "both"
	// Zero differs in other zeros only.
	Zero Result = "zero"
	// Swap is the same number once characters are replaced.
	Swap Result = "swap"
	// Shape is not of the form source:ID.
	Shape Result = "shape"
	// NoCode is a folder name that does not say one number.
	NoCode Result = "nocode"
	NoID   Result = "noid"
	Rest   Result = "rest"
	Other  Result = "other"
)

var (
	form   = regexp.MustCompile(`^((?:H_)?[0-9]{0,4})([A-Z]{2,6})([-_]?)([0-9]{2,5})$`)
	source = regexp.MustCompile(`^([A-Za-z0-9_.-]{1,40}):([^:]{1,80})$`)
	// A number as two shops write it in their addresses, without any separator.
	bare = regexp.MustCompile(`^([0-9]{0,4})([A-Z]{2,6})([0-9]{2,5})$`)
)

// Only these two are known to put digits in front and fill up with 00.
var shops = []string{"fanza", "jav321"}

func ascii(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r >= utf8.RuneSelf })
}

func filled(digits string) bool { return len(digits) == 5 && strings.HasPrefix(digits, "00") }

func sameValue(a, b string) bool {
	x, err := strconv.Atoi(a)
	y, err2 := strconv.Atoi(b)
	return err == nil && err2 == nil && x == y
}

// near compares the number of a folder with a whole ID.
func near(folder, id string) Result {
	a := form.FindStringSubmatch(folder)
	if a == nil || !ascii(id) {
		return Rest
	}
	b := form.FindStringSubmatch(strings.ToUpper(id))
	if b == nil {
		return Rest
	}
	head, digits, shop := b[1], b[4], b[3] == "" && filled(b[4])
	same := head == a[1]
	pick := func(yes, no Result) Result {
		if same {
			return yes
		}
		return no
	}
	switch {
	case b[2] != a[2] || !sameValue(digits, a[4]) || head != "" && a[1] != "" && !same:
		return Other
	case digits == a[4] && !shop:
		return pick(Same, Head)
	case shop && digits[2:] == a[4]:
		return pick(Pad, Both)
	}
	return pick(Zero, Rest)
}

// unescape undoes %41 like a browser would, and leaves what is no such code.
func unescape(s string) string {
	var out []byte
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				out = append(out, byte(n))
				i += 2
				continue
			}
		}
		out = append(out, s[i])
	}
	return strings.ToValidUTF8(string(out), "\uFFFD")
}

func trim(s string) string { return strings.Trim(s, " \t\r\n") }

// split gives the name of the source and the ID of a single readable identifier.
func split(tags []Tag) (from, id string, ok bool) {
	if len(tags) != 1 || tags[0].Odd {
		return "", "", false
	}
	m := source.FindStringSubmatch(trim(tags[0].Text))
	if m == nil {
		return "", "", false
	}
	return strings.ToLower(m[1]), m[2], true
}

// Source is the name of where the identifier comes from, in small letters.
func Source(tags []Tag) string {
	from, _, _ := split(tags)
	return from
}

// Compare reads the identifiers of one work. folder is the number that the
// folder name alone says (see Folder), or empty. The source is never read as a
// number, and two identifiers are not chosen from.
func Compare(folder string, tags []Tag) Result {
	if len(tags) == 0 || len(tags) == 1 && !tags[0].Odd && trim(tags[0].Text) == "" {
		return NoID
	}
	if folder == "" {
		return NoCode
	}
	if len(tags) > 1 || tags[0].Odd {
		return Rest
	}
	_, id, ok := split(tags)
	if !ok {
		return Shape
	}
	plain := videoname.Plain(unescape(id))
	r := near(folder, plain)
	if plain == id || r == Other || r == Rest {
		return r
	}
	return Swap
}

// Folder is the one number a folder name says, or empty: any second spelling,
// even of the same number, leaves it open.
func Folder(codes []videoname.Written) string {
	if len(codes) != 1 || codes[0].Kind != videoname.Sure {
		return ""
	}
	return codes[0].Code
}

// loose splits a number into its letters and its value: zeros do not count.
func loose(code string) (string, int) {
	i := strings.LastIndexByte(code, '-')
	n, _ := strconv.Atoi(code[i+1:])
	return code[:max(i, 0)], n
}

func alike(a, b string) bool {
	x, n := loose(a)
	y, m := loose(b)
	return x == y && n == m
}

// Clash reports whether a file name contradicts the folder name. An unsure
// number does so only with other letters or another value, and what may be words
// never does.
func Clash(folder, files []videoname.Written) bool {
	sure := ""
	several := false
	for _, c := range folder {
		if c.Kind == videoname.Sure {
			several = several || sure != "" && sure != c.Code
			sure = c.Code
		}
	}
	return slices.ContainsFunc(files, func(c videoname.Written) bool {
		switch {
		case c.Kind == videoname.Maybe:
			return false
		case sure == "" || several:
			return len(folder) > 0 && !slices.ContainsFunc(folder, func(f videoname.Written) bool { return alike(f.Code, c.Code) })
		case c.Kind == videoname.Unsure:
			return !alike(sure, c.Code)
		}
		return c.Code != sure
	})
}

// shopForm is an ID of the two shops that says the number of the folder in
// their own form: the letters, and the digits in front.
func shopForm(folder string, tags []Tag) (letters, head string, ok bool) {
	switch Compare(folder, tags) {
	case Same, Head, Pad, Both:
	default:
		return "", "", false
	}
	from, id, _ := split(tags)
	m := bare.FindStringSubmatch(strings.ToUpper(id))
	if m == nil || !slices.Contains(shops, from) {
		return "", "", false
	}
	// Digits that only the folder has may mean another work.
	if m[1] == "" && form.FindStringSubmatch(folder)[1] != "" {
		return "", "", false
	}
	return m[2], m[1], true
}
