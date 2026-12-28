package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/devices"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

// clips is a mount with made-up videos and the files next to them.
type clips struct {
	*harness
	t    *testing.T
	root string
	log  *bytes.Buffer
}

func nfoFile(title, id string) string {
	return "<movie><title>" + title + "</title><studio>架空の会社</studio><premiered>2020-01-02</premiered><actor><name>架空の人</name></actor><metatubeid>" + id + "</metatubeid></movie>"
}

func picture(t *testing.T, shade uint8) string {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 40, 60))
	for i := range img.Pix {
		img.Pix[i] = color.Gray{Y: shade}.Y
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, nil); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// newClips has a folder for every pair of its name and an identifier.
func newClips(t *testing.T, works ...string) *clips {
	t.Helper()
	c := &clips{t: t, root: t.TempDir(), log: &bytes.Buffer{}}
	for pair := range slices.Chunk(works, 2) {
		c.work(pair[0], pair[1])
	}
	c.harness = newHarnessWithLog(t, func(s *config.Settings) {
		s.AdminToken = strings.Repeat("x", 24)
		s.Mounts = []config.Mount{{ID: "clips", Name: "clips", Kind: "video", Path: c.root}}
	}, c.log, nil)
	c.auth = c.srv.Settings.AdminToken
	if err := c.srv.Store.Register(t.Context(), "clips", true); err != nil {
		t.Fatal(err)
	}
	c.scan()
	return c
}

func (c *clips) put(name, content string) {
	c.t.Helper()
	file := filepath.Join(c.root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		c.t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		c.t.Fatal(err)
	}
}

func (c *clips) work(folder, id string) {
	c.t.Helper()
	c.put(folder+"/"+folder+".mp4", folder)
	c.put(folder+"/movie.nfo", nfoFile("題名 "+folder, id))
	c.put(folder+"/poster.jpg", picture(c.t, 100))
}

func (c *clips) scan() {
	c.t.Helper()
	if _, err := c.srv.Store.ScanRoots(c.t.Context(), "clips", c.srv.Log, nil, false); err != nil {
		c.t.Fatal(err)
	}
}

func (c *clips) read() VideoReadJob {
	c.t.Helper()
	c.want(202, "POST", "/read", nil)
	for end := time.Now().Add(hang); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if job := decodeJSON[VideoReadJob](c.t, c.want(200, "GET", "/read", nil)); !job.Running {
			return job
		}
	}
	c.t.Fatal("still reading")
	return VideoReadJob{}
}

func (c *clips) want(code int, method, path string, body any) *httptest.ResponseRecorder {
	c.t.Helper()
	rec := c.do(method, videoInfoPath+path, body)
	if rec.Code != code {
		c.t.Fatalf("%s %s: %d %s, want %d", method, path, rec.Code, rec.Body, code)
	}
	return rec
}

func (c *clips) refused(why, method, path string, body any) {
	c.t.Helper()
	if got := decodeJSON[map[string]string](c.t, c.want(409, method, path, body))["code"]; got != why {
		c.t.Fatalf("%s %s: refused for %q, want %q", method, path, got, why)
	}
}

func (c *clips) open() { c.want(204, "PUT", "/scope", map[string]any{"all": true}) }

func (c *clips) page(view string) library.VideoInfoPage {
	c.t.Helper()
	return decodeJSON[library.VideoInfoPage](c.t, c.want(200, "GET", "?view="+view, nil))
}

func (c *clips) item(view, folder string) library.VideoInfoItem {
	c.t.Helper()
	p := c.page(view)
	at := slices.IndexFunc(p.Items, func(i library.VideoInfoItem) bool { return i.Folder == folder })
	if at < 0 {
		c.t.Fatalf("%s is not in %s: %+v", folder, view, p)
	}
	return p.Items[at]
}

type m = map[string]any

func choose(number int64, each bool, items ...library.VideoInfoItem) m {
	var out []m
	for _, i := range items {
		out = append(out, m{"id": i.ID, "version": i.Version, "each": each})
	}
	return m{"items": out, "number": number}
}

func (c *clips) number() int64 { return c.page("none").Bulk.Number }

// seen is all that viewers get.
func (c *clips) seen() string {
	c.t.Helper()
	was := c.auth
	c.auth = token
	defer func() { c.auth = was }()
	return c.do("GET", mediaPath, nil).Body.String()
}

func (c *clips) shows(folder string) library.Work {
	c.t.Helper()
	var all []library.Work
	if err := json.Unmarshal([]byte(c.seen()), &all); err != nil {
		c.t.Fatal(err)
	}
	for _, w := range all {
		if w.Title == folder {
			return w
		}
	}
	c.t.Fatalf("no %s", folder)
	return library.Work{}
}

