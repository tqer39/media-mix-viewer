package library

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/tqer39/media-mix-viewer/server/internal/archive"
	"github.com/tqer39/media-mix-viewer/server/internal/videomatch"
	"github.com/tqer39/media-mix-viewer/server/internal/videoname"
)

// VideoInfoLimit is how many works one request accepts, and one page shows.
const VideoInfoLimit = 20

// VideoTrialLimit is how many works the trial has.
const VideoTrialLimit = 5

var (
	// ErrVideoInfoStopped refuses to accept many at once, until a person resumes it.
	ErrVideoInfoStopped = errors.New("accepting together is stopped")
	// ErrVideoInfoLocked refuses a work outside the trial.
	ErrVideoInfoLocked = errors.New("the work is not in the trial")
	// ErrVideoInfoUnscanned asks for a scan by this version first.
	ErrVideoInfoUnscanned = errors.New("scan the videos first")
	// ErrVideoInfoInput is a request that no screen makes.
	ErrVideoInfoInput = errors.New("invalid choice of works")
)

// VideoView is one list of the review.
type VideoView string

const (
	ViewSame      VideoView = "same"      // can be selected all at once
	ViewCheck     VideoView = "check"     // one by one
	ViewDifferent VideoView = "different" // has to be opened
	ViewNone      VideoView = "none"      // nothing to decide
	ViewAccepted  VideoView = "accepted"
)

var viewOf = map[videomatch.Color]VideoView{videomatch.Green: ViewSame, videomatch.Yellow: ViewCheck, videomatch.Red: ViewDifferent}

// Why there is nothing to decide about a work.
const (
	NoneMissing    = "missing"    // no information file
	NoneUnread     = "unread"     // not read yet
	NoneStale      = "stale"      // the video changed since
	NoneUnreadable = "unreadable" // the last reading failed
	NoneRejected   = "rejected"   // rejected or taken off
)

// VideoInfoItem is one entry of the review, for administrators only.
type VideoInfoItem struct {
	// ID is of the information, and empty where there is none.
	ID     string `json:"id"`
	WorkID string `json:"workId"`
	State  string `json:"state"`
	// Version stands for all the screen showed. Send it back with a decision.
	Version string `json:"version"`
	Folder  string `json:"folder"`
	// Title is the one lists show once this is accepted.
	Title     string   `json:"title"`
	Code      string   `json:"code,omitempty"`
	Tag       string   `json:"tag,omitempty"`
	Source    string   `json:"source,omitempty"`
	Studio    string   `json:"studio,omitempty"`
	Premiered string   `json:"premiered,omitempty"`
	Actors    []string `json:"actors,omitempty"`
	// Cover is the version of the picture.
	Cover   string              `json:"cover,omitempty"`
	Verdict *videomatch.Verdict `json:"verdict,omitempty"`
	Marks   []videomatch.Reason `json:"marks,omitempty"`
	None    string              `json:"none,omitempty"`
	// Others are the folders of the works that have the same ID or number.
	Others []string `json:"others,omitempty"`
	Undo   bool     `json:"undo"`
	Trial  bool     `json:"trial"`
	Tracks []Track  `json:"tracks"`
}

// VideoBulk says whether many works can be accepted at once.
type VideoBulk struct {
	Number  int64 `json:"number"`
	Stopped bool  `json:"stopped"`
}

// VideoCount is how many candidates have the same color and reasons.
type VideoCount struct {
	View    VideoView           `json:"view"`
	Result  videomatch.Result   `json:"result,omitempty"`
	Reasons []videomatch.Reason `json:"reasons,omitempty"`
	None    string              `json:"none,omitempty"`
	Source  string              `json:"source,omitempty"`
	Count   int                 `json:"count"`
}

// VideoInfoPage is one window of a list, with the numbers of all of them.
type VideoInfoPage struct {
	Items  []VideoInfoItem   `json:"items"`
	Total  int               `json:"total"`
	Views  map[VideoView]int `json:"views"`
	Counts []VideoCount      `json:"counts"`
	Bulk   VideoBulk         `json:"bulk"`
	// All is false during the trial. The lists then have the chosen works only.
	All   bool `json:"all"`
	Trial int  `json:"trial"`
	// Scanned is false until this version has scanned every video.
	Scanned bool `json:"scanned"`
}

