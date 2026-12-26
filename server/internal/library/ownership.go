package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
	"github.com/tqer39/media-mix-viewer/server/internal/owner"
)

// A server that runs on a copy of the database has the same records as the
// original, including unfinished edits and discards. Following them would change
// books that belong to the original. So every place this server may write to has
// a tag naming its database, and nothing there or in the trash is written before
// the tag is compared. Reading, scanning and everything that only changes the
// database go on.

const (
	placeLimit = 2 * time.Second  // for one place to answer
	countLimit = 10 * time.Second // for the numbers shown before taking over
)

var (
	issueOwner   = EditIssue{"owner", "別の DB が使っているため止めています"}
	issueSwapped = EditIssue{"replaced", "DB のファイルが入れ替わりました。サーバーを起動し直してください"}
	issueTag     = EditIssue{"tag", "本の置き場の印を確かめられません"}
	// No text shown to anyone may suggest removing a tag: the next server that looks
	// becomes the owner without being asked, and that may be the copy.
	issueTop  = EditIssue{"tag", "置き場の一番上のフォルダーに、サーバーが書き込めません。写しや試しのサーバーでなければ、下のフォルダーだけでなく、一番上にも書き込めるようにしてください"}
	issueKept = EditIssue{"tag", "本の置き場の印を書き替えられません。サーバーが置き場の一番上のフォルダーと .mmv-owner に書き込めるように権限を直してから、もう一度確かめてください"}
)

// EditOwner is the BookDetail.PageEditBlocked of a book in a place whose tag does
// not let this server write.
const EditOwner = "owner"

// ErrOwnerChanged means that there is nothing to take over, or that it is no
// longer what the person was shown.
var ErrOwnerChanged = errors.New("library tags changed")

// PlaceState is what the tag of one place says.
type PlaceState string

const (
	PlaceOwn         PlaceState = "own"
	PlaceUnsure      PlaceState = "unsure"  // the database's disk cannot tell copies
	PlaceWaiting     PlaceState = "waiting" // no tag, and not the time to make one
	PlaceOther       PlaceState = "other"
	PlaceBroken      PlaceState = "broken"
	PlaceNewer       PlaceState = "newer"
	PlaceUnreadable  PlaceState = "unreadable" // no permission, or no file: only a person can help
	PlaceUnreachable PlaceState = "unreachable"
	PlaceChanged     PlaceState = "changed" // not the registered folder
	// PlaceUnwritable is a place whose top folder takes no tag. Folders below it may
	// take edits all the same, but without a tag nothing tells a copy from the
	// original, so edits stop until a person lets the server write at the top.
	PlaceUnwritable PlaceState = "unwritable"
)

// writable lists the states that let an edit asked for by a person go on.
// Deleting without being asked must also refuse unsure and waiting.
func (p PlaceState) writable() bool {
	return p == PlaceOwn || p == PlaceUnsure || p == PlaceWaiting
}

// asks lists the states that a person can end by taking over. The others need
// something done to the place first, so no button is offered for them.
func (p PlaceState) asks() bool { return p == PlaceOther || p == PlaceBroken }

// OwnerPlace is one place this server may write to.
type OwnerPlace struct {
	ID    string     `json:"id"`
	Name  string     `json:"name"`
	State PlaceState `json:"state"`
	// Since is when the database named by the tag began to use the place.
	Since string `json:"since,omitempty"`
	// Placed tells that this run of the server found no tag and made one.
	Placed bool `json:"placed"`

	path, identity, seen string
	late                 bool // it did not answer in time
}

type ownership struct {
	mu     sync.Mutex // one survey at a time
	known  bool
	blind  bool // this system has no way to identify the database
	path   string
	self   owner.ID
	placed map[string]bool
	states map[string]PlaceState
	// evidence is taken when a place stops being ours, before a scan can bring
	// the records in line with the files.
	evidence *ownerEvidence
	last     atomic.Pointer[ownerSurvey]
	me       atomic.Pointer[databaseID] // path and self, for those who must not wait for mu
}

