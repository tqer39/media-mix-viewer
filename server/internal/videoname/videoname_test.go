package videoname

import (
	"slices"
	"strings"
	"testing"
)

// Every name and number here is invented.

func files(names ...string) []File {
	out := make([]File, len(names))
	for i, n := range names {
		out[i] = File{Name: n, Playable: n[len(n)-1] == '4'}
	}
	return out
}

func TestCode(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ folder, file, code, title string }{
		{"ABC123", "ABC-123 架空の題名.mp4", "ABC-123", "架空の題名"},
		{"abc-123", "", "ABC-123", ""},
		{"ＡＢＣ－１２３", "", "ABC-123", ""},
		{"ＡＢＣ＿１２３", "", "ABC-123", ""},
		{"ABC 123", "", "ABC-123", ""},
		{"ABC–123", "", "ABC-123", ""},
		{"[example.com] ABC-123 1080p H.264", "", "ABC-123", ""},
		{"x", "example.com@ABC-123.mp4", "ABC-123", ""},
		{"x", "hd_abc-123_60fps_4K.MP4", "ABC-123", ""},
		{"【飾り】ABC-123 架空の題名", "", "ABC-123", "架空の題名"},
		{"[ABC-123] 架空の題名", "", "ABC-123", "架空の題名"},
		{"架空の題名 ABC-123", "", "ABC-123", "架空の題名"},
		{"ABC-123 PTA 架空の会", "", "ABC-123", "PTA 架空の会"},
		{"ABC-123 Summer Story", "", "ABC-123", "Summer Story"},
		// Zeros and leading digits belong to the number.
		{"ABC-0123", "", "ABC-0123", ""},
		{"ABC-00123", "", "ABC-00123", ""},
		{"123ABC-456", "", "123ABC-456", ""},
		{"FC2PPV 1234567", "", "FC2-PPV-1234567", ""},
		{"123456-789", "", "123456-789", ""},
		{"123456_789", "", "123456-789", ""},
		// The shop's form is only used when the other name says the same.
		{"abc00123", "ABC-123.mp4", "ABC-123", ""},
		{"abc00123", "", "", ""},
		{"h_123abc00456", "", "", ""},
		{"1abc00123", "abc00123 架空の題名.mp4", "", ""},
		// Not decided: two numbers, a difference, or none.
		{"ABC-123 DEF-456", "", "", ""},
		{"ABC123", "DEF-456.mp4", "", ""},
		{"123ABC-456", "ABC-456.mp4", "", ""},
		{"架空の旅の記録", "", "", ""},
		{"架空の番組 2024-05-01", "", "", ""},
		{"架空の番組 202405-01", "", "", ""},
		{"movie 1080p x265 disc 1", "", "", ""},
		{"Summer 2024", "", "", ""},
		{"Route 246", "", "", ""},
		{"旅行", "IMG_1234.mp4", "", ""},
		{"旅行", "DSC01234.mp4", "", ""},
		{"", "", "", ""},
		// Two numbers of any kind, or what may be one next to a number.
		{"QZX-123 123456-789", "", "", ""},
		{"架空", "QZX-123 123456-789.mp4", "", ""},
		{"123456-789 QZX-123", "", "", ""},
		{"QZX-123", "123456-789.mp4", "", ""},
		{"123456-789 123456-790", "", "", ""},
		{"QZX-123 (DEF-456 の続き)", "", "", ""},
		{"QZX-123 SUNSET 100", "", "", ""},
		{"QZX-123 DEF-4567890", "", "", ""},
		{"FC2-PPV-123456-789", "", "FC2-PPV-123456", "789"},
		// Every digit counts; only the shop's own form fills up with 00.
		{"ABC-0123", "ABC-123.mp4", "", ""},
		{"ABC-00123", "ABC-123.mp4", "", ""},
		{"ABC 00123", "ABC-123.mp4", "", ""},
		{"abc00123", "ABC-0123.mp4", "", ""},
		{"abc00123", "ABC-00123.mp4", "ABC-00123", ""},
		{"ABC-123 ABC-00123", "abc00123.mp4", "", ""},
		// Words with a number, and letters behind one.
		{"SUNSET 100", "", "", ""},
		{"SUNSET-100", "", "SUNSET-100", ""},
		{"QZX123ABC", "", "", ""},
		{"QZX-123ABC 架空の題名", "", "", ""},
		{"QZX123A", "", "QZX-123", ""},
		{"QZX123HD 架空の題名", "", "QZX-123", "架空の題名"},
		// Titles are kept, however short; only known decoration goes.
		{"QZX-123 AI", "", "QZX-123", "AI"},
		{"QZX-123 1984", "", "QZX-123", "1984"},
		{"QZX-123 (星の旅)", "", "QZX-123", "星の旅"},
		{"QZX-123 星【新章】", "", "QZX-123", "星【新章】"},
		{"QZX-123 【新章】星", "", "QZX-123", "【新章】星"},
		{"QZX-123 (朝)(夜)", "", "QZX-123", "(朝)(夜)"},
		{"QZX-123 星 [字幕版] (1080p) (1)", "", "QZX-123", "星"},
		{"QZX-123 [example.com]", "", "QZX-123", ""},
		{"QZX-123cd1架空の題名", "", "QZX-123", "架空の題名"},
		{"01 QZX-123", "", "QZX-123", ""},
		// Leftover marks are no title.
		{"ABC-123-C", "", "ABC-123", ""},
		{"ABC-123-UC", "", "ABC-123", ""},
		{"ABC-123C 架空の題名", "", "ABC-123", "架空の題名"},
	} {
		var list []File
		if c.file != "" {
			list = files(c.file)
		}
		if got := Read(c.folder, list); got.Code != c.code || got.Title != c.title {
			t.Errorf("%q %q: code %q, title %q; want %q, %q", c.folder, c.file, got.Code, got.Title, c.code, c.title)
		}
	}
}

