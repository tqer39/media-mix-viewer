package videomatch

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/videoname"
)

func tag(texts ...string) []Tag {
	var out []Tag
	for _, s := range texts {
		out = append(out, Tag{Text: s})
	}
	return out
}

// All numbers are made up.
func TestCompare(t *testing.T) {
	t.Parallel()
	const a, h = "ABC-123", "300ABC-123"
	for _, c := range []struct {
		folder, id string
		want       Result
	}{
		{a, "ABC-123", Same}, {a, "abc123", Same}, {a, "ABC_123", Same}, {h, "300abc123", Same}, {"ABC-00123", "ABC-00123", Same},
		{a, "118abc123", Head}, {a, "300ABC-123", Head}, {h, "ABC-123", Head}, {a, "h_12abc123", Head},
		{a, "abc00123", Pad}, {h, "300abc00123", Pad}, {a, "118abc00123", Both}, {a, "h_12abc00123", Both},
		{a, "ABC-0123", Zero}, {a, "ABC-00123", Zero}, {"ABC-1234", "abc01234", Zero}, {"ABC-00123", "abc00123", Zero},
		{a, "ABC-①②③", Swap}, {a, "ＡＢＣ-123", Swap}, {a, "ABC%2D123", Swap}, {a, "ABC‐123", Swap},
		{a, "98765", Rest}, {a, "ABC-123-extra", Rest}, {a, "XYZ-999 ABC-123", Rest}, {a, "300ABC-0123", Rest}, {a, "ABC-123%3A1", Rest},
		{a, "ABC-12\u0131", Rest}, {a, "ABC-١٢٣", Rest}, {a, "ABC-123%", Rest}, {a, "ABC-123%zz", Rest}, {a, "ABC-123%ff", Rest},
		{"123456-789", "123456-789", Rest}, {"FC2-PPV-1234567", "1234567", Rest},
		{a, "ABC-124", Other}, {a, "XYZ-123", Other}, {a, "xyz00123", Other}, {a, "ABC-①②④", Other}, {h, "118ABC-123", Other},
		{a, "tag:ABC-123", Shape}, {a, "ABC-123:1", Shape}, {a, "", Shape}, {"", "ABC-123", NoCode},
	} {
		if got := Compare(c.folder, tag("Provider1:"+c.id)); got != c.want {
			t.Errorf("%s and %s: %s, want %s", c.folder, c.id, got, c.want)
		}
	}
	for _, c := range []struct {
		tags []Tag
		want Result
	}{
		{nil, NoID}, {tag(""), NoID}, {tag(" \n"), NoID}, {tag("", ""), Rest}, {tag("P:ABC-123", ""), Rest}, {tag("P:ABC-123", "P:ABC-123"), Rest}, {[]Tag{{Odd: true}}, Rest},
		{tag("ABC-123"), Shape}, {tag(":ABC-123"), Shape}, {tag("あ:ABC-123"), Shape}, {tag(" P:ABC-123\n"), Same},
		// The name of the source is no number.
		{tag("XYZ-999:ABC-123"), Same}, {tag("ABC-123:XYZ-999"), Other},
	} {
		if got := Compare(a, c.tags); got != c.want {
			t.Errorf("%v: %s, want %s", c.tags, got, c.want)
		}
	}
}

// Nothing but another separator or case is the same number.
func TestFewAreGreen(t *testing.T) {
	t.Parallel()
	var green []string
	all := 0
	for _, letters := range []string{"ABC", "XYZ", "QRS"} {
		for _, head := range []string{"", "1", "118", "300", "9999", "h_12"} {
			for _, gap := range []string{"", "-", "_"} {
				for _, digits := range []string{"123", "0123", "00123", "124", "00124", "123x", ":123", "123-2"} {
					all++
					r := Row{Work: "w", Folder: letters + "-123", Titled: true, Tags: tag("P:" + head + letters + gap + digits)}
					if Collect([]Row{r}).Judge(r).Color == Green {
						green = append(green, head+gap+digits)
					}
				}
			}
		}
	}
	if want := []string{"123", "-123", "_123"}; all != 432 || !slices.Equal(green, slices.Repeat(want, 3)) {
		t.Fatal(all, green)
	}
}

// testdata/names.json has a folder name, a file name, and the color with an ID
// that is the same as the number of the folder.
func TestNames(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/names.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases [][3]string
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) < 100 {
		t.Fatal(len(cases), err)
	}
	for _, c := range cases {
		folder, file := videoname.Codes(c[0]), videoname.Codes(c[1]+".mp4")
		r := Row{Work: "w", Folder: Folder(folder), Tags: tag("P:ABC-123"), Titled: true, Files: file, Clash: Clash(folder, file)}
		if got := Collect([]Row{r}).Judge(r); string(got.Color) != c[2] {
			t.Errorf("%q with %q: %+v, want %s", c[0], c[1], got, c[2])
		}
	}
}