// videoWork is a folder with videos that viewers can see.
type videoWork struct {
	id, root, folder, identity, manual string
	tracks                             []Track
	mark, known, current, trial        string
	scanned                            bool

	name    string // the folder's own
	names   workName
	folderN []videoname.Written
	filesN  []videoname.Written
	code    string // the one number of the folder name
	several bool
}

// playable says that a browser shows at least one of the videos.
func (w *videoWork) playable() bool {
	return slices.ContainsFunc(w.tracks, func(t Track) bool { return strings.HasPrefix(t.Mime, "video/") })
}

type videoRow struct {
	infoRow
	payload videoPayload
	tagText string
}

// videoState is everything a decision depends on, from one transaction.
type videoState struct {
	works map[string]*videoWork
	rows  map[string]*videoRow
	stop  videoStop
	all   bool

	pending, accepted map[string]*videoRow // by work, about the video that is there
	before, updates   map[string]bool
	set               *videomatch.Set
	byTag             map[string][]string // folder names by identifier and by number
	last              map[string]int64    // the last decision about a work
	// trials counts the places of the trial that are taken. One stays taken while
	// its work is away or its mount is off: it may come back.
	trials int
	codes  map[string]int
	byWork map[string][]*videoRow
	order  []*videoWork
	failed map[string]bool
}

func (s *Store) loadVideoState(ctx context.Context, tx *sql.Tx) (*videoState, error) {
	st := &videoState{works: map[string]*videoWork{}, rows: map[string]*videoRow{}, failed: s.videoFailures()}
	if err := s.loadVideoWorks(ctx, tx, st, ""); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT v.id,v.work_id,v.digest,v.mark,v.state,v.before,v.known_before,v.replaced_id,v.decided,w.mark,w.known,w.current,w.trial,v.payload
 FROM video_info v JOIN video_works w USING(work_id)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r videoRow
		var raw string
		if err := rows.Scan(&r.id, &r.work, &r.digest, &r.mark, &r.state, &r.before, &r.knownBefore, &r.replaced, &r.decided, &r.now, &r.known, &r.current, &r.trial, &raw); err != nil {
			return nil, err
		}
		if st.works[r.work] == nil {
			continue
		}
		if err := json.Unmarshal([]byte(raw), &r.payload); err != nil {
			return nil, err
		}
		var tags []string
		for _, t := range r.payload.Tags {
			tags = append(tags, t.Text)
		}
		r.tagText = strings.Join(tags, " / ")
		st.rows[r.id] = &r
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if st.stop, err = readVideoStop(ctx, tx); err != nil {
		return nil, err
	}
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM video_works WHERE trial<>''").Scan(&st.trials); err != nil {
		return nil, err
	}
	scope, err := stateValue(ctx, tx, videoScopeKey)
	st.all = scope == scopeAll
	st.judge()
	return st, err
}

// loadVideoWorks reads the works that viewers can see: one, or all.
func (s *Store) loadVideoWorks(ctx context.Context, tx *sql.Tx, st *videoState, id string) error {
	rows, err := tx.QueryContext(ctx, `SELECT p.id,p.root,p.folder,p.tracks,i.identity,coalesce(m.manual_title,''),
 coalesce(w.mark,''),coalesce(w.known,''),coalesce(w.current,''),coalesce(w.trial,''),w.work_id IS NOT NULL
 FROM playback p JOIN mounts r ON r.id=p.root JOIN mount_identity i ON i.id=p.root
 LEFT JOIN work_meta m ON m.work_id=p.id LEFT JOIN video_works w ON w.work_id=p.id
 WHERE r.enabled AND r.configured AND (?1='' OR p.id=?1)`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var w videoWork
		var raw string
		if err := rows.Scan(&w.id, &w.root, &w.folder, &raw, &w.identity, &w.manual, &w.mark, &w.known, &w.current, &w.trial, &w.scanned); err != nil {
			return err
		}
		if m, ok := s.Mount(w.root); !ok || (m.Kind != "audio" && m.Kind != "video") {
			continue
		}
		if err := json.Unmarshal([]byte(raw), &w.tracks); err != nil {
			return err
		}
		videos := slices.DeleteFunc(slices.Clone(w.tracks), func(t Track) bool { return !isVideo(t) })
		if len(videos) == 0 {
			continue
		}
		w.name, w.several = publicPlaybackTitle(w.folder), len(videos) > 1
		w.names, _ = nameWork(w.folder, w.tracks)
		if w.folder != "." { // files right in the mount have no folder that names them
			w.folderN = videoname.Codes(w.name)
		}
		w.code = videomatch.Folder(w.folderN)
		for _, t := range videos {
			w.filesN = append(w.filesN, videoname.Codes(t.Name)...)
		}
		st.works[w.id] = &w
	}
	return rows.Err()
}

