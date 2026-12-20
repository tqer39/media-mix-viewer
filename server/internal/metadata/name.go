// Package metadata extracts authors, circles, titles and tags from file names,
// folder names and ComicInfo.xml, and decides which source wins.
//
// Everything here is pure: no file system or database access. The library
// package stores the results.
package metadata

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Source says where a value came from. Higher priority sources win.
type Source string

const (
	Manual    Source = "manual"
	ComicInfo Source = "comicinfo"
	FileName  Source = "filename"
	Folder    Source = "folder"
	// Path is the unparsed original name, used when nothing else is known.
	Path Source = "path"
)

// Priority orders automatic sources from strongest to weakest. Manual edits
// are stored separately and always win.
var Priority = []Source{ComicInfo, FileName, Folder}

// Extract is what one source says about a work.
type Extract struct {
	Title   string   `json:"title,omitempty"`
	Authors []string `json:"authors,omitempty"`
	Circles []string `json:"circles,omitempty"`
	// Older cached extracts combined Teams and Publisher in Circles.
	SeparateLabels  bool     `json:"separateLabels,omitempty"`
	Labels          []string `json:"labels,omitempty"`
	PublisherFields bool     `json:"publisherFields,omitempty"`
	Publishers      []string `json:"publishers,omitempty"`
	Tags            []string `json:"tags,omitempty"`
	// Series is only filled from ComicInfo.xml and used for series titles.
	Series string `json:"series,omitempty"`
	// Originals are original works of a derivative work: trailing round
	// brackets of a name that also names its circle or author, as in
	// "[Circle (Author)] Title (Original)". They identify source works.
	Originals []string `json:"originals,omitempty"`
	// MaybeOriginals are trailing round brackets of a name without a people
	// bracket. They are only suggested, never attached automatically.
	MaybeOriginals []string `json:"maybeOriginals,omitempty"`
	// Never infer Genres from legacy Tags: they used to share one array.
	SeparateGenres bool     `json:"separateGenres,omitempty"`
	Genres         []string `json:"genres,omitempty"`
	Characters     []string `json:"characters,omitempty"`
}

// Limits keep odd names from producing unusable values.
const (
	MaxName  = 200
	MaxTag   = 50
	maxItems = 30
)

var bracketPairs = strings.NewReplacer(
	"［", "[", "］", "]", "（", "(", "）", ")", "｛", "{", "｝", "}", "　", " ",
)

var spaces = regexp.MustCompile(`\s+`)

// Clean normalizes width and compatibility forms (NFKC: full-width letters
// and digits, half-width kana, composed characters), trims and collapses
// white space and replaces control characters.
func Clean(s string) string {
	s = norm.NFKC.String(s)
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return strings.TrimSpace(spaces.ReplaceAllString(s, " "))
}

// Kept in the title instead of becoming a tag: volume numbers and similar.
var volumeLike = regexp.MustCompile(`(?i)^(第?\s*[0-9０-９]+\s*(巻|話|部|集|号)?|vol\.?\s*[0-9]+|上|中|下|前編|中編|後編|完|完結|前|後)$`)

// Dates and plain numbers in brackets.
var numberLike = regexp.MustCompile(`^[0-9][0-9 ./\-年月日]*$`)

// Separators between several names in one bracket. The middle dot is part of
// many names, so it is not a separator.
var nameSeparators = regexp.MustCompile(`\s*[、,，&＆／;；]\s*`)

// closing returns the matching closing bracket for an opening one.
var closing = map[rune]rune{'(': ')', '[': ']', '{': '}', '【': '】'}

// leadingGroup returns the bracketed group at the start of s.
func leadingGroup(s string) (open rune, inner, rest string, ok bool) {
	r := []rune(s)
	if len(r) == 0 {
		return 0, "", s, false
	}
	end, isOpen := closing[r[0]]
	if !isOpen {
		return 0, "", s, false
	}
	depth := 0
	for i, c := range r {
		switch c {
		case r[0]:
			depth++
		case end:
			depth--
			if depth == 0 {
				return r[0], string(r[1:i]), string(r[i+1:]), true
			}
		}
	}
	return 0, "", s, false
}

// trailingGroup returns the bracketed group at the end of s.
func trailingGroup(s string) (open rune, inner, rest string, ok bool) {
	r := []rune(s)
	if len(r) == 0 {
		return 0, "", s, false
	}
	last := r[len(r)-1]
	for o, c := range closing {
		if c == last {
			open = o
		}
	}
	if open == 0 {
		return 0, "", s, false
	}
	depth := 0
	for i := len(r) - 1; i >= 0; i-- {
		switch r[i] {
		case last:
			depth++
		case open:
			depth--
			if depth == 0 {
				return open, string(r[i+1 : len(r)-1]), string(r[:i]), true
			}
		}
	}
	return 0, "", s, false
}

// SplitNames splits one bracket of names such as "A、B & C".
func SplitNames(s string) []string {
	var out []string
	for _, part := range nameSeparators.Split(s, -1) {
		out = appendUnique(out, part, MaxName)
	}
	return out
}

// People reads "Circle (Author A, Author B)" or "Author A, Author B".
func People(s string) (circles, authors []string) {
	s = Clean(bracketPairs.Replace(s))
	if _, inner, rest, ok := trailingGroup(s); ok && strings.HasSuffix(s, ")") {
		if circle := Clean(rest); circle != "" && Clean(inner) != "" {
			return appendUnique(nil, circle, MaxName), SplitNames(inner)
		}
	}
	return nil, SplitNames(s)
}

