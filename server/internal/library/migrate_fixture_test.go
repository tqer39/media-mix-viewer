package library

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

// Databases written by earlier builds (testdata/migrate-*.sql, dumped from
// those builds with invented data) open with this build, keep what people
// decided, and keep new decisions through recalculation.
func TestMigrateFromEarlierBuilds(t *testing.T) {
	const (
		first  = "同人/[架空サークル (山田花子)] 夜の庭 (架空原作) [DL版].cbz"
		second = "同人/[架空サークル (山田花子)] 星の庭 (架空原作).cbz"
		third  = "雑多/本 [Gone] [OldName].cbz"
	)
	for _, build := range []string{"stage5", "main", "pr18"} {
		t.Run(build, func(t *testing.T) {
			dump, err := os.ReadFile(filepath.Join("testdata", "migrate-"+build+".sql"))
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "old.db")
			old, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := old.Exec(string(dump)); err != nil {
				old.Close()
				t.Fatal(err)
			}
			old.Close()
			var s *Store
			for range 2 { // opening twice changes nothing
				db, err := Open(path)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { db.Close() })
				s = &Store{DB: db, Root: t.TempDir()}
			}
			ctx := context.Background()
			refresh(t, s)
			b1, b2, b3 := ID("book", RootLibrary, first), ID("book", RootLibrary, second), ID("book", RootLibrary, third)

			// Kept: the collection order, the manual tag, reading progress.
			shelf, _, err := s.GroupBooks(ctx, "c-shelf", Filter{Admin: true}, Window{})
			if err != nil || len(shelf) != 2 || shelf[0].ID != b2 || shelf[1].ID != b1 || shelf[1].Progress == nil {
				t.Fatalf("collection: %+v %v", shelf, err)
			}
			if tags := kindsOf(t, s, b2); !slices.Contains(keyNames(tags), "content/手動") {
				t.Fatalf("manual tag: %v", tags)
			}
			if build == "pr18" {
				// Removals and renamed or deleted names recorded by #18 stay.
				if tags := kindsOf(t, s, b1); slices.Contains(keyNames(tags), "content/DL版") {
					t.Fatalf("removed tag came back: %v", tags)
				}
				for _, name := range []string{"Gone", "OldName"} {
					if g := tagByName(t, s, "", name); g.ID != "" {
						t.Fatalf("%s recreated", name)
					}
				}
				if tags := kindsOf(t, s, b3); !slices.Contains(keyNames(tags), "content/NewName") {
					t.Fatalf("renamed tag: %v", tags)
				}
			}
			if got, err := s.searchBooksAll(ctx, Filter{Exact: map[string][]string{"original": {"架空原作"}}}); err != nil || len(got) != 2 {
				t.Fatalf("original: %v %v", got, err)
			}
			orig := addManualOriginal(t, s, b1, b2)

			// New decisions survive recalculation: a removal and kind changes.
			if err := s.EditMember(ctx, orig.ID, MemberEdit{Action: "remove", BookID: b1}); err != nil {
				t.Fatal(err)
			}
			manual := tagByName(t, s, "content", "手動")
			if _, err := s.SaveGroup(ctx, Group{ID: manual.ID, Name: manual.Name, TagKind: metadata.KindCharacter}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.SaveGroup(ctx, Group{ID: orig.ID, Name: orig.Name, TagKind: metadata.KindCharacter}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.DB.Exec(`UPDATE work_meta SET version=''`); err != nil {
				t.Fatal(err)
			}
			refresh(t, s)
			if g := tagByName(t, s, "original", "架空原作"); g.ID != "" {
				t.Fatalf("kind change undone: %+v", g)
			}
			moved := tagByName(t, s, "character", "架空原作")
			if moved.Count != 1 {
				t.Fatalf("kind change: %+v", moved)
			}
			if tags := kindsOf(t, s, b1); slices.Contains(keyNames(tags), "character/架空原作") {
				t.Fatalf("removal undone: %v", tags)
			}
			if tags := kindsOf(t, s, b2); !slices.Contains(keyNames(tags), "character/手動") {
				t.Fatalf("manual kind change: %v", tags)
			}
		})
	}
}

func keyNames(m map[kindTag]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k.kind+"/"+k.name)
	}
	return out
}
