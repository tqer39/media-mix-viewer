package library

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

type keepFixture struct {
	*Store
	t       *testing.T
	file    string
	changes time.Duration
}

func newKeepFixture(t *testing.T) *keepFixture {
	t.Helper()
	dir := t.TempDir()
	f := &keepFixture{&Store{Root: filepath.Join(dir, "lib")}, t, filepath.Join(dir, "test.db"), 0}
	f.reopen()
	return f
}

func (f *keepFixture) reopen() {
	f.t.Helper()
	reopenFieldDB(f.t, f.Store, f.file)
	refresh(f.t, f.Store)
}

// write puts books on disk; an empty body means no ComicInfo.xml.
func (f *keepFixture) write(books map[string]string) {
	f.t.Helper()
	f.changes += time.Hour
	for rel, body := range books {
		p := filepath.Join(f.Root, filepath.FromSlash(rel))
		if body == "" {
			testcbz.Write(f.t, p, testcbz.Mixed()[:1])
		} else {
			comicInfoCBZ(f.t, p, "<ComicInfo>"+body+"</ComicInfo>")
		}
		touch(f.t, p, f.changes)
	}
	scan(f.t, f.Store)
	refresh(f.t, f.Store)
}

func (f *keepFixture) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.DB.Exec(q, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *keepFixture) one(q string, args ...any) string {
	f.t.Helper()
	var v string
	if err := f.DB.QueryRow(q, args...).Scan(&v); err != nil {
		f.t.Fatal(q, err)
	}
	return v
}

// unreadAll puts every book back to the state before ComicInfo.xml was read.
func (f *keepFixture) unreadAll() {
	f.t.Helper()
	f.exec(`UPDATE work_meta SET comicinfo=NULL,comic_stamp='',version='' WHERE kind='book'`)
	f.exec(`UPDATE work_meta SET version='' WHERE kind='series'`)
	refresh(f.t, f.Store)
}

func (f *keepFixture) readAll() {
	f.t.Helper()
	r := f.NewComicInfoReader()
	defer r.Close()
	for more := true; more; {
		var err error
		if _, _, more, err = r.Next(context.Background(), 50); err != nil {
			f.t.Fatal(err)
		}
		refresh(f.t, f.Store)
	}
}

func (f *keepFixture) title(rel string) string { return bookByPath(f.t, f.Store, rel).Meta.Title }