func (c *clips) records() string {
	c.t.Helper()
	var out string
	if err := c.srv.Store.DB.QueryRow(`SELECT (SELECT coalesce(json_group_array(json_array(id,state,before,decided)),'') FROM (SELECT * FROM video_info ORDER BY id))
 ||(SELECT json_group_array(json_array(work_id,known,trial)) FROM (SELECT * FROM video_works ORDER BY work_id))
 ||(SELECT coalesce(json_group_array(json_array(key,value)),'') FROM meta_state WHERE key LIKE 'video%')`).Scan(&out); err != nil {
		c.t.Fatal(err)
	}
	return out
}

// same runs f, which must not change what is stored or shown.
func (c *clips) same(what string, f func()) {
	c.t.Helper()
	records, seen := c.records(), c.seen()
	f()
	if c.records() != records || c.seen() != seen {
		c.t.Fatalf("%s changed something", what)
	}
}

func TestVideoInfoAccept(t *testing.T) {
	t.Parallel()
	c := newClips(t, "ABC-123", "FANZA:300abc00123", "ABC-124", "FANZA:300abc00124", "DEF-456", "Other:DEF0456", "GHI-789", "Other:XYZ-001")
	// A mark in front of the file, as some programs write it.
	c.put("ABC-123/movie.nfo", "\ufeff"+nfoFile("題名 ABC-123", "FANZA:300abc00123"))
	before := c.seen()
	if job := c.read(); job.Read != 4 || !job.Finished || job.Unreadable != 0 {
		t.Fatalf("read: %+v", job)
	}
	c.open()
	if c.seen() != before || c.page("accepted").Total != 0 {
		t.Fatal("reading or ending the trial shows something")
	}
	green, second := c.item("same", "ABC-123"), c.item("same", "ABC-124")
	yellow, red := c.item("check", "DEF-456"), c.item("different", "GHI-789")
	if green.Title != "題名 ABC-123" || green.Tag != "FANZA:300abc00123" || green.Studio == "" || green.Cover == "" || len(green.Actors) != 1 {
		t.Fatalf("item: %+v", green)
	}

	c.same("a refused request", func() {
		c.want(400, "POST", "/accept", choose(0, false, green, yellow))
		c.want(400, "POST", "/accept", choose(0, true, green, red))
		c.want(400, "POST", "/accept", choose(0, true, red))
		c.want(400, "POST", "/accept", choose(0, true, green, green))
		old := green
		old.Version = yellow.Version
		c.refused("changed", "POST", "/accept", choose(0, true, second, old))
		// The change comes before the mistake: the screen could not know.
		c.refused("changed", "POST", "/accept", choose(0, false, old, yellow))
		c.refused("changed", "POST", "/accept", choose(5, false, green))
	})
	// These do not even fit the description of the API.
	raw := func(path, body string) int {
		req := httptest.NewRequest("POST", videoInfoPath+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+c.auth)
		rec := httptest.NewRecorder()
		c.h.ServeHTTP(rec, req)
		return rec.Code
	}
	c.same("a broken request", func() {
		var many []string
		for i := range 21 {
			many = append(many, fmt.Sprintf(`{"id":"%d","version":"v"}`, i))
		}
		for _, body := range []string{`{"items":[],"number":0}`, `{"items":[{"id":"a","version":"v"}]}`, `{"items":[{"id":"a","version":"v","each":"all"}],"number":0}`, `{"items":[` + strings.Join(many, ",") + `],"number":0}`} {
			if code := raw("/accept", body); code != 400 {
				t.Fatalf("%s: %d", body, code)
			}
		}
		if code := raw("/"+green.ID+"/remove", `{"version":"v"}`); code != 400 {
			t.Fatalf("remove without a reason: %d", code)
		}
	})

	out := decodeJSON[library.VideoInfoChange](t, c.want(200, "POST", "/accept", choose(0, true, green, yellow)))
	if len(out.Items) != 2 || out.Items[0].State != "accepted" || !out.Items[0].Undo {
		t.Fatalf("accepted: %+v", out)
	}
	w := c.shows("ABC-123")
	if w.DisplayTitle != "題名 ABC-123" || w.DisplaySource != "nfo" || w.Info == nil || w.Info.Studio != "架空の会社" || w.Info.Premiered != "2020-01-02" || w.Info.Cover == "" || w.Code != "ABC-123" {
		t.Fatalf("shown: %+v %+v", w, w.Info)
	}
	if w := c.shows("ABC-124"); w.Info != nil || w.DisplaySource == "nfo" {
		t.Fatalf("shown without a decision: %+v", w)
	}
	// Opened by a person, red can be right, too. It still brings no number along.
	c.want(200, "POST", "/"+red.ID+"/accept", m{"version": red.Version, "number": 0})
	if w := c.shows("GHI-789"); w.Info == nil || w.Code != "GHI-789" {
		t.Fatalf("red: %+v", w)
	}

	// A title written by hand wins and stays, whatever is decided.
	c.do("PUT", "/api/v1/admin/works/"+w.ID+"/metadata", m{"title": "手の題名"})
	if w := c.shows("ABC-123"); w.DisplayTitle != "手の題名" || w.Info == nil {
		t.Fatalf("by hand: %+v", w)
	}
	at := c.item("accepted", "ABC-123")
	gone := decodeJSON[library.VideoInfoChange](t, c.want(200, "POST", "/"+at.ID+"/remove", m{"version": at.Version, "wrong": false}))
	if w := c.shows("ABC-123"); w.DisplayTitle != "手の題名" || w.Info != nil || gone.Bulk.Stopped {
		t.Fatalf("taken off: %+v %+v", w, gone.Bulk)
	}
	c.same("a second removal", func() {
		c.refused("changed", "POST", "/"+at.ID+"/remove", m{"version": at.Version, "wrong": false})
	})
	c.read()
	if off := c.item("none", "ABC-123"); off.None != library.NoneRejected || !off.Undo || c.shows("ABC-123").Info != nil {
		t.Fatalf("after another reading: %+v", off)
	}
	c.want(200, "POST", "/"+at.ID+"/undo", m{"version": gone.Items[0].Version})
	if c.shows("ABC-123").Info == nil {
		t.Fatal("not back")
	}
}