func row(work, folder, id string) Row {
	return Row{Work: work, Folder: folder, Tags: tag(id), Titled: true}
}

func taken(r Row) Row { r.Accepted = true; return r }

// look gives the color of each candidate, and the marks of what is accepted.
func look(rows ...Row) string {
	s, out := Collect(rows), ""
	for _, r := range rows {
		if r.Accepted {
			out += fmt.Sprint(s.Marks(r), " ")
		} else {
			out += string(s.Judge(r).Color) + " "
		}
	}
	return out
}

func TestShopForms(t *testing.T) {
	t.Parallel()
	const a, h = "ABC-123", "300ABC-123"
	for _, c := range []struct {
		folder, id string
		want       Color
	}{
		{a, "fanza:118abc123", Green}, {a, "FANZA:abc00123", Green}, {a, "jav321:118abc00123", Green}, {h, "fanza:300abc00123", Green}, {a, "fanza:ABC-123", Green}, {a, "duga:ABC-123", Green},
		{a, "fanza:h_118abc00123", Yellow}, {a, "fanza:118abc-123", Yellow}, {a, "fanza:118abc00123so", Yellow}, {a, "fanza:118abc0123", Yellow},
		{"ABC-1234", "fanza:118abc01234", Yellow}, {h, "fanza:abc00123", Yellow}, {h, "fanza:abc123", Yellow}, {a, "duga:118abc123", Yellow}, {a, "fanza2:118abc123", Yellow},
		{a, "fanza:118abc%30%30123", Yellow}, {a, "", Yellow}, {"", "fanza:118abc123", Yellow},
		{a, "fanza:118abc124", Red}, {a, "jav321:118xyz00123", Red}, {h, "fanza:118abc00123", Red},
	} {
		if got := look(row("w", c.folder, c.id)); got != string(c.want)+" " {
			t.Errorf("%s and %s: %s, want %s", c.folder, c.id, got, c.want)
		}
	}
}

func TestHeads(t *testing.T) {
	t.Parallel()
	// Works of the same letters, by the digits in front of their IDs.
	for want, heads := range map[string][]string{
		"green ":                       {"118"},
		"green green green ":           {"118", "118", "118"},
		"green green yellow ":          {"118", "118", "300"},
		"yellow yellow ":               {"118", "300"},
		"yellow yellow yellow yellow ": {"118", "118", "300", "300"},
		"green green yellow yellow ":   {"118", "118", "300", "1"},
		"yellow green green ":          {"", "118", "118"},
	} {
		var rows []Row
		for i, head := range heads {
			rows = append(rows, row(fmt.Sprint(i), fmt.Sprintf("ABC-%d", 100+i), fmt.Sprintf("fanza:%sabc%d", head, 100+i)))
		}
		if got := look(rows...); got != want {
			t.Errorf("%v: %s, want %s", heads, got, want)
		}
	}
	peers := []Row{row("p", "ABC-200", "fanza:118abc200"), row("q", "ABC-201", "jav321:118abc201")}
	a, old := row("a", "ABC-123", "fanza:300abc123"), taken(row("a", "ABC-123", "fanza:118abc123"))
	update := a
	update.Update = true
	suspect := row("s", "ABC-300", "fanza:300abc300")
	suspect.Replaced = true
	for _, c := range []struct {
		want string
		rows []Row
	}{
		{"yellow green green ", append([]Row{a}, peers...)},
		// A mark goes by the ID that was accepted, not by what the file says now.
		{"[] yellow green green ", append([]Row{old, update}, peers...)},
		{"[oddhead] green green ", append([]Row{taken(a)}, peers...)},
		{"[] ", []Row{taken(a)}},
		// A red work has no vote, nor has a work two.
		{"red yellow yellow ", []Row{suspect, a, peers[0]}},
		{"[oddhead] yellow yellow ", []Row{old, row("a", "ABC-123", "fanza:118abc123"), row("b", "ABC-150", "fanza:300abc150")}},
	} {
		if got := look(c.rows...); got != c.want {
			t.Errorf("%+v: %s, want %s", c.rows, got, c.want)
		}
	}
}