type ownerEvidence struct {
	lastRead   string
	mismatched *int
}

type ownerSurvey struct {
	swapped bool // the path of the database now names another file
	places  []OwnerPlace
}

func (v *ownerSurvey) any(match func(PlaceState) bool) bool {
	for _, p := range v.places {
		if match(p.State) {
			return true
		}
	}
	return false
}

// check says why the place must not be written to, or nil. One place of another
// database stops all: a copy may have an empty folder in place of the others.
func (v *ownerSurvey) check(mount string) (OwnerPlace, error) {
	if v.swapped {
		return OwnerPlace{}, issueSwapped
	}
	if v.any(func(p PlaceState) bool { return p == PlaceOther }) {
		return OwnerPlace{}, issueOwner
	}
	for _, p := range v.places {
		switch {
		case p.ID != mount:
		case p.State.writable():
			return p, nil
		case p.State == PlaceUnreachable || p.State == PlaceChanged:
			return p, issueMount
		case p.State == PlaceUnwritable:
			return p, issueTop
		default:
			return p, issueTag
		}
	}
	return OwnerPlace{}, issueMount // never registered
}

// token stands for everything the person was shown the places and the trash by.
func (v *ownerSurvey) token(self owner.ID, trash *OwnerTrash) string {
	text := fmt.Appendf(nil, "%q %q", self.File, self.Born)
	for _, p := range v.places {
		text = fmt.Appendf(text, " %q %q %q", p.ID, p.State, p.seen)
	}
	if trash != nil {
		text = fmt.Appendf(text, " trash %q %q", trash.State, trash.seen)
	}
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:])
}

func (s *Store) logger() *slog.Logger {
	if s.OwnerLog != nil {
		return s.OwnerLog
	}
	return slog.New(slog.DiscardHandler)
}

// CheckOwner compares the tags of all places, and makes missing ones. The first
// call remembers which file the database is, so it must follow Open at once and
// come before anything that writes to the books.
func (s *Store) CheckOwner(ctx context.Context) error {
	s.owner.mu.Lock()
	defer s.owner.mu.Unlock()
	_, err := s.survey(ctx, true)
	return err
}

func (s *Store) identify(ctx context.Context) error {
	o := &s.owner
	if o.known {
		return nil
	}
	o.path = s.DBPath
	if o.path == "" {
		if err := s.DB.QueryRowContext(ctx, "SELECT file FROM pragma_database_list WHERE name='main'").Scan(&o.path); err != nil {
			return err
		}
	}
	id, err := owner.Identify(o.path)
	o.blind = o.path == "" || errors.Is(err, errors.ErrUnsupported)
	if err != nil && !o.blind {
		s.logger().Warn("cannot tell which file the database is, changes to books are off", "err", err)
	}
	o.self, o.known = id, true
	o.me.Store(&databaseID{o.path, id})
	return nil
}

