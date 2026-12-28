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
	// VideoInfo is an information file next to a video, that a person accepted.
	VideoInfo Source = "nfo"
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
	// Originals parsed from paths are only tag candidates. Only an explicit
	// field in the stored ComicInfo extract can confirm a metadata value.
	Originals []string `json:"originals,omitempty"`
	// MaybeOriginals are trailing round brackets of a name without a people
	// bracket. They are only suggested, never attached automatically.
	MaybeOriginals []string `json:"maybeOriginals,omitempty"`
	// Never infer Genres from legacy Tags: they used to share one array.
	SeparateGenres bool     `json:"separateGenres,omitempty"`
	Genres         []string `json:"genres,omitempty"`
	Characters     []string `json:"characters,omitempty"`
	// Raw keeps the ComicInfo.xml fields that are split or translated, under
	// their element names and as written, so that better rules can be applied
	// later without opening the archives again.
	Raw map[string]string `json:"raw,omitempty"`
	// Truncated lists the Raw fields that were too long to keep whole.
	Truncated []string `json:"truncated,omitempty"`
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
		// Strip directional overrides and isolates while preserving RTL text.
		if unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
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

// SplitNames splits one bracket of names such as "A、B & C". Separators
// inside brackets belong to a name, as in "A (B、C)".
func SplitNames(s string) []string {
	var out []string
	for _, part := range splitOutside(s, "、,，&＆/／;；", func(s string) []string { return nameSeparators.Split(s, -1) }) {
		out = appendUnique(out, part, MaxName)
	}
	return out
}

// nested pairs the brackets that keep a separator inside a name.
var nested = map[rune]rune{'(': ')', '（': '）', '[': ']', '［': '］'}

// splitOutside splits s at the separators that are not inside brackets. When
// the brackets do not pair up, nothing says what belongs together, so every
// separator counts, as fallback does.
func splitOutside(s, separators string, fallback func(string) []string) []string {
	var parts []string
	var open []rune
	start := 0
	for i, r := range s {
		switch {
		case nested[r] != 0:
			open = append(open, normalBracket(nested[r]))
		case r == ')' || r == '）' || r == ']' || r == '］':
			if len(open) == 0 || open[len(open)-1] != normalBracket(r) {
				return fallback(s)
			}
			open = open[:len(open)-1]
		case len(open) == 0 && strings.ContainsRune(separators, r):
			parts = append(parts, s[start:i])
			start = i + utf8.RuneLen(r)
		}
	}
	if len(open) > 0 {
		return fallback(s)
	}
	return append(parts, s[start:])
}

// normalBracket lets a full-width bracket close a half-width one.
func normalBracket(r rune) rune {
	switch r {
	case '）':
		return ')'
	case '］':
		return ']'
	}
	return r
}

// Brackets after a name that hold something other than a circle: the
// person's part in the work, another name of the same person, or no circle.
// Kana alone is usually how the name is read. A circle written in kana looks
// the same; leaving it unsplit loses nothing, a reading shown as a circle does.
var (
	partWord  = regexp.MustCompile(`(?i)^(原作|原案|作画|漫画|まんが|マンガ|作|画|絵|文|著|著者|作者|訳|翻訳|監修|編|編集|脚本|構成|シナリオ|ネーム|イラスト|挿絵|彩色|着色|仕上げ|表紙|装丁|デザイン|協力|企画|制作|撮影|写真|解説|キャラクター(原案|デザイン)|(story|art|script|text|cover|colou?rs?|letters?|inks?|pencils?)|(writer|author|artist|illustrator|translator|editor|colou?rist|letterer|inker|penciller|cover ?artist))(担当)?$`)
	aliasWord = regexp.MustCompile(`(?i)^(旧|別名|本名|改名|改め|[現元][:\s・])|名義|ペンネーム|^(aka|a\.k\.a\.?|formerly|ex|pen ?name)([\s:.\-]|$)`)
	noCircle  = regexp.MustCompile(`(?i)^(個人|無所属|フリー|不明|なし|無し|他|ほか|n/?a|none|unknown|et al\.?|故人|ゲスト|.代目|[js]r\.?)$`)
	kanaOnly  = regexp.MustCompile(`^[\p{Hiragana}\p{Katakana}ー・゛゜\s]+$`)
	partSplit = regexp.MustCompile(`[\s、,，&＆/／;；・+＋]+`)
)

// splitCircle reads "Author (Circle A、Circle B)", the form some tools write
// into the author fields when there is no field for the circle. It refuses
// every value it cannot be sure about.
func splitCircle(name string) (author string, circles []string, ok bool) {
	s := Clean(name)
	if strings.Count(s, "(") != 1 || !strings.HasSuffix(s, ")") || strings.ContainsAny(s, "[]{}【】") {
		return "", nil, false
	}
	author, inner, _ := strings.Cut(strings.TrimSuffix(s, ")"), "(")
	author, inner = Clean(author), Clean(inner)
	if author == "" || strings.Contains(inner, ")") || volumeLike.MatchString(inner) || numberLike.MatchString(inner) ||
		notOriginal(inner) || aliasWord.MatchString(inner) || strings.Contains(inner, ":") || strings.IndexFunc(inner, unicode.IsLetter) < 0 {
		return "", nil, false
	}
	for _, part := range partSplit.Split(inner, -1) {
		if kanaOnly.MatchString(part) || partWord.MatchString(part) || noCircle.MatchString(part) {
			return "", nil, false
		}
	}
	circles = SplitNames(inner)
	return author, circles, len(circles) > 0
}

// WithCircles returns e with the circles that its author fields name in
// brackets moved to Circles. A ComicInfo.xml that names its circles itself is
// left alone, and so is a value whose bracket is an author of the same book:
// that reads as "Circle (Author)".
func (e Extract) WithCircles() Extract {
	if len(e.Circles) > 0 {
		return e
	}
	var authors, circles []string
	for _, name := range e.Authors {
		author, found, ok := splitCircle(name)
		for _, other := range e.Authors {
			for _, c := range found {
				ok = ok && !strings.EqualFold(c, other)
			}
		}
		if !ok {
			authors = appendUnique(authors, name, MaxName)
			continue
		}
		authors = appendUnique(authors, author, MaxName)
		for _, c := range found {
			circles = appendUnique(circles, c, MaxName)
		}
	}
	e.Authors, e.Circles = authors, circles
	return e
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
