package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// previousVersion is testdata/previous-version.json: the version people come
// from when they update, and the one they would go back to. Change the commit
// when a new version is in use.
type previousVersion struct {
	Commit string `json:"commit"`
	// BackupRequired says why going back needs the database saved before the
	// update. Empty: the earlier version can open the database of this one.
	BackupRequired string `json:"backupRequired"`
	// Differences are the known ones by step, exactly. Any other fails the
	// test, and so does one that no longer happens.
	Differences map[string]difference `json:"differences"`
}

type difference struct {
	Why  string   `json:"why"`
	Rows []string `json:"rows"`
}

// decisions are what people decided, what waits for them, and what cannot be
// had again once lost. A version may recompute everything else. Add what a new
// version lets people decide.
var decisions = []struct{ name, tables, query string }{
	{"手で付けたタグとコレクション", "group_members", `SELECT m.group_id,m.book_id,m.segment_id,m.position FROM group_members m WHERE m.origin='manual'`},
	{"コレクションと、人が使ったタグの名前", "library_groups", `SELECT id,kind,tag_kind,name FROM library_groups WHERE kind='collection'
 OR id IN (SELECT group_id FROM group_members WHERE origin='manual') OR id IN (SELECT group_id FROM tag_aliases)`},
	// Recomputing may mark an accepted tag as automatic; it stays on the work.
	{"採用したタグ", "group_members", `SELECT m.group_id,m.book_id,m.segment_id FROM group_members m WHERE EXISTS(SELECT 1 FROM suggestions s
 WHERE s.target=m.book_id AND s.segment_id=m.segment_id AND s.source='decision' AND s.state='accepted' AND json_extract(s.value,'$.groupId')=m.group_id)`},
	{"保留", "tag_field_review", `SELECT r.reason,g.tag_kind AS kind,r.role,g.name,m.origin,r.book_id,r.segment_id FROM tag_field_review r JOIN group_members m USING(group_id,book_id,segment_id) JOIN library_groups g ON g.id=r.group_id`},
	{"公開をやめた階層の保留", "withdrawn_tag_review", `SELECT reason,role,group_id,book_id,name FROM withdrawn_tag_review`},
	{"外したタグ", "tag_suppressions", `SELECT work_id,group_id FROM tag_suppressions`},
	{"以前の形で外したタグ", "auto_tag_suppressions", `SELECT work_id,name FROM auto_tag_suppressions`},
	{"消したタグ", "deleted_tags", `SELECT tag_kind,name FROM deleted_tags`},
	{"別名", "tag_aliases", `SELECT group_id,tag_kind,alias FROM tag_aliases`},
	{"タグの関係", "tag_links", `SELECT character_id,original_id FROM tag_links WHERE origin='manual'`},
	{"確かめたキャラクター", "character_confirmed", `SELECT character_id FROM character_confirmed`},
	{"候補の採用と非表示", "suggestions", `SELECT kind,target,segment_id,value,value_key,state,decided_at FROM suggestions WHERE source='decision'`},
	// identity follows the automatic values.
	{"作品情報の候補", "metadata_proposals", `SELECT id,work_id,field,value,url,reason,source,observed_at,status,created_at,decided_at,detached_group FROM metadata_proposals`},
	{"採用した作品情報", "metadata_publication work_facets work_fanza", `SELECT work_id,role,name FROM metadata_publication
 UNION ALL SELECT p.work_id,p.field,p.value FROM metadata_proposals p WHERE p.status='accepted' AND (EXISTS(SELECT 1 FROM work_facets f WHERE f.work_id=p.work_id AND f.role=p.field AND f.name=p.value)
 OR EXISTS(SELECT 1 FROM work_fanza f WHERE f.work_id=p.work_id AND p.field='fanza' AND f.number=p.value))`},
	{"手直しした題名", "work_meta", `SELECT work_id,manual_title FROM work_meta WHERE manual_title IS NOT NULL`},
	{"手直しした欄", "work_meta", `SELECT work_id,manual_authors,manual_circles FROM work_meta WHERE manual_authors OR manual_circles`},
	{"手直しした作者とサークル", "work_people", `SELECT work_id,role,name,position FROM work_people WHERE manual=1`},
	{"棚", "shelves", `SELECT id,name,position,filter,tag_id,tag_name FROM shelves`},
	{"隠した本", "hidden_books", `SELECT book_id,batch,hidden_at FROM hidden_books`},
	{"削除した本", "trash_items", `SELECT number,marker,book_id,rel_path,title,series_title,size,batch,state,reason,moved_at FROM trash_items`},
	{"進捗", "progress", `SELECT book_id,page,completed,updated_at FROM progress`},
	{"再生の位置", "playback_position", `SELECT work,track,seconds,revision FROM playback_position`},
	{"本の設定", "book_settings", `SELECT book_id,shift,single_pages,landscape_mode,portrait_mode FROM book_settings`},
	{"章", "segments", `SELECT id,book_id,title,start_page,end_page,created_at,updated_at FROM segments`},
	{"出典", "work_sources", `SELECT id,work_id,url FROM work_sources`},
	{"作品の紐付け", "work_links", `SELECT a,b FROM work_links`},
	{"読書の記録", "reading_sessions", `SELECT owner,book,touched FROM reading_sessions`},
	{"読んだページ", "reading_pages", `SELECT owner,book,page FROM reading_pages`},
	{"参照頻度", "reading_frequency", `SELECT owner,field,value,opens,pages,recent,updated FROM reading_frequency`},
	{"本", "books", `SELECT id,series_id,root,rel_path,title,size,mtime_ns,page_count FROM books`},
	{"ページ", "pages", `SELECT book_id,idx,name,width,height FROM pages`},
	{"ページが新しい順の本", "book_page_order", `SELECT book_id FROM book_page_order`},
	{"移した本", "adopted_books", `SELECT book,root,rel FROM adopted_books`},
	{"置き場", "mounts", `SELECT id,configured,enabled FROM mounts`},
	{"消したページ", "page_trash", `SELECT seq,book,token,before_hash,after_hash,first_idx,last_idx,snapshot,edited FROM page_trash`},
	{"消したページの退避先", "page_backup", `SELECT token,directory_id,file_id,unlinking FROM page_backup`},
	{"ページの版", "page_revisions", `SELECT book,revision FROM page_revisions`},
	{"取り込んだ値", "imported_fields", `SELECT source,work_id,role,name,field,held,run,position,admitted FROM imported_fields`},
	{"動画の情報の採用", "video_info", `SELECT id,work_id,digest,mark,payload,state,before,known_before,replaced_id,decided,decided_at FROM video_info`},
	{"確かめた動画", "video_works", `SELECT work_id,known,trial FROM video_works WHERE known<>'' OR trial<>''`},
	{"動画の情報の試しと停止", "meta_state", `SELECT key,value FROM meta_state WHERE key IN ('video_info_scope','video_info_stop')`},
	{"取り込みで外した名前", "import_exclusions", `SELECT source,role,name,added FROM import_exclusions`},
}

