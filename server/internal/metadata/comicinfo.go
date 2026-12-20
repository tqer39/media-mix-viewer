package metadata

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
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
		return strings.FieldsFunc(field, func(r rune) bool { return strings.ContainsRune(",，、;；", r) })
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
	if code := strings.ToLower(Clean(x.Language)); code != "" {
		base, _, _ := strings.Cut(code, "-")
		if name, ok := languages[base]; ok {
			code = name
		}
		e.Tags = appendTag(e.Tags, code)
	}
	return e, nil
}