// One ID is one page about one work: two numbers cannot both be right.
func TestSharedID(t *testing.T) {
	t.Parallel()
	const a, h, id = "ABC-123", "300ABC-123", "fanza:300abc00123"
	for _, c := range []struct {
		want string
		rows []Row
	}{
		{"red red ", []Row{row("a", a, id), row("b", h, id)}},
		{"red red ", []Row{row("b", h, id), row("a", a, id)}},
		{"red red ", []Row{row("a", a, "jav321:300abc123"), row("b", h, "JAV321:300ABC123")}},
		{"red red ", []Row{row("a", a, "duga:98765"), row("b", "XYZ-999", "duga:98765")}},
		{"red red red ", []Row{row("a", a, id), row("b", h, id), row("c", "XYZ-999", id)}},
		{"green ", []Row{row("a", a, id)}},
		{"[shared alias] red ", []Row{taken(row("a", a, id)), row("b", h, id)}},
		{"[shared alias] [shared alias] ", []Row{taken(row("a", a, id)), taken(row("b", h, id))}},
		// The same work twice is no conflict.
		{"[] green ", []Row{taken(row("a", a, id)), row("a", a, id)}},
		{"green yellow ", []Row{row("a", a, id), row("n", "", id)}},
		// Both leave the vote, so the others decide it.
		{"red red green ", []Row{row("a", a, id), row("b", h, id), row("c", "ABC-150", "fanza:118abc150")}},
		// Other IDs that say the same number: not together, but no proof either.
		{"yellow yellow ", []Row{row("a", a, id), row("b", h, "jav321:300abc123")}},
		{"yellow yellow green ", []Row{row("a", a, id), row("b", h, "jav321:300abc123"), row("c", "ABC-150", "fanza:118abc150")}},
		{"[alias] yellow ", []Row{taken(row("a", a, id)), row("b", h, "jav321:300abc123")}},
		{"green green ", []Row{row("a", a, id), row("b", h, "duga:300abc123")}},
	} {
		if got := look(c.rows...); got != c.want {
			t.Errorf("%+v: %s, want %s", c.rows, got, c.want)
		}
	}
}

func TestReasons(t *testing.T) {
	t.Parallel()
	for reason, set := range map[Reason]func(*Row){
		Files: func(r *Row) { r.Several = true }, MoreInfo: func(r *Row) { r.MoreInfo = true }, Twin: func(r *Row) { r.Twin = true },
		Clashes: func(r *Row) { r.Clash = true }, Replaced: func(r *Row) { r.Replaced = true },
		Untitled: func(r *Row) { r.Titled = false }, Before: func(r *Row) { r.Before = true }, Update: func(r *Row) { r.Update = true },
		Vague: func(r *Row) { r.Files = []videoname.Written{{Code: "ABC-123", Kind: videoname.Unsure}} },
	} {
		want := Yellow
		if slices.Contains([]Reason{Files, MoreInfo, Twin, Clashes, Replaced}, reason) {
			want = Red
		}
		r := row("w", "ABC-123", "P:ABC-123")
		set(&r)
		if got := Collect([]Row{r}).Judge(r); got.Color != want || !slices.Equal(got.Reasons, []Reason{reason}) {
			t.Errorf("%s: %+v", reason, got)
		}
		// Red stays red whatever else there is.
		r.Before, r.Titled, r.Several = true, false, true
		if got := Collect([]Row{r}).Judge(r); got.Color != Red {
			t.Errorf("%s and red: %+v", reason, got)
		}
	}
}

func TestRank(t *testing.T) {
	t.Parallel()
	rows := []Row{row("same", "XYZ-999", "P:XYZ-999"), row("clear", "QRS-10", "fanza:1qrs10"), row("c2", "QRS-11", "fanza:1qrs11"), row("c3", "QRS-12", "fanza:1qrs12"),
		row("close", "ABC-20", "fanza:1abc20"), row("d2", "ABC-21", "fanza:1abc21"), row("d3", "ABC-22", "fanza:2abc22"), row("alone", "MNO-10", "fanza:1mno10")}
	s := Collect(rows)
	slices.SortStableFunc(rows, func(a, b Row) int { return s.Rank(a) - s.Rank(b) })
	if rows[0].Work != "alone" || rows[1].Work != "close" || rows[len(rows)-1].Work != "same" {
		t.Fatal(rows)
	}
}

// Every work is judged by looking things up, not by going through all others.
func BenchmarkJudge(b *testing.B) {
	var rows []Row
	for i := range 3000 {
		rows = append(rows, row(fmt.Sprint(i), fmt.Sprintf("ABC-%d", 10+i), fmt.Sprintf("fanza:%dabc%d", i%7, 10+i)))
	}
	for b.Loop() {
		s := Collect(rows)
		for _, r := range rows {
			s.Judge(r)
		}
	}
}
