package metadata

import (
	"reflect"
	"strings"
	"testing"
)

// All names below are invented.
func TestParseName(t *testing.T) {
	cases := []struct {
		in   string
		want Extract
	}{
		{"[架空サークル (山田花子)] 星の庭", Extract{Title: "星の庭", Circles: []string{"架空サークル"}, Authors: []string{"山田花子"}}},
		{"[山田花子] 星の庭", Extract{Title: "星の庭", Authors: []string{"山田花子"}}},
		{"[山田花子、鈴木一郎 & Jane Roe] 合同本", Extract{Title: "合同本", Authors: []string{"山田花子", "鈴木一郎", "Jane Roe"}}},
		{"[架空サークル (山田花子, 鈴木一郎)] 合同本", Extract{Title: "合同本", Circles: []string{"架空サークル"}, Authors: []string{"山田花子", "鈴木一郎"}}},
		{"(架空イベント5) [架空サークル (山田花子)] 星の庭 (架空原作) [DL版] {架空グループ}", Extract{
			Title: "星の庭", Circles: []string{"架空サークル"}, Authors: []string{"山田花子"},
			Tags: []string{"架空イベント5", "DL版"}, Originals: []string{"架空原作"},
		}},
		{"［山田花子］　星の庭　（架空原作）", Extract{Title: "星の庭", Authors: []string{"山田花子"}, Originals: []string{"架空原作"}}},
		// Trailing round brackets: notes about the copy are content tags, names are
		// originals only next to a people bracket, otherwise merely suggested.
		{"[山田花子] 星の庭 (英訳) (架空原作)", Extract{Title: "星の庭", Authors: []string{"山田花子"}, Tags: []string{"英訳"}, Originals: []string{"架空原作"}}},
		{"[山田花子] 星の庭 (オリジナル)", Extract{Title: "星の庭", Authors: []string{"山田花子"}, Tags: []string{"オリジナル"}}},
		{"[山田花子] 星の庭 (架空翻訳者 訳)", Extract{Title: "星の庭", Authors: []string{"山田花子"}, Tags: []string{"架空翻訳者 訳"}}},
		{"星の庭 (架空原作)", Extract{Title: "星の庭", MaybeOriginals: []string{"架空原作"}}},
		// Editions and languages by their words; "物語" is a name, not a language.
		{"[山田花子] 星の庭 (新装)", Extract{Title: "星の庭", Authors: []string{"山田花子"}, Tags: []string{"新装"}}},
		{"[山田花子] 星の庭 (中国語)", Extract{Title: "星の庭", Authors: []string{"山田花子"}, Tags: []string{"中国語"}}},
		{"[山田花子] 星の庭 (架空物語)", Extract{Title: "星の庭", Authors: []string{"山田花子"}, Originals: []string{"架空物語"}}},
		{"[山田花子] 星の庭 (2)", Extract{Title: "星の庭 (2)", Authors: []string{"山田花子"}}},
		{"[山田花子] 星の庭 (上) [英訳]", Extract{Title: "星の庭 (上)", Authors: []string{"山田花子"}, Tags: []string{"英訳"}}},
		{"[DL版] 星の庭", Extract{Title: "星の庭", Tags: []string{"DL版"}}},
		{"【架空レーベル】星の庭", Extract{Title: "星の庭", Tags: []string{"架空レーベル"}}},
		{"[山田花子] 【架空レーベル】 星の庭", Extract{Title: "星の庭", Authors: []string{"山田花子"}, Tags: []string{"架空レーベル"}}},
		{"星の庭 第3巻", Extract{Title: "星の庭 第3巻"}},
		{"Vol 10", Extract{Title: "Vol 10"}},
		{"[山田花子]", Extract{Title: "[山田花子]"}},
		{"(2020)", Extract{Title: "(2020)"}},
		{"星の庭 [2020]", Extract{Title: "星の庭 [2020]"}},
		// Dates and volumes in square brackets are neither people nor tags.
		{"[20261220] 星の庭", Extract{Title: "星の庭"}},
		{"[DL版] [山田花子] 星の庭", Extract{Title: "星の庭", Authors: []string{"山田花子"}, Tags: []string{"DL版"}}},
		{"[DL版] [英訳] 星の庭", Extract{Title: "星の庭", Tags: []string{"DL版", "英訳"}}},
		{"[2026.12.20] 星の庭", Extract{Title: "星の庭"}},
		{"星の庭 [第2巻]", Extract{Title: "星の庭 [第2巻]"}},
		// Width and compatibility forms are normalized (NFKC).
		{"［ＹＡＭＡＤＡ］　星の庭　（１）", Extract{Title: "星の庭 (1)", Authors: []string{"YAMADA"}}},
		{"[ﾔﾏﾀﾞ] 星の庭", Extract{Title: "星の庭", Authors: []string{"ヤマダ"}}},
		// A separator inside a circle name does not split it; author lists do split.
		{"[A&Bサークル (山田花子)] 星の庭", Extract{Title: "星の庭", Circles: []string{"A&Bサークル"}, Authors: []string{"山田花子"}}},
		{"[未閉じ 星の庭", Extract{Title: "[未閉じ 星の庭"}},
		{"", Extract{}},
	}
	for _, c := range cases {
		got := ParseName(c.in)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("ParseName(%q)\n got %#v\nwant %#v", c.in, got, c.want)
		}
	}
}