// notCompared are the tables that hold nothing of the above, with their
// columns: read from the files or computed, work in progress, one server's
// undo. A table that is in neither list fails the test, and so does a column
// that is not listed, so that a new one is not forgotten.
var notCompared = map[string]string{
	"series":                   "id root rel_path title",
	"tag_kinds":                "id label weight position",
	"playback":                 "id root folder title tracks",
	"playback_probe":           "root rel_path size mtime_ns",
	"media_kinds":              "root kind",
	"unavailable_roots":        "root",
	"mount_identity":           "id identity",
	"work_tag_moves":           "work_id role name source added",
	"superseded_tag_fields":    "work_id role name",
	"publisher_review":         "work_id name",
	"book_publishers":          "name work_id",
	"metadata_review_versions": "work_id revision",
	"meta_state":               "key value",
	"page_empty":               "book version done",
	"page_discard":             "token book digest directory_id",
	"page_swap":                "book witness old_id new_id committed",
	"pending_publications":     "root directory_id file_id part target",
	"left_pages":               "book_id names", // see TestVersionsKeepPageOrder
	"bulk_watch":               "token group_id book_id changed by_edit",
}

// notAgain are the kinds that decideAgain has no example of: those that only
// recomputing, scans, earlier versions, an import, a command or the setup make.
var notAgain = strings.Fields("保留 公開をやめた階層の保留 以前の形で外したタグ 移した本 ページが新しい順の本 置き場 取り込んだ値 取り込みで外した名前 削除した本 動画の情報の採用 確かめた動画 動画の情報の試しと停止")

// added are the compared columns that an earlier version may not have, with
// what stands for them there: what this version shows then. An example of
// another value must be decided, or losing it would not show.
var added = map[string]string{"landscape_mode": "'auto'", "portrait_mode": "'auto'"}

// columns sorts those of the compared tables: compared, and not. One that is
// in neither fails the test, so that a new one is not forgotten.
var columns = map[string]struct{ compared, not string }{
	"adopted_books":         {"book rel root", ""},
	"auto_tag_suppressions": {"name work_id", ""},
	"book_settings":         {"book_id landscape_mode portrait_mode shift single_pages", ""},
	"book_page_order":       {"book_id", ""},
	"books":                 {"id mtime_ns page_count rel_path root series_id size title", ""},
	"character_confirmed":   {"character_id", ""},
	"deleted_tags":          {"name tag_kind", ""},
	"group_members":         {"book_id group_id origin position segment_id", ""},
	"hidden_books":          {"batch book_id hidden_at", ""},
	"import_exclusions":     {"added name role source", ""},
	"imported_fields":       {"admitted field held name position role run source work_id", ""},
	"library_groups":        {"id kind name tag_kind", ""},
	"metadata_proposals":    {"created_at decided_at detached_group field id observed_at reason source status url value work_id", "comparison identity"},
	"metadata_publication":  {"name role work_id", ""},
	"mounts":                {"configured enabled id", ""},
	"page_backup":           {"directory_id file_id token unlinking", ""},
	"page_revisions":        {"book revision", ""},
	"page_trash":            {"after_hash before_hash book edited first_idx last_idx seq snapshot token", ""},
	"pages":                 {"book_id height idx name width", ""},
	"playback_position":     {"revision seconds track work", ""},
	"progress":              {"book_id completed page updated_at", ""},
	"reading_frequency":     {"field opens owner pages recent updated value", ""},
	"reading_pages":         {"book owner page", ""},
	"reading_sessions":      {"book owner touched", ""},
	"segments":              {"book_id created_at end_page id start_page title updated_at", ""},
	"shelves":               {"filter id name position tag_id tag_name", ""},
	"suggestions":           {"decided_at kind segment_id source state target value value_key", "confidence created_at id reason source_version"},
	"tag_aliases":           {"alias group_id tag_kind", ""},
	"tag_field_review":      {"book_id group_id reason role segment_id", ""},
	"tag_links":             {"character_id origin original_id", ""},
	"tag_suppressions":      {"group_id work_id", ""},
	"trash_items":           {"batch book_id marker moved_at number reason rel_path series_title size state title", "checked_at"},
	"video_info":            {"before decided decided_at digest id known_before mark payload replaced_id state work_id", ""},
	"video_works":           {"known trial work_id", "current mark"},
	"withdrawn_tag_review":  {"book_id group_id name reason role", ""},
	"work_facets":           {"name role work_id", "position"},
	"work_fanza":            {"number work_id", "migrated"},
	"work_links":            {"a b", ""},
	"work_meta":             {"manual_authors manual_circles manual_title work_id", "auto_title auto_title_source comic_stamp comicinfo kind version"},
	"work_people":           {"manual name position role work_id", "source"},
	"work_sources":          {"id url work_id", ""},
}

// held lists the reasons to hold a tag for every kind that can have them, with
// what makes the earlier version hold it: a stored ComicInfo.xml extract naming
// the tag, or something else set up below. NAME stands for the tag. archive is
// the ComicInfo.xml of the book, which is read again after the update.
var held = []hold{
	{kind: "content", reason: "no_evidence", extract: `{}`, archive: "<Writer>作者 (NAME)</Writer>"}, // see newlyRead
	{kind: "content", reason: "missing_meta"},                                                      // the book is gone
	{kind: "content", reason: "invalid_cache", extract: `[]`},
	{kind: "content", reason: "multiple_roles", extract: `{"authors":["NAME"],"circles":["NAME"],"publisherFields":true}`},
	{kind: "content", reason: "legacy_publisher_or_label", extract: `{"publishers":["NAME"]}`},
	{kind: "content", reason: "legacy_team_or_publisher", extract: `{"circles":["NAME"]}`},
	{kind: "content", reason: "series_conflict", extract: `{"series":"NAME"}`},
	{kind: "content", reason: "manual_override", extract: `{"authors":["NAME"]}`},
	{kind: "content", reason: "tags_or_genre", extract: `{"tags":["NAME"]}`},
	{kind: "content", reason: "character_homonym", extract: `{"characters":["NAME"],"separateGenres":true}`},
	{kind: "content", reason: "ambiguous_original", extract: `{"originals":["NAME"]}`},
	{kind: "content", reason: "title_or_series", extract: `{"title":"NAME","originals":["NAME"]}`},
	{kind: "content", reason: "alias", extract: `{}`},
	{kind: "content", reason: "accepted", extract: `{}`},
	// The one reason that follows the archive, so that has it too.
	{kind: "content", reason: "content_conflict", extract: `{"authors":["NAME"],"tags":["NAME"],"publisherFields":true,"separateLabels":true,"separateGenres":true}`, archive: "<Writer>NAME</Writer><Tags>NAME</Tags>"},

	{kind: "character", reason: "no_evidence", extract: `{}`},
	{kind: "character", reason: "missing_meta"},
	{kind: "character", reason: "invalid_cache", extract: `[]`},
	{kind: "character", reason: "multiple_roles", extract: `{"authors":["NAME"],"characters":["NAME"]}`},
	{kind: "character", reason: "alias", extract: `{}`},
	{kind: "character", reason: "accepted", extract: `{}`},
	{kind: "character", reason: "content_conflict", extract: `{"characters":["NAME"],"tags":["NAME"],"separateGenres":true}`, archive: "<Characters>NAME</Characters><Tags>NAME</Tags>"},

	{kind: "original", reason: "no_evidence", extract: `{}`},
	{kind: "original", reason: "missing_meta"},
	{kind: "original", reason: "invalid_cache", extract: `[]`},
	{kind: "original", reason: "multiple_roles", extract: `{"authors":["NAME"],"originals":["NAME"]}`},
	{kind: "original", reason: "ambiguous_original", extract: `{"originals":["NAME"]}`},
	{kind: "original", reason: "title_or_series", extract: `{"title":"NAME","originals":["NAME"]}`},
	{kind: "original", reason: "alias", extract: `{}`},
	{kind: "original", reason: "accepted", extract: `{}`},
	{kind: "original", reason: "content_conflict", extract: `{"originals":["NAME"],"tags":["NAME"],"separateGenres":true}`, archive: "<Parody>NAME</Parody><Tags>NAME</Tags>"},
}

