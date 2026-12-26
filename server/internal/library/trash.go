package library

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/archive"
	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
	"github.com/tqer39/media-mix-viewer/server/internal/moverclient"
)

// Deleting asks the mover to put the file of a book in the trash. Here the book then
// loses its row in books, as if a scan had not found it: progress, tags, collections
// and links have no foreign key and stay, so that a book that is put back under its old
// name gets all of it back. Nothing in this file removes such a row, whatever the mover
// says or does not say, and nothing takes a book for gone because a list lacks it.
//
// A row of trash_items is written before the mover is asked, and stays until the book is
// back in the catalogue. So after a crash or a lost answer SettleTrash knows what to ask
// about. An earlier version does not know the table and leaves it alone.
const trashSchema = `
CREATE TABLE IF NOT EXISTS trash_items (
 number TEXT PRIMARY KEY, marker TEXT NOT NULL, book_id TEXT NOT NULL, rel_path TEXT NOT NULL,
 title TEXT NOT NULL, series_title TEXT NOT NULL, size INTEGER NOT NULL, batch TEXT NOT NULL,
 state TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '', moved_at TEXT NOT NULL, checked_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS trash_items_batch ON trash_items(batch);
`

const (
	itemRequested = "requested" // the mover was asked, or is about to be
	itemTrashed   = "trashed"

	// MaxTrashBatch is the most books that one operation may move.
	MaxTrashBatch = 100
	trashTitles   = 12

	lookLimit     = 10 * time.Second
	registerLimit = 2 * time.Minute
)

// Reasons of this side, beside those of the mover.
const (
	reasonLook     = "viewer_cannot_look"
	reasonRegister = "viewer_cannot_register"
	reasonLost     = "viewer_record_lost"
	reasonPurged   = "viewer_purged"
	// reasonAway is never stored: the library is not there, so the next round has to look.
	reasonAway = "viewer_library_away"
)

// TrashError is why nothing was begun. Its text is shown.
type TrashError struct{ Code, Text string }

func (e TrashError) Error() string { return e.Text }

var trashTexts = map[string]string{
	"path":                "この場所の本は移せません",
	"limit_day":           "24時間に移せる冊数に達しています",
	"limit_total":         "ゴミ箱がいっぱいです",
	"changed":             "ファイルが変わっています。走査し直してください",
	"not_a_file":          "普通のファイルではないので移せません",
	"linked":              "ファイルに別の名前（ハードリンク）があるので移せません",
	"not_found":           "ファイルが見つかりません。走査し直してください",
	"folder_not_writable": "このフォルダーの本は移せません",
	"read_only":           "漫画の置き場に書き込めません",
	"no_space":            "漫画の置き場の空き容量が足りません",
	"other_disk":          "ゴミ箱と別のディスクにあるので移せません",
	"place_occupied":      "同じ場所に別の本があります",
	"folder_not_made":     "元のフォルダーを作れません",
	"io_error":            "ファイルの読み書きに失敗しました",
	"unknown_number":      "移動係に、この本の控えがありません",

	"check_different_file":           "要確認：ゴミ箱のファイルが控えと違います",
	"check_in_both_places":           "要確認：ゴミ箱と元の場所の両方にあります",
	"check_missing":                  "要確認：ゴミ箱にも元の場所にもありません",
	"check_cannot_look":              "要確認：移動係がファイルを確かめられません",
	"check_record_unreadable":        "要確認：移動係の控えを読めません",
	"check_book_without_open_record": "要確認：ゴミ箱に本がありますが、移動係の控えがありません",

	reasonLook:     "要確認：元の場所を確かめられません",
	reasonRegister: "要確認：ファイルは元の場所に戻りましたが、読み込めません。権限とファイルを確かめてください",
	reasonLost:     "要確認：移動係に、この本の控えがありません",
	reasonPurged:   "この版では扱えない状態です",
}

func trashText(code string) string {
	switch text := trashTexts[code]; {
	case code == "" || text != "":
		return text
	case strings.HasPrefix(code, "owner_"):
		return trashBlocks[TrashOther]
	default:
		return "移動係に断られました（" + code + "）"
	}
}

const trashElsewhere TrashState = "places"

// trashBlocks is what is shown while no book can be deleted.
var trashBlocks = map[TrashState]string{
	TrashStopped:   "削除の係が止まっています。今は隠すことだけできます",
	TrashUnknown:   "削除の係の準備ができていません。今は隠すことだけできます",
	TrashVersion:   "削除の係の版が合いません。今は隠すことだけできます",
	TrashOther:     "このゴミ箱は、別の DB が使っています。この画面からは削除できません",
	trashElsewhere: "本の置き場を、別の DB が使っています。この画面からは削除できません",
	TrashUnset:     "ゴミ箱を使う DB が、まだ決まっていません。管理画面の「この DB を本番で使う」で決めてください",
	TrashBroken:    "ゴミ箱を使う DB の記録が壊れています。管理画面の「この DB を本番で使う」で決め直してください",
	TrashNewer:     "ゴミ箱を使う DB の記録は、新しい版が書いたものです。今は隠すことだけできます",
	TrashUnsure:    "この DB が、ゴミ箱を使う DB かどうかを見分けられません。今は隠すことだけできます",
	TrashReplaced:  "DB のファイルが入れ替わりました。サーバーを起動し直してください",
}

