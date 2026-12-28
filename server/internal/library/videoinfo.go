package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Information about a video comes from the file next to it, and shows only once
// a person has accepted it. A work keeps its ID when another video takes the
// place of the one in its folder, so everything here is tied to the videos too.
//
// video_works has one row for a folder with videos, and keeps it while the folder
// is away. mark is what the last scan saw of the videos, empty once only other files
// are left: no information belongs to those. known is the mark a person
// last confirmed, or the first one read: while they differ, the video may have been
// replaced and the information left behind. current is the digest of what was read
// last, trial the mark of a work chosen for the trial.
//
// video_info has what was read, with the decisions. before, known_before and
// replaced_id take back the last one. At most one row of a work is accepted.
const videoInfoSchema = `
CREATE TABLE IF NOT EXISTS video_works (
 work_id TEXT PRIMARY KEY, mark TEXT NOT NULL, known TEXT NOT NULL DEFAULT '',
 current TEXT NOT NULL DEFAULT '', trial TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS video_info (
 id TEXT PRIMARY KEY, work_id TEXT NOT NULL, digest TEXT NOT NULL, mark TEXT NOT NULL, payload TEXT NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('pending','accepted','rejected','replaced')),
 before TEXT NOT NULL DEFAULT '', known_before TEXT NOT NULL DEFAULT '', replaced_id TEXT NOT NULL DEFAULT '',
 decided INTEGER NOT NULL DEFAULT 0, decided_at TEXT, UNIQUE(work_id, digest)
);
CREATE UNIQUE INDEX IF NOT EXISTS video_info_one ON video_info(work_id) WHERE state='accepted';
`

// The states of video_info.
const (
	infoPending  = "pending"
	infoAccepted = "accepted"
	infoRejected = "rejected"
)

// ErrVideoInfoChanged refuses a decision: something is not as the screen showed it.
var ErrVideoInfoChanged = errors.New("the information or the video has changed")

// videoFile is what a scan sees of a video without opening it.
type videoFile struct {
	name string
	size int64
	// Seconds only, and no file number: a copy to another disk keeps the works.
	// Another video of the same name, size and second is not noticed.
	seconds int64
}

