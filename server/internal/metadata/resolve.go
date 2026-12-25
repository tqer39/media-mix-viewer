package metadata

import (
	"errors"
	"path"
	"strings"
)

// Role is the meaning of one folder level in a Layout.
type Role string

const (
	RoleAuthor Role = "author"
	RoleCircle Role = "circle"
	RoleTag    Role = "tag"
	// RoleOriginal reads a level as the original work of what it holds.
	RoleOriginal Role = "original"
	RoleTitle    Role = "title"
	RoleSkip     Role = "-"
)

// Layout gives the meaning of each folder level, counted from the top of a
// mount, for folders of one depth. "-/author/title" reads
// "Category/Author/Title". The last level is always parsed as a name.
type Layout []Role

// Layouts holds at most one layout per depth.
type Layouts map[int]Layout

// DefaultLayouts is used when MMV_FOLDER_LAYOUT is not set. Parent folders
// are private (viewers only ever see a folder's own name), so none are read
// unless the operator publishes them with a layout.
const DefaultLayouts = ""

var ErrLayout = errors.New("MMV_FOLDER_LAYOUT must be comma-separated levels of author, circle, tag, original, - and a final title, at most one per depth")

// ParseLayouts reads "-/author/title,author/title". An empty string disables
// folder levels; only the folder's own name is parsed.
func ParseLayouts(s string) (Layouts, error) {
	out := Layouts{}
	for _, item := range strings.Split(s, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		var l Layout
		for _, part := range strings.Split(item, "/") {
			r := Role(strings.TrimSpace(part))
			switch r {
			case RoleAuthor, RoleCircle, RoleTag, RoleOriginal, RoleSkip, RoleTitle:
			default:
				return nil, ErrLayout
			}
			l = append(l, r)
		}
		for i, r := range l {
			if (r == RoleTitle) != (i == len(l)-1) {
				return nil, ErrLayout
			}
		}
		if _, dup := out[len(l)]; dup || len(l) > 8 {
			return nil, ErrLayout
		}
		out[len(l)] = l
	}
	return out, nil
}

// String is stored with extracted values so that a layout change marks them stale.
func (ls Layouts) String() string {
	var parts []string
	for depth := 1; depth <= 8; depth++ {
		if l, ok := ls[depth]; ok {
			var roles []string
			for _, r := range l {
				roles = append(roles, string(r))
			}
			parts = append(parts, strings.Join(roles, "/"))
		}
	}
	return strings.Join(parts, ",")
}

// FromFolder reads a slash-separated folder path relative to its mount. The
// folder's own name is parsed with ParseName; parent levels are only used
// when a layout of exactly that depth is configured.
func FromFolder(rel string, layouts Layouts) Extract {
	rel = strings.Trim(path.Clean("/"+rel), "/")
	if rel == "" {
		return Extract{}
	}
	parts := strings.Split(rel, "/")
	e := ParseName(parts[len(parts)-1])
	l, ok := layouts[len(parts)]
	if !ok {
		return e
	}
	var authors, circles []string
	for i, role := range l[:len(l)-1] {
		switch role {
		case RoleAuthor:
			c, a := People(parts[i])
			circles = append(circles, c...)
			authors = append(authors, a...)
		case RoleCircle:
			circles = appendUnique(circles, parts[i], MaxName)
		case RoleTag:
			e.Tags = appendTag(e.Tags, parts[i])
		case RoleOriginal:
			e.Originals = appendTag(e.Originals, parts[i])
		}
	}
	// A bracket in the folder's own name is more specific than a parent level.
	if len(e.Authors) == 0 {
		e.Authors = authors
	}
	if len(e.Circles) == 0 {
		e.Circles = circles
	}
	return e
}

// Candidate is one source's extract.
type Candidate struct {
	Source  Source
	Extract Extract
}

// Value is a name with the source it came from.
type Value struct {
	Name   string `json:"name"`
	Source Source `json:"source"`
}

// Tag kinds. More can be added; the database keeps them in tag_kinds.
const (
	KindContent   = "content"
	KindCharacter = "character"
	KindOriginal  = "original"
	// KindLanguage tags name the language of a copy, not what it is about.
	KindLanguage = "language"
)

// TagValue is an automatic tag with its kind and source.
type TagValue struct {
	Name   string
	Kind   string
	Source Source
}

// Resolved is the automatic metadata of a work.
type Resolved struct {
	FanzaNumbers []string
	Title        string
	TitleSource  Source
	Authors      []Value
	Circles      []Value
	// Tags are attached automatically.
	Tags []TagValue
	// Suggested tags are too uncertain to attach; they are only proposed.
	Suggested []TagValue
}

// Resolve picks, per field, the first candidate (in the given order) that has
// a value. Sources do not mix within a field: if ComicInfo.xml names authors,
// the file name's authors are ignored. Tags from every source are combined.
func Resolve(candidates ...Candidate) Resolved {
	var r Resolved
	seen := map[string]bool{}
	for _, c := range candidates {
		e := c.Extract
		if r.TitleSource == "" && e.Title != "" {
			r.Title, r.TitleSource = e.Title, c.Source
		}
		if r.Authors == nil && len(e.Authors) > 0 {
			r.Authors = values(e.Authors, c.Source)
		}
		if r.Circles == nil && len(e.Circles) > 0 {
			r.Circles = values(e.Circles, c.Source)
		}
		add := func(list *[]TagValue, names []string, kind string) {
			for _, t := range names {
				kind := kind
				if kind == KindContent && IsLanguage(t) {
					kind = KindLanguage
				}
				if code := FanzaNumber(t); code != "" && kind != KindCharacter {
					r.FanzaNumbers = appendUnique(r.FanzaNumbers, code, MaxTag)
					continue
				}
				if key := kind + "/" + strings.ToLower(t); !seen[key] {
					seen[key] = true
					*list = append(*list, TagValue{t, kind, c.Source})
				}
			}
		}
		add(&r.Tags, languageTag(e.Raw["LanguageISO"]), KindLanguage)
		add(&r.Tags, e.Tags, KindContent)
		add(&r.Tags, e.Originals, KindOriginal)
		add(&r.Suggested, e.MaybeOriginals, KindOriginal)
	}
	return r
}

func values(names []string, s Source) []Value {
	out := make([]Value, 0, len(names))
	for _, n := range names {
		out = append(out, Value{n, s})
	}
	return out
}