// TrashReplaced: the path of the database names another file than at the start.
const TrashReplaced TrashState = "replaced"

// trashView is what the mover said just now, and why no book may be deleted.
type trashView struct {
	OwnerTrash
	blocked string
}

func (v trashView) answered() bool {
	switch v.State {
	case TrashStopped, TrashUnknown, TrashVersion, TrashReplaced:
		return false
	}
	return v.status.Marker != ""
}

// owned: only then may records be made for books that others may have put there.
func (v trashView) owned() bool { return v.answered() && v.blocked == "" }

// left is how many books the mover takes now.
func (v trashView) left() int {
	return max(0, min(v.status.TotalLimit-v.status.InTrash, v.status.DayLimit-v.status.LastDay))
}

func (v trashView) limitText() string {
	if v.status.InTrash >= v.status.TotalLimit {
		return "ゴミ箱がいっぱいです（" + thousands(v.status.TotalLimit) + "冊）"
	}
	return "24時間に移せる冊数（" + thousands(v.status.DayLimit) + "冊）に達しています"
}

func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// lookTrash compares the file of the database and all tags, makes none, and asks the
// mover. Every change begins with it.
func (s *Store) lookTrash(ctx context.Context) (trashView, error) {
	if s.Mover == nil {
		return trashView{}, ErrNotFound
	}
	s.owner.mu.Lock()
	v, err := s.survey(ctx, false)
	s.owner.mu.Unlock()
	if err != nil {
		return trashView{}, err
	}
	out := trashView{OwnerTrash: OwnerTrash{State: TrashReplaced}}
	if !v.swapped {
		out.OwnerTrash = s.askMover(ctx, v.counts())
		if out.State != TrashUnknown && out.State != TrashStopped && out.State != TrashVersion && !out.status.Ready {
			out.State = TrashUnknown
		}
	}
	switch {
	case out.State != TrashOwn:
		if out.blocked = trashBlocks[out.State]; out.blocked == "" {
			out.blocked = trashBlocks[TrashUnknown]
		}
	case v.any(func(p PlaceState) bool { return p == PlaceOther }):
		out.blocked = trashBlocks[trashElsewhere]
	}
	return out, nil
}

// TrashPreview is what deleting a choice would do.
type TrashPreview struct {
	// Batch names the operation that may follow. Sent twice, it moves nothing twice.
	Batch string `json:"batch"`
	// Revision names the exact volumes with their sizes and times.
	Revision   string         `json:"revision"`
	Books      int            `json:"books"`
	Series     int            `json:"series"`
	Missing    []SelectedWork `json:"missing"`
	Folderless bool           `json:"folderless"`
	// Hidden counts the hidden volumes of the chosen series, which stay.
	Hidden int   `json:"hidden"`
	Size   int64 `json:"size"`
	// Titles has the first few only.
	Titles []string `json:"titles"`
	// Reading counts the books that are begun and not finished.
	Reading int `json:"reading"`
	// Elsewhere counts the books of other places, which have no trash.
	Elsewhere int `json:"elsewhere"`
	// Limit is for one operation, Left for what the mover takes now.
	Limit      int `json:"limit"`
	Left       int `json:"left"`
	InTrash    int `json:"inTrash"`
	TotalLimit int `json:"totalLimit"`
	// Blocked is why nothing can be deleted at all, or empty.
	Blocked string `json:"blocked"`
}

// TrashBook is one book of an operation that was checked.
type TrashBook struct {
	ID, Title, rel, series string
	size, mtime            int64
}

type trashChoice struct {
	books   []TrashBook
	missing []SelectedWork
	preview TrashPreview
}

func (s *Store) chooseTrash(ctx context.Context, items []SelectedWork) (trashChoice, error) {
	var c trashChoice
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		ids, _, missing, err := expandSelection(ctx, tx, items)
		if err != nil {
			return err
		}
		c.missing = missing
		list, err := json.Marshal(ids)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT b.id,b.root,b.rel_path,b.size,b.mtime_ns,b.series_id,
 COALESCE(m.manual_title,NULLIF(m.auto_title,''),b.title),COALESCE(sm.manual_title,NULLIF(sm.auto_title,''),public_name(s.title)),
 s.rel_path='',p.book_id IS NOT NULL
 FROM json_each(?) j JOIN books b ON b.id=j.value JOIN series s ON s.id=b.series_id
 LEFT JOIN work_meta m ON m.work_id=b.id LEFT JOIN work_meta sm ON sm.work_id=s.id
 LEFT JOIN progress p ON p.book_id=b.id AND NOT p.completed ORDER BY j.key`, string(list))
		if err != nil {
			return err
		}
		defer rows.Close()
		names, series := []string{}, map[string]bool{}
		p := &c.preview
		p.Titles = []string{}
		for rows.Next() {
			var b TrashBook
			var root, seriesID string
			var folderless, reading bool
			if err := rows.Scan(&b.ID, &root, &b.rel, &b.size, &b.mtime, &seriesID, &b.Title, &b.series, &folderless, &reading); err != nil {
				return err
			}
			names = append(names, fmt.Sprint(b.ID, " ", b.size, " ", b.mtime))
			series[seriesID] = true
			p.Size += b.size
			if root != RootLibrary {
				p.Elsewhere++
			}
			if reading {
				p.Reading++
			}
			if folderless && slices.ContainsFunc(items, func(i SelectedWork) bool { return i.Kind == "series" && i.ID == seriesID }) {
				p.Folderless = true
			}
			if len(p.Titles) < trashTitles {
				p.Titles = append(p.Titles, b.Title)
			}
			c.books = append(c.books, b)
		}
		p.Books, p.Series, p.Missing, p.Revision = len(c.books), len(series), missing, bulkRevision(names)
		if err := rows.Err(); err != nil {
			return err
		}
		chosen, err := json.Marshal(items)
		if err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM hidden_books h JOIN books b ON b.id=h.book_id
 WHERE b.series_id IN (SELECT value->>'id' FROM json_each(?) WHERE value->>'kind'='series')`, string(chosen)).Scan(&p.Hidden)
	})
	return c, err
}

