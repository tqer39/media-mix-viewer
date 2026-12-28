package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

const hiddenURL = "/api/v1/admin/hidden"

// secrets are the names only the hidden books carry, one for every kind of
// information. All are invented.
var secrets = strings.Fields("秘密の棚 秘密題 秘密の巻 秘密作者 秘密サークル 秘密出版 秘密レーベル 秘密ジャンル 秘密人物 秘密原作 秘密タグ 秘密の手タグ 秘密の順 秘密の章 秘密の手直し")

type hiddenLab struct {
	*harness
	doc              *openapi3.T
	books            []string // hidden: a volume beside visible ones, and a whole series
	series, lonely   string
	viewer, admin    string
	values           map[string][]string // for the parameters in paths
	voice, tag, list string
}

func newHiddenLab(t *testing.T, logTo io.Writer) *hiddenLab {
	t.Helper()
	voice := t.TempDir()
	if err := os.WriteFile(filepath.Join(voice, "sample.mp3"), []byte("dummy"), 0o600); err != nil {
		t.Fatal(err)
	}
	l := &hiddenLab{viewer: token, admin: "admin-fixture-0123456789"}
	info := `<ComicInfo><Title>秘密題</Title><Writer>秘密作者</Writer><Teams>秘密サークル</Teams><Publisher>秘密出版</Publisher><Imprint>秘密レーベル</Imprint>` +
		`<Genre>秘密ジャンル</Genre><Characters>秘密人物</Characters><OriginalWork>秘密原作</OriginalWork><Tags>秘密タグ</Tags></ComicInfo>`
	l.harness = newHarnessOn(t, &often, func(s *config.Settings) {
		s.AdminToken = l.admin
		s.Mounts = []config.Mount{{ID: "voice", Kind: "audio", Name: "Voice", Path: voice}}
	}, logTo, func(root string) {
		for _, name := range []string{"series-a/秘密の巻.cbz", "秘密の棚/秘密の巻.cbz"} {
			testcbz.WriteEntries(t, filepath.Join(root, filepath.FromSlash(name)), []testcbz.Entry{
				{Name: "1.png", Data: testcbz.Image(t, "1.png", 30, 40)}, {Name: "ComicInfo.xml", Data: []byte(info)},
			})
		}
	})
	ctx := t.Context()
	if err := l.srv.Store.Register(ctx, "voice", true); err != nil {
		t.Fatal(err)
	}
	l.srv.Scan(ctx)
	api, err := contract()
	if err != nil {
		t.Fatal(err)
	}
	l.doc = api.doc
	id := func(kind, path string) string { return library.ID(kind, library.RootLibrary, path) }
	l.books = []string{id("book", "series-a/秘密の巻.cbz"), id("book", "秘密の棚/秘密の巻.cbz")}
	l.series, l.lonely = id("series", "series-a"), id("series", "秘密の棚")
	seen := id("book", "series-a/vol 1.cbz")

	l.auth = l.admin
	must := func(method, path string, body any) map[string]any {
		t.Helper()
		rec := l.do(method, "/api/v1"+path, body)
		if rec.Code >= 300 {
			t.Fatal(method, path, rec.Code, rec.Body)
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	l.voice = decodeJSON[[]library.Work](t, l.do("GET", mediaPath, nil))[0].ID
	l.tag = must("POST", "/groups", map[string]string{"kind": "tag", "name": "秘密の手タグ"})["id"].(string)
	l.list = must("POST", "/groups", map[string]string{"kind": "collection", "name": "秘密の順"})["id"].(string)
	for _, b := range l.books {
		for _, g := range []string{l.tag, l.list} {
			must("PUT", "/groups/"+g+"/books", map[string]string{"action": "add", "bookId": b})
		}
		must("PUT", "/works/"+b+"/links/"+l.voice, nil)
		must("PUT", "/books/"+b+"/progress", map[string]any{"page": 0, "completed": false})
		must("POST", "/books/"+b+"/segments", map[string]any{"title": "秘密の章", "startPage": 0, "endPage": 0})
	}
	must("PUT", "/admin/works/"+l.lonely+"/metadata", map[string]any{"authors": []string{"秘密の手直し"}})
	for i, f := range []map[string]any{{"author": []string{"秘密作者"}}, {"target": "tag", "q": l.tag}, {"publisher": []string{"秘密出版"}}} {
		must("POST", "/shelves", map[string]any{"name": fmt.Sprintf("棚%d", i), "filter": f})
	}
	l.auth = l.viewer
	must("PUT", "/books/"+l.books[0]+"/progress", map[string]any{"page": 0, "completed": false}) // counts for the viewer

	l.values = map[string][]string{
		"bookId": append(slices.Clone(l.books), seen), "seriesId": {l.series, l.lonely},
		"workId":  append(slices.Clone(l.books), seen, l.series, l.lonely, l.voice),
		"groupId": {l.tag, l.list}, "pageIndex": {"0"}, "pairingId": {"x"}, "check": {"x"}, "deviceId": {"x"}, "requestId": {"x"}, "trackId": {"x"}, "mountId": {"voice"}, "uploadId": {"x"}, "batchId": {"x"}, "infoId": {"x"},
	}
	return l
}

func (l *hiddenLab) hide(items ...library.SelectedWork) string {
	l.t.Helper()
	before := l.auth
	defer func() { l.auth = before }()
	l.auth = l.admin
	p := decodeJSON[library.HidePreview](l.t, l.do("POST", hiddenURL+"/preview", map[string]any{"items": items}))
	rec := l.do("POST", hiddenURL, map[string]any{"items": items, "revision": p.Revision})
	if rec.Code != 200 {
		l.t.Fatal(rec.Code, rec.Body)
	}
	return decodeJSON[library.HideResult](l.t, rec).Batch
}

// reads calls every GET of the contract with every ID and useful query, so that
// a read added later is looked at too, and returns the answers by URL.
func (l *hiddenLab) reads() map[string]*httptest.ResponseRecorder {
	l.t.Helper()
	queries := map[string][]string{
		"q": append([]string{"秘密", "vol"}, secrets...), "target": nil, "sort": {"author", "circle", "path"}, "read": {"reading", "unread", "finished"},
		"missing": {"any", "author"}, "author": {"秘密作者"}, "circle": {"秘密サークル"}, "role": {"author", "circle"},
		"field": {"author", "circle", "genre", "character", "series", "publisher", "label", "original", "fanza"},
		"genre": {"秘密ジャンル"}, "character": {"秘密人物"}, "publisher": {"秘密出版"}, "label": {"秘密レーベル"}, "original": {"秘密原作"}, "series": {"秘密の棚"},
		"tag": {l.tag, l.list}, "tagKind": {"content", "character"}, "kind": {"manga", "audio"}, "rank": {"recent", "total"},
		"limit": {"1"}, "offset": {"1"}, "order": {"desc"}, "fanza": nil, "ticket": nil, "segmentId": nil,
		"view": {"same", "none", "accepted"},
	}
	out := map[string]*httptest.ResponseRecorder{}
	for path, item := range l.doc.Paths.Map() {
		if item.Get == nil || path == "/healthz" {
			continue
		}
		urls := []string{path}
		var asked []*openapi3.Parameter
		for _, p := range append(slices.Clone(item.Parameters), item.Get.Parameters...) {
			if p.Value.In == "header" {
				continue
			}
			if p.Value.In != "path" {
				if _, ok := queries[p.Value.Name]; !ok {
					l.t.Fatalf("GET %s has the new query parameter %s: add values to look at", path, p.Value.Name)
				}
				asked = append(asked, p.Value)
				continue
			}
			values := l.values[p.Value.Name]
			if len(values) == 0 {
				l.t.Fatalf("GET %s has the new parameter %s: add values to look at", path, p.Value.Name)
			}
			var filled []string
			for _, u := range urls {
				for _, v := range values {
					filled = append(filled, strings.ReplaceAll(u, "{"+p.Value.Name+"}", v))
				}
			}
			urls = filled
		}
		// Every value once, with the first value of what is required besides.
		var needed []string
		for _, p := range asked {
			if p.Required {
				needed = append(needed, p.Name+"="+url.QueryEscape(append(queries[p.Name], "x")[0]))
			}
		}
		for _, u := range urls {
			variants := []string{strings.Join(needed, "&")}
			for _, p := range asked {
				for _, v := range queries[p.Name] {
					rest := slices.DeleteFunc(slices.Clone(needed), func(n string) bool { return strings.HasPrefix(n, p.Name+"=") })
					variants = append(variants, strings.Join(append(rest, p.Name+"="+url.QueryEscape(v)), "&"))
				}
			}
			for _, q := range variants {
				req := httptest.NewRequest("GET", strings.TrimSuffix(u+"?"+q, "?"), nil)
				req.Header.Set("Authorization", "Bearer "+l.auth)
				rec := httptest.NewRecorder()
				l.h.ServeHTTP(rec, req)
				out[req.URL.String()] = rec
			}
		}
	}
	return out
}

func shown(reads map[string]*httptest.ResponseRecorder, what string) (urls []string) {
	for u, rec := range reads {
		if strings.Contains(rec.Body.String(), what) {
			urls = append(urls, u)
		}
	}
	slices.Sort(urls)
	return urls
}

// No read answers a viewer with anything of a hidden book, and none answers an
// administrator with the book, except the list of hidden ones.
func TestNothingShowsHiddenBooks(t *testing.T) {
	t.Parallel()
	l := newHiddenLab(t, io.Discard)
	everything := append(slices.Clone(secrets), l.books...)
	before := l.reads()
	for _, s := range everything { // or the test proves nothing
		if len(shown(before, s)) == 0 {
			t.Errorf("no read shows %s before it is hidden", s)
		}
	}
	first, second := l.hide(library.SelectedWork{Kind: "book", ID: l.books[0]}), l.hide(library.SelectedWork{Kind: "series", ID: l.lonely})
	after := l.reads()
	if len(after) != len(before) {
		t.Fatal(len(before), len(after))
	}
	t.Logf("%d reads", len(after))
	for _, s := range append(slices.Clone(everything), l.lonely) {
		if urls := shown(after, s); len(urls) > 0 {
			t.Errorf("%s is still shown by %d reads: %v", s, len(urls), urls[:min(len(urls), 5)])
		}
	}
	// A hidden work cannot be told from one that never was. Reads that differ only in
	// the ID have the same unknown one, which is asked once.
	unknowns := map[string]*httptest.ResponseRecorder{}
	for u, rec := range after {
		for _, id := range append(slices.Clone(l.books), l.lonely, l.tag, l.list) {
			if !strings.Contains(u, "/"+id) {
				continue
			}
			never := strings.ReplaceAll(u, "/"+id, "/0123456789abcdef")
			unknown := unknowns[never]
			if unknown == nil {
				req := httptest.NewRequest("GET", never, nil)
				req.Header.Set("Authorization", "Bearer "+l.auth)
				unknown = httptest.NewRecorder()
				l.h.ServeHTTP(unknown, req)
				unknowns[never] = unknown
			}
			if rec.Code != unknown.Code || rec.Body.String() != unknown.Body.String() {
				t.Errorf("%s: %d %s, but %d %s for an unknown one", u, rec.Code, rec.Body, unknown.Code, unknown.Body)
			}
		}
	}
	for path, body := range map[string]any{
		"/progress": map[string]any{"page": 0, "completed": true}, "/settings": map[string]any{"shift": true},
	} {
		if rec := l.do("PUT", "/api/v1/books/"+l.books[0]+path, body); rec.Code != 404 {
			t.Error(path, rec.Code)
		}
	}
	if rec := l.do("PUT", "/api/v1/books/"+l.books[0]+"/progress", map[string]any{"page": 0, "completed": false, "guide": true}); rec.Code != 404 {
		t.Error("guide", rec.Code)
	}

	l.auth = l.admin
	private := l.reads()
	for u := range private {
		if strings.HasPrefix(u, hiddenURL) {
			delete(private, u)
		}
	}
	for _, s := range append([]string{"秘密題", "秘密の巻", "秘密の棚"}, l.books...) {
		if urls := shown(private, s); len(urls) > 0 {
			t.Errorf("administrators still see %s: %v", s, urls)
		}
	}

	for _, batch := range []string{first, second} {
		if rec := l.do("POST", hiddenURL+"/restore", map[string]any{"batch": batch}); rec.Code != 200 {
			t.Fatal(rec.Code, rec.Body)
		}
	}
	l.auth = l.viewer
	restored := l.reads()
	for u, rec := range before {
		if got := restored[u]; got.Code != rec.Code || got.Body.String() != rec.Body.String() {
			t.Errorf("%s is not as before:\n%s\n%s", u, rec.Body, got.Body)
		}
	}
}

func TestHiddenAPI(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	l := newHiddenLab(t, &logs)
	items := []library.SelectedWork{{Kind: "book", ID: l.books[0]}}
	bodies := map[string]any{
		hiddenURL + "/preview": map[string]any{"items": items}, hiddenURL: map[string]any{"items": items, "revision": "x"},
		hiddenURL + "/restore": map[string]any{"batch": "x"},
	}
	l.auth = l.admin
	grant := decodeJSON[struct{ Token string }](t, l.do("POST", "/api/v1/books/"+l.books[0]+"/chapter-grant", nil)).Token
	if grant == "" {
		t.Fatal("no grant")
	}
	for auth, code := range map[string]int{l.viewer: 403, grant: 401, "": 401} {
		l.auth = auth
		for path, body := range bodies {
			if got := l.do("POST", path, body).Code; got != code {
				t.Fatal(path, got, code)
			}
		}
		if got := l.do("GET", hiddenURL, nil).Code; got != code {
			t.Fatal(got, code)
		}
	}
	l.auth = l.admin
	post := func(path string, body any, want int) *httptest.ResponseRecorder {
		t.Helper()
		rec := l.do("POST", hiddenURL+path, body)
		if rec.Code != want {
			t.Fatal(path, rec.Code, rec.Body)
		}
		return rec
	}
	post("", bodies[hiddenURL], 409)
	p := decodeJSON[library.HidePreview](t, post("/preview", bodies[hiddenURL+"/preview"], 200))
	hide := map[string]any{"items": items, "revision": p.Revision}
	if _, err := l.srv.Store.DB.Exec(`INSERT INTO page_swap VALUES (?,'w','o','n',0)`, l.books[0]); err != nil {
		t.Fatal(err)
	}
	if got := decodeJSON[map[string]string](t, post("", hide, 409)); got["code"] != "editing" {
		t.Fatal(got)
	}
	if _, err := l.srv.Store.DB.Exec(`DELETE FROM page_swap`); err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	r := decodeJSON[library.HideResult](t, post("", hide, 200))
	if got := decodeJSON[map[string]string](t, post("", hide, 409)); got["code"] != "" {
		t.Fatal(got)
	}
	rec := l.do("GET", hiddenURL+"?q="+url.QueryEscape("秘密")+"&limit=10", nil)
	list := decodeJSON[[]library.HiddenBook](t, rec)
	if len(list) != 1 || rec.Header().Get("X-Total-Count") != "1" || list[0].ID != l.books[0] || list[0].Title != "秘密題" || list[0].SeriesTitle != "series-a" ||
		list[0].Batch != r.Batch || list[0].HiddenAt != "2026-01-02T03:04:05Z" || list[0].BatchBooks != 1 {
		t.Fatalf("%+v", list)
	}
	groups := decodeJSON[[]library.Group](t, l.do("GET", "/api/v1/groups", nil))
	if i := slices.IndexFunc(groups, func(g library.Group) bool { return g.ID == l.tag }); i < 0 || groups[i].Count != 1 || groups[i].HiddenCount != 1 {
		t.Fatalf("%+v", groups)
	}
	if got := post("/restore", map[string]any{"books": []string{l.books[0], "nope"}}, 200).Body.String(); got != "{\"restored\":1}\n" {
		t.Fatal(got)
	}
	if got := post("/restore", map[string]any{"batch": r.Batch}, 200).Body.String(); got != "{\"restored\":0}\n" {
		t.Fatal(got)
	}
	post("/restore", map[string]any{}, 400)
	out := logs.String()
	if strings.Count(out, `msg="hidden books changed" books=1`) != 2 || strings.Contains(out, "秘密") || strings.Contains(out, l.books[0]) {
		t.Fatal(out)
	}
}

// A volume that cannot be recomputed, here for unreadable stored metadata, does
// not turn a change that is stored into an error.
func TestHideSucceedsWithoutTheRefresh(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	l := newHiddenLab(t, &logs)
	if _, err := l.srv.Store.DB.Exec(`UPDATE work_meta SET comicinfo='{"series":' WHERE work_id=?`, library.ID("book", library.RootLibrary, "series-a/vol 1.cbz")); err != nil {
		t.Fatal(err)
	}
	l.hide(library.SelectedWork{Kind: "book", ID: l.books[0]})
	if !strings.Contains(logs.String(), `msg="hidden series cleanup failed" series=1`) {
		t.Fatal(logs.String())
	}
	if body := l.do("GET", "/api/v1/series/"+l.series, nil).Body.String(); strings.Contains(body, "秘密") {
		t.Fatal(body)
	}
}

// Otherwise the scan's numbers less those of the lists would be the number of
// hidden books. A viewer gets the same answers as if the books were gone.
func TestViewersCannotCountHiddenBooks(t *testing.T) {
	t.Parallel()
	l := newHiddenLab(t, io.Discard)
	counts := func(auth string) map[string]any {
		t.Helper()
		l.auth = auth
		out := decodeJSON[map[string]any](t, l.do("GET", "/api/v1/scan", nil))
		for _, k := range []string{"admin", "canScan", "running", "startedAt", "finishedAt", "durationMs", "error"} {
			if _, ok := out[k]; !ok {
				t.Error("no", k)
			}
			delete(out, k)
		}
		return out
	}
	l.hide(library.SelectedWork{Kind: "book", ID: l.books[0]}, library.SelectedWork{Kind: "series", ID: l.lonely})
	l.srv.Scan(t.Context())
	if got := counts(l.viewer); len(got) > 0 {
		t.Error("after a scan", got)
	}
	if got := counts(l.admin); got["seen"] != 5.0 || got["unchanged"] != 5.0 {
		t.Error("administrator", got)
	}
	l.auth = l.viewer
	hidden := l.reads()
	l.srv.scan.begin(l.srv.Now())
	l.srv.scan.progress(library.ScanResult{Added: 1, Updated: 2, Unchanged: 3, Removed: 4, Failed: 5})
	if got := counts(l.viewer); len(got) > 0 {
		t.Error("during a scan", got)
	}
	if got := counts(l.admin); got["seen"] == nil || got["removed"] != 4.0 {
		t.Error("administrator", got)
	}
	l.srv.scan.end(l.srv.Now(), library.ScanResult{}, nil)

	// The same library without the books, and without what is only theirs.
	for _, name := range []string{"series-a/秘密の巻.cbz", "秘密の棚/秘密の巻.cbz"} {
		if err := os.Remove(filepath.Join(l.srv.Store.Root, filepath.FromSlash(name))); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{`DELETE FROM hidden_books`, `DELETE FROM library_groups WHERE name LIKE '秘密%'`} {
		if _, err := l.srv.Store.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	l.srv.Scan(t.Context())
	if got := counts(l.admin); got["removed"] != 2.0 {
		t.Fatal("not removed", got)
	}
	l.auth = l.viewer
	gone := l.reads()
	for u, rec := range hidden {
		if got := gone[u]; got.Code != rec.Code || got.Body.String() != rec.Body.String() || got.Header().Get("X-Total-Count") != rec.Header().Get("X-Total-Count") {
			t.Errorf("%s tells hidden books from none:\n%s %s\n%s %s", u,
				rec.Header().Get("X-Total-Count"), rec.Body, got.Header().Get("X-Total-Count"), got.Body)
		}
	}
}

// Without an administrator the user who scans keeps the numbers, until some
// book was hidden while there was one.
func TestScanCountsWithoutAnAdministrator(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	if st := h.do("GET", "/api/v1/scan", nil).Body.String(); !strings.Contains(st, `"seen":2`) {
		t.Fatal(st)
	}
	if _, err := h.srv.Store.DB.Exec(`INSERT INTO hidden_books VALUES (?,'b','2026-01-02T03:04:05Z')`, library.ID("book", library.RootLibrary, "series-a/vol 1.cbz")); err != nil {
		t.Fatal(err)
	}
	h.srv.Scan(t.Context())
	if st := h.do("GET", "/api/v1/scan", nil).Body.String(); strings.Contains(st, "seen") || strings.Contains(st, "unchanged") || !strings.Contains(st, `"canScan":true`) {
		t.Fatal(st)
	}
}

// A write to a hidden book whose pages were edited is answered as one to a book
// that never was, whatever revision and body it has.
func TestWritesDoNotTellEditedHiddenBooks(t *testing.T) {
	t.Parallel()
	l := newHiddenLab(t, io.Discard)
	id := l.books[0]
	if _, err := l.srv.Store.DB.Exec(`INSERT INTO page_revisions(book,revision) VALUES (?,'edited')`, id); err != nil {
		t.Fatal(err)
	}
	send := func(method, book, path, revision, body string) string {
		req := httptest.NewRequest(method, "/api/v1/books/"+book+path+"?pageRevision="+revision, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+l.viewer)
		rec := httptest.NewRecorder()
		l.h.ServeHTTP(rec, req)
		return fmt.Sprint(rec.Code, rec.Body)
	}
	if got := send("PUT", id, "/progress", "", `{"page":0,"completed":true}`); !strings.HasPrefix(got, "409") {
		t.Fatal("a visible edited book", got)
	}
	l.hide(library.SelectedWork{Kind: "book", ID: id})
	for _, w := range []struct{ method, path, body string }{
		{"PUT", "/progress", `{"page":0,"completed":true}`},
		{"PUT", "/settings", `{"shift":true}`},
		{"POST", "/segments", `{"title":"x","startPage":0,"endPage":0}`},
		{"PUT", "/segments/x", `{"title":"x","startPage":0,"endPage":0}`},
		{"POST", "/segments/x/split", `{"title":"x","splitPage":1,"expected":{"title":"x","startPage":0,"endPage":1}}`},
		{"DELETE", "/segments/x", ""},
	} {
		for _, revision := range []string{"", "old", "edited"} {
			for _, body := range []string{w.body, "{"} {
				got, want := send(w.method, id, w.path, revision, body), send(w.method, "0123456789abcdef", w.path, revision, body)
				if got != want || body == w.body && !strings.HasPrefix(got, "404") {
					t.Errorf("%s %s?%s %s: %s, but %s for an unknown book", w.method, w.path, revision, body, got, want)
				}
			}
		}
	}
}

// held stops whoever logs the end of a refresh until it is released.
type held struct{ reached, release chan struct{} }

func (h held) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("metadata refreshed")) {
		select {
		case h.reached <- struct{}{}:
			<-h.release
		default: // the scans before the test
		}
	}
	return len(p), nil
}

// The other works may take long to recompute. Hiding does not wait for all of
// them, as nothing of the hidden book is left by then.
func TestHideDoesNotWaitForEveryWork(t *testing.T) {
	t.Parallel()
	log := held{make(chan struct{}), make(chan struct{})}
	l := newHiddenLab(t, log)
	l.auth = l.admin
	items := []library.SelectedWork{{Kind: "book", ID: l.books[0]}, {Kind: "series", ID: l.lonely}}
	p := decodeJSON[library.HidePreview](t, l.do("POST", hiddenURL+"/preview", map[string]any{"items": items}))
	done := make(chan *httptest.ResponseRecorder)
	go func() {
		req := httptest.NewRequest("POST", hiddenURL, strings.NewReader(fmt.Sprintf(`{"items":[{"kind":"book","id":%q},{"kind":"series","id":%q}],"revision":%q}`, l.books[0], l.lonely, p.Revision)))
		req.Header.Set("Authorization", "Bearer "+l.admin)
		rec := httptest.NewRecorder()
		l.h.ServeHTTP(rec, req)
		done <- rec
	}()
	<-log.reached
	select {
	case rec := <-done:
		if rec.Code != 200 {
			t.Error(rec.Code, rec.Body)
		}
	case <-time.After(hang):
		t.Error("still waiting")
		defer func() { <-done }()
	}
	close(log.release)
}

// What viewers see between the answer and the end of the recomputing, with
// every work waiting for it.
func TestHiddenBooksBeforeTheRefresh(t *testing.T) {
	t.Parallel()
	l := newHiddenLab(t, io.Discard)
	before := l.reads()
	if _, err := l.srv.Store.DB.Exec(`UPDATE work_meta SET version=''`); err != nil {
		t.Fatal(err)
	}
	items := []library.SelectedWork{{Kind: "book", ID: l.books[0]}, {Kind: "series", ID: l.lonely}}
	p, err := l.srv.Store.PreviewHide(t.Context(), items)
	if err != nil {
		t.Fatal(err)
	}
	r, err := l.srv.Store.Hide(t.Context(), items, p.Revision, l.srv.Now())
	if err != nil {
		t.Fatal(err)
	}
	hidden := l.reads()
	for _, s := range append(slices.Clone(secrets), append(l.books, l.lonely)...) {
		if urls := shown(hidden, s); len(urls) > 0 {
			t.Errorf("%s is still shown: %v", s, urls)
		}
	}
	if _, err := l.srv.Store.RestoreHidden(t.Context(), r.Batch, nil); err != nil {
		t.Fatal(err)
	}
	restored := l.reads()
	for u, rec := range before {
		if got := restored[u]; got.Code != rec.Code || got.Body.String() != rec.Body.String() {
			t.Errorf("%s is not as before:\n%s\n%s", u, rec.Body, got.Body)
		}
	}
}
