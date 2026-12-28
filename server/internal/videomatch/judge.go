package videomatch

import (
	"slices"
	"strings"

	"github.com/tqer39/media-mix-viewer/server/internal/videoname"
)

// Color says how a work can be accepted.
type Color string

const (
	// Green works can be selected all at once.
	Green Color = "green"
	// Yellow works have to be ticked one by one.
	Yellow Color = "yellow"
	// Red works have to be opened.
	Red Color = "red"
)

// Reason is why a work is not green, besides the Result.
type Reason string

const (
	// Red.
	Files    Reason = "files"    // several videos
	MoreInfo Reason = "moreinfo" // other information files
	Twin     Reason = "twin"     // another work has the same number
	Clashes  Reason = "clash"    // the file name says another number
	Replaced Reason = "replaced" // the video may have been replaced
	Shared   Reason = "shared"   // a work of another number has the same ID
	// Yellow.
	Alias    Reason = "alias"   // the ID of a work of another number says the same number
	OddHead  Reason = "oddhead" // other digits in front than most of these letters
	Untitled Reason = "untitled"
	Vague    Reason = "vague"  // the file name has a number that is not sure
	Before   Reason = "before" // rejected or taken off before
	Update   Reason = "update" // would take the place of accepted information
)

// Row is the information of one work: what was read last, or what is accepted
// for the video that is there now. Rejected and earlier ones are left out.
type Row struct {
	Work     string
	Accepted bool
	Folder   string // the one number of the folder name, see Folder
	Tags     []Tag
	Titled   bool
	Files    []videoname.Written
	Several  bool // more than one video
	MoreInfo bool
	Twin     bool
	Clash    bool
	// Replaced and Before have no neutral meaning to fall back to: a caller that
	// forgets one would let a work through as green.
	Replaced bool
	Before   bool
	Update   bool
}

// Verdict is the color of a candidate with every reason for it.
type Verdict struct {
	Color   Color    `json:"color,omitempty"`
	Result  Result   `json:"result"`
	Reasons []Reason `json:"reasons,omitempty"`
}

type identity struct{ source, id string }

// alias is the number that an ID of the two shops says, whichever of them and
// however many zeros. It speaks against a match, never for one.
type alias struct{ letters, head, digits string }

type votes struct {
	heads map[string]int
	// The highest count, how many heads have it, and the next one.
	best, ties, second int
}

// Set holds what the rows of all works say about each other. It is made once
// for all of them, so that judging one takes the same time however many there are.
type Set struct {
	shared  map[identity]bool
	aliases map[alias]bool
	votes   map[string]votes
}

func identify(tags []Tag) (identity, bool) {
	from, id, ok := split(tags)
	return identity{from, strings.ToLower(id)}, ok
}

// Keys names what an identifier has in common with others: the same one, and
// the same number at one of the two shops. Works to compare share a key.
func Keys(tags []Tag) []string {
	var out []string
	if k, ok := identify(tags); ok {
		out = append(out, k.source+":"+k.id)
	}
	if k, ok := aliasOf(tags); ok {
		out = append(out, strings.Join([]string{":", k.letters, k.head, k.digits}, ":"))
	}
	return out
}

func aliasOf(tags []Tag) (alias, bool) {
	from, id, ok := split(tags)
	if !ok || !slices.Contains(shops, from) || !ascii(id) {
		return alias{}, false
	}
	m := bare.FindStringSubmatch(strings.ToUpper(id))
	if m == nil {
		return alias{}, false
	}
	digits := m[3]
	if filled(digits) {
		digits = digits[2:]
	}
	return alias{m[2], m[1], digits}, true
}

// several lists the keys that rows of different numbers have.
func several[K comparable](rows []Row, key func([]Tag) (K, bool)) map[K]bool {
	first, out := map[K]string{}, map[K]bool{}
	for _, r := range rows {
		k, ok := key(r.Tags)
		if !ok || r.Folder == "" {
			continue
		}
		if folder, seen := first[k]; !seen {
			first[k] = r.Folder
		} else if folder != r.Folder {
			out[k] = true
		}
	}
	return out
}

