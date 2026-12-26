package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// All names are invented.
const doujin = "同人/(架空イベント5) [架空サークル (山田花子、鈴木一郎)] 夜の庭 [DL版].cbz"

func comicInfoCBZ(t *testing.T, path, xml string) {
	t.Helper()
	testcbz.WriteEntries(t, path, []testcbz.Entry{
		{Name: "1.png", Data: testcbz.Image(t, "1.png", 30, 40)},
		{Name: "ComicInfo.xml", Data: []byte(xml)},
	})
}

func metaSetup(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "lib")
	testcbz.Write(t, filepath.Join(root, "商業", "山田花子", "星の庭", "第1巻.cbz"), testcbz.Mixed()[:1])
	testcbz.Write(t, filepath.Join(root, "商業", "山田花子", "星の庭", "第2巻.cbz"), testcbz.Mixed()[:1])
	testcbz.Write(t, filepath.Join(root, filepath.FromSlash(doujin)), testcbz.Mixed()[:1])
	comicInfoCBZ(t, filepath.Join(root, "同人", "info.cbz"),
		`<ComicInfo><Title>架空の本</Title><Series>架空シリーズ</Series><Writer>佐藤次郎</Writer><Tags>日常</Tags><LanguageISO>ja</LanguageISO></ComicInfo>`)
	db := empty.New(t, filepath.Join(dir, "state", "test.db"))
	layouts, err := metadata.ParseLayouts("-/author/title")
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{DB: db, Root: root, Layouts: layouts}
	scan(t, s)
	if _, err := s.RefreshMetadata(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s, root
}

func bookByPath(t *testing.T, s *Store, rel string) BookDetail {
	t.Helper()
	b, err := s.GetBook(context.Background(), ID("book", RootLibrary, rel))
	if err != nil {
		t.Fatal(rel, err)
	}
	return b
}

func names(vs []metadata.Value) []string {
	out := []string{}
	for _, v := range vs {
		out = append(out, v.Name+":"+string(v.Source))
	}
	return out
}