// survey looks at every place before it makes a tag in any, so that a copy which
// meets a foreign tag leaves no trace that would stop the original. The caller
// holds owner.mu. It asks the disk each time: what was true a moment ago may not
// be when an edit begins.
func (s *Store) survey(ctx context.Context, create bool) (*ownerSurvey, error) {
	// An answer cut short by a closed browser would look like a missing place.
	ctx = context.WithoutCancel(ctx)
	v := &ownerSurvey{}
	rows, err := s.DB.QueryContext(ctx, "SELECT id,identity FROM mount_identity")
	if err != nil {
		return nil, err
	}
	registered := map[string]string{}
	for rows.Next() {
		var id, identity string
		if err = rows.Scan(&id, &identity); err != nil {
			break
		}
		registered[id] = identity
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	for _, m := range s.Extra {
		if identity, ok := registered[m.ID]; ok && (m.CanImport() || m.PageEdit) {
			v.places = append(v.places, OwnerPlace{ID: m.ID, Name: m.Name, path: m.Path, identity: identity})
		}
	}
	if err = s.identify(ctx); err != nil {
		return nil, err
	}
	o := &s.owner
	if len(v.places) == 0 && s.Mover == nil {
		o.last.Store(v)
		return v, nil
	}
	if !o.blind {
		now, e := owner.Identify(o.path)
		v.swapped = e != nil || now != o.self
	}
	s.eachPlace(ctx, v, func(PlaceState) bool { return true }, func(dir *os.Root, p *OwnerPlace) { s.readTag(dir, p) })
	clear := !v.swapped && !o.blind && !v.any(func(p PlaceState) bool { return p != PlaceOwn && p != PlaceUnsure && p != PlaceWaiting })
	if create && clear {
		waiting := func(p PlaceState) bool { return p == PlaceWaiting }
		s.eachPlace(ctx, v, waiting, func(dir *os.Root, p *OwnerPlace) {
			err := owner.Create(dir, owner.Tag{ID: o.self, Since: time.Now()})
			// Whoever was first has it, also if that was another server just now.
			if s.readTag(dir, p); err == nil {
				p.Placed = true
			} else if p.State == PlaceWaiting {
				p.State = PlaceUnwritable
			}
		})
	}
	s.note(ctx, v)
	o.last.Store(v)
	return v, nil
}

// eachPlace runs work on the registered folder of every place in such a state. A
// disk that does not answer costs placeLimit in all, not for each place.
func (s *Store) eachPlace(ctx context.Context, v *ownerSurvey, which func(PlaceState) bool, work func(*os.Root, *OwnerPlace)) {
	var wg sync.WaitGroup
	for i, p := range v.places {
		if !which(p.State) {
			continue
		}
		wg.Go(func() {
			done, err := fsid.Bounded(ctx, "owner:"+p.path, placeLimit, nil, func(context.Context, func(struct{})) (OwnerPlace, error) {
				q := p // the worker may outlive the wait
				dir, err := os.OpenRoot(q.path)
				if err != nil {
					return q, err
				}
				defer func() { _ = dir.Close() }()
				if actual, err := fsid.RootID(dir); err != nil {
					return q, err
				} else if actual != q.identity {
					q.State = PlaceChanged
					return q, nil
				}
				work(dir, &q)
				return q, nil
			})
			if err != nil {
				done = p
				done.State, done.late = PlaceUnreachable, errors.Is(err, context.DeadlineExceeded)
			}
			v.places[i] = done
		})
	}
	wg.Wait()
}

func (s *Store) readTag(dir *os.Root, p *OwnerPlace) {
	tag, seen, err := owner.Read(dir)
	p.seen, p.Since = seen, ""
	switch {
	case errors.Is(err, os.ErrNotExist):
		p.State = PlaceWaiting
		return
	case errors.Is(err, owner.ErrNewer):
		p.State = PlaceNewer
		return
	case errors.Is(err, owner.ErrBroken) && seen != "":
		p.State = PlaceBroken
		return
	case err != nil:
		p.State = PlaceUnreadable
		return
	}
	p.Since = tag.Since.UTC().Format(time.RFC3339)
	switch {
	case s.owner.blind:
		p.State = PlaceUnsure
	case owner.Compare(tag.ID, s.owner.self) == owner.Own:
		p.State = PlaceOwn
	case owner.Compare(tag.ID, s.owner.self) == owner.Unsure:
		p.State = PlaceUnsure
	default:
		p.State = PlaceOther
	}
}

// note logs what changed and takes the evidence when a place stops being ours.
func (s *Store) note(ctx context.Context, v *ownerSurvey) {
	o := &s.owner
	if o.states == nil {
		o.states, o.placed = map[string]PlaceState{}, map[string]bool{}
	}
	log := s.logger()
	if v.swapped {
		if last := o.last.Load(); last == nil || !last.swapped {
			log.Warn("the database file was replaced while running: changes to books are off until a restart")
		}
	}
	for i := range v.places {
		p := &v.places[i]
		if p.Placed {
			o.placed[p.ID] = true
			log.Info("no tag in this place, made one for this database", "mount", p.ID)
		}
		p.Placed = o.placed[p.ID]
		if o.states[p.ID] == p.State {
			continue
		}
		switch before := o.states[p.ID]; {
		case p.State == PlaceOwn && before != "":
			log.Info("this place belongs to this database again", "mount", p.ID)
		case p.State == PlaceOther:
			log.Warn("another database uses this place: changes to books are off in all places", "mount", p.ID, "since", p.Since)
		case p.State == PlaceUnsure:
			log.Warn("cannot tell a copy of the database from the original here: keep it on an ordinary disk of this computer", "mount", p.ID)
		case p.State == PlaceWaiting:
			log.Warn("this place has no tag, and gets one when all places can be checked", "mount", p.ID)
		case p.State == PlaceUnwritable:
			log.Warn("cannot write to the top folder of this place, so it gets no tag: changes to its books are off", "mount", p.ID)
		case p.State != PlaceOwn:
			log.Warn("cannot check the tag of this place: changes to its books are off", "mount", p.ID, "state", p.State)
		}
		o.states[p.ID] = p.State
	}
	if !v.any(PlaceState.asks) {
		o.evidence = nil
	} else if o.evidence == nil {
		o.evidence = s.takeEvidence(ctx, v)
	}
}

// takeEvidence leaves mismatched nil if it cannot be counted in time.
func (s *Store) takeEvidence(ctx context.Context, v *ownerSurvey) *ownerEvidence {
	e := &ownerEvidence{}
	if err := s.DB.QueryRowContext(ctx, "SELECT COALESCE(max(updated_at),'') FROM progress").Scan(&e.lastRead); err != nil {
		s.logger().Warn("last reading time unknown", "err", err)
	}
	places := append([]OwnerPlace(nil), v.places...)
	n, err := fsid.Bounded(ctx, "owner-count:"+s.owner.path, countLimit, nil, func(ctx context.Context, _ func(struct{})) (int, error) {
		n := 0
		for _, p := range places {
			if p.State == PlaceUnreachable || p.State == PlaceChanged {
				return 0, fs.ErrNotExist // the number would mean nothing
			}
			more, err := s.countMismatched(ctx, p)
			if err != nil {
				return 0, err
			}
			n += more
		}
		return n, nil
	})
	if err == nil {
		e.mismatched = &n
	}
	return e
}

func (s *Store) countMismatched(ctx context.Context, p OwnerPlace) (int, error) {
	type book struct {
		rel         string
		size, mtime int64
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT rel_path,size,mtime_ns FROM books WHERE root=?", p.ID)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var books []book // the only connection must be free while the disk is read
	for rows.Next() {
		var b book
		if err = rows.Scan(&b.rel, &b.size, &b.mtime); err != nil {
			return 0, err
		}
		books = append(books, b)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return 0, err
	}
	dir, err := os.OpenRoot(p.path)
	if err != nil {
		return 0, err
	}
	defer func() { _ = dir.Close() }()
	n := 0
	for _, b := range books {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		if !matchesBook(dir, b.rel, b.size, b.mtime) {
			n++
		}
	}
	return n, nil
}

// writeClaim is a comparison that allowed a change.
type writeClaim struct{ mount, seen string }

// allowWrite must pass before anything in the place, or in the trash for one of
// its books, is changed. Clearing up what this very process made needs no check.
func (s *Store) allowWrite(ctx context.Context, mount string) (writeClaim, error) {
	m, ok := s.Mount(mount)
	if !ok || (!m.CanImport() && !m.PageEdit) {
		return writeClaim{}, issueConfig
	}
	s.owner.mu.Lock()
	defer s.owner.mu.Unlock()
	v, err := s.survey(ctx, true)
	if err != nil {
		return writeClaim{}, err
	}
	p, err := v.check(mount)
	return writeClaim{mount, p.seen}, err
}

// recheck comes right before files move. It makes no tag: one that was there and
// is gone now is a reason to stop.
func (s *Store) recheck(ctx context.Context, c writeClaim) error {
	s.owner.mu.Lock()
	defer s.owner.mu.Unlock()
	v, err := s.survey(ctx, false)
	if err != nil {
		return err
	}
	p, err := v.check(c.mount)
	if err == nil && p.seen == "" && c.seen != "" {
		return issueTag
	}
	return err
}

// allowImport is allowWrite, but a place that is not there stays ErrUnavailable.
func (s *Store) allowImport(ctx context.Context, mount string) (writeClaim, error) {
	claim, err := s.allowWrite(ctx, mount)
	if err != nil && !ownerIssue(err) {
		err = errors.Join(ErrUnavailable, err)
	}
	return claim, err
}

// AllowUpload is for a transfer that is not ready to publish yet.
func (s *Store) AllowUpload(ctx context.Context, mount string) error {
	_, err := s.allowImport(ctx, mount)
	return err
}

// allowBook also refuses if nothing says which place the book is in: then nobody
// can say whose the files in the trash are.
func (s *Store) allowBook(ctx context.Context, book string) (writeClaim, error) {
	var mount string
	err := s.DB.QueryRowContext(ctx, "SELECT root FROM books WHERE id=?", book).Scan(&mount)
	if errors.Is(err, sql.ErrNoRows) {
		return writeClaim{}, issueRow
	}
	if err != nil {
		return writeClaim{}, err
	}
	return s.allowWrite(ctx, mount)
}

// EditStopped explains why no book of the place can be edited. It is only for
// showing, so the last comparison will do while edits are allowed: the edit itself
// compares again. A reason to stop is looked at anew, or it would stay on the
// screen after a person did what it says.
func (s *Store) EditStopped(ctx context.Context, book string) (string, error) {
	v := s.owner.last.Load()
	if v == nil {
		return "", nil
	}
	var mount string
	if err := s.DB.QueryRowContext(ctx, "SELECT root FROM books WHERE id=?", book).Scan(&mount); err != nil {
		return "", err
	}
	if m, ok := s.Mount(mount); !ok || !m.PageEdit {
		return "", nil
	}
	if _, err := v.check(mount); !ownerIssue(err) {
		return "", nil
	}
	s.owner.mu.Lock()
	v, err := s.survey(ctx, true)
	s.owner.mu.Unlock()
	if err != nil {
		return "", err
	}
	if _, err = v.check(mount); ownerIssue(err) {
		return issueOf(err).Text, nil
	}
	return "", nil
}

// allowedNow is the last comparison, for showing only.
func (s *Store) allowedNow(mount string) bool {
	v := s.owner.last.Load()
	if v == nil {
		return false
	}
	_, err := v.check(mount)
	return err == nil
}

// OwnerReport is what an administrator sees before deciding that this database
// is the one in use from now on. Numbers are nil if they could not be counted.
type OwnerReport struct {
	// State is "ok", "stopped" if one place belongs to another database, or
	// "replaced" if only a restart helps.
	State string `json:"state"`
	// Token is set if the person can take over, and names what they were shown.
	Token        string       `json:"token,omitempty"`
	Places       []OwnerPlace `json:"places"`
	LastRead     *string      `json:"lastRead"`
	LastChanged  *string      `json:"lastChanged"`
	Mismatched   *int         `json:"mismatched"`
	UnknownTrash *int         `json:"unknownTrash"`
	// Unfinished counts the books whose interrupted edit taking over completes.
	Unfinished int `json:"unfinished"`
	// Trash is the one for books of the read-only library, if there is a mover.
	Trash *OwnerTrash `json:"trash,omitempty"`
	// UnknownBooks counts the books in it that this database has no record of. It is
	// there if the person can take over and the mover told.
	UnknownBooks *int `json:"unknownBooks,omitempty"`
}

// OwnerReport compares again.
func (s *Store) OwnerReport(ctx context.Context) (OwnerReport, error) {
	s.owner.mu.Lock()
	v, err := s.survey(ctx, true)
	evidence := s.owner.evidence
	self, path := s.owner.self, s.owner.path
	s.owner.mu.Unlock()
	if err != nil {
		return OwnerReport{}, err
	}
	r := OwnerReport{State: "ok", Places: append([]OwnerPlace{}, v.places...)}
	if s.Mover != nil {
		r.Trash = &OwnerTrash{State: TrashUnknown}
	}
	switch {
	case v.swapped:
		r.State = "replaced"
		return r, nil
	case v.any(func(p PlaceState) bool { return p == PlaceOther }):
		r.State = "stopped"
	}
	if evidence != nil {
		if err = s.addEvidence(ctx, &r, v, evidence, path); err != nil {
			return r, err
		}
	}
	if s.Mover != nil { // last, as its answer is about this moment
		if s.owner.me.Load().replaced() { // the counting took a while
			r.State = "replaced"
			return r, nil
		}
		*r.Trash = s.askMover(ctx, v.counts())
	}
	if canTakeOver(v) || canClaim(v, r.Trash) {
		r.Token = v.token(self, r.Trash)
		if r.Trash != nil && r.Trash.State != TrashStopped && r.Trash.State != TrashVersion && r.Trash.State != TrashUnknown {
			r.UnknownBooks = s.unknownBooks(ctx)
		}
	}
	return r, nil
}

func (s *Store) addEvidence(ctx context.Context, r *OwnerReport, v *ownerSurvey, evidence *ownerEvidence, path string) error {
	r.Mismatched = evidence.mismatched
	if evidence.lastRead != "" {
		r.LastRead = &evidence.lastRead
	}
	if err := s.DB.QueryRowContext(ctx, "SELECT count(*) FROM (SELECT book FROM page_swap UNION SELECT book FROM page_discard)").Scan(&r.Unfinished); err != nil {
		return err
	}
	// A scan changes neither of these, so they may be as of now.
	if at, e := fsid.Bounded(ctx, "owner-changed:"+path, countLimit, nil, func(ctx context.Context, _ func(struct{})) (time.Time, error) {
		return lastChange(ctx, v.places)
	}); e == nil && !at.IsZero() {
		text := at.UTC().Format(time.RFC3339)
		r.LastChanged = &text
	}
	known, err := s.trashNames(ctx)
	if err != nil {
		return err
	}
	if n, e := fsid.Bounded(ctx, "owner-trash:"+path, countLimit, nil, func(context.Context, func(struct{})) (int, error) {
		return unknownFiles(s.PageTrash, known)
	}); e == nil {
		r.UnknownTrash = &n
	}
	return nil
}

func canTakeOver(v *ownerSurvey) bool {
	return !v.swapped && v.any(PlaceState.asks) && !v.any(func(p PlaceState) bool { return p == PlaceNewer })
}

// canClaim ignores places that are only out of reach: they do not say whose the trash
// is. But while a tag of another database has to stay, the trash would be of no use.
func canClaim(v *ownerSurvey, trash *OwnerTrash) bool {
	return trash != nil && trash.State.asks() && !v.swapped &&
		(canTakeOver(v) || !v.any(func(p PlaceState) bool { return p == PlaceOther }))
}

func lastChange(ctx context.Context, places []OwnerPlace) (time.Time, error) {
	var last time.Time
	for _, p := range places {
		dir, err := os.OpenRoot(p.path)
		if err != nil {
			return last, err
		}
		err = fs.WalkDir(dir.FS(), ".", func(name string, d fs.DirEntry, err error) error {
			if err = errors.Join(err, ctx.Err()); err != nil || name == "." {
				return err
			}
			if strings.HasPrefix(d.Name(), ".") {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			info, err := d.Info()
			if err == nil && info.ModTime().After(last) {
				last = info.ModTime()
			}
			return err
		})
		if err = errors.Join(err, dir.Close()); err != nil {
			return last, err
		}
	}
	return last, nil
}

func (s *Store) trashNames(ctx context.Context) (map[string]bool, error) {
	var raw string
	if err := s.DB.QueryRowContext(ctx, `SELECT json_group_array(token) FROM (SELECT token FROM page_trash
 UNION SELECT token FROM page_discard UNION SELECT token FROM page_backup)`).Scan(&raw); err != nil {
		return nil, err
	}
	var tokens []string
	if err := json.Unmarshal([]byte(raw), &tokens); err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, t := range tokens {
		known[t+".original"], known[t+".original.discard"] = true, true
	}
	return known, nil
}

func unknownFiles(path string, known map[string]bool) (int, error) {
	if path == "" {
		return 0, nil // no page edits, no trash
	}
	entries, err := os.ReadDir(path)
	n := 0
	for _, e := range entries {
		if !known[e.Name()] {
			n++
		}
	}
	return n, err
}

// TakeOver makes this database the one that changes the books, if everything is
// still as the token says, and finishes the page edits that waited. Nothing else
// ever rewrites a tag that names another database. trash is what TrashOwner says now.
// The answer tells whether there were tags to rewrite.
func (s *Store) TakeOver(ctx context.Context, token string, trash *OwnerTrash) (bool, error) {
	if !s.editMu.TryLock() {
		return false, ErrPageConflict
	}
	defer s.editMu.Unlock()
	if tags, err := s.rewriteTags(ctx, token, trash); err != nil || !tags {
		return tags, err
	}
	var blocked BlockedEdits
	if err := s.RecoverPageSwaps(context.WithoutCancel(ctx)); err != nil && !errors.As(err, &blocked) {
		return true, err
	}
	return true, nil
}

func (s *Store) rewriteTags(ctx context.Context, token string, trash *OwnerTrash) (bool, error) {
	s.owner.mu.Lock()
	defer s.owner.mu.Unlock()
	v, err := s.survey(ctx, false)
	if err != nil {
		return false, err
	}
	if v.swapped {
		return false, issueSwapped
	}
	if !canTakeOver(v) && !canClaim(v, trash) || token != v.token(s.owner.self, trash) {
		return false, ErrOwnerChanged
	}
	if !canTakeOver(v) {
		return false, nil // only the trash
	}
	var mu sync.Mutex
	var errs []error
	asked, done := 0, 0
	for _, p := range v.places {
		if p.State.asks() {
			asked++
		}
	}
	s.eachPlace(context.WithoutCancel(ctx), v, PlaceState.asks, func(dir *os.Root, p *OwnerPlace) {
		err := owner.Replace(dir, owner.Tag{ID: s.owner.self, Since: time.Now()}, p.seen)
		if errors.Is(err, owner.ErrChanged) {
			err = ErrOwnerChanged
		} else if err != nil {
			s.logger().Warn("cannot rewrite the tag of this place", "mount", p.ID, "err", err)
			err = issueKept
		}
		mu.Lock()
		defer mu.Unlock()
		errs = append(errs, err)
		done++
	})
	// Places left as they were still say another database, and are asked about again.
	after, err := s.survey(ctx, true)
	mu.Lock()
	defer mu.Unlock()
	if err = errors.Join(append(errs, err)...); err != nil {
		return false, err
	}
	if after.any(PlaceState.asks) || done < asked {
		return false, ErrOwnerChanged
	}
	s.logger().Info("an administrator made this database the one in use")
	return true, nil
}

// ownerIssue tells a refusal by the tags from a fault of the place.
func ownerIssue(err error) bool {
	var issue EditIssue
	return errors.As(err, &issue) && (issue.Kind == issueOwner.Kind || issue.Kind == issueSwapped.Kind || issue.Kind == issueTag.Kind)
}