func (st *videoState) judge() {
	st.pending, st.accepted, st.byWork = map[string]*videoRow{}, map[string]*videoRow{}, map[string][]*videoRow{}
	st.before, st.updates, st.last = map[string]bool{}, map[string]bool{}, map[string]int64{}
	for _, r := range st.rows {
		st.byWork[r.work] = append(st.byWork[r.work], r)
		st.last[r.work] = max(st.last[r.work], r.decided)
		switch {
		case r.state == infoRejected:
			st.before[r.work] = true
		case r.state == infoAccepted:
			st.updates[r.work] = true
			if r.mark == r.now {
				st.accepted[r.work] = r
			}
		case r.state == infoPending && r.mark == r.now && r.digest == r.current:
			st.pending[r.work] = r
		}
	}
	st.codes = map[string]int{}
	st.byTag = map[string][]string{}
	for _, w := range st.works {
		if w.code != "" {
			st.codes[w.code]++
			st.byTag[w.code] = append(st.byTag[w.code], w.name)
		}
	}
	var all []videomatch.Row
	for _, rows := range []map[string]*videoRow{st.accepted, st.pending} {
		for _, r := range rows {
			all = append(all, st.row(r))
			for _, key := range videomatch.Keys(r.payload.Tags) {
				if name := st.works[r.work].name; !slices.Contains(st.byTag[key], name) {
					st.byTag[key] = append(st.byTag[key], name)
				}
			}
		}
	}
	st.set = videomatch.Collect(all)
}

func (st *videoState) row(r *videoRow) videomatch.Row {
	w := st.works[r.work]
	return videomatch.Row{
		Work: r.work, Accepted: r.state == infoAccepted, Folder: w.code, Tags: r.payload.Tags, Titled: r.payload.Title != "",
		Files: w.filesN, Several: w.several, MoreInfo: r.payload.MoreInfo, Twin: w.code != "" && st.codes[w.code] > 1,
		Clash: videomatch.Clash(w.folderN, w.filesN), Replaced: w.known != w.mark, Before: st.before[r.work], Update: st.updates[r.work],
	}
}