type hold struct{ kind, reason, extract, archive string }

// newlyRead is read once the content tag is held for no_evidence. Versions
// differ in what they take from it: only later ones split off the circle.
const newlyRead = `{"authors":["作者 (NAME)"],"publisherFields":true}`

func (h hold) name() string {
	if h.reason == "ambiguous_original" { // only digits
		return map[string]string{"content": "2020", "original": "2021"}[h.kind]
	}
	return "保留 " + h.kind + " " + h.reason
}
func (h hold) group() string  { return "held-" + h.kind + "-" + h.reason }
func (h hold) folder() string { return "本 " + h.kind + " " + h.reason }
func (h hold) path() string   { return h.folder() + "/巻.cbz" }
func (h hold) book() string   { return library.ID("book", "library", h.path()) }

// fill puts the names of the tag into an extract or an archive.
func (h hold) fill(s string) string { return strings.ReplaceAll(s, "NAME", h.name()) }

type decided map[string][]string

func readDecisions(t *testing.T, path string) decided {
	t.Helper()
	db := openRaw(t, path)
	defer db.Close()
	var check string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&check); err != nil || check != "ok" {
		t.Fatal("integrity_check:", check, err)
	}
	var broken int
	if err := db.QueryRow("SELECT COUNT(*) FROM pragma_foreign_key_check").Scan(&broken); err != nil || broken != 0 {
		t.Fatal("foreign_key_check:", broken, err)
	}
	known, read := slices.Collect(maps.Keys(notCompared)), map[string]string{}
	for _, d := range decisions {
		for _, table := range strings.Fields(d.tables) {
			known = append(known, table)
			read[table] += d.query
		}
	}
	var tables string
	if err := db.QueryRow("SELECT group_concat(name,' ') FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%'").Scan(&tables); err != nil {
		t.Fatal(err)
	}
	present := strings.Fields(tables)
	for _, table := range present {
		if !slices.Contains(known, table) {
			t.Errorf("the table %s is new: say in decisions or notCompared whether it holds what people decided", table)
		}
	}
	has := map[string]bool{}
	for _, table := range present {
		var names string
		if err := db.QueryRow("SELECT group_concat(name,' ') FROM pragma_table_xinfo(?)", table).Scan(&names); err != nil {
			t.Fatal(err)
		}
		if listed, ok := notCompared[table]; ok {
			for _, name := range strings.Fields(names) {
				if !slices.Contains(strings.Fields(listed), name) {
					t.Errorf("the column %s.%s is new: if people decide it, move the table to decisions and columns; if not, add it to notCompared", table, name)
				}
			}
			continue
		}
		for _, name := range strings.Fields(names) {
			has[name] = true
			if !slices.Contains(strings.Fields(columns[table].compared+" "+columns[table].not), name) {
				t.Errorf("the column %s.%s is new: say in columns whether it holds what people decided", table, name)
			}
		}
		for _, name := range strings.Fields(columns[table].compared) {
			if !regexp.MustCompile(`\b` + name + `\b`).MatchString(read[table]) {
				t.Errorf("no query in decisions reads %s.%s", table, name)
			}
			if added[name] == "" && !slices.Contains(strings.Fields(names), name) {
				t.Fatalf("this version does not have the column %s.%s: say in added what stands for it there, and decide another value in decideAgain", table, name)
			}
		}
	}
	out := decided{}
	for _, d := range decisions {
		if slices.ContainsFunc(strings.Fields(d.tables), func(table string) bool { return !slices.Contains(present, table) }) {
			continue // not in this version yet
		}
		query := d.query
		for name, value := range added {
			if !has[name] {
				query = strings.ReplaceAll(query, name, value+" AS "+name)
			}
		}
		rows, err := db.Query(query)
		if err != nil {
			t.Fatal(d.name, err)
		}
		cols, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			values := make([]sql.NullString, len(cols))
			into := make([]any, len(cols))
			for i := range values {
				into[i] = &values[i]
			}
			if err := rows.Scan(into...); err != nil {
				t.Fatal(d.name, err)
			}
			row := make([]string, len(cols))
			for i, v := range values {
				row[i] = cols[i] + "=" + v.String
			}
			out[d.name] = append(out[d.name], strings.Join(row, " "))
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			t.Fatal(d.name, err)
		}
		slices.Sort(out[d.name])
	}
	return out
}

// changes compares two states, each row that went or came on a line.
func changes(before, after decided) []string {
	var out []string
	for _, d := range decisions {
		for _, row := range before[d.name] {
			if !slices.Contains(after[d.name], row) {
				out = append(out, "- "+d.name+": "+row)
			}
		}
		for _, row := range after[d.name] {
			if !slices.Contains(before[d.name], row) {
				out = append(out, "+ "+d.name+": "+row)
			}
		}
	}
	return out
}

func openRaw(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	return db
}