func TestParts(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		names []string
		state string
		order []int
	}{
		{[]string{"ABC-123-cd1.mp4", "ABC-123-cd2.mp4"}, Split, []int{0, 1}},
		{[]string{"ABC-123A.mp4", "ABC-123B.mp4"}, Split, []int{0, 1}},
		{[]string{"ABC-123_1.mp4", "ABC-123_2.mp4"}, Split, []int{0, 1}},
		{[]string{"ABC-123-A.mp4", "ABC-123-B.mp4", "ABC-123-C.mp4"}, Split, []int{0, 1, 2}},
		{[]string{"ABC-123 中編.mp4", "ABC-123 前編.mp4", "ABC-123 後編.mp4"}, Split, []int{1, 0, 2}},
		{[]string{"ABC-123 架空の題名 前編.mp4", "ABC-123 架空の題名 後編.mp4"}, Split, []int{0, 1}},
		// The folder has the number, the files only the marks.
		{[]string{"cd1.mp4", "cd2.mp4"}, Split, []int{0, 1}},
		{[]string{"1.mp4", "2.mp4"}, Split, []int{0, 1}},
		{[]string{"ABC-123-1.mp4", "ABC-123-3.mp4"}, Gap, []int{0, 1}},
		{[]string{"ABC-123-cd2.mp4"}, Gap, []int{0}},
		{[]string{"ABC-123 1080p.mkv", "ABC-123.mp4"}, Editions, []int{1, 0}},
		{[]string{"ABC-123.mp4", "ABC-123-C.mp4"}, Editions, []int{0, 1}},
		{[]string{"ABC-123-A.mp4", "ABC-123-C.mp4"}, Editions, []int{0, 1}},
		{[]string{"ABC-123-cd1.mkv", "ABC-123-cd1.mp4"}, Editions, []int{1, 0}},
		{[]string{"ABC-123.mp4", "DEF-456.mp4"}, "", nil},
		{[]string{"ABC-123.mp4", "おまけ.mp4"}, "", nil},
		{[]string{"ABC-123.mp4"}, "", nil},
		{[]string{"ABC-123-C.mp4"}, "", nil},
		{[]string{"ABC-123 架空の題名 2.mp4", "ABC-123 架空の題名.mp4"}, Editions, []int{0, 1}},
		{[]string{"abc123-cd1.mp4", "ABC-123_cd2.mp4"}, Split, []int{0, 1}},
		{[]string{"ABC-123 (cd2).mp4", "ABC-123 (cd1).mp4"}, Split, []int{1, 0}},
		{[]string{"ABC-123 上巻.mp4", "ABC-123 下巻.mp4"}, Split, []int{0, 1}},
		// Names that differ in more than the mark, also in brackets.
		{[]string{"朝 cd1.mp4", "夜 cd2.mp4"}, "", nil},
		{[]string{"(朝) cd1.mp4", "(夜) cd2.mp4"}, "", nil},
		{[]string{"ABC-123 朝 前編.mp4", "ABC-123 夜 後編.mp4"}, "", nil},
		{[]string{"ABC-123-cd1 朝.mp4", "ABC-123-cd2 夜.mp4"}, "", nil},
		{[]string{"ABC-123-cd1.mp4", "cd2.mp4"}, "", nil},
		// Another number in front, or the shop's form next to the product number.
		{[]string{"1ABC-123-1.mp4", "2ABC-123-2.mp4"}, "", nil},
		{[]string{"1abc00123-cd1.mp4", "2abc00123-cd2.mp4"}, "", nil},
		{[]string{"abc00123-cd1.mp4", "ABC-123-cd2.mp4"}, "", nil},
		{[]string{"1abc00123-cd1.mp4", "1ABC00123_CD2.mp4"}, Split, []int{0, 1}},
		// Known decoration may differ.
		{[]string{"[example.com] ABC-123-cd1.mp4", "abc123 (cd2) 1080p (字幕).mp4"}, Split, []int{0, 1}},
		{[]string{"ABC-123-UC cd1.mp4", "ABC-123 cd2.mp4"}, Split, []int{0, 1}},
		{[]string{"星の旅 cd1.mp4", "星の旅 cd2.mp4"}, Split, []int{0, 1}},
		// Marks of two kinds.
		{[]string{"1.mp4", "B.mp4"}, "", nil},
		{[]string{"ABC-123-1.mp4", "ABC-123-B.mp4"}, "", nil},
		{[]string{"ABC-123 cd1.mp4", "ABC-123 part2.mp4"}, "", nil},
		{[]string{"ABC-123 前編.mp4", "ABC-123 下巻.mp4"}, "", nil},
		{[]string{"ABC-123.mp4", "ABC-123 cd2.mp4"}, "", nil},
		// No end, or no beginning.
		{[]string{"ABC-123 前編.mp4", "ABC-123 中編.mp4"}, Gap, []int{0, 1}},
		{[]string{"ABC-123 中編.mp4", "ABC-123 後編.mp4"}, Gap, []int{0, 1}},
		{[]string{"ABC-123 前編.mp4"}, Gap, []int{0}},
		{[]string{"ABC-123-cd2.mp4", "ABC-123-cd3.mp4"}, Gap, []int{0, 1}},
	} {
		got := Read("ABC-123", files(c.names...))
		if got.Parts != c.state || !slices.Equal(got.Order, c.order) {
			t.Errorf("%q: %q %v; want %q %v", c.names, got.Parts, got.Order, c.state, c.order)
		}
	}
}