// PreviewTrash moves nothing and writes nothing. limit is for one operation.
func (s *Store) PreviewTrash(ctx context.Context, items []SelectedWork, limit int) (TrashPreview, error) {
	c, err := s.chooseTrash(ctx, items)
	if err != nil {
		return TrashPreview{}, err
	}
	v, err := s.lookTrash(ctx)
	if err != nil {
		return TrashPreview{}, err
	}
	p := c.preview
	p.Batch, p.Limit, p.Blocked = NewTrashNumber(), limit, v.blocked
	p.Left, p.InTrash, p.TotalLimit = v.left(), v.status.InTrash, v.status.TotalLimit
	return p, nil
}

// trashNumber names the move of one book by one operation. It is always the same for the
// two, and the mover, which keeps the numbers beside the trash, moves nothing twice for
// one. So a request that arrives again cannot take a book that was put back meanwhile, not
// even after this database was replaced by an earlier copy.
func trashNumber(batch, book string) string {
	sum := sha256.Sum256([]byte("trash\n" + batch + "\n" + book))
	return hex.EncodeToString(sum[:16])
}

// PlanTrash checks a choice as a whole before the first book moves.
func (s *Store) PlanTrash(ctx context.Context, items []SelectedWork, revision, batch string, limit int) ([]TrashBook, error) {
	c, err := s.chooseTrash(ctx, items)
	if err != nil {
		return nil, err
	}
	v, err := s.lookTrash(ctx)
	switch {
	case err != nil:
		return nil, err
	case v.blocked != "":
		return nil, TrashError{"blocked", v.blocked}
	case len(c.missing) > 0 || c.preview.Revision != revision:
		return nil, ErrBulkChanged
	case c.preview.Elsewhere > 0:
		return nil, TrashError{"elsewhere", "この置き場の本はまだ削除できません。隠すことはできます"}
	case len(c.books) > limit:
		return nil, TrashError{"limit", "一度に削除できるのは" + strconv.Itoa(limit) + "冊までです"}
	case v.left() == 0:
		return nil, TrashError{"limit", v.limitText()}
	case len(c.books) > v.left():
		return nil, TrashError{"limit", "今、ゴミ箱に移せるのは、あと" + thousands(v.left()) + "冊です"}
	}
	if len(c.books) == 0 {
		return nil, nil
	}
	// One number that was used means that all of this ran before.
	numbers := make([]string, len(c.books))
	for i, b := range c.books {
		numbers[i] = trashNumber(batch, b.ID)
	}
	_, known, err := s.Mover.Lookup(ctx, numbers)
	if err != nil {
		return nil, TrashError{"blocked", trashBlocks[moverState(err)]}
	}
	if slices.ContainsFunc(known, func(r moverclient.Result) bool { return r.State != "none" || r.Reason != "" }) {
		return nil, TrashError{"used", textUsed}
	}
	return c.books, nil
}

// TrashOutcome is what became of one book.
type TrashOutcome struct {
	// Reason is empty if it was done, and shown otherwise.
	Reason string
	// Stop: the next books would meet the same.
	Stop bool
	// Changed: titles and people of a series may have to be computed again.
	Changed bool
}

func refusedFor(code string) TrashOutcome {
	stop := strings.HasPrefix(code, "owner_") || slices.Contains([]string{"limit_day", "limit_total", "read_only", "no_space"}, code)
	return TrashOutcome{Reason: trashText(code), Stop: stop}
}

const (
	textUnknown = "移動係の返事が途切れました。つながったときに、自動で確かめ直します"
	textHalf    = "途中で止まりました。自動で確かめ直します"
	textAway    = "漫画の置き場がつながっていません。ディスクを確かめてください"
	textScan    = "漫画の置き場の走査が最後まで終わっていません。走査の結果を確かめてください"
	textLook    = "この本のファイルを確かめられません。フォルダーの権限を確かめてください"
	textUsed    = "この削除の要求は、前に届いています。どこまで移したかは、ゴミ箱の画面で確かめてください。戻した本は移しません"
	textWasBack = "この削除で移した後に、もう戻した本です。削除するには、もう一度選んでください"
	textGoneOut = "ゴミ箱へ移しましたが、漫画の置き場を確かめられません。つながったときに、自動で一覧から外します"
	textGoneIn  = "ファイルは戻しましたが、漫画の置き場を確かめられません。つながったときに、自動で一覧に入れます"
	textMarker  = "別のゴミ箱がつながっています。移動係の設定を確かめてください"
)