// ParseName reads common file and folder name forms:
//
//	(Event) [Circle (Author)] Title (Original work) [Language] {Group}
//	[Author] Title
//	【Label】Title
//
// Leading round brackets, trailing round and square brackets and lenticular
// brackets become tags. Curly brackets (scan groups, uploaders) are dropped.
// Volume numbers stay in the title. A name without this structure is kept
// as the title unchanged.
func ParseName(name string) Extract {
	original := Clean(name)
	s := Clean(bracketPairs.Replace(name))
	var e Extract
	for {
		open, inner, rest, ok := leadingGroup(s)
		if !ok || open == '[' || open == '{' {
			break
		}
		e.Tags = appendTag(e.Tags, inner)
		s = strings.TrimSpace(rest)
	}
	// Leading square brackets: dates and labels are skipped until the first
	// one naming people, as in "[DL版] [Author] Title".
	for {
		open, inner, rest, ok := leadingGroup(s)
		if !ok || open != '[' || Clean(rest) == "" {
			break
		}
		s = strings.TrimSpace(rest)
		if numberLike.MatchString(Clean(inner)) {
			continue // a date or number, such as "[20261220]": neither people nor a tag
		}
		if isLabel(inner) {
			e.Tags = appendTag(e.Tags, inner)
			continue
		}
		e.Circles, e.Authors = People(inner)
		break
	}
	for {
		open, inner, rest, ok := trailingGroup(s)
		if !ok || Clean(rest) == "" {
			break
		}
		if (open == '(' || open == '[') && volumeLike.MatchString(Clean(inner)) {
			break
		}
		switch {
		case open == '{':
		case open != '(' || notOriginal(inner):
			e.Tags = appendTag(e.Tags, inner)
		case len(e.Authors)+len(e.Circles) > 0:
			e.Originals = appendTag(e.Originals, inner)
		default:
			e.MaybeOriginals = appendTag(e.MaybeOriginals, inner)
		}
		s = strings.TrimSpace(rest)
	}
	// Labels just after the people bracket, such as "[A] 【Label】 Title".
	for {
		open, inner, rest, ok := leadingGroup(s)
		if !ok || open != '【' || Clean(rest) == "" {
			break
		}
		e.Tags = appendTag(e.Tags, inner)
		s = strings.TrimSpace(rest)
	}
	e.Title = Clean(s)
	if e.Title == "" {
		e.Title = original
	}
	e.Title = limit(e.Title, MaxName)
	return e
}

// Version and language labels that sometimes appear first instead of last.
var labels = map[string]bool{
	"dl版": true, "デジタル版": true, "電子版": true, "english": true, "chinese": true, "korean": true,
	"英訳": true, "英語": true, "中国翻訳": true, "中国語": true, "韓国翻訳": true, "韓国語": true, "日本語": true,
	"無修正": true, "カラー": true, "フルカラー": true, "修正版": true, "完全版": true, "新装版": true,
}

// FanzaNumber recognizes a complete product label, including the legacy
// space separator. Keep short labels like "D 2" and titles untouched.
func FanzaNumber(s string) string {
	if fanzaLabel.MatchString(s) {
		return "d_" + s[2:]
	}
	return ""
}

var fanzaLabel = regexp.MustCompile(`^d[_ ][0-9]{6}$`)

func isLabel(s string) bool {
	return FanzaNumber(s) != "" || labels[strings.ToLower(Clean(s))]
}

// Trailing round brackets that describe the copy rather than its original
// work: languages, translations, versions, ratings and similar.
// Languages are matched by name ("物語" is not a language), versions and
// editions by their usual words.
var copyNote = regexp.MustCompile(`(?i)((日本|英|中国|韓国|台湾|繁体字?|簡体字?|フランス|ドイツ|スペイン|イタリア|ロシア|タイ|ベトナム)語|版|訳|翻訳|修正|カラー|コミック|総集編|再録|新装|愛蔵|復刻|改訂|増補|english|chinese|korean|japanese|digital|uncensored|decensored|colou?r(ized)?|raw|translated|eng)$|翻訳|訳:|^(オリジナル|original|一般|成年|r-?18)$`)

// notOriginal reports whether a trailing round bracket is a note about the
// copy (a content tag) rather than the name of an original work.
func notOriginal(s string) bool {
	s = Clean(s)
	return isLabel(s) || copyNote.MatchString(s)
}

// AmbiguousOriginal also guards explicit folder roles and older extracts.
// These generic descriptors cannot establish the identity of a source work.
func AmbiguousOriginal(key string) bool {
	if notOriginal(key) || strings.IndexFunc(key, unicode.IsLetter) < 0 {
		return true
	}
	switch strings.ToLower(key) {
	case "漫画", "マンガ", "まんが", "アニメ", "ゲーム", "小説", "同人", "同人誌", "一般向け", "成人向け", "創作", "創作物", "原作", "作品", "作品名", "不明", "その他", "未分類", "なし", "パロディ", "まとめ", "短編集", "限定", "通常", "特典", "おまけ", "manga", "comic", "comics", "anime", "game", "novel", "unknown", "other", "parody", "edition":
		return true
	}
	return false
}

func appendTag(tags []string, s string) []string {
	s = Clean(s)
	if strings.IndexFunc(s, func(r rune) bool { return unicode.IsLetter(r) }) < 0 {
		return tags // numbers and punctuation only
	}
	return appendUnique(tags, s, MaxTag)
}

func appendUnique(list []string, s string, max int) []string {
	s = Clean(s)
	if s == "" || utf8.RuneCountInString(s) > max || len(list) >= maxItems {
		return list
	}
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return list
		}
	}
	return append(list, s)
}

func limit(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}