func hashed(parts ...any) string {
	raw, _ := json.Marshal(parts)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

// record is the version of the decisions about one work. What the other works
// say does not count here, so that wrong information can always be taken off.
func (st *videoState) record(r *videoRow) string {
	accepted := ""
	for _, o := range st.of(r.work) {
		if o.state == infoAccepted {
			accepted = o.id
		}
	}
	return hashed(r.id, r.state, r.before, r.decided, st.last[r.work], accepted)
}

func (st *videoState) item(r *videoRow) VideoInfoItem {
	w := st.works[r.work]
	p := r.payload
	out := VideoInfoItem{
		ID: r.id, WorkID: r.work, State: r.state, Folder: w.name, Code: w.names.Code, Tag: r.tagText, Source: videomatch.Source(p.Tags),
		Title: cmp.Or(w.manual, p.Title, w.names.DisplayTitle), Studio: p.Studio, Premiered: p.Premiered, Actors: p.Actors,
		Undo: r.before != "" && r.decided == st.last[r.work], Trial: w.trial != "" && w.trial == w.mark, Tracks: w.tracks,
	}
	if p.Cover != nil {
		out.Cover = p.Cover.Hash[:16]
	}
	own := st.row(r)
	switch {
	case st.pending[r.work] == r:
		v := st.set.Judge(own)
		out.Verdict = &v
	case st.accepted[r.work] == r:
		v := videomatch.Verdict{Result: videomatch.Compare(w.code, p.Tags)}
		out.Verdict, out.Marks = &v, st.set.Marks(own)
	case r.state == infoRejected && r.mark == r.now:
		out.None = NoneRejected
	default:
		out.None = NoneStale
	}
	why := slices.Clone(out.Marks)
	if out.Verdict != nil {
		why = append(why, out.Verdict.Reasons...)
	}
	add := func(key string) {
		for _, name := range st.byTag[key] {
			if name != w.name && !slices.Contains(out.Others, name) {
				out.Others = append(out.Others, name)
			}
		}
	}
	if slices.Contains(why, videomatch.Shared) || slices.Contains(why, videomatch.Alias) {
		for _, key := range videomatch.Keys(p.Tags) {
			add(key)
		}
	}
	if slices.Contains(why, videomatch.Twin) {
		add(w.code)
	}
	slices.SortFunc(out.Others, archive.NaturalCompare)
	// The part behind the dot is about accepting only, see record.
	out.Version = st.record(r) + "." + hashed(r.now, r.known, r.current, out.Verdict, out.Others)
	return out
}

// blank is a work without anything to decide.
func (st *videoState) blank(w *videoWork) VideoInfoItem {
	out := VideoInfoItem{WorkID: w.id, Folder: w.name, Code: w.names.Code, Title: cmp.Or(w.manual, w.names.DisplayTitle), Tracks: w.tracks, None: NoneMissing}
	switch {
	case st.failed[w.id]:
		out.None = NoneUnreadable
	case w.known == "":
		out.None = NoneUnread
	case w.current == "" && w.known != w.mark:
		out.None = NoneStale
	}
	return out
}

// lists sorts every work into the views.
func (st *videoState) lists() map[VideoView][]VideoInfoItem {
	out := map[VideoView][]VideoInfoItem{}
	only := !st.all && st.trials > 0
	for _, w := range st.sorted() {
		if only && w.trial == "" {
			continue
		}
		pending, accepted := st.pending[w.id], st.accepted[w.id]
		if accepted != nil {
			out[ViewAccepted] = append(out[ViewAccepted], st.item(accepted))
		}
		if pending != nil {
			i := st.item(pending)
			out[viewOf[i.Verdict.Color]] = append(out[viewOf[i.Verdict.Color]], i)
		}
		if pending != nil || accepted != nil {
			continue
		}
		i := st.blank(w)
		// What was read last may have been decided about, or be about another video.
		if at := slices.IndexFunc(st.of(w.id), func(r *videoRow) bool { return r.digest == w.current }); at >= 0 && i.None != NoneUnreadable {
			i = st.item(st.of(w.id)[at])
		}
		out[ViewNone] = append(out[ViewNone], i)
	}
	kind := func(i VideoInfoItem) string { return hashed(i.count()) }
	order := map[string]int{}
	for _, view := range []VideoView{ViewCheck, ViewDifferent, ViewNone} {
		for _, i := range out[view] {
			order[kind(i)]++
		}
	}
	// Alike ones stand together, the most frequent kind first.
	for _, view := range []VideoView{ViewCheck, ViewDifferent, ViewNone} {
		slices.SortStableFunc(out[view], func(a, b VideoInfoItem) int {
			x, y := kind(a), kind(b)
			return cmp.Or(order[y]-order[x], strings.Compare(x, y))
		})
	}
	// The same letters together show other digits in front.
	slices.SortStableFunc(out[ViewSame], func(a, b VideoInfoItem) int {
		return archive.NaturalCompare(st.works[a.WorkID].code, st.works[b.WorkID].code)
	})
	if cause := st.rows[st.stop.Cause]; st.stop.Stopped && cause != nil {
		from, result := videomatch.Source(cause.payload.Tags), videomatch.Compare(st.works[cause.work].code, cause.payload.Tags)
		alike := func(i VideoInfoItem) int {
			if i.Source == from && i.Verdict.Result == result {
				return 0
			}
			return 1
		}
		slices.SortStableFunc(out[ViewAccepted], func(a, b VideoInfoItem) int { return alike(a) - alike(b) })
	}
	return out
}

func (i VideoInfoItem) count() VideoCount {
	c := VideoCount{View: ViewNone, None: i.None, Source: i.Source}
	if i.Verdict != nil {
		c.View, c.Result, c.Reasons = viewOf[i.Verdict.Color], i.Verdict.Result, i.Verdict.Reasons
	}
	if i.State == infoAccepted {
		c.View, c.Reasons = ViewAccepted, i.Marks
	}
	return c
}

func (st *videoState) sorted() []*videoWork {
	if st.order == nil {
		for _, w := range st.works {
			st.order = append(st.order, w)
		}
		slices.SortFunc(st.order, func(a, b *videoWork) int {
			return cmp.Or(archive.NaturalCompare(a.name, b.name), strings.Compare(a.id, b.id))
		})
	}
	return st.order
}

func (st *videoState) of(work string) []*videoRow { return st.byWork[work] }

func (st *videoState) scannedAll() bool {
	for _, w := range st.works {
		if !w.scanned {
			return false
		}
	}
	return true
}

// inVideoTx runs f on the state, and commits what it did.
func inVideoTx[T any](ctx context.Context, s *Store, f func(*sql.Tx, *videoState) (T, error)) (T, error) {
	var zero T
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	defer func() { _ = tx.Rollback() }()
	st, err := s.loadVideoState(ctx, tx)
	if err != nil {
		return zero, err
	}
	out, err := f(tx, st)
	if err != nil {
		return zero, err
	}
	return out, tx.Commit()
}

// VideoInfo gives one window of a list of the review.
func (s *Store) VideoInfo(ctx context.Context, view VideoView, w Window) (VideoInfoPage, error) {
	st, err := inVideoTx(ctx, s, func(_ *sql.Tx, st *videoState) (*videoState, error) { return st, nil })
	if err != nil {
		return VideoInfoPage{}, err
	}
	lists := st.lists()
	out := VideoInfoPage{Items: Slice(lists[view], w), Total: len(lists[view]), Views: map[VideoView]int{}, Counts: []VideoCount{},
		Bulk: VideoBulk{st.stop.Number, st.stop.Stopped}, All: st.all, Trial: st.trials, Scanned: st.scannedAll()}
	if out.Items == nil {
		out.Items = []VideoInfoItem{}
	}
	at := map[string]int{}
	for _, v := range []VideoView{ViewSame, ViewCheck, ViewDifferent, ViewNone, ViewAccepted} {
		out.Views[v] = len(lists[v])
		for _, i := range lists[v] {
			c := i.count()
			key := hashed(c)
			if _, ok := at[key]; !ok {
				at[key] = len(out.Counts)
				out.Counts = append(out.Counts, c)
			}
			out.Counts[at[key]].Count++
		}
	}
	return out, nil
}

// VideoChoice is one work of a request to accept.
type VideoChoice struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	// Each says that a person ticked this one, not all of the page.
	Each bool `json:"each"`
}