// TrashBook moves one book of a plan to the trash.
func (s *Store) TrashBook(ctx context.Context, b TrashBook, batch string, now time.Time) (TrashOutcome, error) {
	ctx = context.WithoutCancel(ctx) // half of it must not depend on a browser
	v, err := s.lookTrash(ctx)
	if err != nil {
		return TrashOutcome{}, err
	}
	if v.blocked != "" {
		return TrashOutcome{Reason: v.blocked, Stop: true}, nil
	}
	var same bool
	if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM visible_books WHERE id=? AND root=? AND rel_path=? AND size=? AND mtime_ns=?)`,
		b.ID, RootLibrary, b.rel, b.size, b.mtime).Scan(&same); err != nil {
		return TrashOutcome{}, err
	}
	if !same {
		return TrashOutcome{Reason: "確認した後に、この本の情報が変わりました"}, nil
	}
	// The mover may hold on to a disk that this side has lost, or see another one.
	switch s.lookAtBook(ctx, b.rel) {
	case bookAway:
		return TrashOutcome{Reason: textAway, Stop: true}, nil
	case bookUnscanned:
		return TrashOutcome{Reason: textScan, Stop: true}, nil
	case bookUnclear:
		return TrashOutcome{Reason: textLook}, nil
	}
	book := moverclient.Book{ID: b.ID, Path: b.rel}
	marker, found, err := s.Mover.Inspect(ctx, []moverclient.Book{book})
	switch {
	case err != nil:
		return TrashOutcome{Reason: trashBlocks[moverState(err)], Stop: true}, nil
	case marker != v.status.Marker:
		return TrashOutcome{Reason: textMarker, Stop: true}, nil
	case found[0].Reason != "":
		return refusedFor(found[0].Reason), nil
	case found[0].Size != b.size || found[0].Mtime != b.mtime:
		return refusedFor("changed"), nil
	}
	it := trashRow{number: trashNumber(batch, b.ID), marker: marker, id: b.ID, rel: b.rel, state: itemRequested}
	// A record that is there is of the same book and the same operation.
	if _, err := s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO trash_items(number,marker,book_id,rel_path,title,series_title,size,batch,state,moved_at) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		it.number, marker, b.ID, b.rel, b.Title, b.series, b.size, batch, itemRequested, now.UTC().Format(time.RFC3339)); err != nil {
		return TrashOutcome{}, err
	}
	me := s.owner.me.Load()
	if me.replaced() {
		return TrashOutcome{Reason: trashBlocks[TrashReplaced], Stop: true}, s.dropItem(ctx, s.DB, it.number)
	}
	marker, r, err := s.Mover.Trash(ctx, me.id, it.number, book, found[0].Identity)
	if errors.Is(err, moverclient.ErrNotReady) { // it did nothing
		return TrashOutcome{Reason: trashBlocks[TrashUnknown], Stop: true}, s.dropItem(ctx, s.DB, it.number)
	}
	if err != nil {
		if marker, r, err = s.lookup(ctx, it.number); err != nil {
			return TrashOutcome{Reason: textUnknown, Stop: true}, nil
		}
	}
	if marker != it.marker {
		return TrashOutcome{Reason: textMarker, Stop: true}, nil
	}
	if (r.State == "none" || r.State == "restored") && !needsPerson(r.Reason) {
		// The file is where it was, and so is the row of the book.
		out := refusedFor(r.Reason)
		switch {
		case r.Reason == "" && r.State == "restored":
			out.Reason = textWasBack
		case r.Reason == "":
			out.Reason = "移動係に頼めませんでした"
		}
		if r.Reason == "limit_total" || r.Reason == "limit_day" {
			if now, err := s.lookTrash(ctx); err == nil && now.answered() {
				out.Reason = now.limitText()
			}
		}
		return out, s.dropItem(ctx, s.DB, it.number)
	}
	changed, reason, err := s.settleItem(ctx, it, r, true)
	out := TrashOutcome{Reason: trashText(reason), Changed: changed}
	switch {
	case reason == reasonAway:
		out.Reason, out.Stop = textGoneOut, true
	case out.Reason == "" && r.State != "trashed":
		out.Reason = textHalf
	}
	return out, err
}

func moverState(err error) TrashState {
	switch {
	case errors.Is(err, moverclient.ErrNotReady):
		return TrashUnknown
	case errors.Is(err, moverclient.ErrVersion):
		return TrashVersion
	}
	return TrashStopped
}

func (s *Store) lookup(ctx context.Context, number string) (string, moverclient.Result, error) {
	marker, all, err := s.Mover.Lookup(ctx, []string{number})
	if err != nil {
		return "", moverclient.Result{}, err
	}
	return marker, all[0], nil
}

func needsPerson(reason string) bool { return strings.HasPrefix(reason, "check_") }

// trashRow is a row of trash_items, as far as settling needs it.
type trashRow struct{ number, marker, id, rel, state, reason string }

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (s *Store) dropItem(ctx context.Context, db execer, number string) error {
	_, err := db.ExecContext(ctx, `DELETE FROM trash_items WHERE number=?`, number)
	return err
}

// settleItem brings the catalogue in line with what the mover said about one number. The
// reason is why a person has to look, or reasonAway. Only with retry it reads again a book that could
// not be read the last time.
func (s *Store) settleItem(ctx context.Context, it trashRow, r moverclient.Result, retry bool) (changed bool, reason string, err error) {
	mark := func(state, reason string) error {
		_, err := s.DB.ExecContext(ctx, `UPDATE trash_items SET state=?,reason=? WHERE number=?`, state, reason, it.number)
		return err
	}
	switch {
	case needsPerson(r.Reason):
		return false, r.Reason, mark(it.state, r.Reason)
	case r.State == "none" && it.state == itemRequested:
		return false, "", s.dropItem(ctx, s.DB, it.number) // it never arrived
	case r.State == "none":
		return false, reasonLost, mark(it.state, reasonLost)
	case r.State == "purged":
		return false, reasonPurged, mark(it.state, reasonPurged)
	case r.State == "trashed":
		switch s.lookAtBook(ctx, it.rel) {
		case bookAway, bookUnscanned:
			return false, reasonAway, nil // the next round
		case bookUnclear:
			return false, reasonLook, mark(itemTrashed, reasonLook)
		case bookThere: // another one under the same name keeps its row
			return false, "", mark(itemTrashed, "")
		}
		err := s.inTx(ctx, func(tx *sql.Tx) error {
			if changed, err = s.leaveCatalogue(ctx, tx, it.id, it.rel); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `UPDATE trash_items SET state=?,reason='' WHERE number=?`, itemTrashed, it.number)
			return err
		})
		return changed && err == nil, "", err
	case r.State == "restored":
		switch s.lookAtBook(ctx, it.rel) {
		case bookAway, bookUnscanned:
			return false, reasonAway, nil
		case bookUnclear:
			return false, reasonLook, mark(it.state, reasonLook)
		case bookGone: // someone moved it since. A scan decides about a row, if there is one
			return false, "", s.dropItem(ctx, s.DB, it.number)
		}
		if it.reason == reasonRegister && !retry {
			return false, reasonRegister, nil
		}
		if err := s.registerBook(ctx, it); err != nil {
			s.logger().Warn("a book that was put back cannot be registered", "number", it.number, "err", withoutPath(err))
			return false, reasonRegister, mark(it.state, reasonRegister)
		}
		return true, "", nil
	}
	return false, "", nil // on its way
}

// withoutPath keeps names of books out of the log.
func withoutPath(err error) error {
	var p *fs.PathError
	if errors.As(err, &p) {
		return p.Err
	}
	return err
}

// leaveCatalogue is what a scan does for a file that is gone, for one book. The series
// is computed at once, so that nothing of the book is left in it.
func (s *Store) leaveCatalogue(ctx context.Context, tx *sql.Tx, id, rel string) (bool, error) {
	res, err := tx.ExecContext(ctx, `DELETE FROM books WHERE id=? AND root=? AND rel_path=?`, id, RootLibrary, rel)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	series := ID("series", RootLibrary, seriesPath(rel))
	if err := afterRemoval(ctx, tx, id, series); err != nil {
		return false, err
	}
	res, err = tx.ExecContext(ctx, `DELETE FROM series WHERE id=? AND NOT EXISTS(SELECT 1 FROM books WHERE series_id=?)`, series, series)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return true, err
	}
	_, err = s.settle(ctx, tx, []settling{{series, seriesPath(rel)}}, true)
	return true, err
}

type bookSeen int

const (
	bookThere     bookSeen = iota
	bookGone               // the system says that no such file exists
	bookUnclear            // no permission or a read error, which says nothing
	bookAway               // the library is not there, or another one is
	bookUnscanned          // no scan of the library ever ended, so that nobody knows which one it is
)

// openLibrary opens the library if it is the one that was scanned.
func (s *Store) openLibrary(ctx context.Context) (*os.Root, error) {
	var known string
	if err := s.DB.QueryRowContext(ctx, `SELECT identity FROM mount_identity WHERE id=?`, RootLibrary).Scan(&known); err != nil {
		return nil, err
	}
	dir, err := os.OpenRoot(s.Root)
	if err != nil {
		return nil, err
	}
	if is, err := fsid.RootID(dir); err != nil || is != known {
		return nil, errors.Join(ErrUnavailable, err, dir.Close())
	}
	return dir, nil
}

func (s *Store) lookAtBook(ctx context.Context, rel string) bookSeen {
	seen, err := fsid.Bounded(ctx, "trash-look:"+s.Root, lookLimit, nil, func(ctx context.Context, _ func(struct{})) (bookSeen, error) {
		dir, err := s.openLibrary(ctx)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return bookUnscanned, nil
		case err != nil:
			return bookAway, nil
		}
		defer func() { _ = dir.Close() }()
		_, err = dir.Lstat(filepath.FromSlash(rel))
		switch {
		case err == nil:
			return bookThere, nil
		case errors.Is(err, fs.ErrNotExist):
			return bookGone, nil
		}
		return bookUnclear, nil
	})
	if err != nil {
		return bookAway
	}
	return seen
}

// registerBook reads one book that is back, and drops its record with the same commit.
func (s *Store) registerBook(ctx context.Context, it trashRow) error {
	type read struct {
		bookRead
		size, mtime int64
	}
	got, err := fsid.Bounded(ctx, "trash-read:"+s.Root, registerLimit, nil, func(ctx context.Context, _ func(struct{})) (read, error) {
		var r read
		dir, err := s.openLibrary(ctx)
		if err != nil {
			return r, err
		}
		defer func() { _ = dir.Close() }()
		before, err := dir.Lstat(filepath.FromSlash(it.rel))
		if err != nil {
			return r, err
		}
		if !before.Mode().IsRegular() {
			return r, errors.New("not a regular file")
		}
		if r.bookRead, err = readBook(dir, it.rel); err != nil {
			return r, err
		}
		r.size, r.mtime = before.Size(), before.ModTime().UnixNano()
		return r, nil
	})
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := saveBook(ctx, tx, RootLibrary, it.rel, got.size, got.mtime, got.pages, true, got.comic); err != nil {
			return err
		}
		if _, err := s.settle(ctx, tx, []settling{{ID("series", RootLibrary, seriesPath(it.rel)), seriesPath(it.rel)}}, false); err != nil {
			return err
		}
		return s.dropItem(ctx, tx, it.number)
	})
}

// RestoreBook puts one book back and registers it. Whoever uses the trash, any database
// may do so: the file only returns to its place, over nothing.
func (s *Store) RestoreBook(ctx context.Context, number string) (TrashOutcome, error) {
	ctx = context.WithoutCancel(ctx)
	v, err := s.lookTrash(ctx)
	if err != nil {
		return TrashOutcome{}, err
	}
	if !v.answered() {
		return TrashOutcome{Reason: trashBlocks[v.State], Stop: true}, nil
	}
	it := trashRow{number: number}
	err = s.DB.QueryRowContext(ctx, `SELECT marker,book_id,rel_path,state,reason FROM trash_items WHERE number=?`, number).Scan(&it.marker, &it.id, &it.rel, &it.state, &it.reason)
	if errors.Is(err, sql.ErrNoRows) {
		// This database does not know it. It gets no record either.
		marker, all, err := s.Mover.Items(ctx)
		if err != nil {
			return TrashOutcome{Reason: trashBlocks[moverState(err)], Stop: true}, nil
		}
		i := slices.IndexFunc(all, func(i moverclient.Item) bool { return i.Number == number })
		if i < 0 {
			return TrashOutcome{Reason: "もうゴミ箱にありません"}, nil
		}
		it = trashRow{number: number, marker: marker, id: all[i].ID, rel: string(all[i].Path), state: itemTrashed}
	} else if err != nil {
		return TrashOutcome{}, err
	}
	if it.marker != v.status.Marker {
		return TrashOutcome{Reason: textMarker, Stop: true}, nil
	}
	marker, r, err := s.Mover.Restore(ctx, number)
	if errors.Is(err, moverclient.ErrNotReady) {
		return TrashOutcome{Reason: trashBlocks[TrashUnknown], Stop: true}, nil
	}
	if err != nil {
		if marker, r, err = s.lookup(ctx, number); err != nil {
			return TrashOutcome{Reason: textUnknown, Stop: true}, nil
		}
	}
	if marker != it.marker {
		return TrashOutcome{Reason: textMarker, Stop: true}, nil
	}
	if r.State == "trashed" && !needsPerson(r.Reason) {
		out := refusedFor(r.Reason)
		if r.Reason == "" {
			out.Reason = "移動係に頼めませんでした"
		}
		return out, nil
	}
	if it.rel == "" { // finished moves have no path, and unreadable ones none that is known
		return TrashOutcome{Reason: trashText(r.Reason)}, nil
	}
	changed, reason, err := s.settleItem(ctx, it, r, true)
	out := TrashOutcome{Reason: trashText(reason), Changed: changed}
	switch {
	case reason == reasonAway:
		out.Reason, out.Stop = textGoneIn, true
	case out.Reason != "" || changed: // only what is registered is back
	case r.State == "restored":
		out.Reason = textBack
	default:
		out.Reason = textHalf
	}
	return out, err
}

const textBack = "ファイルは戻しましたが、元の場所を確かめられません。走査し直してください"

// TrashAnswers tells whether the mover can be asked about the trash now.
func (s *Store) TrashAnswers(ctx context.Context) bool {
	v, err := s.lookTrash(ctx)
	return err == nil && v.answered()
}

// SettleTrash asks the mover about every number that has not ended, and brings the
// catalogue in line. The caller keeps scans and other changes away. It tells whether the
// catalogue changed, and whether all of it was compared.
func (s *Store) SettleTrash(ctx context.Context, retry bool, now time.Time) (changed, all bool, err error) {
	v, err := s.lookTrash(ctx)
	if err != nil || !v.answered() {
		return false, false, err
	}
	items, err := s.trashItems(ctx, v.status.Marker)
	if err != nil {
		return false, false, err
	}
	all = true
	known := map[string]bool{}
	for _, it := range items {
		known[it.number] = true
	}
	away := false // the library, for one book as for all
	for chunk := range slices.Chunk(items, moverclient.MaxBatch) {
		if away {
			break
		}
		numbers := make([]string, len(chunk))
		for i, it := range chunk {
			numbers[i] = it.number
		}
		marker, found, err := s.Mover.Lookup(ctx, numbers)
		if err != nil || marker != v.status.Marker {
			return changed, false, err
		}
		for i, it := range chunk {
			c, reason, err := s.settleItem(ctx, it, found[i], retry)
			changed = changed || c
			if err != nil {
				return changed, false, err
			}
			if away = reason == reasonAway; away {
				break
			}
			onItsWay := found[i].State == "moving" || found[i].State == "restoring"
			all = all && (!onItsWay || needsPerson(found[i].Reason))
		}
	}
	if v.owned() && v.status.InTrash > 0 {
		var c bool
		c, away, err = s.adoptItems(ctx, v.status.Marker, known, retry, away)
		changed = changed || c
		if err != nil {
			return changed, false, err
		}
	}
	if away {
		return changed, false, nil
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE trash_items SET checked_at=? WHERE marker=?`, now.UTC().Format(time.RFC3339), v.status.Marker)
	return changed, all && err == nil, err
}

