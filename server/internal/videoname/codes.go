package videoname

import (
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// Certainty tells how clearly a name says a number.
type Certainty int

const (
	Sure Certainty = iota
	// Unsure is a number that may stand for another one: the shop's own spelling
	// (abc00123), or a name with characters that only look like letters and digits.
	Unsure
	// Maybe is what may be words: SUNSET 100.
	Maybe
)

// Written is a number as one name spells it.
type Written struct {
	Code string
	Kind Certainty
}

func certainty(c code, clear bool) Certainty {
	switch {
	case !clear:
		return Maybe
	case c.shop:
		return Unsure
	}
	return Sure
}

// Codes lists every spelling of a number in one name, in the order found. Read
// joins the spellings that may be the same number, which loses that one of them
// was unsure. A comparison with another source needs to know.
func Codes(raw string) []Written {
	unsure := swapped(raw)
	var out []Written
	for _, w := range parse(raw).written {
		if unsure {
			w.Kind = max(w.Kind, Unsure)
		}
		if !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

// swapped reports a character that parse turns into a letter, digit, hyphen or
// underscore: ＡＢＣ, ①, ‐. Which number it ended up in is not asked. The wide
// space of ordinary Japanese names is none of them.
func swapped(raw string) bool {
	return strings.ContainsFunc(raw, func(r rune) bool {
		if r < 0x80 {
			return false
		}
		return strings.ContainsFunc(Plain(string(r)), func(r rune) bool {
			return r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z'
		})
	})
}

// Plain writes compatible characters and all hyphens in one way.
func Plain(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '‐' && r <= '―' || r == '−' {
			return '-'
		}
		return r
	}, norm.NFKC.String(s))
}