// VideoInfoChange is what a decision left behind.
type VideoInfoChange struct {
	Items []VideoInfoItem `json:"items"`
	Bulk  VideoBulk       `json:"bulk"`
}

func (s *Store) changedVideos(ctx context.Context, tx *sql.Tx, ids []string) (VideoInfoChange, error) {
	st, err := s.loadVideoState(ctx, tx)
	if err != nil {
		return VideoInfoChange{}, err
	}
	out := VideoInfoChange{Items: []VideoInfoItem{}, Bulk: VideoBulk{st.stop.Number, st.stop.Stopped}}
	for _, id := range ids {
		if r := st.rows[id]; r != nil {
			out.Items = append(out.Items, st.item(r))
		}
	}
	return out, nil
}

// readForDecision reads the folders of the given information again. It happens
// before the transaction, which must never wait for a disk.
func (s *Store) readForDecision(ctx context.Context, ids []string) (map[string]videoNow, error) {
	works, err := inVideoTx(ctx, s, func(_ *sql.Tx, st *videoState) (map[string]videoWork, error) {
		out := map[string]videoWork{}
		for _, id := range ids {
			r := st.rows[id]
			if r == nil {
				return nil, ErrVideoInfoChanged
			}
			out[id] = *st.works[r.work]
		}
		return out, nil
	})
	if err != nil {
		return nil, err
	}
	out := map[string]videoNow{}
	for _, id := range ids {
		read, err := s.readVideo(ctx, works[id])
		if errors.Is(err, errVideoUnreadable) {
			return nil, ErrVideoInfoChanged
		}
		if err != nil {
			return nil, err
		}
		out[id] = read.now()
	}
	return out, nil
}