func (s *Store) trashItems(ctx context.Context, marker string) ([]trashRow, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT number,marker,book_id,rel_path,state,reason FROM trash_items WHERE marker=? ORDER BY number`, marker)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []trashRow
	for rows.Next() {
		var it trashRow
		if err := rows.Scan(&it.number, &it.marker, &it.id, &it.rel, &it.state, &it.reason); err != nil {
			return nil, err
		}
		all = append(all, it)
	}
	return all, rows.Err()
}

// adoptItems makes records for books in the trash that this database, such as an older
// copy that was put back, does not know. With the library away it only makes the records.
func (s *Store) adoptItems(ctx context.Context, marker string, known map[string]bool, retry, gone bool) (changed, away bool, err error) {
	now, all, err := s.Mover.Items(ctx)
	if err != nil || now != marker {
		return false, gone, err
	}
	away = gone
	for _, i := range all {
		rel := string(i.Path)
		if known[i.Number] || ID("book", RootLibrary, rel) != i.ID {
			continue
		}
		t, err := s.itemTitles(ctx, i)
		if err != nil {
			return changed, false, err
		}
		it := trashRow{number: i.Number, marker: marker, id: i.ID, rel: rel, state: itemTrashed}
		if _, err := s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO trash_items(number,marker,book_id,rel_path,title,series_title,size,batch,state,moved_at) VALUES (?,?,?,?,?,?,?,?,?,?)`,
			it.number, marker, it.id, rel, t.Title, t.SeriesTitle, i.Size, i.Number, itemTrashed, t.MovedAt); err != nil {
			return changed, false, err
		}
		if away {
			continue // all are listed, and compared in a later round
		}
		c, reason, err := s.settleItem(ctx, it, i.Result, retry)
		changed = changed || c
		if err != nil {
			return changed, true, err
		}
		away = reason == reasonAway
	}
	return changed, away, nil
}