// buildPrevious builds the server of an earlier commit of this repository. If go
// test reaches its time limit, one that runs stays behind: see endWithParent.
func buildPrevious(t *testing.T, commit string) string {
	t.Helper()
	dir := t.TempDir()
	command := func(where, name string, args ...string) []byte {
		t.Helper()
		c := exec.CommandContext(t.Context(), name, args...) //nolint:gosec // fixed commands; the commit comes from testdata
		c.Dir = where
		var errs bytes.Buffer
		c.Stderr = &errs
		out, err := c.Output()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s\nThe commit must be in this clone: git fetch --unshallow", name, args, err, errs.String())
		}
		return out
	}
	files := tar.NewReader(bytes.NewReader(command(filepath.Join("..", "..", ".."), "git", "archive", "--format=tar", commit, "server")))
	for {
		h, err := files.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		if !filepath.IsLocal(h.Name) {
			t.Fatal("not a path of the repository:", h.Name)
		}
		raw, err := io.ReadAll(files)
		if err != nil {
			t.Fatal(err)
		}
		to := filepath.Join(dir, filepath.FromSlash(h.Name))
		if err := errors.Join(os.MkdirAll(filepath.Dir(to), 0o700), os.WriteFile(to, raw, 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(dir, "previous.exe")
	command(filepath.Join(dir, "server"), "go", "build", "-tags", "nodynamic", "-o", bin, "./cmd/media-mix-viewer")
	return bin
}

// running is a started server. Its log says when it has finished something.
type running struct {
	t     *testing.T
	c     *exec.Cmd
	addr  string
	token string
	lines chan string
	log   strings.Builder
	// fails marks the one error the test brings about. It may be logged at any
	// time, as the work in the background does not wait for anything.
	fails string
}

// broken tells an error that the test did not ask for.
func (s *running) broken(line string) bool {
	return strings.Contains(line, "level=ERROR") && (s.fails == "" || !strings.Contains(line, s.fails))
}

func startServer(t *testing.T, program string, env ...string) *running {
	t.Helper()
	s := launch(t, program, env...)
	s.wait("msg=listening")
	// Logged after the metadata refresh that follows the scan.
	s.wait(`msg="scan finished"`)
	return s
}

// launch does not wait until the server is ready.
func launch(t *testing.T, program string, env ...string) *running {
	t.Helper()
	s := &running{t: t, addr: freeAddr(t), token: bootAdmin, lines: make(chan string, 1000)}
	s.c = exec.CommandContext(t.Context(), program) //nolint:gosec // built above, or the test binary itself
	s.c.Env = append(append(os.Environ(), "MMV_TEST_SERVE=1", "MMV_LISTEN="+s.addr), env...)
	out, err := s.c.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	s.c.Stdout = s.c.Stderr
	endWithParent(t, s.c)
	if err := s.c.Start(); err != nil {
		t.Fatal(err)
	}
	// The context only tells it to end. A test that fails here may be the last one,
	// and this process would be gone before that happens.
	t.Cleanup(func() { _ = s.c.Process.Kill(); _ = s.c.Wait() })
	go func() {
		defer close(s.lines)
		for in := bufio.NewScanner(out); in.Scan(); {
			s.lines <- in.Text()
		}
	}()
	return s
}

// wait returns once the log has the mark. No fixed delay: only a server that
// hangs reaches the limit.
func (s *running) wait(mark string) {
	s.t.Helper()
	if strings.Contains(s.log.String(), mark) {
		return
	}
	limit := time.After(patience)
	for {
		select {
		case line, ok := <-s.lines:
			if !ok {
				err := s.c.Wait()
				s.t.Fatalf("the server ended (%v) before %q\n%s", err, mark, s.log.String())
			}
			s.log.WriteString(line + "\n")
			if s.broken(line) {
				s.t.Fatal(s.log.String())
			}
			if strings.Contains(line, mark) {
				return
			}
		case <-limit:
			_ = s.c.Process.Kill()
			s.t.Fatalf("no %q in the log\n%s", mark, s.log.String())
		}
	}
}

func (s *running) stop() {
	s.t.Helper()
	s.end(false)
}

func (s *running) end(kill bool) {
	s.t.Helper()
	if kill {
		_ = s.c.Process.Kill()
	} else if s.c.Process.Signal(syscall.SIGTERM) != nil { // Windows has no such signal
		_ = s.c.Process.Kill()
	}
	limit := time.After(patience)
	for open := true; open; {
		var line string
		select {
		case line, open = <-s.lines:
			if open {
				s.log.WriteString(line + "\n")
			}
			if s.broken(line) {
				s.t.Error(line)
			}
		case <-limit:
			s.t.Error("the server does not stop")
			_ = s.c.Process.Kill()
		}
	}
	_ = s.c.Wait()
}

// call sends a request and decodes the answer into a T.
func call[T any](s *running, method, path string, body any) T {
	s.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		s.t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(s.t.Context(), method, "http://"+s.addr+"/api/v1"+path, bytes.NewReader(raw))
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	answer, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode >= 300 {
		s.t.Fatal(method, path, res.Status, string(answer), err)
	}
	var out T
	if len(answer) > 0 {
		if err := json.Unmarshal(answer, &out); err != nil {
			s.t.Fatal(method, path, err)
		}
	}
	return out
}

type object = map[string]any

// decide makes every kind of decision through the API, as people do.
func decide(s *running) {
	s.t.Helper()
	do := func(method, path string, body any) { s.t.Helper(); call[any](s, method, path, body) }
	group := func(kind, tagKind, name string) string {
		s.t.Helper()
		in := object{"kind": kind, "name": name}
		if tagKind != "" {
			in["tagKind"] = tagKind
		}
		return call[struct{ ID string }](s, "POST", "/groups", in).ID
	}
	member := func(group, action, book, segment string) {
		s.t.Helper()
		do("PUT", "/groups/"+group+"/books", object{"action": action, "bookId": book, "segmentId": segment})
	}
	one, two, three := library.ID("book", "library", "本/1.cbz"), library.ID("book", "library", "本/2.cbz"), library.ID("book", "library", "本/3.cbz")
	voice := voiceOf(s)

	chapter := call[struct{ ID string }](s, "POST", "/books/"+one+"/segments", object{"title": "章", "startPage": 1, "endPage": 2}).ID
	tag, unused := group("tag", "content", "手のタグ"), group("tag", "content", "消すタグ")
	hero, origin := group("tag", "character", "手の人物"), group("tag", "original", "手の原作")
	member(tag, "add", one, "")
	member(tag, "add", three, chapterOf(s, three, 0))
	member(tag, "add", voice.ID, "")
	member(hero, "add", one, chapter)
	member(hero, "add", two, "")
	member(origin, "add", two, "")
	do("PUT", "/groups/"+tag+"/aliases", object{"aliases": []string{"手の別名"}})
	do("PUT", "/groups/"+hero+"/originals", object{"originals": []string{origin}})
	member(unused, "add", one, "")
	do("DELETE", "/groups/"+unused, nil)
	list := group("collection", "", "手の順")
	for _, b := range []string{one, two, three} {
		member(list, "add", b, "")
	}
	member(list, "up", three, "")
	group("collection", "", "空の順")

	// Renamed, merged, and moved to another kind.
	renamed, merged, moved := group("tag", "content", "改名前"), group("tag", "content", "まとめる前"), group("tag", "content", "種類を変えた")
	for _, g := range []string{renamed, merged, moved} {
		member(g, "add", two, "")
	}
	do("PUT", "/groups/"+renamed, object{"kind": "tag", "name": "改名後"})
	do("PUT", "/groups/"+moved, object{"kind": "tag", "tagKind": "character", "name": "種類を変えた"})
	do("POST", "/groups/"+merged+"/merge", object{"into": tag})

	// An automatic tag taken off, and candidates accepted and hidden.
	for _, g := range call[[]struct{ ID, Name string }](s, "GET", "/groups", nil) {
		if g.Name == "自動のタグ" {
			member(g.ID, "remove", two, "")
			// Taken off and accepted again: by a person now, though the archive has it too.
			member(g.ID, "remove", one, "")
			do("POST", "/admin/works/"+one+"/suggestions", object{"action": "accept", "items": []object{{"key": "g:" + g.ID}}})
		}
	}
	for action, name := range map[string]string{"accept": "採用", "hide": "非表示"} {
		do("POST", "/admin/works/"+three+"/suggestions", object{"action": action, "items": []object{{"key": "g:" + group("tag", "content", name)}}})
	}
	for _, h := range held {
		switch h.reason {
		case "accepted":
			do("POST", "/admin/works/"+h.book()+"/suggestions", object{"action": "accept", "items": []object{{"key": "g:" + group("tag", h.kind, h.name())}}})
		case "manual_override":
			do("PUT", "/admin/works/"+h.book()+"/metadata", object{"authors": []string{"別の作者"}})
		case "series_conflict":
			do("PUT", "/admin/works/"+library.ID("series", "library", h.folder())+"/metadata", object{"title": "手のシリーズ"})
		}
	}

	do("PUT", "/admin/works/"+one+"/metadata", object{"title": "手の題名", "authors": []string{"手の作者", "二人目"}, "circles": []string{"手のサークル"}})

	do("POST", "/shelves", object{"name": "棚", "filter": object{"target": "tag", "q": tag}})
	do("POST", "/shelves", object{"name": "次の棚", "filter": object{"author": []string{"手の作者"}}})
	do("PUT", "/books/"+one+"/progress", object{"page": 2, "completed": false})
	do("PUT", "/books/"+two+"/progress", object{"page": 4, "completed": true})
	do("PUT", "/books/"+two+"/settings", object{"shift": true, "singlePages": []int{2}})
	do("PUT", "/playback/"+voice.ID+"/position", object{"trackId": voice.Tracks[0].ID, "seconds": 12.5, "revision": positions[0], "base": ""})
	do("POST", "/admin/works/"+one+"/sources", object{"url": "https://example.org/item"})
	do("PUT", "/works/"+one+"/links/"+voice.ID, nil)

	propose(s, three, "候補")

	deletePage(s)
}

// deletePage moves the first page of a book to the trash.
func deletePage(s *running) {
	s.t.Helper()
	edited := library.ID("book", "page-edit", "編集/1.cbz")
	version := call[struct{ PageEdit struct{ Version string } }](s, "GET", "/books/"+edited, nil).PageEdit.Version
	call[any](s, "POST", "/admin/books/"+edited+"/pages", object{"action": "delete", "version": version, "first": 1, "last": 1})
}

// hideBook takes a book out of sight.
func hideBook(s *running, id string) {
	s.t.Helper()
	items := []object{{"kind": "book", "id": id}}
	revision := call[struct{ Revision string }](s, "POST", "/admin/hidden/preview", object{"items": items}).Revision
	call[any](s, "POST", "/admin/hidden", object{"items": items, "revision": revision})
}

// propose has some proposals accepted, one rejected, and one still waiting.
func propose(s *running, book, value string) {
	s.t.Helper()
	do := func(method, path string, body any) { s.t.Helper(); call[any](s, method, path, body) }
	type review struct {
		Version string
		Items   []struct{ ID, Field string }
	}
	proposals := "/admin/works/" + book + "/metadata-proposals"
	r := call[review](s, "GET", proposals, nil)
	fields := []string{"author", "circle", "genre", "character", "publisher"}
	grant := call[struct{ Token string }](s, "POST", "/works/"+book+"/metadata-grant", object{"terms": []string{value}, "fields": fields, "version": r.Version})
	s.token = grant.Token
	for _, f := range fields {
		do("POST", "/works/"+book+"/metadata-agent", object{"field": f, "value": value, "url": "https://example.org/item", "reason": "Example", "observedAt": time.Now().UTC().Format(time.RFC3339), "version": r.Version})
	}
	s.token = bootAdmin
	for f, action := range map[string]string{"author": "accept", "character": "accept", "publisher": "accept", "circle": "reject"} {
		r = call[review](s, "GET", proposals, nil)
		i := slices.IndexFunc(r.Items, func(p struct{ ID, Field string }) bool { return p.Field == f })
		if i < 0 {
			s.t.Fatal("no proposal for", f, r)
		}
		do("POST", proposals+"/"+r.Items[i].ID+"/"+action, object{"version": r.Version})
	}
}

// decideAgain is what people decide later, while they are on one of the
// versions: label tells which.
func decideAgain(s *running, label string) {
	s.t.Helper()
	do := func(method, path string, body any) { s.t.Helper(); call[any](s, method, path, body) }
	one, two, three := library.ID("book", "library", "本/1.cbz"), library.ID("book", "library", "本/2.cbz"), library.ID("book", "library", "本/3.cbz")
	groups := map[string]string{}
	for _, g := range [][3]string{{"tag", "content", "タグ"}, {"tag", "character", "人物"}, {"tag", "original", "原作"}, {"tag", "content", "消すタグ"}, {"collection", "", "順"}} {
		in := object{"kind": g[0], "name": label + "の" + g[2]}
		if g[1] != "" {
			in["tagKind"] = g[1]
		}
		id := call[struct{ ID string }](s, "POST", "/groups", in).ID
		groups[g[2]] = id
		do("PUT", "/groups/"+id+"/books", object{"action": "add", "bookId": one})
		do("PUT", "/groups/"+id+"/books", object{"action": "add", "bookId": three})
	}
	do("PUT", "/groups/"+groups["タグ"]+"/books", object{"action": "add", "bookId": two, "segmentId": chapterOf(s, two, map[bool]int{true: 0, false: 2}[label == onCurrent])})
	do("PUT", "/groups/"+groups["タグ"]+"/aliases", object{"aliases": []string{label + "の別名"}})
	do("PUT", "/groups/"+groups["人物"]+"/originals", object{"originals": []string{groups["原作"]}})
	do("DELETE", "/groups/"+groups["消すタグ"], nil)
	do("PUT", "/groups/"+groups["順"]+"/books", object{"action": "up", "bookId": three})
	accepted := call[struct{ ID string }](s, "POST", "/groups", object{"kind": "tag", "name": label + "の採用"}).ID
	do("POST", "/admin/works/"+two+"/suggestions", object{"action": "accept", "items": []object{{"key": "g:" + accepted}}})

	// Decide on a tag that is held, as people are asked to.
	i := slices.IndexFunc(held, func(h hold) bool { return h.reason == "alias" && (h.kind == "character") == (label == onCurrent) })
	do("PUT", "/groups/"+held[i].group()+"/books", object{"action": "remove", "bookId": held[i].book()})

	do("PUT", "/books/"+one+"/progress", object{"page": 3, "completed": label == onCurrent})
	title := object{"title": label + "の題名"}
	if label == onCurrent {
		title["authors"], title["circles"] = []string{label + "の作者"}, []string{label + "のサークル"}
	}
	do("PUT", "/admin/works/"+two+"/metadata", title)
	do("POST", "/shelves", object{"name": label + "の棚", "filter": object{"author": []string{"手の作者"}}})
	do("POST", "/admin/works/"+two+"/sources", object{"url": "https://example.org/" + map[bool]string{true: "current", false: "earlier"}[label == onCurrent]})
	do("PUT", "/works/"+two+"/links/"+map[bool]string{true: one, false: three}[label == onCurrent], nil)
	propose(s, library.ID("book", "library", "候補/"+label+".cbz"), label+"の候補")
	if label == onCurrent { // what only this version lets people decide
		do("PUT", "/books/"+two+"/settings", object{"landscapeMode": "single", "portraitMode": "double"})
		do("PUT", "/books/"+three+"/settings", object{"landscapeMode": "double", "portraitMode": "single"})
		do("PUT", "/books/"+three+"/progress", object{"page": 1, "completed": false}) // not read yet: the times are in seconds
		deletePage(s)
		hideBook(s, library.ID("book", "library", "階層のタグ/題/1.cbz"))
		voice := voiceOf(s)
		do("PUT", "/playback/"+voice.ID+"/position", object{"trackId": voice.Tracks[0].ID, "seconds": 20, "revision": positions[1], "base": positions[0]})
	} else { // it does not know those, and must leave them
		do("PUT", "/books/"+two+"/settings", object{"shift": false, "singlePages": []int{1}})
	}
}

// replaced are the rows that decideAgain changes, by where they start: one
// that starts the same must come instead. The rows of gone need no other.
func replaced(label string) (changed, gone []string) {
	one, two, edited := library.ID("book", "library", "本/1.cbz"), library.ID("book", "library", "本/2.cbz"), library.ID("book", "page-edit", "編集/1.cbz")
	changed = []string{"進捗: book_id=" + one + " ", "本の設定: book_id=" + two + " ", "読書の記録: .* book=" + one + " ", "参照頻度: .* opens="}
	if label == onCurrent {
		changed = append(changed, "再生の位置: work=.* track=", "本: id="+edited+" ", "ページの版: book="+edited+" ")
		gone = []string{"保留: reason=alias kind=character ", "ページ: book_id=" + edited + " "}
	} else {
		changed = append(changed, "手直しした題名: work_id="+two+" ")
		gone = []string{"保留: reason=alias kind=content "}
	}
	return changed, gone
}

// The labels for decideAgain.
const (
	onCurrent = "今の版で"
	onEarlier = "戻してから"
)

// positions are the revisions of where the voice was left.
var positions = []string{strings.Repeat("a", 32) + ":000000000001", strings.Repeat("a", 32) + ":000000000002"}

type voiceWork struct {
	ID     string
	Tracks []struct{ ID string }
}

func voiceOf(s *running) voiceWork {
	s.t.Helper()
	return call[[]voiceWork](s, "GET", "/playback", nil)[0]
}

func chapterOf(s *running, book string, first int) string {
	s.t.Helper()
	return call[struct{ ID string }](s, "POST", "/books/"+book+"/segments", object{"title": "話", "startPage": first, "endPage": first + 1}).ID
}

// collected leaves the automatic side as earlier collections did, which the
// API cannot: automatic tags and the extracts they are judged by.
func collected(t *testing.T, path string) {
	t.Helper()
	db := openRaw(t, path)
	defer db.Close()
	run := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(q, err)
		}
	}
	for _, h := range held {
		// Nothing left from the scan, which the version may have judged already.
		run(`DELETE FROM work_people WHERE manual=0 AND work_id=?`, h.book())
		run(`DELETE FROM work_facets WHERE work_id=?`, h.book())
		run(`DELETE FROM group_members WHERE origin='auto' AND book_id=?`, h.book())
		run(`INSERT INTO library_groups(id,kind,name,tag_kind) SELECT ?1,'tag',?2,?3 WHERE NOT EXISTS(SELECT 1 FROM library_groups WHERE name=?2 AND tag_kind=?3)`, h.group(), h.name(), h.kind)
		run(`INSERT INTO group_members(group_id,book_id,origin) SELECT id,?,'auto' FROM library_groups WHERE name=? AND tag_kind=?
 ON CONFLICT DO UPDATE SET origin='auto'`, h.book(), h.name(), h.kind)
		run(`UPDATE work_meta SET comicinfo=?,version='' WHERE work_id=?`, h.fill(h.extract), h.book())
		if h.reason == "alias" {
			run(`INSERT INTO tag_aliases(group_id,tag_kind,alias) VALUES (?,?,?)`, h.group(), h.kind, "別名 "+h.kind)
		}
	}
	run(`INSERT INTO auto_tag_suppressions(work_id,name) VALUES (?,'以前に外した名前')`, library.ID("book", "library", "本/1.cbz"))
}