// One folder, one video: how most collections are kept. A title behind the
// number in the file name comes first, then the folder's, then what else a file says.
func TestOneVideoInOneFolder(t *testing.T) {
	t.Parallel()
	folders := []struct{ name, code, title string }{
		{"ABC-123", "ABC-123", ""},
		{"abc123", "ABC-123", ""},
		{"ＡＢＣ＿１２３", "ABC-123", ""},
		{"[example.com] ABC-123 1080p", "ABC-123", ""},
		{"ABC-123 UC", "ABC-123", ""},
		{"ABC-123 月の海", "ABC-123", "月の海"},
		{"月の海 ABC-123", "ABC-123", "月の海"},
		{"ABC-123-UC 月の海", "ABC-123", "月の海"},
		{"ABC-123 UC 月の海", "ABC-123", "月の海"},
		{"架空の棚", "", ""},
	}
	// Where the title is in a name. Only one behind the number goes before the folder's.
	const (
		bare = iota // the name has no number
		numbered
		inFront
	)
	files := []struct {
		name, title string
		kind        int
	}{
		// A title, with and without the number.
		{"星の旅.mp4", "星の旅", bare},
		{"星の旅 1080p.mp4", "星の旅", bare},
		{"example.com@星の旅.mp4", "星の旅", bare},
		{"(星の旅).mp4", "星の旅", bare},
		{"星【新章】.mp4", "星【新章】", bare},
		{"星の旅 前編.mp4", "星の旅 前編", bare},
		{"Star Journey 2.mp4", "Star Journey 2", bare},
		{"AI.mp4", "AI", bare},
		{"ABC-123 星の旅.mp4", "星の旅", numbered},
		{"abc123_星の旅_4K.mp4", "星の旅", numbered},
		{"星の旅 ABC-123.mp4", "星の旅", inFront},
		{"ABC-123 星の旅 1920x1080.mp4", "星の旅", numbered},
		{"ABC-123 星の旅 Full HD.mp4", "星の旅", numbered},
		{"ABC-123 星の旅 (1920x1080) [Full HD].mp4", "星の旅", numbered},
		{"ABC-123 Full Moon.mp4", "Full Moon", numbered},
		{"ABC-123 UC 星の旅.mp4", "星の旅", numbered},
		{"ABC-123-CH 星の旅 [字幕].mp4", "星の旅", numbered},
		{"ABC-123 Sub Zero.mp4", "Sub Zero", numbered},
		{"ABC-123 AI.mp4", "AI", numbered},
		{"ABC-123 1984.mp4", "1984", numbered},
		// Nothing but the number and known marks.
		{"ABC-123.mp4", "", numbered},
		{"abc123.mp4", "", numbered},
		{"ABC-123 1080p.mp4", "", numbered},
		{"ABC-123 (字幕).mp4", "", numbered},
		{"ABC-123 字幕版.mp4", "", numbered},
		{"ABC-123 UC.mp4", "", numbered},
		{"ABC-123 CH.mp4", "", numbered},
		{"ABC-123 SUB.mp4", "", numbered},
		{"ABC-123 sub 1080p.mp4", "", numbered},
		{"ABC-123-UC.mp4", "", numbered},
		{"ABC-123-U.mp4", "", numbered},
		{"ABC-123_CH_4K.mp4", "", numbered},
		{"ABC-123 UC CH.mp4", "", numbered},
		{"ABC-123 C.mp4", "", numbered},
		{"ABC-123 Full HD.mp4", "", numbered},
		{"ABC-123 FullHD 1080p.mp4", "", numbered},
		{"ABC-123 1920x1080.mp4", "", numbered},
		{"ABC-123 1920×1080.mp4", "", numbered},
		{"ABC-123 字幕なし.mp4", "", numbered},
		{"ABC-123 日本語吹替版.mp4", "", numbered},
		{"ABC-123 video.mp4", "", numbered},
		{"ABC-123 001.mp4", "", numbered},
		// Names that say nothing.
		{"video.mp4", "", bare},
		{"Movie 01.mp4", "", bare},
		{"movie.mp4", "", bare},
		{"動画.mp4", "", bare},
		{"本編 1080p.mp4", "", bare},
		{"1.mp4", "", bare},
		{"001.mp4", "", bare},
		{"12345.mp4", "", bare},
		{"2024-05-01.mp4", "", bare},
		{"20240501_123456.mp4", "", bare},
		{"1080p.mp4", "", bare},
		{"HD.mp4", "", bare},
		{"4K 60fps.mp4", "", bare},
		{"UC.mp4", "", bare},
		{"字幕.mp4", "", bare},
		{"Full HD.mp4", "", bare},
		{"Full HD 1080p.mp4", "", bare},
		{"1920x1080.mp4", "", bare},
		{"1920×1080 60fps.mp4", "", bare},
		{"字幕なし.mp4", "", bare},
		{"字幕なし 1080p.mp4", "", bare},
		{"日本語吹替版.mp4", "", bare},
		// Not known as a word for every video: shown only where the folder has no title.
		{"本編動画.mp4", "本編動画", bare},
		{"IMG_1234.mp4", "", bare},
		{"DSC01234.mp4", "", bare},
		{"0f3a9c1e-77b2.mp4", "", bare},
		{"a.mp4", "", bare},
	}
	for _, d := range folders {
		for _, f := range files {
			code, title := d.code, f.title
			if code == "" && f.kind != bare {
				code = "ABC-123"
			}
			if code == "" {
				// No number at all: the list shows the folder's name as it is.
				title = ""
			}
			if d.title != "" && f.kind != numbered {
				title = ""
			}
			fromFile := title != ""
			if title == "" {
				title = d.title
			}
			got := Read(d.name, []File{{Name: f.name, Playable: true}})
			if got.Code != code || got.Title != title || got.FromFile != fromFile || got.Parts != "" && f.title != "星の旅 前編" {
				t.Errorf("%q / %q: %+v; want code %q, title %q, from the file %v", d.name, f.name, got, code, title, fromFile)
			}
		}
	}
}

