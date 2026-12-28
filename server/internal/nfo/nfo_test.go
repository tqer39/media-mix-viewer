package nfo

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/videomatch"
)

const (
	head = `<?xml version="1.0" encoding="utf-8" standalone="yes"?>` + "\n"
	body = `<movie><title>星の旅</title><metatubeid>P:ABC-123</metatubeid><studio>架空社</studio><premiered>2024-02-29</premiered>
<actor><name>山田 花子</name><role>主役</role></actor><actor><name>佐藤 一郎</name></actor></movie>`
)

func full() Info {
	return Info{Title: "星の旅", Studio: "架空社", Premiered: "2024-02-29", Actors: []string{"山田 花子", "佐藤 一郎"}, Tags: []videomatch.Tag{{Text: "P:ABC-123"}}}
}

// Media managers write a byte order mark more often than not.
func TestByteOrderMark(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		data string
		want error
	}{
		"mark and declaration": {mark + head + body, nil},
		"mark only in front":   {mark + body, nil},
		"declaration":          {head + body, nil},
		"neither":              {body, nil},
		"two marks":            {mark + mark + head + body, ErrBroken},
		"two marks, no head":   {mark + mark + body, ErrBroken},
		"a mark after a space": {" " + mark + body, ErrBroken},
		"nothing else":         {mark, ErrEmpty},
		"mark and spaces":      {mark + " \n", ErrEmpty},
		"empty":                {"", ErrEmpty},
	} {
		got, err := Parse([]byte(c.data))
		want := Info{}
		if c.want == nil {
			want = full()
		}
		if !errors.Is(err, c.want) || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	// Inside a text it is a character like any other.
	if got, err := Parse([]byte(mark + "<movie><metatubeid>P:ABC" + mark + "-123</metatubeid></movie>")); err != nil || got.Tags[0].Text != "P:ABC"+mark+"-123" {
		t.Error(got, err)
	}
}

func TestRefused(t *testing.T) {
	t.Parallel()
	for data, want := range map[string]error{
		"\xff\xfe<\x00":                                      ErrEncoding,
		"<movie><title>\x82\xa0</title></movie>":             ErrEncoding,
		`<?xml version="1.0" encoding="shift_jis"?><movie/>`: ErrEncoding,
		`<!DOCTYPE movie><movie/>`:                           ErrDTD,
		`<!DOCTYPE movie [<!ENTITY a SYSTEM "file:///etc/hostname">]><movie><title>&a;</title></movie>`: ErrDTD,
		`<movie><title>&a;</title></movie>`: ErrBroken,
		`<movie><title>x</movie>`:           ErrBroken,
		`<movie><title>x</title>`:           ErrBroken,
		`<movie/><movie/>`:                  ErrBroken,
		`<movie/>https://example.org/`:      ErrBroken,
		`x<movie/>`:                         ErrBroken,
		`<!-- nothing -->`:                  ErrBroken,
		strings.Repeat(" ", Max+1):          ErrTooLarge,
		strings.Repeat("<a>", 100_000):      ErrBroken,
	} {
		if got, err := Parse([]byte(data)); !errors.Is(err, want) || !reflect.DeepEqual(got, Info{}) {
			t.Errorf("%.60q: %+v %v, want %v", data, got, err, want)
		}
	}
	for _, encoding := range []string{"UTF-8", "utf8", "US-ASCII"} {
		if _, err := Parse([]byte(`<?xml version="1.0" encoding="` + encoding + `"?><movie/>`)); err != nil {
			t.Error(encoding, err)
		}
	}
}

func TestFields(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("あ", 250)
	odd := videomatch.Tag{Odd: true}
	for data, want := range map[string]Info{
		// Only what stands right below the outermost element, and no attribute.
		`<movie title="x"><set><title>集</title><metatubeid>P:XYZ-999</metatubeid></set></movie>`:                                  {},
		`<movie><metatubeid id="P:XYZ-999"/></movie>`:                                                                             {Tags: []videomatch.Tag{{}}},
		`<movie><x:title xmlns:x="urn:x">他</x:title></movie>`:                                                                     {},
		`<movie><title/><TITLE> 星 &amp; <![CDATA[<旅>]]> </TITLE><title>次</title></movie>`:                                         {Title: "星 & <旅>"},
		`<movie><title>星<b>の</b>旅</title></movie>`:                                                                                {},
		`<movie><title>` + long + `</title></movie>`:                                                                              {Title: strings.Repeat("あ", 200)},
		`<movie><title>星` + "\u202e\n" + `旅</title></movie>`:                                                                      {Title: "星 旅"},
		`<movie><premiered>2023-02-29</premiered></movie>`:                                                                        {},
		`<movie><premiered>2023-02-28 00:00:00</premiered></movie>`:                                                               {},
		`<movie><premiered> 2023-02-28 </premiered></movie>`:                                                                      {Premiered: "2023-02-28"},
		`<movie><genre>g</genre><tag>t</tag><director>d</director><set>s</set><uniqueid>ABC-123</uniqueid><plot>p</plot></movie>`: {},
		// Identifiers are kept whole or not at all.
		`<movie><metatubeid>P:ABC-123<x/></metatubeid></movie>`:                                                              {Tags: []videomatch.Tag{odd}},
		`<movie><metatubeid>P:ABC-123` + strings.Repeat(" ", 300) + `x</metatubeid></movie>`:                                 {Tags: []videomatch.Tag{odd}},
		`<movie><metatubeid>` + long + long[:150] + `</metatubeid></movie>`:                                                  {Tags: []videomatch.Tag{{Text: long + long[:150]}}},
		`<movie><metatubeid>` + long + long[:153] + `</metatubeid></movie>`:                                                  {Tags: []videomatch.Tag{odd}},
		`<movie><metatubeid/><metatubeid>P:ABC-123</metatubeid><metatubeid>x</metatubeid></movie>`:                           {Tags: []videomatch.Tag{{}, {Text: "P:ABC-123"}}},
		`<movie><actor>名<name>山<b/>田</name><x><name>違</name></x></actor><actor><role>役</role></actor><name>違</name></movie>`: {},
	} {
		if got, err := Parse([]byte(data)); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%.90s: %+v %v", data, got, err)
		}
	}
	var many strings.Builder
	for i := range 12 {
		many.WriteString("<actor><name>" + strings.Repeat("a", i+1) + "</name></actor><actor><name>a</name></actor>")
	}
	if got, err := Parse([]byte("<movie>" + many.String() + "</movie>")); err != nil || len(got.Actors) != 10 {
		t.Error(got.Actors, err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(mark + head + body))
	f.Fuzz(func(_ *testing.T, data []byte) { _, _ = Parse(data) })
}