func tagsOf(t *testing.T, s *Store, id string) map[string]bool {
	t.Helper()
	ctx := context.Background()
	members, err := s.Memberships(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	groups, err := s.Groups(ctx, "", true)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, m := range members {
		for _, g := range groups {
			if g.ID == m.GroupID {
				out[g.Name] = m.Auto
			}
		}
	}
	return out
}

func TestAutomaticMetadata(t *testing.T) {
	t.Parallel()
	s, _ := metaSetup(t)
	ctx := context.Background()

	vol := bookByPath(t, s, "商業/山田花子/星の庭/第1巻.cbz").Meta
	if vol.Title != "第1巻" || vol.TitleSource != metadata.FileName || !slices.Equal(names(vol.Authors), []string{"山田花子:folder"}) {
		t.Fatalf("volume: %+v", vol)
	}
	d := bookByPath(t, s, doujin).Meta
	if d.Title != "夜の庭" || !slices.Equal(names(d.Authors), []string{"山田花子:filename", "鈴木一郎:filename"}) ||
		!slices.Equal(names(d.Circles), []string{"架空サークル:filename"}) {
		t.Fatalf("doujin: %+v", d)
	}
	info := bookByPath(t, s, "同人/info.cbz").Meta
	if info.Title != "架空の本" || info.TitleSource != metadata.ComicInfo || !slices.Equal(names(info.Authors), []string{"佐藤次郎:comicinfo"}) {
		t.Fatalf("comicinfo: %+v", info)
	}
	if tags := tagsOf(t, s, ID("book", RootLibrary, doujin)); !tags["DL版"] || !tags["架空イベント5"] {
		t.Fatalf("tags: %v", tags)
	}
	if tags := tagsOf(t, s, ID("book", RootLibrary, "同人/info.cbz")); !tags["日常"] || !tags["日本語"] {
		t.Fatalf("comicinfo tags: %v", tags)
	}

	series, _, err := s.ListSeries(ctx, Window{})
	if err != nil || len(series) != 2 {
		t.Fatal(series, err)
	}
	// "同人" holds works of different people; the ComicInfo series of one of them does not name it.
	if series[0].Meta.Title != "同人" || series[0].Meta.TitleSource != metadata.Folder || series[1].Meta.Title != "星の庭" {
		t.Fatalf("series: %+v %+v", series[0].Meta, series[1].Meta)
	}

	byAuthor, err := s.searchSeriesAll(ctx, Filter{Author: "鈴木一郎"})
	if err != nil || len(byAuthor) != 1 || byAuthor[0].Title != "同人" {
		t.Fatalf("series by author: %+v %v", byAuthor, err)
	}
	books, err := s.searchBooksAll(ctx, Filter{Author: "山田花子", Sort: "title", Desc: true})
	if err != nil || len(books) != 3 || books[0].Meta.Title != "第2巻" || books[2].Meta.Title != "夜の庭" {
		t.Fatalf("books by author: %+v %v", books, err)
	}
	books, err = s.searchBooksAll(ctx, Filter{Q: "サークル"})
	if err != nil || len(books) != 1 {
		t.Fatalf("q matches circles: %+v %v", books, err)
	}
	if books, err = s.searchBooksAll(ctx, Filter{Q: "佐藤", Target: "title"}); err != nil || len(books) != 0 {
		t.Fatalf("title target: %+v %v", books, err)
	}
	if books, err = s.searchBooksAll(ctx, Filter{Q: "佐藤", Target: "author"}); err != nil || len(books) != 1 {
		t.Fatalf("author target: %+v %v", books, err)
	}
	if books, err = s.searchBooksAll(ctx, Filter{Q: "庭", Target: "author"}); err != nil || len(books) != 0 {
		t.Fatalf("author target ignores titles: %+v %v", books, err)
	}
	if series, err := s.searchSeriesAll(ctx, Filter{Q: "佐藤", Target: "circle"}); err != nil || len(series) != 0 {
		t.Fatalf("circle target: %+v %v", series, err)
	}
	books, err = s.searchBooksAll(ctx, Filter{Q: "%"})
	if err != nil || len(books) != 0 {
		t.Fatalf("q is literal: %+v %v", books, err)
	}
	books, err = s.searchBooksAll(ctx, Filter{Sort: "author"})
	if err != nil || len(books) != 4 || books[0].Meta.Authors[0].Name != "佐藤次郎" {
		t.Fatalf("sort by author: %+v %v", books, err)
	}
	books, err = s.searchBooksAll(ctx, Filter{Sort: "circle", Desc: true})
	if err != nil || books[0].Meta.Circles[0].Name != "架空サークル" {
		t.Fatalf("works without circles go last: %+v %v", books, err)
	}
	if _, err := s.searchBooksAll(ctx, Filter{Sort: "x"}); !errors.Is(err, ErrFilter) {
		t.Fatal(err)
	}
	people, err := s.People(ctx, "author", "")
	if err != nil || len(people) != 3 || people[0] != (Person{Name: "山田花子", Books: 3}) {
		t.Fatalf("people: %+v %v", people, err)
	}
}

func TestManualMetadataSurvivesRescan(t *testing.T) {
	t.Parallel()
	s, root := metaSetup(t)
	ctx := context.Background()
	id := ID("book", RootLibrary, doujin)
	title := "直した題"
	authors := []string{"手直し作者", " 手直し作者 "}
	m, err := s.EditMetadata(ctx, id, MetaEdit{Title: &title, Authors: &authors})
	if err != nil || m.Title != title || !slices.Equal(names(m.Authors), []string{"手直し作者:manual"}) ||
		!slices.Equal(m.Overrides, []string{"title", "authors"}) || len(m.Circles) != 1 {
		t.Fatalf("edit: %+v %v", m, err)
	}
	empty := []string{}
	if m, err = s.EditMetadata(ctx, id, MetaEdit{Circles: &empty}); err != nil || len(m.Circles) != 0 {
		t.Fatalf("manual empty circles: %+v %v", m, err)
	}
	blank := " "
	if _, err := s.EditMetadata(ctx, id, MetaEdit{Title: &blank}); !errors.Is(err, ErrInvalidMeta) {
		t.Fatal(err)
	}
	if _, err := s.EditMetadata(ctx, "nope", MetaEdit{Title: &title}); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	// Remove one automatic tag by hand.
	groups, _ := s.Groups(ctx, "", true)
	var dl string
	for _, g := range groups {
		if g.Name == "DL版" {
			dl = g.ID
		}
	}
	if err := s.EditMember(ctx, dl, MemberEdit{Action: "remove", BookID: id}); err != nil {
		t.Fatal(err)
	}

	// The archive changes: the scan reads it again and the refresh recomputes.
	path := filepath.Join(root, filepath.FromSlash(doujin))
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	if res := scan(t, s); res.Updated != 1 {
		t.Fatalf("rescan: %+v", res)
	}
	if _, err := s.RefreshMetadata(ctx); err != nil {
		t.Fatal(err)
	}
	m = *bookByPath(t, s, doujin).Meta
	if m.Title != title || !slices.Equal(names(m.Authors), []string{"手直し作者:manual"}) || len(m.Circles) != 0 {
		t.Fatalf("manual values lost: %+v", m)
	}
	if tags := tagsOf(t, s, id); tags["DL版"] || !tags["架空イベント5"] {
		t.Fatalf("removed tag came back: %v", tags)
	}
	// The series lists the corrected author.
	series, _ := s.searchSeriesAll(ctx, Filter{Author: "手直し作者"})
	if len(series) != 1 || !slices.Contains(names(series[0].Meta.Authors), "手直し作者:manual") {
		t.Fatalf("series: %+v", series)
	}
	// Adding the tag by hand makes it manual; removing an automatic one keeps manual ones.
	if err := s.EditMember(ctx, dl, MemberEdit{Action: "add", BookID: id}); err != nil {
		t.Fatal(err)
	}
	if tags := tagsOf(t, s, id); tags["DL版"] || !tags["架空イベント5"] {
		t.Fatalf("manual tag: %v", tags)
	}

	m, err = s.EditMetadata(ctx, id, MetaEdit{ResetTitle: true, ResetAuthors: true, ResetCircles: true})
	if err != nil || m.Title != "夜の庭" || len(m.Overrides) != 0 || !slices.Equal(names(m.Circles), []string{"架空サークル:filename"}) {
		t.Fatalf("reset: %+v %v", m, err)
	}
}

func TestComicInfoBackfill(t *testing.T) {
	t.Parallel()
	s, _ := metaSetup(t)
	ctx := context.Background()
	// A database from before this feature: nothing read yet.
	if _, err := s.DB.Exec(`DELETE FROM work_meta; DELETE FROM work_people; DELETE FROM group_members`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RefreshMetadata(ctx); err != nil {
		t.Fatal(err)
	}
	if m := bookByPath(t, s, "同人/info.cbz").Meta; m.TitleSource != metadata.FileName {
		t.Fatalf("names come first: %+v", m)
	}
	pending, total, err := s.PendingComicInfo(ctx)
	if err != nil || pending != 4 || total != 4 {
		t.Fatal(pending, err)
	}
	r := s.NewComicInfoReader()
	defer r.Close()
	done, failed, more, err := r.Next(ctx, 3)
	if err != nil || done != 3 || failed != 0 || !more {
		t.Fatal(done, failed, more, err)
	}
	if pending, _, _ = s.PendingComicInfo(ctx); pending != 1 {
		t.Fatal("resumable progress", pending)
	}
	// A fresh reader (a restarted job) continues with what is left.
	r2 := s.NewComicInfoReader()
	defer r2.Close()
	for more = true; more; {
		if _, _, more, err = r2.Next(ctx, 3); err != nil {
			t.Fatal(err)
		}
	}
	if pending, _, _ = s.PendingComicInfo(ctx); pending != 0 {
		t.Fatal(pending)
	}
	if _, err := s.RefreshMetadata(ctx); err != nil {
		t.Fatal(err)
	}
	if m := bookByPath(t, s, "同人/info.cbz").Meta; m.Title != "架空の本" || m.TitleSource != metadata.ComicInfo {
		t.Fatalf("comicinfo applied: %+v", m)
	}
}

// Databases from earlier builds gain the origin column; existing tags stay manual.
func TestMetaMigration(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE library_groups (id TEXT PRIMARY KEY, kind TEXT NOT NULL, name TEXT NOT NULL, UNIQUE(kind,name));
CREATE TABLE group_members (group_id TEXT NOT NULL, book_id TEXT NOT NULL, segment_id TEXT NOT NULL DEFAULT '', position INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(group_id,book_id,segment_id));
INSERT INTO library_groups VALUES ('g','tag','既存');
INSERT INTO group_members VALUES ('g','b','',1);`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		db, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var origin string
		if err := db.QueryRow(`SELECT origin FROM group_members WHERE group_id='g'`).Scan(&origin); err != nil || origin != "manual" {
			t.Fatal(origin, err)
		}
		db.Close()
	}
}

func TestPlaybackMetadataAndTags(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db, err := Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	root := filepath.Join(dir, "秘密の親フォルダー")
	folder := filepath.Join(root, "非公開の分類", "[架空サークル (山田花子)] 朗読集 [ASMR]")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "1.mp3"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	layouts, _ := metadata.ParseLayouts("tag/title")
	s := &Store{DB: db, Root: t.TempDir(), Layouts: layouts, Extra: []config.Mount{{ID: "voice", Name: "秘密の置き場", Path: root, Kind: "audio"}}}
	if err := s.ConfigureMounts(); err != nil {
		t.Fatal(err)
	}
	if err := s.Register(ctx, "voice", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ScanRoots(ctx, "voice", quiet, nil, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RefreshMetadata(ctx); err != nil {
		t.Fatal(err)
	}
	works, err := s.Playback(ctx, "")
	if err != nil || len(works) != 1 {
		t.Fatal(works, err)
	}
	w := works[0]
	if w.Meta.Title != "朗読集" || !slices.Equal(names(w.Meta.Authors), []string{"山田花子:folder"}) || !slices.Equal(names(w.Meta.Circles), []string{"架空サークル:folder"}) {
		t.Fatalf("playback meta: %+v", w.Meta)
	}
	raw, _ := json.Marshal(w)
	people, _ := s.People(ctx, "author", "")
	rawPeople, _ := json.Marshal(people)
	for _, secret := range []string{"秘密", "非公開", filepath.ToSlash(dir)} {
		if strings.Contains(string(raw)+string(rawPeople), secret) {
			t.Fatalf("leaked %q: %s %s", secret, raw, rawPeople)
		}
	}
	// Parent folders never become tags of audio works, even with a tag layout.
	tags := tagsOf(t, s, w.ID)
	if !tags["ASMR"] || len(tags) != 1 {
		t.Fatalf("playback tags: %v", tags)
	}
	// Audio works take manual tags too; collections stay manga only.
	tag, err := s.SaveGroup(ctx, Group{Kind: "tag", Name: "手動タグ"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditMember(ctx, tag.ID, MemberEdit{Action: "add", BookID: w.ID}); err != nil {
		t.Fatal(err)
	}
	if tags := tagsOf(t, s, w.ID); tags["手動タグ"] || len(tags) != 2 {
		t.Fatalf("manual playback tag: %v", tags)
	}
	col, _ := s.SaveGroup(ctx, Group{Kind: "collection", Name: "棚"})
	if err := s.EditMember(ctx, col.ID, MemberEdit{Action: "add", BookID: w.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatal("collection accepted an audio work", err)
	}
	title := "直した朗読集"
	if m, err := s.EditMetadata(ctx, w.ID, MetaEdit{Title: &title}); err != nil || m.Title != title {
		t.Fatal(m, err)
	}
}