func TestTitleOfParts(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		names []string
		title string
	}{
		{[]string{"ABC-123 架空の題名 前編.mp4", "ABC-123 架空の題名 後編.mp4"}, "架空の題名"},
		{[]string{"ABC-123-cd1 架空の題名.mp4", "ABC-123-cd2 架空の題名.mp4"}, "架空の題名"},
		// Alone, the mark says which half this is.
		{[]string{"ABC-123 架空の題名 前編.mp4"}, "架空の題名 前編"},
		{[]string{"ABC-123 架空の題名 2.mp4"}, "架空の題名 2"},
		// The file that plays gives the title.
		{[]string{"ABC-123 開けない方.mkv", "ABC-123 架空の題名.mp4"}, "架空の題名"},
		{[]string{"ABC-123.mp4", "おまけ映像.mp4"}, "フォルダーの題名"},
		{[]string{"ABC-123 朝 cd1.mp4", "ABC-123 夜 cd2.mp4"}, "フォルダーの題名"},
		// Files without numbers do not speak against the folder.
		{[]string{"星の旅 cd1.mp4", "星の旅 cd2.mp4"}, "フォルダーの題名"},
	} {
		if got := Read("ABC-123 フォルダーの題名", files(c.names...)); got.Title != c.title {
			t.Errorf("%q: %q, want %q", c.names, got.Title, c.title)
		}
	}
	for _, c := range []struct {
		names []string
		title string
	}{
		// Without numbers the files name the work only together.
		{[]string{"星の旅 cd1.mp4", "星の旅 cd2.mp4"}, "星の旅"},
		{[]string{"星の旅.mp4", "星の旅 1080p.mkv"}, "星の旅"},
		{[]string{"星の旅.mp4", "おまけ.mp4"}, ""},
		{[]string{"星の旅.mp4", "video.mp4"}, ""},
		{[]string{"星の旅.mp4", "ABC-123.mp4"}, ""},
	} {
		if got := Read("ABC-123", files(c.names...)); got.Title != c.title {
			t.Errorf("%q: %q, want %q", c.names, got.Title, c.title)
		}
	}
	if got := Read("ABC-123 フォルダーの題名", files("ABC-123.mp4")); got.FromFile {
		t.Error("the title came from the folder")
	}
	if got := Read("ABC-123", files("ABC-123 架空の題名.mp4")); !got.FromFile {
		t.Error("the title came from the file")
	}
}