func (f *keepFixture) pending() int {
	f.t.Helper()
	n, _, err := f.PendingComicInfo(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	return n
}

// Books read before comicFormat was raised are read once more, with or
// without a ComicInfo.xml.
func TestOlderReadsAreRepeated(t *testing.T) {
	t.Parallel()
	f := newKeepFixture(t)
	f.write(map[string]string{"Demo/1.cbz": "<Writer>山田花子（架空堂、星の工房）</Writer>", "Demo/2.cbz": ""})
	if f.pending() != 0 {
		t.Fatal("a scan reads new books")
	}
	f.exec(`UPDATE work_meta SET comicinfo=NULL,comic_stamp=(SELECT json_array(size,mtime_ns) FROM books WHERE id=work_id) WHERE kind='book'`)
	if f.pending() != 2 {
		t.Fatal("old stamps must count as unread", f.pending())
	}
	f.readAll()
	if f.pending() != 0 {
		t.Fatal("read again more than once", f.pending())
	}
	m := bookByPath(t, f.Store, "Demo/1.cbz").Meta
	if !slices.Equal(names(m.Authors), []string{"山田花子:comicinfo"}) || !slices.Equal(names(m.Circles), []string{"架空堂:comicinfo", "星の工房:comicinfo"}) {
		t.Fatalf("%+v", m)
	}
}

// Names set by hand win over the split, and stay when it is recomputed.
func TestCircleSplitKeepsManualNames(t *testing.T) {
	t.Parallel()
	f := newKeepFixture(t)
	f.write(map[string]string{"Demo/1.cbz": "<Writer>山田花子(架空堂)</Writer>"})
	id := ID("book", RootLibrary, "Demo/1.cbz")
	circles := []string{"手で直した名前"}
	if _, err := f.EditMetadata(context.Background(), id, MetaEdit{Circles: &circles}); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE work_meta SET version=''`)
	f.reopen()
	m := bookByPath(t, f.Store, "Demo/1.cbz").Meta
	if !slices.Equal(names(m.Authors), []string{"山田花子:comicinfo"}) || !slices.Equal(names(m.Circles), []string{"手で直した名前:manual"}) {
		t.Fatalf("%+v", m)
	}
}

// A held tag waits for a person whatever ComicInfo.xml says about its name,
// through later reads and restarts, and can then still be detached.
func TestHeldTagsWaitForAPerson(t *testing.T) {
	t.Parallel()
	fields := map[string]string{
		"author": "Writer", "circle": "Teams", "publisher": "Publisher", "label": "Imprint",
		"genre": "Genre", "character": "Characters", "original": "OriginalWork", "series": "Series", "content": "Tags",
	}
	for role, element := range fields {
		t.Run(role, func(t *testing.T) {
			ctx := context.Background()
			f := newKeepFixture(t)
			f.write(map[string]string{"Demo/1.cbz": "<" + element + ">Held Name</" + element + ">"})
			f.unreadAll()
			id := ID("book", RootLibrary, "Demo/1.cbz")
			f.exec(`INSERT OR IGNORE INTO library_groups(id,kind,name) VALUES ('held','tag','Held Name')`)
			group := f.one(`SELECT id FROM library_groups WHERE name='Held Name' AND tag_kind='content'`)
			f.exec(`INSERT INTO group_members(group_id,book_id,origin) VALUES (?,?,'auto')`, group, id)
			f.reopen()
			state := func() string {
				return f.one(`SELECT (SELECT count(*) FROM group_members WHERE group_id=?1 AND book_id=?2 AND origin='auto')||
 COALESCE((SELECT '/'||role||'/'||reason FROM tag_field_review WHERE group_id=?1 AND book_id=?2),'')`, group, id)
			}
			const want = "1/unknown/no_evidence"
			if got := state(); got != want {
				t.Fatal("before reading:", got)
			}
			now := time.Now()
			// Proposed before the read, decided after it.
			proposed := map[string]string{"author": "circle", "circle": "author"}[role]
			if proposed == "" {
				proposed = "author"
			}
			r, err := f.ReviewProposals(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.SubmitProposal(ctx, id, ProposalInput{Field: proposed, Value: "Held Name", URL: "https://example.org/work", Reason: "Edition verified", ObservedAt: now, Version: r.Version}, now); err != nil {
				t.Fatal(err)
			}
			f.readAll()
			if got := state(); got != want {
				t.Fatal("after reading:", got)
			}
			for range 2 {
				f.reopen()
				f.exec(`UPDATE work_meta SET version=''`)
				refresh(t, f.Store)
				if got := state(); got != want {
					t.Fatal("after a restart:", got)
				}
			}
			r, err = f.ReviewProposals(ctx, id)
			if err != nil || len(r.Items) != 1 || len(r.Held) != 1 {
				t.Fatalf("undecided proposal lost: %+v %v", r, err)
			}
			if err := f.DecideProposal(ctx, id, r.Items[0].ID, r.Version, group, true, now); err != nil {
				t.Fatal(err)
			}
			f.reopen()
			if got := state(); got != "0" {
				t.Fatal("after confirming:", got)
			}
		})
	}
}

// An undecided proposal survives new information about the same file, but not
// a different file in its place.
func TestProposalsFollowTheFile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newKeepFixture(t)
	f.write(map[string]string{"Demo/#1.cbz": "<Title>星の庭</Title><Number>1</Number>", "Demo/#2.cbz": "<Title>星の庭</Title><Number>2</Number>"})
	f.unreadAll()
	id := ID("book", RootLibrary, "Demo/#1.cbz")
	items := func() int {
		t.Helper()
		r, err := f.ReviewProposals(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return len(r.Items)
	}
	r, err := f.ReviewProposals(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := f.SubmitProposal(ctx, id, ProposalInput{Field: "publisher", Value: "架空出版", URL: "https://example.org/work", Reason: "Edition verified", ObservedAt: now, Version: r.Version}, now); err != nil {
		t.Fatal(err)
	}
	f.readAll()
	if f.title("Demo/#1.cbz") != "星の庭 1" || items() != 1 {
		t.Fatal(f.title("Demo/#1.cbz"), items())
	}
	f.write(map[string]string{"Demo/#1.cbz": "<Title>別の本</Title>"})
	if items() != 0 {
		t.Fatal("proposal for a replaced file")
	}
	if status := f.one(`SELECT status FROM metadata_proposals`); status != "pending" {
		t.Fatal(status)
	}
}

func TestSameTitlesGetVolumeNumbers(t *testing.T) {
	t.Parallel()
	f := newKeepFixture(t)
	f.write(map[string]string{
		"A/#1.cbz": "<Title>星の庭</Title><Number>1</Number>", "A/#2.cbz": "<Title>星の庭</Title><Number>2</Number>",
		"A/#3.cbz": "<Title>星の庭</Title>", "A/夜の庭.cbz": "<Title>夜の庭</Title><Number>7</Number>",
		"B/#1.cbz": "<Title>星の庭</Title><Number>1</Number>",
		"C/a.cbz":  "<Title>朝の庭</Title><Number>1</Number>", "C/b.cbz": "<Title>朝の庭</Title><Number>1</Number>",
	})
	for range 2 {
		for rel, want := range map[string]string{
			"A/#1.cbz": "星の庭 1", "A/#2.cbz": "星の庭 2", "A/#3.cbz": "星の庭 #3", "A/夜の庭.cbz": "夜の庭",
			"B/#1.cbz": "星の庭", "C/a.cbz": "朝の庭 a", "C/b.cbz": "朝の庭 b",
		} {
			if got := f.title(rel); got != want {
				t.Errorf("%s: %q, want %q", rel, got, want)
			}
		}
		f.exec(`UPDATE work_meta SET version=''`)
		f.reopen()
	}
	// The last one left with a title needs no number.
	f.write(map[string]string{"A/#2.cbz": "<Title>別の本</Title>", "A/#3.cbz": "<Title>また別の本</Title>"})
	if got := f.title("A/#1.cbz"); got != "星の庭" {
		t.Fatal(got)
	}
}

func TestFolderNameUnlessMostBooksShareASeries(t *testing.T) {
	t.Parallel()
	f := newKeepFixture(t)
	f.write(map[string]string{"まとめ/1.cbz": "<Series>星の庭</Series>", "まとめ/2.cbz": "<Series>星の庭</Series>", "まとめ/3.cbz": "", "まとめ/4.cbz": ""})
	title := func() string { return f.one(`SELECT auto_title FROM work_meta WHERE kind='series'`) }
	if title() != "まとめ" {
		t.Fatal("half of the books:", title())
	}
	f.write(map[string]string{"まとめ/3.cbz": "<Series>星の庭</Series>"})
	if title() != "星の庭" {
		t.Fatal("most of the books:", title())
	}
	f.unreadAll()
	if title() != "まとめ" {
		t.Fatal("unread books:", title())
	}
}

// A book whose only automatic tag is a language lacks content.
func TestLanguageIsNotContent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newKeepFixture(t)
	f.write(map[string]string{
		"Demo/1.cbz": "<LanguageISO>ja</LanguageISO>", "Demo/2.cbz": "<LanguageISO>zh-TW</LanguageISO><Tags>日常</Tags>", "Demo/3.cbz": "<Tags>英語</Tags>",
	})
	missing := func(rel string) bool {
		t.Helper()
		r, err := f.ReviewProposals(ctx, ID("book", RootLibrary, rel))
		if err != nil {
			t.Fatal(err)
		}
		var filtered bool
		if err := f.DB.QueryRow(`SELECT `+missingCondition("b.id", "content")+` FROM visible_books b WHERE b.id=?`, ID("book", RootLibrary, rel)).Scan(&filtered); err != nil {
			t.Fatal(err)
		}
		if got := slices.Contains(r.Missing, "content"); got != filtered {
			t.Fatalf("%s: review says %v, the filter %v", rel, got, filtered)
		}
		return filtered
	}
	if !missing("Demo/1.cbz") || missing("Demo/2.cbz") || !missing("Demo/3.cbz") {
		t.Fatal("languages counted as content")
	}
	if got := kindsOf(t, f.Store, ID("book", RootLibrary, "Demo/2.cbz")); !got[kindTag{"language", "中国語"}] || !got[kindTag{"content", "日常"}] || len(got) != 2 {
		t.Fatal(got)
	}
}

// Before the language kind existed, languages were content tags. What a
// person did with those stays.
func TestLanguageKeepsEarlierDecisions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const rel = "Demo/1.cbz"
	id := ID("book", RootLibrary, rel)
	setup := func(t *testing.T) *keepFixture {
		f := newKeepFixture(t)
		f.write(map[string]string{rel: "<LanguageISO>ja</LanguageISO>", "Demo/2.cbz": "<LanguageISO>ja</LanguageISO>"})
		// As the previous version left it.
		f.exec(`UPDATE library_groups SET tag_kind='content' WHERE name='日本語'`)
		return f
	}
	update := func(f *keepFixture) map[kindTag]bool {
		f.exec(`UPDATE work_meta SET version='2|'`)
		f.reopen()
		return kindsOf(f.t, f.Store, id)
	}
	check := func(t *testing.T, got map[kindTag]bool, want ...kindTag) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatal(got)
		}
		for _, w := range want {
			if _, ok := got[w]; !ok {
				t.Fatal(got)
			}
		}
	}
	language, content := kindTag{"language", "日本語"}, kindTag{"content", "日本語"}
	t.Run("automatic", func(t *testing.T) {
		f := setup(t)
		before := groupID(t, f.Store, "日本語")
		check(t, update(f), language)
		if after := groupID(t, f.Store, "日本語"); after != before {
			t.Fatal("shelves and links lose the tag")
		}
	})
	t.Run("manual", func(t *testing.T) {
		f := setup(t)
		f.exec(`UPDATE group_members SET origin='manual' WHERE book_id=?`, id)
		check(t, update(f), language, content)
	})
	t.Run("removed", func(t *testing.T) {
		f := setup(t)
		if err := f.EditMember(ctx, groupID(t, f.Store, "日本語"), MemberEdit{BookID: id, Action: "remove"}); err != nil {
			t.Fatal(err)
		}
		check(t, update(f))
		check(t, kindsOf(t, f.Store, ID("book", RootLibrary, "Demo/2.cbz")), language)
	})
	t.Run("renamed", func(t *testing.T) {
		f := setup(t)
		if _, err := f.SaveGroup(ctx, Group{ID: groupID(t, f.Store, "日本語"), Name: "和書"}); err != nil {
			t.Fatal(err)
		}
		check(t, update(f), kindTag{"content", "和書"})
	})
	t.Run("deleted", func(t *testing.T) {
		f := setup(t)
		if err := f.DeleteGroup(ctx, groupID(t, f.Store, "日本語")); err != nil {
			t.Fatal(err)
		}
		check(t, update(f))
	})
	t.Run("held", func(t *testing.T) {
		f := setup(t)
		f.exec(`INSERT INTO tag_field_review(group_id,book_id,role,reason) SELECT group_id,book_id,'unknown','no_evidence' FROM group_members WHERE book_id=?`, id)
		check(t, update(f), language, content)
	})
}

// The aliases of a language tag keep working when it gets its own kind,
// whether the tag itself changes or a content tag a person used stays.
func TestLanguageKeepsAliases(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const one, two, later = "Demo/1.cbz", "Demo/2.cbz", "Demo/3.cbz"
	id := ID("book", RootLibrary, one)
	setup := func(t *testing.T, aliases ...string) *keepFixture {
		f := newKeepFixture(t)
		f.write(map[string]string{one: "<LanguageISO>ja</LanguageISO>", two: "<LanguageISO>ja</LanguageISO>"})
		// As the previous version left it.
		f.exec(`UPDATE library_groups SET tag_kind='content' WHERE name='日本語'`)
		if err := f.SetAliases(ctx, groupID(t, f.Store, "日本語"), aliases); err != nil {
			t.Fatal(err)
		}
		return f
	}
	update := func(f *keepFixture) {
		f.exec(`UPDATE work_meta SET version='2|'`)
		f.reopen()
	}
	language := func(f *keepFixture, name string) Group {
		f.t.Helper()
		groups, err := f.Groups(ctx, "", true)
		if err != nil {
			f.t.Fatal(err)
		}
		for _, g := range groups {
			if g.TagKind == "language" && g.Name == name {
				return g
			}
		}
		f.t.Fatalf("no language %s: %+v", name, groups)
		return Group{}
	}
	check := func(f *keepFixture, name string, aliases ...string) {
		f.t.Helper()
		got := language(f, name).Aliases
		slices.Sort(got)
		slices.Sort(aliases)
		if !slices.Equal(got, aliases) {
			f.t.Fatalf("aliases of %s: %q, want %q", name, got, aliases)
		}
	}
	found := func(f *keepFixture, filter Filter, want int) {
		f.t.Helper()
		filter.Admin = true
		books, err := f.searchBooksAll(ctx, filter)
		if err != nil || len(books) != want {
			f.t.Fatalf("%+v: %d books, want %d, %v", filter, len(books), want, err)
		}
	}
	// use checks the list, search and filter, then a book read later whose
	// file spells the language as the alias, all again after a second start.
	use := func(f *keepFixture) {
		f.t.Helper()
		books := 2
		for range 2 {
			check(f, "日本語", "nihongo", "にほんご")
			for _, q := range []string{"日本語", "にほんご", "NIHONGO"} {
				found(f, Filter{Q: q}, books)
				found(f, Filter{Q: q, Target: "language"}, books)
			}
			found(f, Filter{Group: language(f, "日本語").ID}, books)
			books = 3
			f.write(map[string]string{later: "<LanguageISO>nihongo</LanguageISO>"})
			if got := kindsOf(f.t, f.Store, ID("book", RootLibrary, later)); len(got) != 1 || !got[kindTag{"language", "日本語"}] {
				f.t.Fatal(got)
			}
			update(f)
		}
	}
	t.Run("automatic", func(t *testing.T) {
		f := setup(t, "nihongo", "にほんご")
		before := groupID(t, f.Store, "日本語")
		update(f)
		use(f)
		if language(f, "日本語").ID != before {
			t.Fatal("another tag")
		}
		// Collected as content, the alias still leads to the tag.
		f.write(map[string]string{later: "<Tags>にほんご</Tags>"})
		if got := kindsOf(t, f.Store, ID("book", RootLibrary, later)); len(got) != 1 || !got[kindTag{"language", "日本語"}] {
			t.Fatal(got)
		}
	})
	for name, keep := range map[string]string{
		"manual": `UPDATE group_members SET origin='manual' WHERE book_id=?`,
		"held": `INSERT INTO tag_field_review(group_id,book_id,role,reason)
 SELECT group_id,book_id,'unknown','no_evidence' FROM group_members WHERE book_id=?`,
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t, "nihongo", "にほんご")
			content := groupID(t, f.Store, "日本語")
			f.exec(keep, id)
			update(f)
			if language(f, "日本語").ID == content {
				t.Fatal("the content tag changed")
			}
			use(f)
			if got := f.one(`SELECT (SELECT tag_kind FROM library_groups WHERE id=?1)||(SELECT count(*) FROM tag_aliases WHERE group_id=?1)`, content); got != "content2" {
				t.Fatal(got)
			}
		})
	}
	t.Run("merged", func(t *testing.T) {
		f := setup(t, "にほんご")
		if _, err := f.SaveGroup(ctx, Group{Kind: "tag", TagKind: "content", Name: "nihongo"}); err != nil {
			t.Fatal(err)
		}
		if err := f.MergeTags(ctx, groupID(t, f.Store, "nihongo"), groupID(t, f.Store, "日本語")); err != nil {
			t.Fatal(err)
		}
		update(f)
		use(f)
	})
	t.Run("taken", func(t *testing.T) {
		f := setup(t, "nihongo", "にほんご", "Other")
		if _, err := f.SaveGroup(ctx, Group{Kind: "tag", TagKind: "language", Name: "別の言語"}); err != nil {
			t.Fatal(err)
		}
		if err := f.SetAliases(ctx, groupID(t, f.Store, "別の言語"), []string{"NIHONGO"}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.SaveGroup(ctx, Group{Kind: "tag", TagKind: "language", Name: "other"}); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			update(f)
			check(f, "日本語", "にほんご")
			check(f, "別の言語", "NIHONGO")
			check(f, "other")
		}
		// The language that shows the alias is the one it leads to.
		f.write(map[string]string{later: "<LanguageISO>nihongo</LanguageISO>"})
		if got := kindsOf(t, f.Store, ID("book", RootLibrary, later)); len(got) != 1 || !got[kindTag{"language", "別の言語"}] {
			t.Fatal(got)
		}
	})
	t.Run("removed", func(t *testing.T) {
		f := setup(t, "nihongo", "にほんご", "けした")
		tag := groupID(t, f.Store, "日本語")
		if err := f.SetAliases(ctx, tag, []string{"nihongo", "にほんご"}); err != nil {
			t.Fatal(err)
		}
		update(f)
		check(f, "日本語", "nihongo", "にほんご")
		found(f, Filter{Q: "けした"}, 0)
		if err := f.SetAliases(ctx, tag, []string{"にほんご"}); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			update(f)
			check(f, "日本語", "にほんご")
		}
	})
}

func TestComicInfoReaderResumes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newKeepFixture(t)
	books := map[string]string{}
	for i := range 5 {
		books[fmt.Sprintf("Demo/%d.cbz", i)] = "<Title>星の庭</Title>"
	}
	f.write(books)
	f.unreadAll()
	first := f.NewComicInfoReader()
	defer first.Close()
	done, _, position, err := first.Limited(ctx, 2, "")
	if err != nil || done != 2 {
		t.Fatal(done, err)
	}
	f.unreadAll()
	next := f.NewComicInfoReader()
	defer next.Close()
	if done, failed, _, err := next.Limited(ctx, 4, position); err != nil || done != 4 || failed != 0 {
		t.Fatal(done, failed, err)
	}
	// The three behind the position first, then one from the start.
	if f.pending() != 1 || f.one("SELECT work_id FROM work_meta WHERE comic_stamp='' AND kind='book'") != position || len(next.Unread()) != 0 {
		t.Fatal(f.pending())
	}
}

// Once the read fills the field a held tag names, no proposal can take the
// tag along. Removing it from the work does, for good.
func TestHeldTagOfAFilledFieldIsRemovedByHand(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newKeepFixture(t)
	f.write(map[string]string{"Demo/1.cbz": "<Writer>Held Name</Writer>"})
	f.unreadAll()
	id := ID("book", RootLibrary, "Demo/1.cbz")
	f.exec(`INSERT INTO library_groups(id,kind,name) VALUES ('held','tag','Held Name')`)
	f.exec(`INSERT INTO group_members(group_id,book_id,origin) VALUES ('held',?,'auto')`, id)
	f.reopen()
	f.readAll()
	r, err := f.ReviewProposals(ctx, id)
	if err != nil || slices.Contains(r.Missing, "author") || len(r.Held) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	now := time.Now()
	if err := f.SubmitProposal(ctx, id, ProposalInput{Field: "author", Value: "Held Name", URL: "https://example.org/work", Reason: "Edition verified", ObservedAt: now, Version: r.Version}, now); err == nil {
		t.Fatal("proposal for a filled field")
	}
	if err := f.EditMember(ctx, "held", MemberEdit{BookID: id, Action: "remove"}); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE work_meta SET version=''`)
	f.reopen()
	if got := f.one(`SELECT (SELECT count(*) FROM group_members)||(SELECT count(*) FROM tag_field_review)`); got != "00" {
		t.Fatal(got)
	}
	if m := bookByPath(t, f.Store, "Demo/1.cbz").Meta; !slices.Equal(names(m.Authors), []string{"Held Name:comicinfo"}) {
		t.Fatalf("%+v", m)
	}
}