func TestParseComicInfo(t *testing.T) {
	x := `<?xml version="1.0"?><ComicInfo><Title>星の庭</Title><Series>庭シリーズ</Series><Number>2</Number>
<Writer>山田花子, 鈴木一郎</Writer><Penciller>山田花子</Penciller><Publisher>架空出版</Publisher><Teams>架空サークル</Teams>
<Tags>ファンタジー, 日常</Tags><Genre>日常、学園</Genre><LanguageISO>ja</LanguageISO><Characters>架空の主人公, 架空の相棒</Characters></ComicInfo>`
	got, err := ParseComicInfo([]byte(x))
	if err != nil {
		t.Fatal(err)
	}
	want := Extract{
		Title: "星の庭", Series: "庭シリーズ",
		Authors: []string{"山田花子", "鈴木一郎"}, Circles: []string{"架空サークル"},
		SeparateGenres: true, PublisherFields: true, SeparateLabels: true, Publishers: []string{"架空出版"},
		Tags:       []string{"ファンタジー", "日常"},
		Genres:     []string{"日常", "学園"},
		Characters: []string{"架空の主人公", "架空の相棒"},
		Raw: map[string]string{
			"Number": "2", "Writer": "山田花子, 鈴木一郎", "Penciller": "山田花子", "Publisher": "架空出版", "Teams": "架空サークル",
			"Tags": "ファンタジー, 日常", "Genre": "日常、学園", "LanguageISO": "ja", "Characters": "架空の主人公, 架空の相棒",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v", got)
	}
	got, err = ParseComicInfo([]byte(`<ComicInfo><Series>庭シリーズ</Series><Number>3</Number></ComicInfo>`))
	if err != nil || got.Title != "庭シリーズ 3" {
		t.Fatalf("series title: %#v %v", got, err)
	}
	if _, err := ParseComicInfo([]byte("not xml")); err == nil {
		t.Fatal("broken xml")
	}
	if _, err := ParseComicInfo([]byte(strings.Repeat(" ", MaxComicInfo+1))); err == nil {
		t.Fatal("oversized")
	}
	// External entities are never fetched or expanded.
	got, _ = ParseComicInfo([]byte(`<!DOCTYPE x [<!ENTITY e SYSTEM "file:///etc/passwd">]><ComicInfo><Title>&e;</Title></ComicInfo>`))
	if strings.Contains(got.Title, "root") {
		t.Fatal("entity expanded")
	}
}

func TestLayouts(t *testing.T) {
	ls, err := ParseLayouts("-/author/title, circle/title")
	if err != nil || ls.String() != "circle/title,-/author/title" {
		t.Fatalf("%v %v", ls, err)
	}
	for _, bad := range []string{"author", "title/author", "x/title", "author/title,circle/title"} {
		if _, err := ParseLayouts(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	empty, err := ParseLayouts("")
	if err != nil || len(empty) != 0 {
		t.Fatal(empty, err)
	}

	got := FromFolder("商業/山田花子/星の庭", ls)
	if got.Title != "星の庭" || !reflect.DeepEqual(got.Authors, []string{"山田花子"}) {
		t.Fatalf("%#v", got)
	}
	got = FromFolder("同人/架空サークル (山田花子)/星の庭", ls)
	if !reflect.DeepEqual(got.Circles, []string{"架空サークル"}) || !reflect.DeepEqual(got.Authors, []string{"山田花子"}) {
		t.Fatalf("%#v", got)
	}
	// The folder's own bracket wins over the parent level.
	got = FromFolder("商業/山田花子/[鈴木一郎] 星の庭", ls)
	if !reflect.DeepEqual(got.Authors, []string{"鈴木一郎"}) {
		t.Fatalf("%#v", got)
	}
	// Other depths only parse the folder's own name.
	got = FromFolder("a/b/c/星の庭", ls)
	if got.Title != "星の庭" || got.Authors != nil {
		t.Fatalf("%#v", got)
	}
	if got := FromFolder("架空サークル/星の庭", ls); !reflect.DeepEqual(got.Circles, []string{"架空サークル"}) {
		t.Fatalf("%#v", got)
	}
	if got := FromFolder("", ls); got.Title != "" {
		t.Fatalf("%#v", got)
	}
}

func TestResolve(t *testing.T) {
	r := Resolve(
		Candidate{ComicInfo, Extract{Tags: []string{"日常"}, Characters: []string{"架空の主人公"}}},
		Candidate{FileName, Extract{Title: "星の庭", Authors: []string{"山田花子"}, Tags: []string{"日常", "DL版"},
			Originals: []string{"日常"}, MaybeOriginals: []string{"架空原作"}}},
		Candidate{Folder, Extract{Title: "庭", Authors: []string{"鈴木一郎"}, Circles: []string{"架空サークル"}}},
	)
	if r.Title != "星の庭" || r.TitleSource != FileName {
		t.Fatalf("%#v", r)
	}
	if !reflect.DeepEqual(r.Authors, []Value{{"山田花子", FileName}}) || !reflect.DeepEqual(r.Circles, []Value{{"架空サークル", Folder}}) {
		t.Fatalf("%#v", r)
	}
	// The same name in two kinds is two tags.
	want := []TagValue{
		{"日常", KindContent, ComicInfo},
		{"DL版", KindContent, FileName}, {"日常", KindOriginal, FileName},
	}
	if !reflect.DeepEqual(r.Tags, want) || !reflect.DeepEqual(r.Suggested, []TagValue{{"架空原作", KindOriginal, FileName}}) {
		t.Fatalf("%#v %#v", r.Tags, r.Suggested)
	}
}

func TestParseComicInfoBidiControls(t *testing.T) {
	const doc = "<ComicInfo><Title>א!ב</Title><Publisher>A!B</Publisher><Imprint>C!D</Imprint><Writer>E!F</Writer><Characters>G!H</Characters><Genre>I!J</Genre><Tags>K!L</Tags><OriginalWork>M!N</OriginalWork><Parody>O!P</Parody></ComicInfo>"
	const controls = "\u061c\u200e\u200f\u202a\u202b\u202c\u202d&#x202E;\u2066\u2067\u2068\u2069"
	want, err := ParseComicInfo([]byte(strings.ReplaceAll(doc, "!", "")))
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseComicInfo([]byte(strings.ReplaceAll(doc, "!", controls)))
	// Raw is evidence for a later rule and never shown.
	got.Raw, want.Raw = nil, nil
	if err != nil || got.Title != "אב" || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, err %v, want %+v", got, err, want)
	}
}