func TestSeveralNumbersInOneFolder(t *testing.T) {
	t.Parallel()
	got := Read("架空の全集", files("ABC-123.mp4", "def456.mp4", "abc00789.mp4"))
	if got.Code != "" || got.Title != "" || !slices.Equal(got.FileCodes, []string{"ABC-123", "DEF-456", ""}) {
		t.Fatalf("%+v", got)
	}
	for _, c := range []struct{ names, codes []string }{
		{[]string{"ABC-123-1.mp4", "ABC-0123-2.mp4"}, []string{"ABC-123", "ABC-0123"}},
		{[]string{"ABC-123.mp4", "ABC-0123.mp4"}, []string{"ABC-123", "ABC-0123"}},
		{[]string{"ABC-123.mp4", "123456-789.mp4"}, []string{"ABC-123", ""}},
		{[]string{"123456-788.mp4", "123456-789.mp4"}, []string{"123456-788", "123456-789"}},
		{[]string{"ABC-123.mp4", "DEF-456 123456-789.mp4"}, nil},
	} {
		if got := Read("架空", files(c.names...)); got.Code != "" || got.Parts != "" || got.Order != nil || !slices.Equal(got.FileCodes, c.codes) {
			t.Errorf("%q: %+v, want %q", c.names, got, c.codes)
		}
	}
	if got := Read("ABC-123", files("ABC-123.mp4", "abc123.mkv")); got.FileCodes != nil {
		t.Fatalf("one number: %+v", got)
	}
}

func FuzzRead(f *testing.F) {
	for _, s := range []string{"[ABC-123", "ABC-123)】", "(((", "example.com ", "H_", "ABC-123 (x) (ABC-123)", "\xff\xfe", "ſK-123", "((星)", ")(", "【】【", "a)b(", "ABC-123(cd1)"} {
		f.Add(s, s+".mp4")
	}
	f.Fuzz(func(_ *testing.T, folder, file string) {
		Read(folder, []File{{Name: file, Playable: true}, {Name: folder}})
	})
}

// A list of thousands of works is named on every request.
func BenchmarkRead(b *testing.B) {
	list := files("[example.com] ABC-123 架空の題名 1080p H.264 前編.mp4", "[example.com] ABC-123 架空の題名 1080p H.264 後編.mp4")
	for b.Loop() {
		Read("ABC-123 架空の題名", list)
	}
}

// The longest names a file system keeps, made of what the rules look for.
func BenchmarkReadLongest(b *testing.B) {
	for _, long := range []string{strings.Repeat("HD ", 85), strings.Repeat("(A)", 85), strings.Repeat("a ", 5000)} {
		b.Run(long[:3], func(b *testing.B) {
			for b.Loop() {
				Read(long, []File{{Name: long}})
			}
		})
	}
}