// An automatic tag that is not held moves to Genre, both when the read finds
// it there and at the start after it.
func TestGenreTakesTagsThatAreNotHeld(t *testing.T) {
	t.Parallel()
	for _, during := range []string{"read", "start"} {
		t.Run(during, func(t *testing.T) {
			f := newKeepFixture(t)
			f.write(map[string]string{"Demo/1.cbz": "<Genre>History</Genre>"})
			id := ID("book", RootLibrary, "Demo/1.cbz")
			if during == "read" {
				f.unreadAll()
			}
			f.exec(`INSERT INTO library_groups(id,kind,name) VALUES ('g','tag','History')`)
			f.exec(`INSERT INTO group_members(group_id,book_id,origin) VALUES ('g',?,'auto')`, id)
			if during == "read" {
				f.readAll()
			} else {
				f.reopen()
			}
			if got := f.one(`SELECT (SELECT count(*) FROM group_members)||(SELECT count(*) FROM tag_field_review)||
 (SELECT count(*) FROM work_facets WHERE role='genre' AND name='History')||(SELECT detached FROM private_tag_counts WHERE role='genre')`); got != "0011" {
				t.Fatal("members, held, genres, moved:", got)
			}
		})
	}
}

// An alias keeps a tag from being moved to a field. A tag that ComicInfo.xml
// lists as content has no field to move to, so a restart must not hold it.
func TestAliasedContentIsNotHeldByARestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const rel = "Demo/1.cbz"
	id := ID("book", RootLibrary, rel)
	for _, c := range []struct{ name, body, rename, want string }{
		{"listed", "<Tags>日常</Tags>", "", ""},
		{"listed in another case", "<Tags>Daily Life</Tags>", "daily life", ""},
		{"listed under the alias", "<Tags>日常</Tags>", "日々", ""},
		{"also a genre", "<Tags>日常</Tags><Genre>日常</Genre>", "", "genre/content_conflict"},
		{"alias is an author", "<Tags>日常</Tags><Writer>くらし</Writer>", "", "unknown/alias"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newKeepFixture(t)
			f.write(map[string]string{rel: c.body})
			group := Group{ID: f.one(`SELECT group_id FROM group_members`), Name: f.one(`SELECT name FROM library_groups`)}
			if err := f.SetAliases(ctx, group.ID, []string{"くらし"}); err != nil {
				t.Fatal(err)
			}
			if c.rename != "" {
				group.Name = c.rename
				if _, err := f.SaveGroup(ctx, group); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				f.reopen()
				got := f.one(`SELECT COALESCE((SELECT role||'/'||reason FROM tag_field_review WHERE book_id=?),'')`, id)
				r, err := f.ReviewProposals(ctx, id)
				if err != nil || got != c.want || slices.Contains(r.Missing, "content") != (c.want != "") {
					t.Fatalf("held %q, missing %v, %v", got, r.Missing, err)
				}
			}
			if f.one(`SELECT count(*) FROM group_members WHERE group_id=?`, group.ID) != "1" {
				t.Fatal("detached")
			}
			if c.want != "" {
				return
			}
			// Not held, so it still follows the archive.
			f.write(map[string]string{rel: "<Tags>別の話</Tags>"})
			if f.one(`SELECT count(*) FROM group_members WHERE group_id=?`, group.ID) != "0" {
				t.Fatal("kept after ComicInfo.xml dropped it")
			}
		})
	}
	t.Run("accepted", func(t *testing.T) {
		for body, want := range map[string]string{"<Tags>日常</Tags>": "", "<LanguageISO>ja</LanguageISO>": "accepted"} {
			f := newKeepFixture(t)
			f.write(map[string]string{rel: body})
			// Languages were content tags in the previous version.
			f.exec(`UPDATE library_groups SET tag_kind='content'`)
			f.exec(`INSERT INTO suggestions(id,kind,target,value,value_key,source,created_at,state)
 SELECT 'choice','add_tag',book_id,json_object('groupId',group_id),'key','decision','','accepted' FROM group_members`)
			f.exec(`UPDATE work_meta SET version='2|'`)
			for range 2 {
				f.reopen()
				if got := f.one(`SELECT COALESCE((SELECT reason FROM tag_field_review),'')||(SELECT count(*) FROM group_members m
 JOIN library_groups g ON g.id=m.group_id WHERE g.tag_kind='content')`); got != want+"1" {
					t.Fatalf("%s: %q", body, got)
				}
			}
		}
	})
	t.Run("already held", func(t *testing.T) {
		f := newKeepFixture(t)
		f.write(map[string]string{rel: "<Tags>日常</Tags>"})
		if err := f.SetAliases(ctx, groupID(t, f.Store, "日常"), []string{"くらし"}); err != nil {
			t.Fatal(err)
		}
		f.exec(`INSERT INTO tag_field_review(group_id,book_id,role,reason) SELECT group_id,book_id,'unknown','alias' FROM group_members`)
		f.reopen()
		if got := f.one(`SELECT reason FROM tag_field_review`); got != "alias" {
			t.Fatal(got)
		}
	})
}

func TestReaderCountsInvalidComicInfo(t *testing.T) {
	t.Parallel()
	f := newKeepFixture(t)
	f.write(map[string]string{"Demo/1.cbz": "<Title>broken", "Demo/2.cbz": "<Title>星の庭</Title>"})
	f.unreadAll()
	r := f.NewComicInfoReader()
	defer r.Close()
	if done, failed, _, err := r.Next(context.Background(), 50); err != nil || done != 2 || failed != 0 || r.Invalid != 1 {
		t.Fatal(done, failed, r.Invalid, err)
	}
}