// place is a database directory that versions take turns in.
type place struct {
	t   *testing.T
	dir string
	env []string
}

func (p place) in(t *testing.T) place { p.t = t; return p }
func (p place) path() string          { return filepath.Join(p.dir, "s.db") }

func (p place) start(program string, more ...string) *running {
	p.t.Helper()
	return startServer(p.t, program, slices.Concat(p.env, []string{"MMV_DB_PATH=" + p.path()}, more)...)
}

// twice starts a version two times: some changes only show at the second
// start, from what the first computed.
func (p place) twice(program string) decided {
	p.t.Helper()
	p.start(program).stop()
	p.start(program).stop()
	return p.decisions()
}

func (p place) decisions() decided {
	p.t.Helper()
	return readDecisions(p.t, p.path())
}

// decideAgain has people decide on a version, which may take nothing else.
func (p place) decideAgain(program, label string) (before, after decided) {
	p.t.Helper()
	before = p.decisions()
	s := p.start(program)
	decideAgain(s, label)
	s.stop()
	after = p.decisions()
	diff := changes(before, after)
	changed, gone := replaced(label)
	for _, row := range diff {
		row, lost := strings.CutPrefix(row, "- ")
		if !lost || slices.ContainsFunc(gone, func(start string) bool { return regexp.MustCompile("^" + start).MatchString(row) }) {
			continue
		}
		if !slices.ContainsFunc(changed, func(start string) bool {
			key := regexp.MustCompile("^" + start).FindString(row)
			return key != "" && slices.ContainsFunc(diff, func(other string) bool { return strings.HasPrefix(other, "+ "+key) })
		}) {
			p.t.Errorf("%s: deciding something else took this away (or say in replaced that it should): %s", label, row)
		}
	}
	return before, after
}

