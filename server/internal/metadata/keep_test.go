package metadata

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestSplitNamesKeepsBrackets(t *testing.T) {
	for in, want := range map[string][]string{
		"作者(円A、円B)":      {"作者(円A、円B)"},
		"作者（円A＆円B）":      {"作者(円A&円B)"},
		"甲、乙(丙, 丁)／戊":    {"甲", "乙(丙, 丁)", "戊"},
		"甲[丙;丁]&乙":       {"甲[丙;丁]", "乙"},
		"甲(乙[丙、丁])、戊":    {"甲(乙[丙、丁])", "戊"},
		"甲（丙、丁)、乙":       {"甲(丙、丁)", "乙"}, // mixed widths still pair up
		"作者(円A、円B":       {"作者(円A", "円B"},
		"作者)円A、円B(":      {"作者)円A", "円B("},
		"作者(円A]、円B[甲、乙)": {"作者(円A]", "円B[甲", "乙)"},
	} {
		if got := SplitNames(in); !reflect.DeepEqual(got, want) {
			t.Errorf("SplitNames(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWithCircles(t *testing.T) {
	type people struct{ authors, circles []string }
	for in, want := range map[string]people{
		"山田花子(架空堂)":                 {[]string{"山田花子"}, []string{"架空堂"}},
		"山田花子（架空堂、星の工房）":            {[]string{"山田花子"}, []string{"架空堂", "星の工房"}},
		"山田花子 (架空堂), 鈴木一郎":          {[]string{"山田花子", "鈴木一郎"}, []string{"架空堂"}},
		"山田花子(架空堂), 鈴木一郎(架空堂)":      {[]string{"山田花子", "鈴木一郎"}, []string{"架空堂"}},
		"山田花子(原作), 鈴木一郎(架空堂)":       {[]string{"山田花子(原作)", "鈴木一郎"}, []string{"架空堂"}},
		"山田花子(ねこの家)":                {[]string{"山田花子"}, []string{"ねこの家"}},
		"山田花子(現代花壇)":                {[]string{"山田花子"}, []string{"現代花壇"}},
		"山田花子(現代花壇), 鈴木一郎(作画担当)":    {[]string{"山田花子", "鈴木一郎(作画担当)"}, []string{"現代花壇"}},
		"Hana Yamada (Studio Kaku)": {[]string{"Hana Yamada"}, []string{"Studio Kaku"}},
	} {
		got := Extract{Authors: SplitNames(in)}.WithCircles()
		if !reflect.DeepEqual(got.Authors, want.authors) || !reflect.DeepEqual(got.Circles, want.circles) {
			t.Errorf("%q: authors %q circles %q", in, got.Authors, got.Circles)
		}
	}
	// Everything that could mean something else stays as written.
	for _, name := range []string{
		"山田花子", "山田花子(2)", "山田花子(上)", "山田花子(第3巻)", "山田花子(2026)", "山田花子(原作)", "山田花子(原作・作画)", "山田花子(訳)", "山田花子(story & art)",
		"山田花子(旧名:山田ハナ)", "山田花子(旧山田ハナ)", "山田花子(別名義)", "山田花子(aka Hana)", "山田花子(元:架空堂)", "山田花子(個人)",
		"山田花子(架空堂)(星の工房)", "山田花子(架空堂(旧名))", "山田花子[架空堂]", "(架空堂)", "山田花子(架空堂)他", "山田花子()", "山田花子(!?)",
		"山田花子(やまだはなこ)", "山田花子(ヤマダ ハナコ)", "山田花子（ヤマダ・ハナコ）", "山田花子(はーと)", "山田花子(ﾔﾏﾀﾞﾊﾅｺ)", "山田花子(架空堂、やまだはなこ)",
		"山田花子(故人)", "山田花子(二代目)", "山田花子(ゲスト)", "山田花子(CV:鈴木)", "山田花子（原作：鈴木）", "Hana(Jr.)", "山田花子(架空堂",
	} {
		got := Extract{Authors: []string{name}}.WithCircles()
		if !reflect.DeepEqual(got.Authors, []string{Clean(name)}) || got.Circles != nil {
			t.Errorf("%q split into %q %q", name, got.Authors, got.Circles)
		}
	}
	// The other way round: the bracket holds an author of the same book.
	reversed := Extract{Authors: []string{"架空堂(山田花子)", "山田花子"}}
	if got := reversed.WithCircles(); !reflect.DeepEqual(got, reversed) {
		t.Errorf("reversed: %+v", got)
	}
	// Teams names the circle, in kana or not.
	kana, err := ParseComicInfo([]byte("<ComicInfo><Writer>山田花子(ほしのや)</Writer><Teams>ほしのや</Teams></ComicInfo>"))
	if err != nil {
		t.Fatal(err)
	}
	if got := kana.WithCircles(); !reflect.DeepEqual(got, kana) || got.Circles[0] != "ほしのや" {
		t.Errorf("teams: %+v", got)
	}
	if e, _ := ParseComicInfo([]byte("<ComicInfo><Writer>山田花子(ほしのや)</Writer></ComicInfo>")); e.WithCircles().Raw["Writer"] != "山田花子(ほしのや)" {
		t.Error("the value as written is lost")
	}
	named := Extract{Authors: []string{"山田花子(架空堂)"}, Circles: []string{"星の工房"}}
	if got := named.WithCircles(); !reflect.DeepEqual(got, named) {
		t.Errorf("a book that names its circle: %+v", got)
	}
}

func TestParseComicInfoKeepsRawFields(t *testing.T) {
	long := strings.Repeat("長", maxRaw+1)
	e, err := ParseComicInfo([]byte(`<ComicInfo><Number> 03 </Number><Writer>山田花子（架空堂、星の工房）／鈴木一郎</Writer><Inker>鈴木一郎</Inker>` +
		`<Tags>髪(長い、黒), 日常</Tags><Characters>` + long + `</Characters><LanguageISO>zh-TW</LanguageISO></ComicInfo>`))
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	var stored Extract
	if err := json.Unmarshal(b, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Raw["Writer"] != "山田花子（架空堂、星の工房）／鈴木一郎" || stored.Raw["Inker"] != "鈴木一郎" || stored.Raw["LanguageISO"] != "zh-TW" || stored.Raw["Number"] != "03" {
		t.Fatalf("raw: %q", stored.Raw)
	}
	if _, ok := stored.Raw["Teams"]; ok || len([]rune(stored.Raw["Characters"])) != maxRaw || !reflect.DeepEqual(stored.Truncated, []string{"Characters"}) {
		t.Fatal("empty or long field", stored.Truncated)
	}
	if !reflect.DeepEqual(stored.Tags, []string{"髪(長い、黒)", "日常"}) {
		t.Fatalf("tags: %q", stored.Tags)
	}
}

func TestLanguagesAreNotContent(t *testing.T) {
	r := Resolve(
		Candidate{ComicInfo, Extract{Tags: []string{"英語", "日常", "物語"}, Raw: map[string]string{"LanguageISO": "pt-BR"}}},
		Candidate{FileName, Extract{Title: "星の庭", Tags: []string{"English", "英語", "英訳"}}},
	)
	want := []TagValue{
		{"pt-br", KindLanguage, ComicInfo}, {"英語", KindLanguage, ComicInfo}, {"日常", KindContent, ComicInfo}, {"物語", KindContent, ComicInfo},
		{"English", KindLanguage, FileName}, {"英訳", KindContent, FileName},
	}
	if !reflect.DeepEqual(r.Tags, want) {
		t.Fatalf("%+v", r.Tags)
	}
}

func TestVolumeTitle(t *testing.T) {
	long := strings.Repeat("長", MaxName)
	for _, c := range []struct {
		title, number, file string
		distinct            bool
		want                string
	}{
		{"星の庭", " 3 ", "#3", true, "星の庭 3"},
		{"星の庭", "", "#3", true, "星の庭 #3"},
		{"星の庭", "1", "#3", false, "星の庭 #3"},
		{"星の庭", "", "[山田花子] 星の庭 第3巻", true, "星の庭 第3巻"},
		{long, "3", "x", true, long[:len("長")*(MaxName-2)] + " 3"},
	} {
		if got := VolumeTitle(c.title, c.number, c.file, c.distinct); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
}
