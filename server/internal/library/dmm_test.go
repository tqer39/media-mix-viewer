package library

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestDMMProposals(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/dmm.json")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	review := ProposalReview{SingleNumber: true, Version: "v", Missing: []string{"author", "genre", "circle", "content"}}
	convert := func(data string) []DMMProposal {
		return DMMProposals([]byte(data), "fixture-cid", "fixture-floor", review, now)
	}
	got := convert(string(raw))
	if len(got) != 2 || got[0].Field != "author" || got[0].Value != "Example A" || got[1].Field != "genre" || got[1].Value != "Example G" {
		t.Fatal(got)
	}
	for _, p := range got {
		if p.Source != "dmm" || p.URL != "https://example.org/item" || p.Version != "v" || p.ObservedAt != now || !strings.Contains(p.Reason, "fixture-cid") {
			t.Fatal(p)
		}
	}
	for _, pair := range [][2]string{{"fixture-cid", "other"}, {"fixture-floor", "other"}, {"200", "500"}, {`"total_count": 1`, `"total_count": 2`}, {"https://example.org/item", "invalid"}, {"[{", "[{},{"}} {
		if got := convert(strings.Replace(string(raw), pair[0], pair[1], 1)); len(got) > 0 {
			t.Errorf("%v: %v", pair, got)
		}
	}
	review.SingleNumber = false
	if len(convert(string(raw))) != 0 {
		t.Fatal("ambiguous number")
	}
}
