package library

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// All names are invented.

func suggestSetup(t *testing.T) (*Store, map[string]string) {
	t.Helper()
	s, root := metaSetup(t)
	books := map[string]string{
		"a1": "同人/[架空サークル (山田花子)] 作品A1.cbz",
		"a2": "同人/[架空サークル (山田花子)] 作品A2.cbz",
		"a3": "同人/[架空サークル (山田花子)] 作品A3 海辺.cbz",
		"o1": "雑多/[別の作者] 作品O1.cbz",
		"o2": "雑多/[別の作者] 作品O2.cbz",
	}
	for _, rel := range books {
		testcbz.Write(t, filepath.Join(root, filepath.FromSlash(rel)), testcbz.Mixed()[:1])
	}
	scan(t, s)
	refresh(t, s)
	ids := map[string]string{}
	for k, rel := range books {
		ids[k] = ID("book", RootLibrary, rel)
	}
	ctx := context.Background()
	tag := func(kind, name string, works ...string) string {
		g, err := s.SaveGroup(ctx, Group{Kind: "tag", TagKind: kind, Name: name})
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range works {
			if err := s.EditMember(ctx, g.ID, MemberEdit{Action: "add", BookID: ids[w]}); err != nil {
				t.Fatal(err)
			}
		}
		return g.ID
	}
	ids["夏"] = tag("content", "夏", "a1", "a2")
	ids["海辺"] = tag("content", "海辺")
	ids["夜"] = tag("content", "夜", "o1", "o2")
	ids["星"] = tag("content", "星", "o1", "o2")
	ids["主人公"] = tag("character", "架空の主人公", "a3")
	ids["原作"] = tag("original", "架空原作")
	if err := s.SetOriginals(ctx, ids["主人公"], []string{ids["原作"]}); err != nil {
		t.Fatal(err)
	}
	return s, ids
}

func find(list []Suggestion, name string) *Suggestion {
	for i := range list {
		if list[i].Name == name {
			return &list[i]
		}
	}
	return nil
}

func reasons(s *Suggestion) string {
	var out []string
	for _, r := range s.Reasons {
		out = append(out, r.Source)
	}
	return strings.Join(out, ",")
}

