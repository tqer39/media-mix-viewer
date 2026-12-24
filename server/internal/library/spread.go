package library

import (
	"encoding/json"
	"slices"
)

// spreadPage is a row of the page snapshot: [name, width, height].
type spreadPage struct{ Width, Height int }

func (p *spreadPage) UnmarshalJSON(data []byte) error {
	var name string
	return json.Unmarshal(data, &[]any{&name, &p.Width, &p.Height})
}

// buildSpreads groups pages like the reader in two-page mode (web/src/spread.ts, which
// describes the rule). Both are tested with api/spread-cases.json.
func buildSpreads(pages []spreadPage, shift bool, singles []int) [][]int {
	alone := func(i int) bool {
		p := pages[i]
		return i == 0 || slices.Contains(singles, i) || (p.Height > 0 && p.Width > p.Height)
	}
	var out [][]int
	for i := 0; i < len(pages); {
		switch {
		case alone(i) || i+1 >= len(pages) || alone(i+1):
			out = append(out, []int{i})
			i++
		case shift:
			shift = false
			out = append(out, []int{i})
			i++
		default:
			out = append(out, []int{i, i + 1})
			i += 2
		}
	}
	return out
}

func firstPair(spreads [][]int, usable func(a, b int) bool) []int {
	for _, s := range spreads {
		if len(s) == 2 && usable(s[0], s[1]) {
			return s
		}
	}
	return nil
}

// shiftAfterDelete tells whether a shifted book stays shifted once pages are removed.
// While the page set apart by the shift stays the one set apart, nothing changes. When it
// moved (it was removed, or became the cover), the shift stays unless only turning it off
// keeps the first surviving pair together. boundary[p] is the new index of old page p.
func shiftAfterDelete(pages []spreadPage, singles, kept, boundary []int, removes func(int) bool) bool {
	any := func(int, int) bool { return true }
	target := firstPair(buildSpreads(pages, false, singles), any)
	if target == nil {
		return true
	}
	var left []spreadPage
	for i, p := range pages {
		if !removes(i) {
			left = append(left, p)
		}
	}
	plain := buildSpreads(left, false, kept)
	moved := firstPair(plain, any)
	if moved == nil || (!removes(target[0]) && moved[0] == boundary[target[0]]) {
		return true
	}
	pair := firstPair(buildSpreads(pages, true, singles), func(a, b int) bool { return !removes(a) && !removes(b) })
	if pair == nil {
		return true
	}
	holds := func(spreads [][]int) bool {
		return slices.ContainsFunc(spreads, func(s []int) bool {
			return len(s) == 2 && s[0] == boundary[pair[0]] && s[1] == boundary[pair[1]]
		})
	}
	return holds(buildSpreads(left, true, kept)) || !holds(plain)
}