func (p place) edit(query string, args ...any) {
	p.t.Helper()
	db := openRaw(p.t, p.path())
	_, err := db.Exec(query, args...)
	if err := errors.Join(err, db.Close()); err != nil {
		p.t.Fatal(err)
	}
}

func (p place) copyTo(dir string) place {
	p.t.Helper()
	if err := os.CopyFS(dir, os.DirFS(p.dir)); err != nil {
		p.t.Fatal(err)
	}
	p.dir = dir
	return p
}

// What people decided must survive an update, and going back to the earlier
// version too, unless previous-version.json says that needs the saved database.
func TestVersionsKeepDecisions(t *testing.T) {
	if os.Getenv("MMV_TEST_VERSIONS") == "" {
		t.Skip("builds an earlier version: set MMV_TEST_VERSIONS=1")
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "previous-version.json"))
	if err != nil {
		t.Fatal(err)
	}
	var previous previousVersion
	if err := json.Unmarshal(raw, &previous); err != nil || previous.Commit == "" {
		t.Fatal(previous, err)
	}
	earlier, current := buildPrevious(t, previous.Commit), os.Args[0]

	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	in := func(parts ...string) string { return filepath.Join(append([]string{base}, parts...)...) }
	for _, d := range []string{"lib", "cache", "trash", "edit", "voice/朗読", "state"} {
		if err := os.MkdirAll(in(filepath.FromSlash(d)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	book := func(info string, parts ...string) {
		t.Helper()
		var entries []testcbz.Entry
		for _, p := range testcbz.Mixed() {
			entries = append(entries, testcbz.Entry{Name: p.Name, Data: testcbz.Image(t, p.Name, p.Width, p.Height)})
		}
		if info != "" {
			entries = append(entries, testcbz.Entry{Name: "ComicInfo.xml", Data: []byte("<ComicInfo>" + info + "</ComicInfo>")})
		}
		testcbz.WriteEntries(t, in(parts...), entries)
	}
	book("<Tags>自動のタグ</Tags><LanguageISO>ja</LanguageISO>", "lib", "本", "1.cbz")
	book("<Tags>自動のタグ</Tags><LanguageISO>ja</LanguageISO>", "lib", "本", "2.cbz")
	book("", "lib", "本", "3.cbz")
	book("", "lib", "階層のタグ", "題", "1.cbz")
	book("", "edit", "編集", "1.cbz")
	book("", "lib", "移す本", "1.cbz")
	book("", "lib", "候補", onCurrent+".cbz")
	book("", "lib", "候補", onEarlier+".cbz")
	for _, h := range held {
		if h.reason != "missing_meta" {
			book(h.fill(h.archive), "lib", filepath.FromSlash(h.path()))
		}
	}
	if err := os.WriteFile(in("voice", "朗読", "1.mp3"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	mounts, err := json.Marshal([]config.Mount{{ID: "page-edit", Name: "Edit", Path: in("edit"), PageEdit: true}, {ID: "voice", Name: "Voice", Path: in("voice"), Kind: "audio"}})
	if err != nil {
		t.Fatal(err)
	}
	work := place{t: t, dir: in("state"), env: []string{"MMV_LIBRARY_DIR=" + in("lib"), "MMV_CACHE_DIR=" + in("cache"), "MMV_PAGE_TRASH=" + in("trash"),
		"MMV_API_TOKEN=" + bootView, "MMV_ADMIN_TOKEN=" + bootAdmin, "MMV_SCAN_ON_STARTUP=true", "MMV_MOUNTS=" + string(mounts), "MMV_FOLDER_LAYOUT="}}

	s := work.start(earlier, "MMV_FOLDER_LAYOUT=tag/title")
	for _, id := range []string{"page-edit", "voice"} {
		call[any](s, "PUT", "/admin/mounts/"+id, object{"enabled": true})
	}
	s.stop()
	s = work.start(earlier) // withdraws the folder level and scans the new mounts
	decide(s)
	s.stop()
	adoptWith(t, earlier, append(work.env, "MMV_DB_PATH="+work.path()), in)
	collected(t, work.path())
	work.start(earlier).stop() // holds the tags
	first := held[0]
	work.edit(`UPDATE work_meta SET comicinfo=?,version='' WHERE work_id=?`, first.fill(newlyRead), first.book())
	made := work.twice(earlier)
	for _, h := range held {
		if !slices.ContainsFunc(made["保留"], func(row string) bool {
			return strings.HasPrefix(row, "reason="+h.reason+" kind="+h.kind+" ") && strings.Contains(row, " name="+h.name()+" ")
		}) {
			t.Errorf("no %s tag held for %s:\n%s", h.kind, h.reason, strings.Join(made["保留"], "\n"))
		}
	}
	if diff := changes(made, work.twice(earlier)); len(diff) > 0 {
		t.Fatalf("the earlier version alone changes this data, so it shows nothing about versions:\n%s", strings.Join(diff, "\n"))
	}

	// Saved as an update would find it, here after a crash: part is in the WAL.
	work.start(earlier).end(true)
	if st, err := os.Stat(work.path() + "-wal"); err != nil || st.Size() == 0 {
		t.Fatal("no WAL to save", err)
	}
	saved := work.copyTo(in("saved"))

	var mu sync.Mutex
	found := map[string]difference{}
	compare := func(t *testing.T, step string, before, after decided) {
		t.Helper()
		diff := changes(before, after)
		want := previous.Differences[step]
		if len(diff) > 0 {
			mu.Lock()
			found[step] = difference{want.Why, diff}
			mu.Unlock()
		}
		for _, row := range diff {
			if !slices.Contains(want.Rows, row) {
				t.Errorf("%s: changed what people decided: %s", step, row)
			}
		}
		for _, row := range want.Rows {
			if !slices.Contains(diff, row) {
				t.Errorf("%s: this recorded difference no longer happens: %s", step, row)
			}
		}
		if len(want.Rows) > 0 && want.Why == "" {
			t.Errorf("%s: say why this is accepted", step)
		}
	}

	updated := work.twice(current)
	compare(t, "上げる", made, updated)
	// With the saved database nothing is lost, whatever is recorded. Before
	// anyone edits a file on the current version: the files do not go back.
	restored := saved.twice(earlier)
	if diff := changes(made, restored); len(diff) > 0 {
		t.Errorf("going back with the saved database changed what people decided:\n%s", strings.Join(diff, "\n"))
	}
	compare(t, "上げる", restored, saved.twice(current))

	// A book that comes now has its pages in the new order.
	book("", "lib", "新しい本", "1.cbz")
	// People go on to decide there, which going back may not take from them.
	before, updated := work.decideAgain(current, onCurrent)
	for _, d := range decisions {
		if !slices.Contains(notAgain, d.name) && !slices.ContainsFunc(changes(before, updated), func(row string) bool { return strings.HasPrefix(row, "+ "+d.name+": ") }) {
			t.Errorf("nothing decided on the current version for %s", d.name)
		}
	}
	// What the importer keeps, the books in the trash, and the information about videos came after some earlier versions.
	work.edit(`INSERT INTO imported_fields(source,work_id,role,name,field,held,run,position,admitted) VALUES ('komga',?1,'genre','取り込んだ名前','genre','','1',0,0);
 INSERT INTO import_exclusions(source,role,name,added) VALUES ('komga','genre','外した名前','1');
 INSERT INTO trash_items(number,marker,book_id,rel_path,title,series_title,size,batch,state,moved_at)
 VALUES ('n1','m1','gone','消した棚/1.cbz','題','消した棚',5,'b1','trashed','2026-01-02T03:04:05Z');
 INSERT INTO video_works(work_id,mark,known,current,trial) VALUES ('v1','m1','m1','d1','m1');
 INSERT INTO video_info(id,work_id,digest,mark,payload,state,before,known_before,replaced_id,decided,decided_at)
 VALUES ('i1','v1','d1','m1','{}','accepted','pending','m0','i0',1,'2026-01-02T03:04:05Z');
 INSERT INTO meta_state VALUES ('video_info_scope','all'),('video_info_stop','1 stop i1')`, library.ID("book", "library", "本/3.cbz"))
	updated = work.decisions()
	compare(t, "上げて決め、起動し直す", updated, work.twice(current))
	updated = work.decisions()
	for _, d := range decisions { // or the comparisons prove nothing
		if len(updated[d.name]) == 0 {
			t.Errorf("no example of %s", d.name)
		}
	}

	for name, value := range added { // or going back could reset it unnoticed
		usual := " " + name + "=" + strings.Trim(value, "'") + " "
		if !slices.ContainsFunc(decisions, func(d struct{ name, tables, query string }) bool {
			return slices.ContainsFunc(updated[d.name], func(row string) bool {
				return strings.Contains(" "+row+" ", " "+name+"=") && !strings.Contains(" "+row+" ", usual)
			})
		}) {
			t.Errorf("no example of %s other than %s: decide one in decideAgain", name, value)
		}
	}

	// Go back, decide something there, and update again.
	back := func(t *testing.T, at place, name string, before decided) {
		compare(t, name+"に戻す", before, at.twice(earlier))
		at.decideAgain(earlier, onEarlier)
		for book, modes := range map[string]string{"2": " landscape_mode=single portrait_mode=double", "3": " landscape_mode=double portrait_mode=single"} {
			if id := library.ID("book", "library", "本/"+book+".cbz"); !slices.ContainsFunc(at.decisions()["本の設定"], func(row string) bool {
				return strings.HasPrefix(row, "book_id="+id+" ") && strings.HasSuffix(row, modes)
			}) {
				t.Errorf("%sに戻す: the earlier version changed how book %s is shown: %q", name, book, at.decisions()["本の設定"])
			}
		}
		compare(t, name+"に戻し、また上げる", at.decisions(), at.twice(current))
	}
	reading := work.copyTo(in("reading"))
	t.Run("ways", func(t *testing.T) { // each has its own database; the files are only read
		t.Run("back", func(t *testing.T) {
			t.Parallel()
			back(t, work.in(t), "上げた後", updated)
		})
		t.Run("read and back", func(t *testing.T) {
			t.Parallel()
			at := reading.in(t)
			s := at.start(current)
			call[any](s, "POST", "/admin/metadata/comicinfo", nil)
			s.wait(`msg="comicinfo job finished"`) // and the works recomputed
			s.stop()
			read := at.twice(current)
			compare(t, "上げて ComicInfo.xml を読み直す", updated, read)
			back(t, at, "読み直した後", read)
		})
	})

	for step := range previous.Differences {
		if _, ok := found[step]; !ok {
			t.Errorf("previous-version.json records %q, which has no differences or does not exist", step)
		}
	}
	if lost := len(found["上げた後に戻す"].Rows)+len(found["読み直した後に戻す"].Rows) > 0; lost != (previous.BackupRequired != "") {
		t.Errorf("backupRequired must say why going back needs the saved database exactly when going back loses something (%v)", lost)
	}
	if t.Failed() {
		raw, err := json.MarshalIndent(found, "", "  ")
		t.Logf("all differences found, for previous-version.json once each is understood:\n%s\n%v", raw, err)
	}
}

// Positions, chapters, single pages and the page trash count pages, so no
// version may put the pages of a book in another order. The one exception is
// at the end.
func TestVersionsKeepPageOrder(t *testing.T) {
	if os.Getenv("MMV_TEST_VERSIONS") == "" {
		t.Skip("builds an earlier version: set MMV_TEST_VERSIONS=1")
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "previous-version.json"))
	if err != nil {
		t.Fatal(err)
	}
	var previous previousVersion
	if err := json.Unmarshal(raw, &previous); err != nil {
		t.Fatal(err)
	}
	earlier, current := buildPrevious(t, previous.Commit), os.Args[0]
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	lib, away := filepath.Join(base, "lib"), filepath.Join(base, "away")
	for _, d := range []string{lib, away, filepath.Join(base, "cache"), filepath.Join(base, "state")} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	names := []string{"０１０.png", "００９.png", "５.png", "10.png", "１.png"}
	asBefore, asNow := []string{"０１０.png", "００９.png", "10.png", "１.png", "５.png"}, []string{"１.png", "５.png", "００９.png", "10.png", "０１０.png"}
	add := func(books ...string) {
		t.Helper()
		for _, b := range books {
			var entries []testcbz.Entry
			for i, n := range names {
				entries = append(entries, testcbz.Entry{Name: n, Data: testcbz.Image(t, n, 8, 10+i)})
			}
			testcbz.WriteEntries(t, filepath.Join(lib, b+".cbz"), entries)
		}
	}
	id := func(book string) string { return library.ID("book", "library", book+".cbz") }
	hour := time.Now().Truncate(time.Second)
	touch := func(books ...string) { // so that they are read again
		t.Helper()
		hour = hour.Add(time.Hour)
		for _, b := range books {
			if err := os.Chtimes(filepath.Join(lib, b+".cbz"), hour, hour); err != nil {
				t.Fatal(err)
			}
		}
	}
	at := place{t: t, dir: filepath.Join(base, "state"), env: []string{"MMV_LIBRARY_DIR=" + lib, "MMV_CACHE_DIR=" + filepath.Join(base, "cache"),
		"MMV_API_TOKEN=" + bootView, "MMV_ADMIN_TOKEN=" + bootAdmin, "MMV_SCAN_ON_STARTUP=true"}}
	leave := func(program string, books ...string) { // and come back later
		t.Helper()
		for _, b := range books {
			if err := os.Rename(filepath.Join(lib, b+".cbz"), filepath.Join(away, b+".cbz")); err != nil {
				t.Fatal(err)
			}
		}
		at.start(program).stop()
		for _, b := range books {
			if slices.ContainsFunc(at.decisions()["本"], func(row string) bool { return strings.Contains(row, id(b)) }) {
				t.Fatalf("%s is still here", b)
			}
			var left int
			db := openRaw(t, at.path())
			// The table comes with this version. Then the earlier one fills it too.
			err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('left_pages')`).Scan(&left)
			if err == nil && left > 0 {
				err = db.QueryRow(`SELECT count(*) FROM left_pages WHERE book_id=?`, id(b)).Scan(&left)
				if left != 1 {
					t.Errorf("%s left, but its pages were not remembered", b)
				}
			}
			if err := errors.Join(err, db.Close()); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(filepath.Join(away, b+".cbz"), filepath.Join(lib, b+".cbz")); err != nil {
				t.Fatal(err)
			}
		}
	}
	count := func(s *running, book string) { // records that count pages
		t.Helper()
		call[any](s, "PUT", "/books/"+id(book)+"/progress", object{"page": 2, "completed": false})
		call[any](s, "PUT", "/books/"+id(book)+"/settings", object{"shift": true, "singlePages": []int{1}})
		chapterOf(s, id(book), 1)
	}
	want := map[string][]string{}
	var counted decided
	check := func(when string) {
		t.Helper()
		now := at.decisions()
		for book, pages := range want {
			for i, name := range pages {
				row := "book_id=" + id(book) + " idx=" + string(rune('0'+i)) + " name=" + name + " width=8 height=" + map[string]string{"０１０.png": "10", "００９.png": "11", "５.png": "12", "10.png": "13", "１.png": "14"}[name]
				if !slices.Contains(now["ページ"], row) {
					t.Errorf("%s: page %d of %s is not %s: %q", when, i, book, name, now["ページ"])
				}
			}
		}
		for _, kind := range []string{"進捗", "本の設定", "章"} {
			for _, row := range counted[kind] {
				if !slices.Contains(now[kind], row) {
					t.Errorf("%s: lost %s: %s", when, kind, row)
				}
			}
		}
		if len(now["ページ"]) != len(want)*len(names) {
			t.Errorf("%s: %d pages", when, len(now["ページ"]))
		}
	}

	old := []string{"old", "old-left", "old-gone"}
	add(old...)
	s := at.start(earlier)
	count(s, "old")
	s.stop()
	for _, b := range old {
		want[b] = asBefore
	}
	counted = at.decisions()
	check("on the earlier version")
	leave(earlier, "old-gone") // so that it is away during the update

	at.start(current).stop()
	check("updated")
	touch(old...)
	at.start(current).stop()
	check("read again")
	leave(current, "old", "old-left")
	at.start(current).stop()
	check("back again")

	add("new", "new-left", "new-read")
	s = at.start(current)
	count(s, "new")
	s.stop()
	want["new"], want["new-left"], want["new-read"] = asNow, asNow, asNow
	counted = at.decisions()
	check("new books")
	touch("new")
	leave(current, "new-left")
	at.start(current).stop()
	check("new books read again")

	// Going back: the earlier version leaves the pages it has.
	add("between")
	want["between"] = asBefore
	at.twice(earlier)
	check("gone back")
	leave(earlier, "old-left")
	touch("old")
	at.start(earlier).stop()
	check("gone back and read again")
	// A book of the new order that the earlier version reads again gets the
	// old one. docs/rollback.md warns of it.
	touch("new-read")
	at.start(earlier).stop()
	want["new-read"] = asBefore
	check("a new book read again by the earlier version")

	at.twice(current)
	check("updated again")
	touch("old", "old-left", "old-gone", "new", "new-left", "new-read", "between")
	at.start(current).stop()
	check("updated and read again")
	leave(current, "between")
	at.start(current).stop()
	check("a book of the earlier version back again")
}

// adoptWith moves a book to the mount for page edits, as its command does.
func adoptWith(t *testing.T, program string, env []string, in func(...string) string) {
	t.Helper()
	from, to := in("lib", "移す本", "1.cbz"), in("edit", "移す本", "1.cbz")
	raw, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Mkdir(filepath.Dir(to), 0o700), os.WriteFile(to, raw, 0o600), os.Mkdir(in("adopt"), 0o700)); err != nil { //nolint:gosec // in the test's own directory
		t.Fatal(err)
	}
	c := exec.CommandContext(t.Context(), program, "adopt-book", library.ID("book", "library", "移す本/1.cbz"), "page-edit", in("adopt", "before.db")) //nolint:gosec // built above
	c.Env = append(os.Environ(), env...)
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if err := os.Remove(from); err != nil {
		t.Fatal(err)
	}
}
