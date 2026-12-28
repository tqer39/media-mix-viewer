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
	} {
		got := Read("ABC-123", files(c.names...))
		if got.Parts != c.state || !slices.Equal(got.Order, c.order) {
			t.Errorf("%q: %q %v; want %q %v", c.names, got.Parts, got.Order, c.state, c.order)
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
	} {
		if got := Read("ABC-123 フォルダーの題名", files(c.names...)); got.Title != c.title {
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
	if got := Read("ABC-123", files("ABC-123.mp4", "abc123.mkv")); got.FileCodes != nil {
		t.Fatalf("one number: %+v", got)
	}
}

func FuzzRead(f *testing.F) {
	for _, s := range []string{"[ABC-123", "ABC-123)】", "(((", "example.com ", "H_", "ABC-123 (x) (ABC-123)", "\xff\xfe", "ſK-123"} {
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
	long := strings.Repeat("HD ", 85)
	for b.Loop() {
		Read(long, []File{{Name: long}})
	}
}