func TestSuggestionSources(t *testing.T) {
	t.Parallel()
	s, ids := suggestSetup(t)
	ctx := context.Background()
	got, err := s.SuggestTags(ctx, ids["a3"], "")
	if err != nil {
		t.Fatal(err)
	}
	// Same author and circle, in the title, the character's original.
	summer := find(got.Open, "夏")
	if summer == nil || !strings.Contains(reasons(summer), sourcePeople) || summer.TagKind != "content" {
		t.Fatalf("people: %+v", got.Open)
	}
	if beach := find(got.Open, "海辺"); beach == nil || !strings.Contains(reasons(beach), sourceTitle) {
		t.Fatalf("title: %+v", got.Open)
	}
	if orig := find(got.Open, "架空原作"); orig == nil || orig.TagKind != "original" || !strings.Contains(reasons(orig), sourceCharacter) {
		t.Fatalf("original: %+v", got.Open)
	}
	// Attached tags and unrelated works' tags are not offered; strongest first.
	if find(got.Open, "架空の主人公") != nil || find(got.Open, "夜") != nil {
		t.Fatalf("unexpected: %+v", got.Open)
	}
	for i := 1; i < len(got.Open); i++ {
		if got.Open[i].Strength > got.Open[i-1].Strength {
			t.Fatal("not ordered by strength")
		}
	}
	// Tags that go together.
	if err := s.EditMember(ctx, ids["夜"], MemberEdit{Action: "add", BookID: ids["a1"]}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.SuggestTags(ctx, ids["a1"], "")
	if star := find(got.Open, "星"); star == nil || !strings.Contains(reasons(star), sourceCooccurring) {
		t.Fatalf("cooccurrence: %+v", got.Open)
	}
	// Reasons only carry public values.
	for _, x := range got.Open {
		for _, r := range x.Reasons {
			if strings.Contains(r.Text, "同人") || strings.Contains(r.Text, "雑多") {
				t.Fatalf("folder name in a reason: %+v", r)
			}
		}
	}
}

func TestSuggestionDecisions(t *testing.T) {
	t.Parallel()
	s, ids := suggestSetup(t)
	ctx := context.Background()
	a3 := ids["a3"]
	key := "g:" + ids["夏"]
	if err := s.AcceptSuggestions(ctx, a3, []SuggestionAction{{Key: key}, {Key: "g:" + ids["海辺"]}}); err != nil {
		t.Fatal(err)
	}
	members, _ := s.Memberships(ctx, a3)
	var suggested int
	for _, m := range members {
		if m.Suggested {
			suggested++
		}
	}
	got, _ := s.SuggestTags(ctx, a3, "")
	if suggested != 2 || find(got.Accepted, "夏") == nil || find(got.Open, "夏") != nil {
		t.Fatalf("accept: %d %+v", suggested, got)
	}
	// Recalculation keeps tags added from suggestions.
	if _, err := s.DB.Exec(`UPDATE work_meta SET version=''`); err != nil {
		t.Fatal(err)
	}
	refresh(t, s)
	if tags := tagsOf(t, s, a3); !slices.Contains(keys(tags), "夏") {
		t.Fatalf("suggested tag lost: %v", tags)
	}
	// Undo takes it off and offers it again.
	if err := s.UndoSuggestion(ctx, a3, SuggestionAction{Key: key}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.SuggestTags(ctx, a3, "")
	if find(got.Open, "夏") == nil || find(got.Accepted, "夏") != nil {
		t.Fatalf("undo: %+v", got)
	}
	if tags := tagsOf(t, s, a3); slices.Contains(keys(tags), "夏") {
		t.Fatal("undo left the tag")
	}
	// Hidden ("今後出さない") until shown again.
	if err := s.HideSuggestion(ctx, a3, SuggestionAction{Key: key}, true); err != nil {
		t.Fatal(err)
	}
	got, _ = s.SuggestTags(ctx, a3, "")
	if find(got.Open, "夏") != nil || find(got.Hidden, "夏") == nil {
		t.Fatalf("hide: %+v", got)
	}
	if err := s.HideSuggestion(ctx, a3, SuggestionAction{Key: key}, false); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.SuggestTags(ctx, a3, ""); find(got.Open, "夏") == nil {
		t.Fatal("show again")
	}
	if err := s.AcceptSuggestions(ctx, a3, []SuggestionAction{{Key: "x"}}); !errors.Is(err, ErrSuggestion) {
		t.Fatal(err)
	}
}

// New terms (no tag has the name) are kept apart. Adopting one either makes
// a tag or files it under an existing tag as an alias.
func TestSuggestionNewTerms(t *testing.T) {
	t.Parallel()
	s, ids := suggestSetup(t)
	ctx := context.Background()
	work := ID("book", RootLibrary, unsure)
	testcbz.Write(t, filepath.Join(s.Root, filepath.FromSlash(unsure)), testcbz.Mixed()[:1])
	scan(t, s)
	refresh(t, s)
	got, err := s.SuggestTags(ctx, work, "")
	if err != nil {
		t.Fatal(err)
	}
	term := find(got.Open, "架空の何か")
	if term == nil || !term.New || term.TagKind != "original" || term.Key != newKey("original", "架空の何か") {
		t.Fatalf("new term: %+v", got.Open)
	}
	// File it under the existing original as an alias.
	a := SuggestionAction{Key: term.Key, Name: term.Name, TagKind: term.TagKind, Into: ids["原作"]}
	if err := s.AcceptSuggestions(ctx, work, []SuggestionAction{a}); err != nil {
		t.Fatal(err)
	}
	if g := tagByName(t, s, "original", "架空原作"); !slices.Contains(g.Aliases, "架空の何か") || g.Count != 1 {
		t.Fatalf("into: %+v", g)
	}
	// Elsewhere the same term now lands on that tag, not as a new term.
	if err := s.UndoSuggestion(ctx, work, a); err != nil {
		t.Fatal(err)
	}
	got, _ = s.SuggestTags(ctx, work, "")
	if x := find(got.Open, "架空原作"); x == nil || x.New {
		t.Fatalf("after alias: %+v", got.Open)
	}
}

func TestSuggestionsForSegmentsAndAudio(t *testing.T) {
	t.Parallel()
	s, ids := suggestSetup(t)
	ctx := context.Background()
	seg, err := s.CreateSegment(ctx, ids["a3"], SegmentInput{Title: "第1話", StartPage: 0, EndPage: 0}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.SuggestTags(ctx, ids["a3"], seg.ID)
	if err != nil || find(got.Open, "夏") == nil {
		t.Fatalf("segment: %+v %v", got, err)
	}
	if err := s.AcceptSuggestions(ctx, ids["a3"], []SuggestionAction{{Key: "g:" + ids["夏"], SegmentID: seg.ID}}); err != nil {
		t.Fatal(err)
	}
	members, _ := s.Memberships(ctx, ids["a3"])
	if !slices.ContainsFunc(members, func(m Membership) bool { return m.SegmentID == seg.ID && m.Suggested }) {
		t.Fatalf("segment membership: %+v", members)
	}
	if _, err := s.SuggestTags(ctx, ids["a3"], "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestSuggestionMembershipTransitions(t *testing.T) {
	t.Parallel()
	for _, op := range []string{"merge-manual", "remove", "stale-hide", "stale-show"} {
		t.Run(op, func(t *testing.T) {
			s, ids := suggestSetup(t)
			ctx := context.Background()
			work, tag := ids["a3"], ids["夏"]
			a := SuggestionAction{Key: "g:" + tag}
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(s.AcceptSuggestions(ctx, work, []SuggestionAction{a}))
			switch op {
			case "merge-manual":
				must(s.EditMember(ctx, ids["夜"], MemberEdit{Action: "add", BookID: work}))
				must(s.MergeTags(ctx, ids["夜"], tag))
				must(s.UndoSuggestion(ctx, work, a))
				if !slices.Contains(keys(tagsOf(t, s, work)), "夏") {
					t.Fatal("undo removed manual membership")
				}
			case "remove":
				must(s.EditMember(ctx, tag, MemberEdit{Action: "remove", BookID: work}))
				got, err := s.SuggestTags(ctx, work, "")
				must(err)
				if find(got.Open, "夏") == nil || len(got.Accepted) != 0 {
					t.Fatal("removed tag is still suppressed")
				}
			default:
				if err := s.HideSuggestion(ctx, work, a, op == "stale-hide"); !errors.Is(err, ErrSuggestion) {
					t.Fatalf("stale action: %v", err)
				}
				got, err := s.SuggestTags(ctx, work, "")
				must(err)
				if find(got.Accepted, "夏") == nil {
					t.Fatal("lost accepted decision")
				}
				must(s.UndoSuggestion(ctx, work, a))
				if slices.Contains(keys(tagsOf(t, s, work)), "夏") {
					t.Fatal("could not undo")
				}
			}
		})
	}
}

func TestSuggestionMergeOrigins(t *testing.T) {
	t.Parallel()
	for _, other := range []string{"absent", "manual", "auto", "suggestion", "auto-refresh"} {
		for _, reverse := range []bool{false, true} {
			name := other + "-into-accepted"
			if reverse {
				name = "accepted-into-" + other
			}
			t.Run(name, func(t *testing.T) {
				s, ids := suggestSetup(t)
				ctx := context.Background()
				work, a, b := ids["a3"], ids["夏"], ids["海辺"]
				must := func(err error) {
					t.Helper()
					if err != nil {
						t.Fatal(err)
					}
				}
				accept := func(tag string) { must(s.AcceptSuggestions(ctx, work, []SuggestionAction{{Key: "g:" + tag}})) }
				accept(a)
				switch other {
				case "manual", "auto", "auto-refresh":
					_, err := s.DB.Exec("INSERT INTO group_members(group_id,book_id,segment_id,position,origin) VALUES (?,?,'',1,?)", b, work, strings.TrimSuffix(other, "-refresh"))
					must(err)
				case "suggestion":
					accept(b)
				}
				src, dst := b, a
				if reverse {
					src, dst = a, b
				}
				must(s.MergeTags(ctx, src, dst))
				if other == "auto-refresh" {
					must(s.inTx(ctx, func(tx *sql.Tx) error { return applyAutoTags(ctx, tx, work, nil) }))
				}
				got, err := s.SuggestTags(ctx, work, "")
				must(err)
				want := 1
				if other == "suggestion" {
					want = 2
				}
				if len(got.Accepted) != want {
					t.Fatalf("accepted after merge: %+v", got.Accepted)
				}
				for _, item := range got.Accepted {
					if item.GroupID != dst {
						t.Fatal("old group")
					}
				}
				undo := func(tag string) { must(s.UndoSuggestion(ctx, work, SuggestionAction{Key: "g:" + tag})) }
				undo(a)
				check := func(want string) {
					var origin string
					err := s.DB.QueryRow("SELECT origin FROM group_members WHERE book_id=? AND group_id=?", work, dst).Scan(&origin)
					if want == "absent" && errors.Is(err, sql.ErrNoRows) {
						return
					}
					must(err)
					if origin != want {
						t.Fatalf("got %s, want %s", origin, want)
					}
				}
				if other == "auto-refresh" {
					check("absent")
				} else {
					check(other)
				}
				if other == "suggestion" {
					undo(b)
					check("absent")
				}
			})
		}
	}
}

func TestSuggestionAutoReturnsAfterMerge(t *testing.T) {
	t.Parallel()
	for _, origin := range []string{"auto", "manual"} {
		t.Run(origin, func(t *testing.T) {
			s, ids := suggestSetup(t)
			ctx := context.Background()
			work, a, b := ids["a3"], ids["夏"], ids["海辺"]
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			recalc := func(tags ...metadata.TagValue) {
				t.Helper()
				must(s.inTx(ctx, func(tx *sql.Tx) error { return applyAutoTags(ctx, tx, work, tags) }))
			}
			check := func(want string) {
				t.Helper()
				var got string
				must(s.DB.QueryRow("SELECT origin FROM group_members WHERE book_id=? AND group_id=?", work, b).Scan(&got))
				if got != want {
					t.Fatalf("got %s, want %s", got, want)
				}
			}
			tag := metadata.TagValue{Name: "海辺", Kind: "content"}
			if origin == "manual" {
				must(s.EditMember(ctx, b, MemberEdit{Action: "add", BookID: work}))
			}
			recalc(tag)
			action := SuggestionAction{Key: "g:" + a}
			must(s.AcceptSuggestions(ctx, work, []SuggestionAction{action}))
			must(s.MergeTags(ctx, a, b))
			check(origin)
			for range 2 {
				recalc()
				if origin == "auto" {
					check("suggestion")
				} else {
					check("manual")
				}
				recalc(tag)
				recalc(tag)
				check(origin)
			}
			must(s.UndoSuggestion(ctx, work, action))
			check(origin)
			recalc(tag)
			check(origin)
			got, err := s.SuggestTags(ctx, work, "")
			must(err)
			if len(got.Accepted) != 0 {
				t.Fatal("undo left an acceptance")
			}
		})
	}
}
