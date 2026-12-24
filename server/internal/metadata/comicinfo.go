package metadata

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

// MaxComicInfo is the largest ComicInfo.xml read from an archive.
const MaxComicInfo = 1 << 20

// ErrComicInfo is returned for an unreadable or oversized ComicInfo.xml.
var ErrComicInfo = errors.New("invalid ComicInfo.xml")

type comicInfoXML struct {
	XMLName     xml.Name `xml:"ComicInfo"`
	Title       string   `xml:"Title"`
	Series      string   `xml:"Series"`
	Number      string   `xml:"Number"`
	Writer      string   `xml:"Writer"`
	Penciller   string   `xml:"Penciller"`
	Inker       string   `xml:"Inker"`
	Colorist    string   `xml:"Colorist"`
	Letterer    string   `xml:"Letterer"`
	CoverArtist string   `xml:"CoverArtist"`
	Publisher   string   `xml:"Publisher"`
	Imprint     string   `xml:"Imprint"`
	// Optional source-specific extensions, never inferred from Title or Series.
	OriginalWork []string `xml:"OriginalWork"`
	Parody       []string `xml:"Parody"`
	Teams        string   `xml:"Teams"`
	Tags         string   `xml:"Tags"`
	Genre        string   `xml:"Genre"`
	Language     string   `xml:"LanguageISO"`
	Characters   string   `xml:"Characters"`
}

// Language codes shown as Japanese tag names. Other codes are kept as written.
var languages = map[string]string{
	"ja": "日本語", "en": "英語", "zh": "中国語", "ko": "韓国語",
	"fr": "フランス語", "de": "ドイツ語", "es": "スペイン語", "it": "イタリア語",
}

// languageNames are the tags that name the language of a copy.
var languageNames = func() map[string]bool {
	out := map[string]bool{"english": true, "japanese": true, "chinese": true, "korean": true}
	for _, name := range languages {
		out[name] = true
	}
	return out
}()

// IsLanguage reports whether a tag only names a language.
func IsLanguage(name string) bool {
	return languageNames[strings.ToLower(Clean(name))]
}

// languageTag names a LanguageISO code such as "zh-TW".
func languageTag(code string) []string {
	code = strings.ToLower(Clean(code))
	base, _, _ := strings.Cut(code, "-")
	if name, ok := languages[base]; ok {
		code = name
	}
	return appendTag(nil, code)
}

// maxRaw limits one field kept as written.
const maxRaw = MaxName * maxItems

// keepRaw records a field as written.
func (e *Extract) keepRaw(name, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	if cut := limit(value, maxRaw); cut != value {
		value = cut
		e.Truncated = append(e.Truncated, name)
	}
	if e.Raw == nil {
		e.Raw = map[string]string{}
	}
	e.Raw[name] = value
}

// VolumeTitle tells a volume apart from others with the same title. number is
// the Number written in its ComicInfo.xml, used only if it is distinct.
func VolumeTitle(title, number, file string, distinct bool) string {
	label := limit(Clean(number), MaxTag)
	if label == "" || !distinct {
		label = ParseName(file).Title
		if strings.Contains(label, title) {
			return label
		}
	}
	if label == "" {
		return title
	}
	// Shorten the title rather than what tells the volumes apart.
	return limit(Clean(limit(title, max(MaxName-utf8.RuneCountInString(label)-1, 0))+" "+label), MaxName)
}

// ParseComicInfo reads the fields used for metadata. Writer, Penciller,
// Inker, Colorist, Letterer and CoverArtist are authors. Teams are circles.
// Publisher and Imprint are distinct from Teams in newly read archives.
func ParseComicInfo(data []byte) (Extract, error) {
	var e Extract
	if len(data) > MaxComicInfo {
		return e, ErrComicInfo
	}
	var x comicInfoXML
	// Decode alone stops after the first element. Require exactly one
	// complete ComicInfo document before treating empty fields as deletions.
	dec := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\uFEFF"))))
	for {
		token, err := dec.Token()
		if errors.Is(err, io.EOF) && x.XMLName.Local != "" {
			break
		}
		if err != nil {
			return e, errors.Join(ErrComicInfo, err)
		}
		switch v := token.(type) {
		case xml.StartElement:
			if x.XMLName.Local != "" {
				return e, ErrComicInfo
			}
			if err := dec.DecodeElement(&x, &v); err != nil {
				return e, errors.Join(ErrComicInfo, err)
			}
		case xml.CharData:
			if len(bytes.TrimSpace(v)) != 0 {
				return e, ErrComicInfo
			}
		case xml.Directive:
			if x.XMLName.Local != "" {
				return e, ErrComicInfo
			}
		}
	}
	e.Series = limit(Clean(x.Series), MaxName)
	e.Title = limit(Clean(x.Title), MaxName)
	if e.Title == "" && e.Series != "" {
		e.Title = limit(Clean(e.Series+" "+x.Number), MaxName)
	}
	for _, f := range []struct{ name, value string }{
		{"Number", x.Number}, {"Writer", x.Writer}, {"Penciller", x.Penciller}, {"Inker", x.Inker},
		{"Colorist", x.Colorist}, {"Letterer", x.Letterer}, {"CoverArtist", x.CoverArtist},
		{"Teams", x.Teams}, {"Publisher", x.Publisher}, {"Imprint", x.Imprint},
		{"OriginalWork", strings.Join(x.OriginalWork, "\n")}, {"Parody", strings.Join(x.Parody, "\n")},
		{"Tags", x.Tags}, {"Genre", x.Genre}, {"Characters", x.Characters}, {"LanguageISO", x.Language},
	} {
		e.keepRaw(f.name, f.value)
	}
	for _, field := range []string{x.Writer, x.Penciller, x.Inker, x.Colorist, x.Letterer, x.CoverArtist} {
		for _, name := range SplitNames(field) {
			e.Authors = appendUnique(e.Authors, name, MaxName)
		}
	}
	e.PublisherFields = true
	e.SeparateGenres = true
	for _, name := range SplitNames(x.Teams) {
		e.Circles = appendUnique(e.Circles, name, MaxName)
	}
	e.SeparateLabels = true
	for _, name := range SplitNames(x.Publisher) {
		e.Publishers = appendUnique(e.Publishers, name, MaxName)
	}
	for _, name := range SplitNames(x.Imprint) {
		e.Labels = appendUnique(e.Labels, name, MaxName)
	}
	split := func(field string) []string {
		const separators = ",，、;；"
		return splitOutside(field, separators, func(s string) []string {
			return strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(separators, r) })
		})
	}
	for _, field := range append(x.OriginalWork, x.Parody...) {
		for _, name := range split(field) {
			e.Originals = appendTag(e.Originals, name)
		}
	}
	for _, tag := range split(x.Tags) {
		e.Tags = appendTag(e.Tags, tag)
	}
	for _, genre := range split(x.Genre) {
		e.Genres = appendUnique(e.Genres, genre, MaxName)
	}
	for _, name := range SplitNames(x.Characters) {
		e.Characters = appendUnique(e.Characters, name, MaxName)
	}
	return e, nil
}