// videoMark stands for the videos of one folder.
func videoMark(files []videoFile) string {
	files = slices.Clone(files)
	slices.SortFunc(files, func(a, b videoFile) int { return strings.Compare(a.name, b.name) })
	h := sha256.New()
	for _, f := range files {
		_, _ = fmt.Fprintf(h, "%q %d %d\n", f.name, f.size, f.seconds)
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// saveVideoMark records what a finished scan saw, and nothing that people decided.
func saveVideoMark(ctx context.Context, tx *sql.Tx, work, mark string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO video_works(work_id,mark) VALUES(?,?)
 ON CONFLICT(work_id) DO UPDATE SET mark=excluded.mark WHERE mark<>excluded.mark`, work, mark)
	return err
}

// clearVideoMark is for a folder that a scan saw without videos. Everything else
// stays, and counts again when the same videos are back.
func clearVideoMark(ctx context.Context, tx *sql.Tx, work string) error {
	_, err := tx.ExecContext(ctx, "UPDATE video_works SET mark='' WHERE work_id=? AND mark<>''", work)
	return err
}

// videoNow is what lies in the folder at this moment, read again for a decision.
type videoNow struct {
	mark string
	// digest is infoDigest of the information file and the cover, or empty.
	digest string
}

func infoDigest(mark, payload string) string {
	if payload == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(mark + "\x00" + payload))
	return hex.EncodeToString(sum[:16])
}

type infoRow struct {
	id, work, digest, mark, state, before, knownBefore, replaced string
	decided                                                      int64
	// Of the work.
	now, known, current, trial string
}

func readInfo(ctx context.Context, tx *sql.Tx, id string) (infoRow, error) {
	var r infoRow
	err := tx.QueryRowContext(ctx, `SELECT v.id,v.work_id,v.digest,v.mark,v.state,v.before,v.known_before,v.replaced_id,v.decided,w.mark,w.known,w.current,w.trial
 FROM video_info v JOIN video_works w USING(work_id) WHERE v.id=?`, id).Scan(&r.id, &r.work, &r.digest, &r.mark, &r.state, &r.before, &r.knownBefore, &r.replaced, &r.decided, &r.now, &r.known, &r.current, &r.trial)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrVideoInfoChanged
	}
	return r, err
}

func execAll(ctx context.Context, tx *sql.Tx, steps ...[]any) error {
	for _, s := range steps {
		if _, err := tx.ExecContext(ctx, s[0].(string), s[1:]...); err != nil {
			return err
		}
	}
	return nil
}

// putInfo keeps what was read for a work; an empty payload says that there is
// nothing to read. It accepts nothing, and what is accepted stays.
func putInfo(ctx context.Context, tx *sql.Tx, work, mark, payload string) error {
	var scanned string
	if err := tx.QueryRowContext(ctx, "SELECT mark FROM video_works WHERE work_id=?", work).Scan(&scanned); errors.Is(err, sql.ErrNoRows) || err == nil && scanned != mark {
		return ErrVideoInfoChanged
	} else if err != nil {
		return err
	}
	digest := infoDigest(mark, payload)
	steps := [][]any{{"UPDATE video_works SET current=?, known=CASE known WHEN '' THEN mark ELSE known END WHERE work_id=?", digest, work}}
	if digest != "" {
		// The same as before waits again if it only made way for something newer. What was rejected stays so.
		steps = append(steps, []any{`INSERT INTO video_info(id,work_id,digest,mark,payload,state) VALUES(?,?,?,?,?,'pending')
 ON CONFLICT(work_id,digest) DO UPDATE SET state='pending' WHERE state='replaced'`, infoDigest(work, digest), work, digest, mark, payload})
	}
	steps = append(steps, []any{"DELETE FROM video_info WHERE work_id=? AND state='pending' AND decided=0 AND digest<>?", work, digest})
	return execAll(ctx, tx, steps...)
}

// The lock of the trial, and the stop of accepting together. Neither row is
// there until a person decides.
const (
	videoScopeKey = "video_info_scope"
	videoStopKey  = "video_info_stop"
)

func stateValue(ctx context.Context, tx *sql.Tx, key string) (string, error) {
	var v string
	err := tx.QueryRowContext(ctx, "SELECT value FROM meta_state WHERE key=?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func setStateValue(ctx context.Context, tx *sql.Tx, key, value string) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO meta_state VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, value)
	return err
}

// infoOpen reports whether a work may be accepted: all may once an administrator
// has ended the trial, and only the chosen ones, with the same videos, before.
func infoOpen(ctx context.Context, tx *sql.Tx, r infoRow) (bool, error) {
	scope, err := stateValue(ctx, tx, videoScopeKey)
	return scope == scopeAll || r.trial != "" && r.trial == r.now, err
}

func decidedNow(ctx context.Context, tx *sql.Tx) (int64, string, error) {
	var n int64
	err := tx.QueryRowContext(ctx, "SELECT coalesce(max(decided),0)+1 FROM video_info").Scan(&n)
	return n, time.Now().UTC().Format(time.RFC3339), err
}

func refuseUnless(ok bool, err error) error {
	if err == nil && !ok {
		return ErrVideoInfoChanged
	}
	return err
}

// acceptInfo shows the information from now on. opened says that a person looked
// at this one work, which is asked for when its video may have been replaced.
func acceptInfo(ctx context.Context, tx *sql.Tx, id string, now videoNow, opened bool) error {
	r, err := readInfo(ctx, tx, id)
	if err != nil {
		return err
	}
	open, err := infoOpen(ctx, tx, r)
	if err := refuseUnless(open && r.state == infoPending && r.mark == r.now && r.now == now.mark &&
		r.digest == r.current && r.digest == now.digest && (opened || r.known == r.now), err); err != nil {
		return err
	}
	var old string
	if err := tx.QueryRowContext(ctx, "SELECT id FROM video_info WHERE work_id=? AND state='accepted'", r.work).Scan(&old); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	n, at, err := decidedNow(ctx, tx)
	if err != nil {
		return err
	}
	return execAll(ctx, tx,
		[]any{"UPDATE video_info SET state='replaced' WHERE id=?", old},
		[]any{"UPDATE video_info SET state='accepted',before='pending',known_before=?,replaced_id=?,decided=?,decided_at=? WHERE id=?", r.known, old, n, at, id},
		[]any{"UPDATE video_works SET known=mark WHERE work_id=?", r.work})
}

// dropInfo rejects what waits, or takes off what is accepted: state says which
// of the two the person saw. No other information takes its place.
func dropInfo(ctx context.Context, tx *sql.Tx, id, state string) error {
	r, err := readInfo(ctx, tx, id)
	if err := refuseUnless(r.state == state && (state == infoPending || state == infoAccepted), err); err != nil {
		return err
	}
	n, at, err := decidedNow(ctx, tx)
	if err != nil {
		return err
	}
	return execAll(ctx, tx, []any{"UPDATE video_info SET state='rejected',before=?,replaced_id='',decided=?,decided_at=? WHERE id=?", state, n, at, id})
}

// undoInfo takes back the last decision about a work, once.
func undoInfo(ctx context.Context, tx *sql.Tx, id string, now videoNow) error {
	r, err := readInfo(ctx, tx, id)
	if err != nil {
		return err
	}
	var last int64
	if err := tx.QueryRowContext(ctx, "SELECT max(decided) FROM video_info WHERE work_id=?", r.work).Scan(&last); err != nil {
		return err
	}
	open, err := infoOpen(ctx, tx, r)
	ok := r.before != "" && r.decided == last && r.now == now.mark
	if r.before == infoAccepted { // it would show again
		ok = ok && open && r.mark == r.now && r.digest == now.digest
	}
	if err := refuseUnless(ok, err); err != nil {
		return err
	}
	var steps [][]any
	back := ""
	if r.state == infoAccepted {
		steps = append(steps, []any{"UPDATE video_works SET known=? WHERE work_id=?", r.knownBefore, r.work})
		if r.replaced != "" {
			old, err := readInfo(ctx, tx, r.replaced)
			if err != nil {
				return err
			}
			// What it replaced comes back, unless that was about another video.
			if old.mark == old.now {
				if err := refuseUnless(open, nil); err != nil {
					return err
				}
				back = old.id
			}
		}
	}
	steps = append(steps, []any{"UPDATE video_info SET state=before,before='' WHERE id=?", id},
		[]any{"UPDATE video_info SET state='accepted' WHERE id=?", back})
	return execAll(ctx, tx, steps...)
}

// videoStop says whether accepting many works at once is stopped. A person who
// finds a wrong work stops it everywhere, and it takes a person to go on.
type videoStop struct {
	// Number grows with every stop and every resumption. A screen sends the one it
	// was made with, so that one from before a stop is refused after it, too.
	Number  int64
	Stopped bool
	// Cause is the information that was wrong, the last one if there were several.
	Cause string
}

func readVideoStop(ctx context.Context, tx *sql.Tx) (videoStop, error) {
	v, err := stateValue(ctx, tx, videoStopKey)
	if err != nil || v == "" {
		return videoStop{}, err
	}
	number, rest, _ := strings.Cut(v, " ")
	n, err := strconv.ParseInt(number, 10, 64)
	if err != nil {
		return videoStop{}, fmt.Errorf("%s: %w", videoStopKey, err)
	}
	cause, stopped := strings.CutPrefix(rest, "stop ")
	if !stopped {
		cause = ""
	}
	return videoStop{n, stopped, cause}, nil
}

// wrongInfo takes accepted information off because it is about another work. The
// caller must be in one transaction with it: it also stops accepting together.
func wrongInfo(ctx context.Context, tx *sql.Tx, id string) error {
	if err := dropInfo(ctx, tx, id, infoAccepted); err != nil {
		return err
	}
	stop, err := readVideoStop(ctx, tx)
	if err != nil {
		return err
	}
	return setStateValue(ctx, tx, videoStopKey, fmt.Sprintf("%d stop %s", stop.Number+1, id))
}

// resumeVideoInfo allows accepting together again. seen is the number the person
// saw: one who has not seen the last wrong work cannot go on.
func resumeVideoInfo(ctx context.Context, tx *sql.Tx, seen int64) error {
	stop, err := readVideoStop(ctx, tx)
	if err := refuseUnless(stop.Stopped && stop.Number == seen, err); err != nil {
		return err
	}
	return setStateValue(ctx, tx, videoStopKey, fmt.Sprintf("%d go", stop.Number+1))
}
