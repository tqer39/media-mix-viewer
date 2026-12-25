package archive

import (
	"slices"
	"strings"
	"testing"
)

func TestNaturalCompare(t *testing.T) {
	for _, names := range [][]string{
		{"2.jpg", "10.jpg"},
		{"a1", "a01x"},
		{"p9", "p10"},
		{"A", "b"},
		{"２.jpg", "１０.jpg"},
		{"５.jpg", "10.jpg"},
		{"００９", "０１０"},
		{"第１巻", "第2巻", "第２巻", "第9巻", "第１０巻", "第１1巻", "第20巻"},
		{"9%", "１０％", "２０％", "５０％", "100%"},
		{"1", "１", "01", "０１", "001", "2"},
		{"x1b", "x01a"}, // fewer zeros first, whatever follows
		{"0", "０", "00", "1"},
		{"A", "a", "b"},
		{"1844674407370955162", "1844674407370955163"},
		{"20240101000000000001", "20240101000000000002"},
		{"99999999999999999999999", "１００００００００００００００００００００００００"},
		{"", "-", "1", "a", "一"},
		{"a", "a1", "a1b", "ab"},
		// Kanji numerals and circled digits stay in code point order.
		{"第一巻", "第三巻", "第二巻", "第十巻"},
		{"①", "②", "⑩"},
		{"a\xfe", "a\xff"},
	} {
		for i, a := range names {
			for j, b := range names {
				if got := NaturalCompare(a, b); (got < 0) != (i < j) || (got > 0) != (i > j) {
					t.Errorf("%q, %q: %d", a, b, got)
				}
			}
		}
	}
}

// words returns every name of one or two parts.
func words(parts ...string) []string {
	out := slices.Clone(parts)
	for _, a := range parts {
		for _, b := range parts {
			out = append(out, a+b)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// A sort or a paged list is only reliable when the order never contradicts
// itself, which full width digits once did.
func TestNaturalCompareIsTotal(t *testing.T) {
	names := words("", "0", "1", "2", "10", "０", "１", "２", "a", "A", "ａ", "%", "％", "-", "巻", "一", "①", "٢")
	less := make([][]bool, len(names))
	for i, a := range names {
		less[i] = make([]bool, len(names))
		for j, b := range names {
			c := NaturalCompare(a, b)
			less[i][j] = c < 0
			if (c == 0) != (a == b) || (c < 0) != (NaturalCompare(b, a) > 0) {
				t.Fatalf("%q, %q: %d", a, b, c)
			}
		}
	}
	for i := range names {
		for j := range names {
			if !less[i][j] {
				continue
			}
			for k := range names {
				if less[j][k] && !less[i][k] {
					t.Fatalf("%q < %q < %q, but not the first before the last", names[i], names[j], names[k])
				}
			}
		}
	}
}

// Without full width digits and huge numbers lists keep the order they had,
// which pages still have; only ties are decided now.
func TestNaturalCompareKeepsHalfWidthOrder(t *testing.T) {
	names := words("", "0", "1", "2", "00", "10", "a1", "1a", "a", "A", "ａ", "%", "％", "-", ".", "_", " ", "巻", "一", "①")
	for _, a := range names {
		for _, b := range names {
			if old, now := ComparePages(a, b), NaturalCompare(a, b); old < 0 && now >= 0 || old > 0 && now <= 0 {
				t.Fatalf("%q, %q: was %d, is %d", a, b, old, now)
			}
		}
	}
}

// The order of pages must not change, right or wrong: see ComparePages.
func TestComparePagesStays(t *testing.T) {
	sign := map[string]int{"<": -1, "=": 0, ">": 1}
	for _, c := range []string{
		"2.jpg < 10.jpg", "a1 < a01x", "p9 < p10", "A < b", "A.jpg = a.jpg", "01 > 1",
		"２.jpg > １０.jpg", "５.jpg > 10.jpg", "００９.jpg > ０１０.jpg", "１９.jpg > ２０.jpg", "１.jpg < ２.jpg",
		"第１巻/1.jpg > 第2巻/1.jpg", "１ = ２", "1 > １", "100% > ５０％",
		"20240101000000000001.jpg = 20240101000000000002.jpg", "999999999999999999 < 1000000000000000000",
	} {
		f := strings.Fields(c)
		if got := ComparePages(f[0], f[2]); max(-1, min(got, 1)) != sign[f[1]] {
			t.Errorf("%s: got %d", c, got)
		}
	}
}