// AcceptVideos accepts the works a person chose from a list: all of them or, if
// anything is not as the screen showed it, none.
func (s *Store) AcceptVideos(ctx context.Context, choices []VideoChoice, number int64) (VideoInfoChange, error) {
	var ids []string
	for _, c := range choices {
		if c.ID == "" || slices.Contains(ids, c.ID) {
			return VideoInfoChange{}, ErrVideoInfoInput
		}
		ids = append(ids, c.ID)
	}
	if len(ids) == 0 || len(ids) > VideoInfoLimit {
		return VideoInfoChange{}, ErrVideoInfoInput
	}
	now, err := s.readForDecision(ctx, ids)
	if err != nil {
		return VideoInfoChange{}, err
	}
	return inVideoTx(ctx, s, func(tx *sql.Tx, st *videoState) (VideoInfoChange, error) {
		if st.stop.Stopped {
			return VideoInfoChange{}, ErrVideoInfoStopped
		}
		if st.stop.Number != number { // a screen from before a stop
			return VideoInfoChange{}, ErrVideoInfoChanged
		}
		var items []VideoInfoItem
		for _, c := range choices {
			r := st.rows[c.ID]
			if r == nil || st.pending[r.work] != r {
				return VideoInfoChange{}, ErrVideoInfoChanged
			}
			i := st.item(r)
			if i.Version != c.Version {
				return VideoInfoChange{}, ErrVideoInfoChanged
			}
			if !st.all && !i.Trial {
				return VideoInfoChange{}, ErrVideoInfoLocked
			}
			items = append(items, i)
		}
		// Only now: a work that turned red behind the screen is a change, not a mistake.
		for n, i := range items {
			if i.Verdict.Color == videomatch.Red || i.Verdict.Color == videomatch.Yellow && !choices[n].Each {
				return VideoInfoChange{}, ErrVideoInfoInput
			}
		}
		for _, id := range ids {
			if err := acceptInfo(ctx, tx, id, now[id], false); err != nil {
				return VideoInfoChange{}, err
			}
		}
		return s.changedVideos(ctx, tx, ids)
	})
}

// AcceptVideo accepts a work that a person opened, whatever its color. It goes on
// while accepting together is stopped, but not from a screen of before.
func (s *Store) AcceptVideo(ctx context.Context, id, version string, number int64) (VideoInfoChange, error) {
	now, err := s.readForDecision(ctx, []string{id})
	if err != nil {
		return VideoInfoChange{}, err
	}
	return inVideoTx(ctx, s, func(tx *sql.Tx, st *videoState) (VideoInfoChange, error) {
		if st.stop.Number != number {
			return VideoInfoChange{}, ErrVideoInfoChanged
		}
		r := st.rows[id]
		if r == nil || st.pending[r.work] != r || st.item(r).Version != version {
			return VideoInfoChange{}, ErrVideoInfoChanged
		}
		if w := st.works[r.work]; !st.all && (w.trial == "" || w.trial != w.mark) {
			return VideoInfoChange{}, ErrVideoInfoLocked
		}
		if err := acceptInfo(ctx, tx, id, now[id], true); err != nil {
			return VideoInfoChange{}, err
		}
		return s.changedVideos(ctx, tx, []string{id})
	})
}

// decideVideo runs one decision that only depends on the record of the work.
func (s *Store) decideVideo(ctx context.Context, id, version string, f func(*sql.Tx) error) (VideoInfoChange, error) {
	return inVideoTx(ctx, s, func(tx *sql.Tx, st *videoState) (VideoInfoChange, error) {
		r := st.rows[id]
		record, _, _ := strings.Cut(version, ".")
		if r == nil || st.record(r) != record {
			return VideoInfoChange{}, ErrVideoInfoChanged
		}
		if err := f(tx); err != nil {
			return VideoInfoChange{}, err
		}
		return s.changedVideos(ctx, tx, []string{id})
	})
}

// RejectVideo keeps information from being offered again.
func (s *Store) RejectVideo(ctx context.Context, id, version string) (VideoInfoChange, error) {
	return s.decideVideo(ctx, id, version, func(tx *sql.Tx) error { return dropInfo(ctx, tx, id, infoPending) })
}

// RemoveVideo takes accepted information off. wrong says that it was about
// another work, which stops accepting together at the same moment.
func (s *Store) RemoveVideo(ctx context.Context, id, version string, wrong bool) (VideoInfoChange, error) {
	return s.decideVideo(ctx, id, version, func(tx *sql.Tx) error {
		if wrong {
			return wrongInfo(ctx, tx, id)
		}
		return dropInfo(ctx, tx, id, infoAccepted)
	})
}

// UndoVideo takes back the last decision about a work.
func (s *Store) UndoVideo(ctx context.Context, id, version string) (VideoInfoChange, error) {
	now, err := s.readForDecision(ctx, []string{id})
	if err != nil {
		return VideoInfoChange{}, err
	}
	return s.decideVideo(ctx, id, version, func(tx *sql.Tx) error { return undoInfo(ctx, tx, id, now[id]) })
}

// ResumeVideos allows accepting together again.
func (s *Store) ResumeVideos(ctx context.Context, number int64) (VideoBulk, error) {
	return inVideoTx(ctx, s, func(tx *sql.Tx, _ *videoState) (VideoBulk, error) {
		if err := resumeVideoInfo(ctx, tx, number); err != nil {
			return VideoBulk{}, err
		}
		stop, err := readVideoStop(ctx, tx)
		return VideoBulk{stop.Number, stop.Stopped}, err
	})
}