// What other works say may change while a screen is open.
func TestVideoInfoBehindTheScreen(t *testing.T) {
	t.Parallel()
	c := newClips(t, "ABC-123", "FANZA:300abc00123", "DEF-456", "Other:DEF0456", "GHI-789", "Other:GHI-789")
	c.read()
	c.open()
	green, yellow, plain := c.item("same", "ABC-123"), c.item("check", "DEF-456"), c.item("same", "GHI-789")

	c.work("300ABC-123", "FANZA:300abc00123")
	c.scan()
	c.read()
	c.same("a stale screen", func() {
		c.refused("changed", "POST", "/accept", choose(0, false, plain, green))
		// Now red, but that is no mistake of the person.
		c.refused("changed", "POST", "/accept", choose(0, false, yellow, green))
	})
	if now := c.item("different", "ABC-123"); !slices.Contains(now.Others, "300ABC-123") {
		t.Fatalf("the other work is not named: %+v", now)
	}

	c.put("GHI-789/movie.nfo", nfoFile("別の題名", "Other:GHI-789"))
	c.same("another file", func() { c.refused("changed", "POST", "/accept", choose(0, false, plain)) })
	c.put("GHI-789/movie.nfo", nfoFile("題名 GHI-789", "Other:GHI-789"))
	c.put("GHI-789/poster.jpg", picture(t, 101))
	c.same("another picture", func() { c.refused("changed", "POST", "/accept", choose(0, false, plain)) })
	c.put("GHI-789/poster.jpg", picture(t, 100))
	c.put("GHI-789/GHI-789.mp4", "another video")
	c.same("another video", func() { c.refused("changed", "POST", "/accept", choose(0, false, plain)) })

	c.scan()
	c.read()
	left := c.item("different", "GHI-789")
	if !slices.Contains(left.Verdict.Reasons, "replaced") {
		t.Fatalf("replaced: %+v", left.Verdict)
	}
	c.want(400, "POST", "/accept", choose(0, true, left))
	c.want(200, "POST", "/"+left.ID+"/accept", m{"version": left.Version, "number": 0})

	// The video goes away behind accepted information: a scan takes it from view.
	c.put("GHI-789/GHI-789.mp4", "a third video, longer")
	at := c.item("accepted", "GHI-789")
	if c.do("GET", mediaPath+"/"+at.WorkID+"/cover", nil).Code != 404 {
		t.Fatal("a cover of another video")
	}
	c.scan()
	if w := c.shows("GHI-789"); w.Info != nil || w.DisplaySource == "nfo" {
		t.Fatalf("information of another video: %+v", w)
	}
}

func TestVideoInfoStop(t *testing.T) {
	t.Parallel()
	c := newClips(t, "ABC-123", "Other:ABC-123", "ABC-124", "Other:ABC-124", "ABC-125", "Other:ABC-125", "ABC-126", "Other:ABC-126", "ZZZ-900", "Else:ZZZ-900")
	c.read()
	c.open()
	first, second := c.item("same", "ABC-123"), c.item("same", "ZZZ-900")
	c.want(200, "POST", "/accept", choose(0, false, first, second, c.item("same", "ABC-126")))
	old := c.item("same", "ABC-124") // the screen of another device
	first, second = c.item("accepted", "ABC-123"), c.item("accepted", "ZZZ-900")

	out := decodeJSON[library.VideoInfoChange](t, c.want(200, "POST", "/"+second.ID+"/remove", m{"version": second.Version, "wrong": true}))
	if !out.Bulk.Stopped || out.Bulk.Number != 1 || c.shows("ZZZ-900").Info != nil {
		t.Fatalf("stop: %+v", out.Bulk)
	}
	c.same("accepting while stopped", func() {
		c.refused("stopped", "POST", "/accept", choose(0, false, old))
		c.refused("stopped", "POST", "/accept", choose(1, false, c.item("same", "ABC-124")))
	})
	// Opening one goes on, though not from before the stop.
	c.refused("changed", "POST", "/"+old.ID+"/accept", m{"version": old.Version, "number": 0})
	c.want(200, "POST", "/"+old.ID+"/accept", m{"version": old.Version, "number": 1})

	// A second one: who has not seen it cannot go on. The alike ones stand first.
	decodeJSON[library.VideoInfoChange](t, c.want(200, "POST", "/"+first.ID+"/remove", m{"version": first.Version, "wrong": true}))
	if got := c.page("accepted").Items; got[0].Source != "other" {
		t.Fatalf("alike: %+v", got)
	}
	c.refused("changed", "POST", "/resume", m{"number": 1})
	was := c.item("same", "ABC-125")
	if bulk := decodeJSON[library.VideoBulk](t, c.want(200, "POST", "/resume", m{"number": 2})); bulk.Stopped || bulk.Number != 3 {
		t.Fatalf("resumed: %+v", bulk)
	}
	c.refused("changed", "POST", "/accept", choose(2, false, was))
	c.want(200, "POST", "/accept", choose(3, false, was))
}