// TrashItem is one row of the trash screen.
type TrashItem struct {
	Number      string `json:"number"`
	ID          string `json:"id"`
	Title       string `json:"title"`
	SeriesTitle string `json:"seriesTitle"`
	Size        int64  `json:"size"`
	MovedAt     string `json:"movedAt"`
	Batch       string `json:"batch"`
	// BatchBooks counts the books of the same operation that are in the trash, also those
	// that a search leaves out: it is what restoring the operation puts back.
	BatchBooks int `json:"batchBooks"`
	// Reason is why a person has to look, or empty.
	Reason string `json:"reason"`
}

// itemTitles names a book that has no record, by what this database knows about it and
// otherwise by its file.
func (s *Store) itemTitles(ctx context.Context, i moverclient.Item) (TrashItem, error) {
	rel := string(i.Path)
	t := TrashItem{Number: i.Number, ID: i.ID, Title: strings.TrimSuffix(path.Base(rel), path.Ext(rel)), SeriesTitle: PublicName(seriesPath(rel)),
		Size: i.Size, MovedAt: time.Unix(i.Moved.At, 0).UTC().Format(time.RFC3339), Batch: i.Number, Reason: i.Reason}
	for _, w := range []struct {
		id string
		to *string
	}{{i.ID, &t.Title}, {ID("series", RootLibrary, seriesPath(rel)), &t.SeriesTitle}} {
		var title sql.NullString
		err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(manual_title,NULLIF(auto_title,'')) FROM work_meta WHERE work_id=?`, w.id).Scan(&title)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return t, err
		}
		if title.String != "" {
			*w.to = title.String
		}
	}
	return t, nil
}

// TrashList is the trash screen.
type TrashList struct {
	State TrashState `json:"state"`
	// Blocked is why nothing can be deleted now, or empty.
	Blocked string `json:"blocked"`
	// CanRestore is false while the mover does not answer. The list is of CheckedAt then.
	CanRestore bool        `json:"canRestore"`
	CheckedAt  string      `json:"checkedAt"`
	InTrash    int         `json:"inTrash"`
	TotalLimit int         `json:"totalLimit"`
	Total      int         `json:"total"`
	Items      []TrashItem `json:"items"`
}

// TrashList lists what this database put in the trash. While the trash belongs to
// another one it lists all that is in it, and writes nothing.
func (s *Store) TrashList(ctx context.Context, q string, w Window) (TrashList, error) {
	if len([]rune(q)) > 200 {
		return TrashList{}, ErrFilter
	}
	v, err := s.lookTrash(ctx)
	if err != nil {
		return TrashList{}, err
	}
	out := TrashList{State: v.State, Blocked: v.blocked, CanRestore: v.answered(), InTrash: v.status.InTrash, TotalLimit: v.status.TotalLimit}
	all, checked, err := s.recordedItems(ctx)
	if err != nil {
		return out, err
	}
	out.CheckedAt = checked
	if v.answered() && !v.owned() {
		known := map[string]TrashItem{}
		for _, t := range all {
			known[t.Number] = t
		}
		_, items, err := s.Mover.Items(ctx)
		if err != nil {
			out.State, out.CanRestore = moverState(err), false
			out.Blocked = trashBlocks[out.State]
		} else {
			all = make([]TrashItem, len(items))
			for n, i := range items {
				if all[n], err = s.itemTitles(ctx, i); err != nil {
					return out, err
				}
				if t, ok := known[i.Number]; ok {
					all[n].Title, all[n].SeriesTitle, all[n].Batch = t.Title, t.SeriesTitle, t.Batch
				}
			}
		}
	}
	batches, latest := map[string]int{}, map[string]string{}
	for _, t := range all {
		batches[t.Batch]++
		latest[t.Batch] = max(latest[t.Batch], t.MovedAt)
	}
	for i := range all {
		all[i].BatchBooks, all[i].Reason = batches[all[i].Batch], trashText(all[i].Reason)
	}
	key := nameMatchKey(q)
	all = slices.DeleteFunc(all, func(t TrashItem) bool { return !nameMatch(t.Title, key) && !nameMatch(t.SeriesTitle, key) })
	slices.SortStableFunc(all, func(a, b TrashItem) int {
		return cmp.Or(strings.Compare(latest[b.Batch], latest[a.Batch]), strings.Compare(a.Batch, b.Batch),
			archive.NaturalCompare(a.SeriesTitle, b.SeriesTitle), archive.NaturalCompare(a.Title, b.Title), strings.Compare(a.Number, b.Number))
	})
	out.Total, out.Items = len(all), append([]TrashItem{}, Slice(all, w)...)
	return out, nil
}

func (s *Store) recordedItems(ctx context.Context) (all []TrashItem, checked string, err error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT number,book_id,title,series_title,size,moved_at,batch,reason,checked_at FROM trash_items`)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	for rows.Next() {
		var t TrashItem
		var at string
		if err := rows.Scan(&t.Number, &t.ID, &t.Title, &t.SeriesTitle, &t.Size, &t.MovedAt, &t.Batch, &t.Reason, &at); err != nil {
			return nil, "", err
		}
		checked = max(checked, at)
		all = append(all, t)
	}
	return all, checked, rows.Err()
}