const (
	scopeAll   = "all"
	scopeTrial = "trial"
)

// SetVideoScope ends the trial or goes back to it. It accepts nothing.
func (s *Store) SetVideoScope(ctx context.Context, all bool) error {
	_, err := inVideoTx(ctx, s, func(tx *sql.Tx, _ *videoState) (any, error) {
		scope := scopeTrial
		if all {
			scope = scopeAll
		}
		return nil, setStateValue(ctx, tx, videoScopeKey, scope)
	})
	return err
}

// VideoTrialGroup offers works of one kind for the trial.
type VideoTrialGroup struct {
	View   VideoView         `json:"view"`
	Result videomatch.Result `json:"result"`
	Source string            `json:"source,omitempty"`
	Items  []VideoInfoItem   `json:"items"`
}

// VideoTrial offers works for the trial, those least supported by others first.
// Only works that the browser can play: looking is the one real check.
func (s *Store) VideoTrial(ctx context.Context) ([]VideoTrialGroup, error) {
	st, err := inVideoTx(ctx, s, func(_ *sql.Tx, st *videoState) (*videoState, error) { return st, nil })
	if err != nil {
		return nil, err
	}
	var rows []*videoRow
	for _, w := range st.sorted() {
		if r := st.pending[w.id]; r != nil && w.playable() {
			rows = append(rows, r)
		}
	}
	slices.SortStableFunc(rows, func(a, b *videoRow) int { return st.set.Rank(st.row(a)) - st.set.Rank(st.row(b)) })
	out := []VideoTrialGroup{}
	for _, r := range rows {
		i := st.item(r)
		g := VideoTrialGroup{View: viewOf[i.Verdict.Color], Result: i.Verdict.Result}
		if g.View == ViewSame {
			g.Source = i.Source
		}
		at := slices.IndexFunc(out, func(o VideoTrialGroup) bool { return o.View == g.View && o.Result == g.Result && o.Source == g.Source })
		if at < 0 {
			at = len(out)
			out = append(out, g)
		}
		if len(out[at].Items) < VideoTrialLimit {
			out[at].Items = append(out[at].Items, i)
		}
	}
	views := []VideoView{ViewSame, ViewCheck, ViewDifferent}
	slices.SortStableFunc(out, func(a, b VideoTrialGroup) int { return slices.Index(views, a.View) - slices.Index(views, b.View) })
	return out, nil
}