// Two devices at the same moment: whatever comes first, a wrong work stops
// accepting together, and a resumption never covers a work found meanwhile.
func TestVideoInfoRaces(t *testing.T) {
	t.Parallel()
	c := newClips(t, "ABC-123", "Other:ABC-123", "ABC-124", "Other:ABC-124", "ABC-125", "Other:ABC-125")
	c.read()
	c.open()
	c.want(200, "POST", "/accept", choose(0, false, c.item("same", "ABC-123"), c.item("same", "ABC-124")))
	send := func(path string, body m) int {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", videoInfoPath+path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+c.auth)
		rec := httptest.NewRecorder()
		c.h.ServeHTTP(rec, req)
		return rec.Code
	}
	both := func(a, b func() int) (x, y int) {
		var wg sync.WaitGroup
		start := make(chan struct{})
		wg.Go(func() { <-start; x = a() })
		wg.Go(func() { <-start; y = b() })
		close(start)
		wg.Wait()
		return x, y
	}
	remove := func(i library.VideoInfoItem) int {
		return send("/"+i.ID+"/remove", m{"version": i.Version, "wrong": true})
	}
	undo := func(folder string) {
		i := c.item("none", folder)
		c.want(200, "POST", "/"+i.ID+"/undo", m{"version": i.Version})
	}
	for range 15 {
		wrong, waits := c.item("accepted", "ABC-123"), c.item("same", "ABC-125")
		n := c.number()
		removed, accepted := both(func() int { return remove(wrong) }, func() int { return send("/accept", choose(n, false, waits)) })
		bulk := c.page("accepted").Bulk
		shown := c.shows("ABC-125").Info != nil
		if removed != 200 || !bulk.Stopped || shown != (accepted == 200) || accepted != 200 && accepted != 409 {
			t.Fatalf("remove %d, accept %d, %+v, shown %v", removed, accepted, bulk, shown)
		}

		other := c.item("accepted", "ABC-124")
		removed, resumed := both(func() int { return remove(other) }, func() int { return send("/resume", m{"number": bulk.Number}) })
		after := c.page("accepted").Bulk
		want := bulk.Number + 1
		if resumed == 200 {
			want++
		}
		if removed != 200 || !after.Stopped || after.Number != want || resumed != 200 && resumed != 409 {
			t.Fatalf("remove %d, resume %d: %+v after %+v", removed, resumed, after, bulk)
		}

		undo("ABC-123")
		undo("ABC-124")
		c.want(200, "POST", "/resume", m{"number": after.Number})
		if accepted == 200 {
			i := c.item("accepted", "ABC-125")
			c.want(200, "POST", "/"+i.ID+"/undo", m{"version": i.Version})
		}
	}

	// Two devices accept the same work: one does.
	waits, n := c.item("same", "ABC-125"), c.number()
	accept := func() int { return send("/accept", choose(n, false, waits)) }
	if a, b := both(accept, accept); a+b != 200+409 {
		t.Fatalf("accepted by %d and %d", a, b)
	}
}

