package archive

import (
	"cmp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// NaturalCompare orders names in lists: digits, half or full width, by the
// number they write however long it is, other text without case. Equal numbers
// put fewer leading zeros first. Names that are still equal are ordered as
// written, so only identical names compare as 0 and the order is total.
//
// Pages of a book from before this order keep theirs, see ComparePages.
func NaturalCompare(a, b string) int {
	x, y := a, b
	for x != "" && y != "" {
		r, _ := utf8.DecodeRuneInString(x)
		q, _ := utf8.DecodeRuneInString(y)
		xd, yd := digit(r) >= 0, digit(q) >= 0
		c := 0
		switch {
		case xd && yd:
			c, x, y = compareNumbers(x, y)
		case xd: // a number stands where "0" does among other text
			c = cmp.Compare('0', q)
		case yd:
			c = cmp.Compare(r, '0')
		default:
			c, x, y = compareText(x, y)
		}
		if c != 0 {
			return c
		}
	}
	if x != "" || y != "" {
		return cmp.Compare(len(x), len(y))
	}
	return strings.Compare(a, b)
}

// digit returns the value of a half or full width digit, or -1.
func digit(r rune) int {
	switch {
	case '0' <= r && r <= '9':
		return int(r - '0')
	case '０' <= r && r <= '９':
		return int(r - '０')
	}
	return -1
}

// compareNumbers compares the digits both names begin with and returns the
// rest of each.
func compareNumbers(a, b string) (c int, restA, restB string) {
	zerosA, a := skipZeros(a)
	zerosB, b := skipZeros(b)
	for {
		r, n := utf8.DecodeRuneInString(a)
		q, m := utf8.DecodeRuneInString(b)
		x, y := digit(r), digit(q)
		if x < 0 || y < 0 {
			// The longer number is larger; if they end together the first
			// different digit decides, then the zeros.
			return cmp.Or(cmp.Compare(min(x, 0), min(y, 0)), c, cmp.Compare(zerosA, zerosB)), a, b
		}
		if c == 0 {
			c = cmp.Compare(x, y)
		}
		a, b = a[n:], b[m:]
	}
}

func skipZeros(s string) (zeros int, rest string) {
	for {
		r, n := utf8.DecodeRuneInString(s)
		if digit(r) != 0 {
			return zeros, s
		}
		zeros++
		s = s[n:]
	}
}

// compareText compares the text up to the next digit of both names, without
// case, and returns the rest of each. A text that ends first is smaller.
func compareText(a, b string) (c int, restA, restB string) {
	for {
		r, n := utf8.DecodeRuneInString(a)
		q, m := utf8.DecodeRuneInString(b)
		endA, endB := a == "" || digit(r) >= 0, b == "" || digit(q) >= 0
		switch {
		case endA && endB:
			return 0, a, b
		case endA:
			return -1, a, b
		case endB:
			return 1, a, b
		}
		if r != q {
			if c := cmp.Compare(unicode.ToLower(r), unicode.ToLower(q)); c != 0 {
				return c, a, b
			}
		}
		a, b = a[n:], b[m:]
	}
}