// PlanRestore finds the books of one operation, or the given ones, among those that the
// screen shows.
func (s *Store) PlanRestore(ctx context.Context, batch string, numbers []string) ([]TrashItem, error) {
	list, err := s.TrashList(ctx, "", Window{})
	if err != nil {
		return nil, err
	}
	if !list.CanRestore {
		return nil, TrashError{"blocked", list.Blocked}
	}
	found := slices.DeleteFunc(list.Items, func(t TrashItem) bool { return t.Batch != batch && !slices.Contains(numbers, t.Number) })
	if len(found) == 0 { // also the second of two equal requests
		return nil, TrashError{"gone", "もうゴミ箱にありません"}
	}
	return found, nil
}

// CountTrashed tells how many books of one operation are in the trash.
func (s *Store) CountTrashed(ctx context.Context, batch string) (n int, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT count(*) FROM trash_items WHERE batch=? AND state=?`, batch, itemTrashed).Scan(&n)
	return n, err
}

// AnyTrash tells whether there is something to settle.
func (s *Store) AnyTrash(ctx context.Context) (is bool, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM trash_items)`).Scan(&is)
	return is, err
}

// unknownBooks counts the books in the trash without a record here, or is nil.
func (s *Store) unknownBooks(ctx context.Context) *int {
	_, items, err := s.Mover.Items(context.WithoutCancel(ctx))
	if err != nil {
		return nil
	}
	all, _, err := s.recordedItems(ctx)
	if err != nil {
		return nil
	}
	known := map[string]bool{}
	for _, t := range all {
		known[t.Number] = true
	}
	n := 0
	for _, i := range items {
		if !known[i.Number] {
			n++
		}
	}
	return &n
}

// NewTrashNumber names an operation.
func NewTrashNumber() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // crypto/rand does not fail on supported platforms
	}
	return hex.EncodeToString(b[:])
}