func TestVideoInfoTrial(t *testing.T) {
	t.Parallel()
	var works []string
	for i := range 7 {
		works = append(works, fmt.Sprintf("ABC-10%d", i), fmt.Sprintf("Other:ABC-10%d", i))
	}
	c := newClips(t, append(works, "GHI-789", "Other:XYZ-001")...)
	c.put("WMV-001/WMV-001.wmv", "x")
	c.put("WMV-001/movie.nfo", nfoFile("題名", "Other:WMV-001"))
	c.scan()
	c.read()
	groups := decodeJSON[[]library.VideoTrialGroup](t, c.want(200, "GET", "/trial", nil))
	if len(groups) != 2 || groups[0].View != library.ViewSame || len(groups[0].Items) != 5 || groups[1].View != library.ViewDifferent {
		t.Fatalf("offered: %+v", groups)
	}
	pick := func(folders ...string) m {
		var out []m
		for _, f := range folders {
			view := "same"
			if f == "GHI-789" {
				view = "different"
			}
			i := c.item(view, f)
			out = append(out, m{"id": i.ID, "version": i.Version})
		}
		return m{"items": out}
	}
	outside, off := c.item("same", "ABC-106"), c.item("same", "WMV-001")
	c.same("a trial that cannot be", func() {
		c.refused("locked", "POST", "/accept", choose(0, false, outside))
		c.want(400, "PUT", "/trial", m{"items": []m{{"id": off.ID, "version": off.Version}}})
	})
	c.want(204, "PUT", "/trial", pick("ABC-100", "ABC-101", "ABC-102", "GHI-789"))
	if p := c.page("same"); p.Total != 3 || p.Trial != 4 || p.All {
		t.Fatalf("the lists show more than the trial: %+v", p)
	}
	add := m{"items": []m{{"id": outside.ID, "version": outside.Version}, {"id": off.ID, "version": off.Version}}}
	c.same("too many", func() { c.want(400, "PUT", "/trial", add) })
	one := m{"items": []m{{"id": outside.ID, "version": outside.Version}}}
	c.want(204, "PUT", "/trial", one)
	c.same("a sixth work", func() {
		c.refused("locked", "PUT", "/trial", one)
		waits := decodeJSON[[]library.VideoTrialGroup](t, c.want(200, "GET", "/trial", nil))[0].Items
		sixth := waits[slices.IndexFunc(waits, func(i library.VideoInfoItem) bool { return !i.Trial })]
		c.refused("locked", "PUT", "/trial", m{"items": []m{{"id": sixth.ID, "version": sixth.Version}}})
		c.refused("locked", "POST", "/accept", choose(0, false, sixth))
		c.refused("locked", "POST", "/"+sixth.ID+"/accept", m{"version": sixth.Version, "number": 0})
	})
	c.want(200, "POST", "/accept", choose(0, false, c.item("same", "ABC-100")))

	// Another video in a chosen folder: the place is used up.
	c.put("ABC-101/ABC-101.mp4", "another video")
	c.scan()
	c.read()
	i := c.item("different", "ABC-101")
	if i.Trial {
		t.Fatal("still in the trial")
	}
	c.refused("locked", "POST", "/"+i.ID+"/accept", m{"version": i.Version, "number": 0})

	c.open()
	if p := c.page("accepted"); p.Total != 1 || !p.All {
		t.Fatalf("ending the trial: %+v", p)
	}
	c.want(200, "POST", "/accept", choose(0, false, c.item("same", "ABC-105")))
}

// A place of the trial stays taken while its work cannot be seen.
func TestVideoInfoTrialAway(t *testing.T) {
	t.Parallel()
	var works []string
	for i := range 7 {
		works = append(works, fmt.Sprintf("ABC-10%d", i), fmt.Sprintf("Other:ABC-10%d", i))
	}
	c := newClips(t, works...)
	c.read()
	var five []m
	for i := range 5 {
		at := c.item("same", fmt.Sprintf("ABC-10%d", i))
		five = append(five, m{"id": at.ID, "version": at.Version})
	}
	sixth := c.item("same", "ABC-105")
	c.want(204, "PUT", "/trial", m{"items": five})
	refused := func(what string, items int) {
		t.Helper()
		c.same(what, func() {
			c.refused("locked", "PUT", "/trial", m{"items": []m{{"id": sixth.ID, "version": sixth.Version}}})
		})
		if p := c.page("same"); p.Trial != 5 || p.Total != items {
			t.Fatalf("%s: %+v", what, p)
		}
	}
	away := t.TempDir()
	for i := range 5 {
		folder := fmt.Sprintf("ABC-10%d", i)
		if err := os.Rename(filepath.Join(c.root, folder), filepath.Join(away, folder)); err != nil {
			t.Fatal(err)
		}
		c.scan()
		refused("away", 4-i)
	}
	for i := range 5 {
		folder := fmt.Sprintf("ABC-10%d", i)
		if err := os.Rename(filepath.Join(away, folder), filepath.Join(c.root, folder)); err != nil {
			t.Fatal(err)
		}
	}
	c.scan()
	refused("back again", 5)
	enable := func(on bool) {
		t.Helper()
		if err := c.srv.Store.Register(t.Context(), "clips", on); err != nil {
			t.Fatal(err)
		}
	}
	enable(false)
	if p := c.page("same"); p.Trial != 5 || p.Total != 0 {
		t.Fatalf("the mount is off: %+v", p)
	}
	enable(true)
	refused("on again", 5)
}