// Collect compares the rows of all works.
func Collect(rows []Row) *Set {
	s := &Set{shared: several(rows, identify), aliases: several(rows, aliasOf), votes: map[string]votes{}}
	// One vote for a work: what was read last, else what is accepted.
	latest := map[string]Row{}
	for _, r := range rows {
		if _, seen := latest[r.Work]; !seen || !r.Accepted {
			latest[r.Work] = r
		}
	}
	for _, r := range latest {
		letters, head, ok := shopForm(r.Folder, r.Tags)
		// A wrong ID must not speak for the digits it brought along.
		if !ok || len(s.red(r)) > 0 || s.alias(r) {
			continue
		}
		v := s.votes[letters]
		if v.heads == nil {
			v.heads = map[string]int{}
		}
		v.heads[head]++
		s.votes[letters] = v
	}
	for letters, v := range s.votes {
		for _, n := range v.heads {
			switch {
			case n > v.best:
				v.best, v.ties, v.second = n, 1, v.best
			case n == v.best:
				v.ties, v.second = v.ties+1, n
			default:
				v.second = max(v.second, n)
			}
		}
		s.votes[letters] = v
	}
	return s
}

func (s *Set) alias(r Row) bool {
	k, ok := aliasOf(r.Tags)
	return ok && s.aliases[k]
}

func (s *Set) sharedID(r Row) bool {
	k, ok := identify(r.Tags)
	return ok && s.shared[k]
}

// oddHead reports fewer votes than another head has, or as many.
func (s *Set) oddHead(r Row) bool {
	letters, head, ok := shopForm(r.Folder, r.Tags)
	if !ok {
		return false
	}
	v := s.votes[letters]
	return v.heads[head] < v.best || v.ties > 1
}

type check struct {
	on  bool
	why Reason
}

func pick(checks ...check) []Reason {
	var out []Reason
	for _, c := range checks {
		if c.on {
			out = append(out, c.why)
		}
	}
	return out
}

func (s *Set) red(r Row) []Reason {
	return pick(check{r.Replaced, Replaced}, check{s.sharedID(r), Shared}, check{r.Clash, Clashes},
		check{r.Several, Files}, check{r.MoreInfo, MoreInfo}, check{r.Twin, Twin})
}

// Judge gives the color of a candidate. Red comes first: nothing else makes a
// red work yellow or green.
func (s *Set) Judge(r Row) Verdict {
	v := Verdict{Color: Red, Result: Compare(r.Folder, r.Tags)}
	yellow := pick(check{s.alias(r), Alias}, check{s.oddHead(r), OddHead}, check{!r.Titled, Untitled},
		check{slices.ContainsFunc(r.Files, func(c videoname.Written) bool { return c.Kind != videoname.Sure }), Vague},
		check{r.Before, Before}, check{r.Update, Update})
	red := s.red(r)
	v.Reasons = append(red, yellow...)
	_, _, shop := shopForm(r.Folder, r.Tags)
	switch {
	case v.Result == Other || len(red) > 0:
	case len(yellow) > 0 || v.Result != Same && !shop:
		v.Color = Yellow
	default:
		v.Color = Green
	}
	return v
}

// Marks says what now speaks against accepted information. It goes by the ID
// that was accepted, whatever the file next to the video says today, and takes
// nothing off.
func (s *Set) Marks(r Row) []Reason {
	return pick(check{s.sharedID(r), Shared}, check{s.alias(r), Alias}, check{s.oddHead(r), OddHead})
}

// Rank sorts green works for a trial, the least supported first: those without
// others to compare with, then by how clearly their digits in front won.
func (s *Set) Rank(r Row) int {
	const unrelated = 1 << 30
	letters, _, ok := shopForm(r.Folder, r.Tags)
	v := s.votes[letters]
	switch {
	case !ok || v.best == 0:
		return unrelated
	case v.best == 1 && len(v.heads) == 1:
		return 0
	}
	return 1 + v.best - v.second
}