// ChooseTrial adds works to the trial, tied to the videos they have now. None
// leaves it again: five wrong ones are not to be replaced by five others.
func (s *Store) ChooseTrial(ctx context.Context, choices []VideoChoice) error {
	if len(choices) == 0 || len(choices) > VideoTrialLimit {
		return ErrVideoInfoInput
	}
	_, err := inVideoTx(ctx, s, func(tx *sql.Tx, st *videoState) (any, error) {
		seen := map[string]bool{}
		for _, c := range choices {
			r := st.rows[c.ID]
			if r == nil || st.pending[r.work] != r || st.item(r).Version != c.Version {
				return nil, ErrVideoInfoChanged
			}
			w := st.works[r.work]
			if seen[r.work] || !w.playable() {
				return nil, ErrVideoInfoInput
			}
			if w.trial != "" {
				return nil, ErrVideoInfoLocked
			}
			seen[r.work] = true
		}
		if st.trials+len(seen) > VideoTrialLimit {
			return nil, ErrVideoInfoLocked
		}
		for work := range seen {
			if err := execAll(ctx, tx, []any{"UPDATE video_works SET trial=mark WHERE work_id=?", work}); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
	return err
}

// VideoReading counts what a run has read so far. No names: it is logged.
type VideoReading struct {
	Total      int `json:"total"`
	Read       int `json:"read"`
	Missing    int `json:"missing"`
	Unreadable int `json:"unreadable"`
}

func (s *Store) videoFailures() map[string]bool {
	out := map[string]bool{}
	s.videoFailed.Range(func(k, _ any) bool { out[k.(string)] = true; return true })
	return out
}

// ReadVideos reads the information next to every video, for people to decide
// about. Viewers see no difference. A work that cannot be read keeps what it has.
func (s *Store) ReadVideos(ctx context.Context, progress func(VideoReading)) (VideoReading, error) {
	var n VideoReading
	works, err := inVideoTx(ctx, s, func(_ *sql.Tx, st *videoState) ([]*videoWork, error) {
		if !st.scannedAll() {
			return nil, ErrVideoInfoUnscanned
		}
		return st.sorted(), nil
	})
	if err != nil {
		return n, err
	}
	n.Total = len(works)
	progress(n)
	away := map[string]bool{} // mounts that did not answer are not asked for every work
	for _, w := range works {
		read, err := videoRead{}, ErrUnavailable
		if !away[w.root] {
			read, err = s.readVideo(ctx, *w)
		}
		if err == nil {
			err = s.putVideo(ctx, w.id, read)
		}
		switch {
		case ctx.Err() != nil:
			return n, ctx.Err()
		case errors.Is(err, errVideoUnreadable), errors.Is(err, ErrUnavailable), errors.Is(err, ErrVideoInfoChanged):
			// Changed since the scan: the next one settles it.
			away[w.root] = errors.Is(err, ErrUnavailable)
			n.Unreadable++
			s.videoFailed.Store(w.id, true)
		case err != nil:
			return n, err
		default:
			s.videoFailed.Delete(w.id)
			if read.payload == "" {
				n.Missing++
			} else {
				n.Read++
			}
		}
		progress(n)
	}
	return n, nil
}

func (s *Store) putVideo(ctx context.Context, work string, read videoRead) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := putInfo(ctx, tx, work, read.mark, read.payload); err != nil {
		return err
	}
	return tx.Commit()
}

// VideoCover opens the cover of information: any that an administrator reviews
// (id), or what viewers see of a work. The picture must be the one that was read.
func (s *Store) VideoCover(ctx context.Context, work, id string) ([]byte, string, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = tx.Rollback() }()
	var raw, mark string
	err = tx.QueryRowContext(ctx, `SELECT v.work_id,v.payload,v.mark FROM video_info v JOIN video_works w USING(work_id)
 WHERE v.mark=w.mark AND CASE WHEN ?1<>'' THEN v.id=?1 AND (v.state='accepted' OR v.digest=w.current) ELSE v.work_id=?2 AND v.state='accepted' END`, id, work).Scan(&work, &raw, &mark)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	st := &videoState{works: map[string]*videoWork{}}
	if err := s.loadVideoWorks(ctx, tx, st, work); err != nil {
		return nil, "", err
	}
	_ = tx.Rollback() // the disk may be slow
	var p videoPayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, "", err
	}
	w := st.works[work]
	if w == nil || p.Cover == nil {
		return nil, "", ErrNotFound
	}
	data, err := inVideoFolder(ctx, s, *w, func(f *videoFolder) ([]byte, error) {
		if f.mark() != mark {
			return nil, ErrNotFound
		}
		data, hash, err := f.cover(p.Cover.Name)
		if err == nil && hash != p.Cover.Hash {
			err = ErrNotFound
		}
		return data, err
	})
	if errors.Is(err, errVideoUnreadable) {
		err = ErrNotFound
	}
	return data, p.Cover.Hash, err
}

// VideoInfo is what viewers get of accepted information, besides the title. The
// review has a type of its own, so that nothing of it can slip in here.
type VideoInfo struct {
	Studio    string   `json:"studio,omitempty"`
	Premiered string   `json:"premiered,omitempty"`
	Actors    []string `json:"actors,omitempty"`
	// Cover changes with the picture; empty if there is none.
	Cover string `json:"cover,omitempty"`
}

// acceptedVideos reads what viewers see, of one work or all.
func (s *Store) acceptedVideos(ctx context.Context, id string) (map[string]videoPayload, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT v.work_id,v.payload FROM video_info v JOIN video_works w USING(work_id)
 WHERE v.state='accepted' AND v.mark=w.mark AND (?1='' OR v.work_id=?1)`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]videoPayload{}
	for rows.Next() {
		var work, raw string
		if err := rows.Scan(&work, &raw); err != nil {
			return nil, err
		}
		var p videoPayload
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			return nil, fmt.Errorf("video information: %w", err)
		}
		out[work] = p
	}
	return out, rows.Err()
}

// VideosScanned refuses until this version has scanned every video.
func (s *Store) VideosScanned(ctx context.Context) error {
	_, err := inVideoTx(ctx, s, func(_ *sql.Tx, st *videoState) (any, error) {
		if !st.scannedAll() {
			return nil, ErrVideoInfoUnscanned
		}
		return nil, nil
	})
	return err
}