// Only sound is left in the folder: what was accepted is about something else.
func TestVideoInfoWithoutTheVideo(t *testing.T) {
	t.Parallel()
	c := newClips(t, "ABC-123", "Other:ABC-123", "DEF-456", "Other:DEF-456")
	c.read()
	c.open()
	i := c.item("same", "ABC-123")
	c.want(200, "POST", "/accept", choose(0, false, i))
	other := c.shows("DEF-456").ID
	related := func() string {
		t.Helper()
		rec := c.do("GET", "/api/v1/works/"+other+"/candidates?q=ABC", nil)
		if rec.Code != 200 {
			t.Fatal(rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	shown := func(what string, want bool) {
		t.Helper()
		w := c.shows("ABC-123")
		one := c.do("GET", mediaPath+"/"+i.WorkID, nil).Body.String()
		if (w.Info != nil) != want || (w.DisplaySource == "nfo") != want || strings.Contains(one, "架空の会社") != want || strings.Contains(related(), "題名 ABC-123") != want {
			t.Fatalf("%s: %+v %s %s", what, w, one, related())
		}
	}
	shown("accepted", true)
	records := c.records()
	video := filepath.Join(c.root, "ABC-123", "ABC-123.mp4")
	if err := os.Rename(video, video+".away"); err != nil {
		t.Fatal(err)
	}
	c.put("ABC-123/ABC-123.mp3", "sound")
	c.scan()
	shown("only sound", false)
	if code := c.do("GET", mediaPath+"/"+i.WorkID+"/cover", nil).Code; code != 404 {
		t.Fatal("a cover without the video:", code)
	}
	if c.records() != records {
		t.Fatal("the records are gone")
	}
	// A mark that another version left behind shows nothing either.
	if _, err := c.srv.Store.DB.Exec("UPDATE video_works SET mark=(SELECT mark FROM video_info WHERE id=?) WHERE work_id=?", i.ID, i.WorkID); err != nil {
		t.Fatal(err)
	}
	shown("an old mark", false)
	if err := os.Rename(video+".away", video); err != nil {
		t.Fatal(err)
	}
	c.scan()
	shown("the video is back", true)
}

func TestVideoInfoCovers(t *testing.T) {
	t.Parallel()
	c := newClips(t, "ABC-123", "Other:ABC-123", "ABC-124", "Other:ABC-124")
	file := filepath.Join(c.root, "ABC-123", "poster.jpg")
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	// Another picture of the same size and time, which only its content tells.
	swap := func(shade uint8) {
		c.put("ABC-123/poster.jpg", picture(t, shade))
		if now, err := os.Stat(file); err != nil || now.Size() != info.Size() {
			t.Fatalf("size: %v %v", now, err)
		}
		if err := os.Chtimes(file, info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	c.read()
	c.open()
	i := c.item("same", "ABC-123")
	cover := mediaPath + "/" + i.WorkID + "/cover"
	get := func(path, tag, auth string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("If-None-Match", tag)
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		rec := httptest.NewRecorder()
		c.h.ServeHTTP(rec, req)
		return rec
	}
	hidden := func(what, tag string) {
		t.Helper()
		if rec := get(cover, tag, token); rec.Code != 404 || rec.Header().Get("ETag") != "" {
			t.Fatalf("%s: %d", what, rec.Code)
		}
	}
	hidden("before it is accepted", "")
	if rec := c.want(200, "GET", "/"+i.ID+"/cover", nil); rec.Header().Get("Cache-Control") != "no-store" || rec.Body.Len() == 0 {
		t.Fatalf("preview: %v", rec.Header())
	}
	swap(140)
	c.want(404, "GET", "/"+i.ID+"/cover", nil)
	c.same("a picture nobody saw", func() { c.refused("changed", "POST", "/accept", choose(0, false, i)) })
	swap(100)
	c.want(200, "POST", "/accept", choose(0, false, i))

	rec := c.do("GET", cover, nil)
	tag := rec.Header().Get("ETag")
	if rec.Code != 200 || tag == "" || rec.Header().Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("cover: %d %v", rec.Code, rec.Header())
	}
	if rec := get(cover, tag, token); rec.Code != 304 || rec.Body.Len() != 0 {
		t.Fatalf("again: %d", rec.Code)
	}
	ticket := decodeJSON[map[string]string](t, c.do("POST", mediaPath+"/"+i.WorkID+"/"+i.Tracks[0].ID+"/ticket", nil))["url"]
	_, query, _ := strings.Cut(ticket, "?")
	for _, auth := range []string{"", "wrong"} {
		if rec := get(cover+"?"+query, tag, auth); rec.Code != 401 {
			t.Fatalf("without the right: %d", rec.Code)
		}
	}
	swap(140)
	hidden("another picture", tag)
	swap(100)
	if get(cover, tag, token).Code != 304 {
		t.Fatal("the picture is back")
	}
	if _, err := c.srv.Store.DB.Exec("UPDATE mounts SET enabled=0 WHERE id='clips'"); err != nil {
		t.Fatal(err)
	}
	hidden("a mount that is off", tag)
	if _, err := c.srv.Store.DB.Exec("UPDATE mounts SET enabled=1 WHERE id='clips'"); err != nil {
		t.Fatal(err)
	}
	at := c.item("accepted", "ABC-123")
	c.want(200, "POST", "/"+at.ID+"/remove", m{"version": at.Version, "wrong": false})
	hidden("taken off", tag)
}

// Nothing that waits for a person reaches a viewer, and nothing is written next
// to the videos or, by name, to the log.
func TestVideoInfoStaysPrivate(t *testing.T) {
	t.Parallel()
	c := newClips(t, "ABC-123", "Other:ABC-123", "ABC-124", "Other:ABC-124", "ABC-125", "Other:ABC-125")
	secret := func(folder, id string) {
		c.put(folder+"/movie.nfo", "<movie><title>秘密の題名</title><set>秘密の組</set><genre>秘密の種類</genre><tag>秘密の札</tag><director>秘密の監督</director><metatubeid>"+id+"</metatubeid></movie>")
		c.put(folder+"/秘密の絵-poster.jpg", picture(t, 90))
	}
	secret("ABC-123", "Secret:ABC-123")
	secret("ABC-124", "Secret:ABC-124")
	files := func() string {
		var out strings.Builder
		dir := os.DirFS(c.root)
		err := fs.WalkDir(dir, ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			raw, err := fs.ReadFile(dir, p)
			fmt.Fprintf(&out, "%s %v %x\n", p, info.ModTime(), raw)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	disk := files()
	c.read()
	c.open()
	reject := c.item("same", "ABC-124")
	c.want(200, "POST", "/"+reject.ID+"/reject", m{"version": reject.Version})
	c.want(200, "POST", "/accept", choose(0, false, c.item("same", "ABC-125")))
	id := c.shows("ABC-123").ID

	var all strings.Builder
	for _, auth := range []string{token, c.srv.Settings.AdminToken} { // an administrator gets no more there
		c.auth = auth
		for _, path := range []string{mediaPath, mediaPath + "/" + id, "/api/v1/groups", "/api/v1/people?role=author", "/api/v1/facets?field=genre", "/api/v1/works/" + id + "/metadata", "/api/v1/works/" + id + "/links", "/api/v1/search-suggestions?q=" + "%E7%A7%98%E5%AF%86"} {
			all.WriteString(c.do("GET", path, nil).Body.String())
		}
	}
	for _, word := range []string{"秘密", "ecret", "Other", "poster", "pending", "rejected", "metatube"} {
		if strings.Contains(all.String(), word) {
			t.Errorf("viewers see %q: %s", word, all.String())
		}
	}
	for _, word := range []string{"秘密", "ecret:", "題名", "movie.nfo", "ABC-12"} {
		if strings.Contains(c.log.String(), word) {
			t.Errorf("the log has %q", word)
		}
	}
	var kept string
	if err := c.srv.Store.DB.QueryRow("SELECT group_concat(payload) FROM video_info").Scan(&kept); err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"秘密の組", "秘密の種類", "秘密の札", "秘密の監督"} {
		if strings.Contains(kept, word) {
			t.Errorf("kept %q", word)
		}
	}
	if files() != disk {
		t.Error("the files changed")
	}

	c.auth = token
	body := m{"items": []m{{"id": "a", "version": "v"}}, "number": 0}
	one := m{"version": "v"}
	for _, r := range []struct {
		method, path string
		body         any
	}{
		{"GET", "?view=same", nil}, {"POST", "/accept", body}, {"POST", "/a/accept", m{"version": "v", "number": 0}}, {"POST", "/a/reject", one},
		{"POST", "/a/remove", m{"version": "v", "wrong": true}}, {"POST", "/a/undo", one}, {"GET", "/a/cover", nil}, {"POST", "/resume", m{"number": 0}},
		{"GET", "/read", nil}, {"POST", "/read", nil}, {"DELETE", "/read", nil}, {"GET", "/trial", nil},
		{"PUT", "/trial", m{"items": body["items"]}}, {"PUT", "/scope", m{"all": true}},
	} {
		if rec := c.want(403, r.method, r.path, r.body); rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s may be cached", r.method, r.path)
		}
		c.srv.Settings.AdminToken = "" // a server without administrators
		c.want(403, r.method, r.path, r.body)
		c.srv.Settings.AdminToken = strings.Repeat("x", 24)
	}
}

func TestVideoInfoReading(t *testing.T) {
	t.Parallel()
	c := newClips(t, "ABC-123", "Other:ABC-123", "ABC-124", "Other:ABC-124", "ABC-125", "Other:ABC-125", "ABC-126", "Other:ABC-126")
	db := c.srv.Store.DB
	exec := func(q string) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	// A library that this version has not scanned yet.
	exec("DELETE FROM video_works")
	c.refused("scan", "POST", "/read", nil)
	if c.page("same").Scanned {
		t.Fatal("scanned")
	}
	c.scan()
	c.srv.scan.begin(time.Now())
	c.refused("scanning", "POST", "/read", nil)
	c.srv.scan.end(time.Now(), library.ScanResult{}, nil)

	c.put("ABC-124/movie.nfo", "<movie><title>")
	c.put("ABC-125/poster.jpg", "not a picture")
	if err := os.Remove(filepath.Join(c.root, "ABC-126", "movie.nfo")); err != nil {
		t.Fatal(err)
	}
	if job := c.read(); job.Total != 4 || job.Read != 2 || job.Unreadable != 1 || job.Missing != 1 {
		t.Fatalf("read: %+v", job)
	}
	for folder, why := range map[string]string{"ABC-124": library.NoneUnreadable, "ABC-126": library.NoneMissing} {
		if i := c.item("none", folder); i.None != why {
			t.Errorf("%s: %+v", folder, i)
		}
	}

	c.open()
	// Information without a usable picture is accepted like any other.
	plain := c.item("same", "ABC-125")
	if plain.Cover != "" {
		t.Fatalf("cover: %+v", plain)
	}
	c.want(200, "POST", "/accept", choose(0, false, plain))
	c.want(404, "GET", "/"+plain.ID+"/cover", nil)

	// What cannot be read later leaves what was read, and what is accepted.
	c.want(200, "POST", "/accept", choose(0, false, c.item("same", "ABC-123")))
	c.put("ABC-123/movie.nfo", "<broken")
	c.same("a broken file", func() { c.read() })
	c.put("ABC-123/movie.nfo", nfoFile("新しい題名", "Other:ABC-123"))
	c.read()
	if i := c.item("check", "ABC-123"); i.Title != "新しい題名" || !slices.Contains(i.Verdict.Reasons, "update") || c.shows("ABC-123").DisplayTitle != "題名 ABC-123" {
		t.Fatalf("update: %+v", i)
	}
	c.want(204, "DELETE", "/read", nil)

	for _, q := range []string{"", "?view=", "?view=all", "?view=same&limit=21", "?view=same&limit=0", "?view=same&offset=-1"} {
		req := httptest.NewRequest(http.MethodGet, videoInfoPath+q, nil)
		req.Header.Set("Authorization", "Bearer "+c.auth)
		rec := httptest.NewRecorder()
		c.h.ServeHTTP(rec, req)
		if rec.Code != 400 {
			t.Errorf("%q: %d", q, rec.Code)
		}
	}
}

// A device with a token of its own counts as what it was let in as, until it is cut off.
func TestVideoInfoByDevice(t *testing.T) {
	t.Parallel()
	c := newClips(t, "ABC-123", "Other:ABC-123", "ABC-124", "Other:ABC-124")
	c.read()
	c.open()
	l := &deviceLab{harness: c.harness, dir: t.TempDir(), logs: c.log}
	l.srv.Settings.PublicURL = byName
	if err := devices.Reset(l.dir, nil); err != nil {
		t.Fatal(err)
	}
	l.open()
	t.Cleanup(func() { l.srv.Devices.Close() })
	_, viewer := l.add(devices.Shared, "居間", devices.Viewer)
	id, admin := l.add(devices.Shared, "書斎", devices.Admin)

	first, second := c.item("same", "ABC-123"), c.item("same", "ABC-124")
	one := m{"version": first.Version, "number": 0, "wrong": false}
	// Every operation of the contract, so that a new one cannot be forgotten here.
	var all []struct {
		method, path string
		body         any
	}
	api, err := contract()
	if err != nil {
		t.Fatal(err)
	}
	for path, item := range api.doc.Paths.Map() {
		if !strings.HasPrefix(path, videoInfoPath) {
			continue
		}
		for method := range item.Operations() {
			var body any
			if method == "POST" || method == "PUT" {
				body = m{"items": choose(0, true, first)["items"], "version": first.Version, "number": 0, "wrong": false, "all": true}
			}
			all = append(all, struct {
				method, path string
				body         any
			}{method, strings.ReplaceAll(path, "{infoId}", first.ID), body})
		}
	}
	if len(all) < 14 {
		t.Fatalf("only %d operations", len(all))
	}
	refused := func(what, auth, at string, code int) {
		t.Helper()
		c.same(what, func() {
			for _, r := range all {
				rec := l.call(at, auth, r.method, r.path, r.body)
				if rec.Code != code || strings.Contains(rec.Body.String(), "ABC-") {
					t.Errorf("%s: %s %s: %d %s", what, r.method, r.path, rec.Code, rec.Body)
				}
			}
		})
	}
	refused("a device that only watches", viewer, byName, 403)
	refused("the token of an administrator at another address", admin, byAddress, 401)

	l.want(200, l.call(byName, admin, "GET", videoInfoPath+"?view=same", nil))
	l.want(200, l.call(byName, admin, "GET", videoInfoPath+"/"+first.ID+"/cover", nil))
	l.want(200, l.call(byName, admin, "POST", videoInfoPath+"/"+first.ID+"/accept", one))
	l.want(200, l.call(byName, admin, "POST", videoInfoPath+"/accept", choose(0, false, second)))
	// What was accepted is for everybody.
	if rec := l.want(200, l.call(byName, viewer, "GET", mediaPath, nil)); !strings.Contains(rec.Body.String(), "題名 ABC-123") {
		t.Fatal(rec.Body)
	}
	l.want(200, l.call(byName, viewer, "GET", mediaPath+"/"+first.WorkID+"/cover", nil))

	l.want(200, l.call(byName, c.auth, "POST", devicesPath+"/"+id+"/revoke", m{"reason": "retired"}))
	refused("a device that was cut off", admin, byName, 401)
	l.want(401, l.call(byName, admin, "GET", mediaPath+"/"+first.WorkID+"/cover", nil))
}
