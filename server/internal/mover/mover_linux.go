package mover

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const (
	day       = 24 * time.Hour
	packAfter = 2 * day // the limit for a day must be able to count them until then
)

type entry struct {
	record
	check    reason // a person has to look; found anew each time, never saved
	recorded bool   // has a file of its own
	packed   bool   // has a line in finished.jsonl
}

// Mover holds the trash. op lets one change happen at a time. mu guards what status
// shows, so that a slow disk does not keep the health check waiting.
type Mover struct {
	cfg     Config
	log     *slog.Logger
	now     func() time.Time
	library *os.File
	trash   *os.File
	lock    *os.File
	contact contact

	op sync.Mutex

	mu         sync.RWMutex
	notReady   string
	entries    map[number]*entry
	unreadable map[number]bool // records
	stray      map[number]bool // books in the trash without a record that is still open
	finished   []byte          // finished.jsonl as it is on the disk
	lines      int             // in it
	holder     holder          // as owner.json was when last read
	noJournal  bool            // only return-all goes on then
}

// open takes hold of the trash and nothing else. Until it has the lock, it has
// changed nothing. leaving is for return-all, which a missing journal does not stop:
// books that cannot get out would be worse off.
func open(cfg Config, log *slog.Logger, leaving bool) (_ *Mover, err error) {
	if uid := os.Geteuid(); uid == 0 || uint32(uid) == cfg.ViewerUID { //nolint:gosec // user IDs have 32 bits
		return nil, errors.New("移動係は、root でも viewer でもない、漫画のファイルの持ち主で動かします")
	}
	unix.Umask(0o077)
	m := &Mover{cfg: cfg, log: log, now: time.Now, notReady: "起動しています"}
	defer func() {
		if err != nil {
			m.close()
		}
	}()
	if m.library, err = openLibrary(cfg.Library); err != nil {
		return nil, err
	}
	known, err := journal(m.library)
	if leaving && errors.Is(err, errNoJournal) {
		m.noJournal, err = true, nil
		log.Warn("漫画の置き場のファイルシステムに journal がありません。本を戻しますが、終わるまで電源を切らないでください。途中で切れると、本が2か所に残ったり、どちらにも見えなくなったりすることがあります")
	}
	if err != nil {
		return nil, err
	}
	if !known {
		log.Warn("漫画の置き場の ext4 に journal があるかを確かめられません。docs/mover.md の方法で確かめてください")
	}
	if m.trash, err = openTrash(m.library); err != nil {
		return nil, err
	}
	m.lock, err = lockTrash(m.trash)
	return m, err
}

func (m *Mover) close() {
	for _, f := range []*os.File{m.lock, m.trash, m.library} {
		if f != nil {
			_ = f.Close()
		}
	}
}

// confirm looks at the marker again, and whether the library is still the folder
// that was opened. Every command does so first.
func (m *Mover) confirm() error {
	marker, err := readMarker(m.trash)
	if err != nil {
		return fmt.Errorf("目印を読めません: %w", err)
	}
	if marker != m.cfg.Marker {
		return errors.New("目印の番号が設定と違います")
	}
	var held, there, trash, named unix.Stat_t
	if err := errors.Join(unix.Fstat(fd(m.library), &held), unix.Stat(m.cfg.Library, &there),
		unix.Fstat(fd(m.trash), &trash), unix.Fstatat(fd(m.library), trashFolder, &named, unix.AT_SYMLINK_NOFOLLOW)); err != nil {
		return fmt.Errorf("漫画の置き場を確かめられません: %w", err)
	}
	if held.Dev != there.Dev || held.Ino != there.Ino || trash.Dev != named.Dev || trash.Ino != named.Ino {
		return errors.New("漫画の置き場かゴミ箱が入れ替わりました。移動係を起動し直してください")
	}
	return nil
}

// tryRename finds out whether books can be moved, with an empty file.
func (m *Mover) tryRename() (err error) {
	if err := removeProbe(m.library, m.trash); err != nil {
		return err
	}
	if err := makeProbe(m.trash); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, removeProbe(m.library, m.trash)) }()
	if err := moveBook(m.trash, probeFile, m.library, probeOutside); err != nil {
		return err
	}
	return moveBook(m.library, probeOutside, m.trash, probeFile)
}

// prepare makes the mover ready for commands, or says why it is not. It may be
// called again: a full or read-only disk needs no restart once it is mended.
func (m *Mover) prepare() {
	m.op.Lock()
	defer m.op.Unlock()
	err := m.confirm()
	if err == nil {
		if err = m.tryRename(); err != nil {
			err = fmt.Errorf("漫画の置き場とゴミ箱の間で、ファイルを動かせません: %w", err)
		}
	}
	if err == nil {
		step("loading")
		err = m.load(true)
	}
	if err != nil {
		m.setNotReady(err.Error())
		return
	}
	m.readHolder()
	m.reconcileAll()
	m.setNotReady("")
	m.pack()
}

func (m *Mover) setNotReady(why string) {
	m.mu.Lock()
	before := m.notReady
	m.notReady = why
	if before != "" && why == "" {
		m.contact.watch(m.now()) // greetings said nothing until now
	}
	m.mu.Unlock()
	switch {
	case before == why:
	case why == "":
		m.log.Info("mover ready")
	default:
		m.log.Warn("mover not ready", "reason", why)
	}
}

// load reads all records. Without needFinished, for return-all, an unreadable
// finished.jsonl is no reason to stop: no book in the trash depends on it.
func (m *Mover) load(needFinished bool) error {
	entries, unreadable := map[number]*entry{}, map[number]bool{}
	raw2, stateErr := readOwn(m.trash, ownState)
	var saved savedState
	if stateErr == nil {
		stateErr = strict(raw2, &saved)
	}
	if stateErr != nil || saved.Version != recordVersion || saved.Elapsed < 0 {
		m.log.Warn("saved time lost, going on from the records", "err", stateErr)
		saved = savedState{}
	}
	raw, err := readOwn(m.trash, ownFinished)
	var lines []summary
	if err == nil {
		lines, err = decodeFinished(raw)
	}
	if err == nil && len(lines) < saved.Finished {
		err = fmt.Errorf("%d 行のはずが %d 行です。古い物に替わっています", saved.Finished, len(lines))
	}
	if err != nil {
		if needFinished {
			return fmt.Errorf("%s を読めません: %w", finishedFile, err)
		}
		m.log.Warn("finished moves unreadable, going on without them", "err", err)
		raw, lines = nil, nil
	}
	var elapsed int64
	note := func(s summary) {
		elapsed = max(elapsed, s.Moved.Elapsed)
		if s.Ended != nil {
			elapsed = max(elapsed, s.Ended.Elapsed)
		}
	}
	for _, s := range lines {
		note(s)
		entries[s.Number] = &entry{record: record{summary: s}, packed: true}
	}

	names, err := m.listTrash()
	if err != nil {
		return err
	}
	books := map[number]bool{}
	for _, name := range names {
		if s, ok := strings.CutSuffix(name, bookSuffix); ok {
			if n, err := parseNumber(s); err == nil {
				books[n] = true
			}
			continue
		}
		if s, ok := strings.CutSuffix(name, recordSuffix+tempSuffix); ok {
			// Never got its name, so the book had not moved yet.
			if n, err := parseNumber(s); err == nil {
				if err := removeOwn(m.trash, ownRecord(n).temp()); err != nil {
					m.log.Warn("unfinished record stays", "number", n, "err", err)
				}
			}
			continue
		}
		s, ok := strings.CutSuffix(name, recordSuffix)
		n, err := parseNumber(s)
		if !ok || err != nil {
			continue
		}
		raw, err := readOwn(m.trash, ownRecord(n))
		var r record
		if err == nil {
			r, err = decodeRecord(raw, n)
		}
		if known := entries[n]; err == nil && known != nil {
			// The end came between writing the line and removing the record.
			if known.State == r.State && known.ID == r.ID {
				known.recorded = true
				continue
			}
			err = errors.New("differs from the finished move")
		}
		if err != nil {
			m.log.Warn("record unreadable", "number", n, "err", err)
			delete(entries, n)
			unreadable[n] = true
			continue
		}
		note(r.summary)
		entries[n] = &entry{record: r, recorded: true}
	}
	stray := map[number]bool{}
	for n := range books {
		if e := entries[n]; !unreadable[n] && (e == nil || e.State.final()) {
			stray[n] = true
			m.log.Warn("a book in the trash has no open record", "number", n)
		}
	}
	m.contact.resume(max(elapsed, saved.Elapsed))
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries, m.unreadable, m.stray, m.finished, m.lines = entries, unreadable, stray, raw, len(lines)
	return nil
}

func (m *Mover) listTrash() ([]string, error) {
	again, err := openFolder(m.trash, ".") // a listing of its own
	if err != nil {
		return nil, err
	}
	names, err := again.Readdirnames(-1)
	if err = errors.Join(err, again.Close()); err != nil {
		return nil, fmt.Errorf("ゴミ箱の一覧を読めません: %w", err)
	}
	return names, nil
}

// readHolder takes over what owner.json says now. Whoever decides by it reads it
// first, and the greetings, which wait for nobody, go by what was read last.
func (m *Mover) readHolder() holder {
	h := readOwner(m.trash)
	m.mu.Lock()
	defer m.mu.Unlock()
	if h.seen != m.holder.seen {
		m.log.Info("owner of the trash", "state", h.state)
		m.contact.watch(m.now())
		m.contact.resume(h.since.Elapsed)
		m.holder = h
	}
	return h
}

// relation is about the one who asks, by what was read last. Hold mu.
func (m *Mover) relation(asking ownerID) relation {
	if m.notReady != "" {
		return relUnknown
	}
	return m.holder.relationTo(asking)
}

func seconds(d *time.Duration) *int64 {
	if d == nil {
		return nil
	}
	s := int64((*d + time.Second - 1) / time.Second) // 0 only if nothing is left
	return &s
}

// standing is what a database learns about itself and the trash.
type standing struct {
	Relation relation `json:"relation"`
	// LastContact is how many seconds ago the owner was heard of, if it was since the
	// mover became ready.
	LastContact *int64 `json:"lastContact,omitempty"`
	// Wait is how many seconds are left until this one can become the owner. Without
	// it, waiting does not help.
	Wait *int64 `json:"wait,omitempty"`
	Seen string `json:"seen,omitempty"`
}

// stand needs mu.
func (m *Mover) stand(asking ownerID) standing {
	s := standing{Relation: m.relation(asking)}
	if s.Relation == relUnknown {
		return s
	}
	quiet, ago := m.contact.quiet(m.now())
	s.Seen, s.Wait = m.holder.seen, seconds(s.Relation.wait(quiet))
	if ago != nil && m.holder.state == holdSet {
		whole := int64(*ago / time.Second)
		s.LastContact = &whole
	}
	return s
}

// greet is the only thing that counts as being in touch, and only from the owner. It
// does not wait for op, so that a long tidying does not make the owner look gone.
func (m *Mover) greet(asking ownerID, counts bool) standing {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.relation(asking) == relOwn {
		m.contact.heard(m.now(), counts)
	}
	return m.stand(asking)
}

type claimed struct {
	standing
	Since  *stamp `json:"since,omitempty"`
	Reason reason `json:"reason,omitempty"`
}

// claim makes a database the owner, if it may be. It is for a person who has seen who
// the owner is, and never happens by itself.
func (m *Mover) claim(asking ownerID, seen string) claimed {
	h := m.readHolder()
	var why reason
	if h.relationTo(asking) != relOwn {
		quiet, _ := m.contact.quiet(m.now())
		if why = h.refuseClaim(asking, seen, quiet); why == "" {
			why = m.setHolder(asking)
		}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return claimed{m.stand(asking), m.since(), why}
}

func (m *Mover) setHolder(to ownerID) reason {
	err := writeOwn(m.trash, ownOwner, encode(savedOwner{ownerVersion, to, m.stamp()}))
	m.readHolder() // also after a failure: the file may have its new name all the same
	if err != nil {
		m.log.Warn("owner of the trash not changed as asked", "err", err)
		return reasonOf(err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.contact.changed(m.now())
	return ""
}

// since needs mu.
func (m *Mover) since() *stamp {
	if m.notReady != "" || m.holder.state != holdSet {
		return nil
	}
	s := m.holder.since
	return &s
}

func (m *Mover) stamp() stamp { return stamp{m.now().Unix(), m.contact.elapsed()} }

// save writes the record of e in a new state, and only then takes it over.
func (m *Mover) save(e *entry, s state) error {
	r := e.record
	r.State = s
	if s.final() {
		now := m.stamp()
		r.Ended = &now
	}
	if err := writeOwn(m.trash, ownRecord(r.Number), encode(r)); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	e.record, e.recorded = r, true
	m.entries[r.Number] = e
	return nil
}

func (m *Mover) setCheck(e *entry, why reason) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if why != "" && e.check != why {
		m.log.Warn("a person has to look at a book in the trash", "number", e.Number, "reason", why)
	}
	e.check = why
}

// reconcile brings the record in line with where the book is. It moves nothing.
func (m *Mover) reconcile(e *entry) error {
	if e.State.final() {
		return nil
	}
	if e.State == stateRestoring {
		m.sweepFolders(e)
	}
	next, check := decide(e.State, lookAt(m.trash, e.Number.book(), e.identity), lookAt(m.library, string(e.Path), e.identity))
	m.setCheck(e, check)
	if next == e.State {
		return nil
	}
	return m.save(e, next)
}

func (m *Mover) reconcileAll() {
	for _, e := range m.unfinished() {
		if err := m.reconcile(e); err != nil {
			m.log.Warn("record not brought in line, trying again later", "number", e.Number, "err", err)
		}
	}
}

// unfinished lists the books that are in the trash, or may be, by number.
func (m *Mover) unfinished() []*entry {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var all []*entry
	for _, e := range m.entries {
		if !e.State.final() {
			all = append(all, e)
		}
	}
	slices.SortFunc(all, func(a, b *entry) int { return strings.Compare(string(a.Number), string(b.Number)) })
	return all
}

// sweepFolders removes the folder that an interrupted restore left without a name.
func (m *Mover) sweepFolders(e *entry) {
	folder, _ := splitPath(string(e.Path))
	for {
		if dir, err := openFolder(m.library, folder); err == nil {
			if err := removeFolder(dir, e.Number); err != nil {
				m.log.Warn("unfinished folder stays", "number", e.Number, "err", err)
			}
			_ = dir.Close()
		}
		if folder == "." {
			return
		}
		folder, _ = splitPath(folder)
	}
}

// counts are for the limits and for status. Everything that may be a book counts.
func (m *Mover) counts() (inTrash, lastDay, check int) {
	now := m.stamp()
	m.mu.RLock()
	defer m.mu.RUnlock()
	inTrash = len(m.stray) + len(m.unreadable)
	check = inTrash
	for _, e := range m.entries {
		if e.Moved.within(day, now) {
			lastDay++
		}
		if !e.State.final() {
			inTrash++
			if e.check != "" {
				check++
			}
		}
	}
	return inTrash, lastDay, check
}

// result is what happened to one book. The state is where the record stands now.
type result struct {
	Number number `json:"number"`
	ID     string `json:"id,omitempty"`
	State  state  `json:"state"`
	Reason reason `json:"reason,omitempty"`
}

func (m *Mover) resultOf(e *entry, why reason) result {
	if why == "" {
		why = e.check
	}
	if why == "" && m.stray[e.Number] {
		why = checkStray
	}
	return result{e.Number, e.ID, e.State, why}
}

// find reports a number that is known already. No file is moved for it again.
func (m *Mover) find(n number) (*entry, *result) {
	if m.unreadable[n] {
		return nil, &result{Number: n, State: stateNone, Reason: checkRecord}
	}
	return m.entries[n], nil
}

func (m *Mover) lookup(n number) result {
	e, bad := m.find(n)
	if bad != nil {
		return *bad
	}
	if e == nil {
		r := result{Number: n, State: stateNone}
		if m.stray[n] {
			r.Reason = checkStray
		}
		return r
	}
	if err := m.reconcile(e); err != nil {
		return m.resultOf(e, reasonOf(err))
	}
	return m.resultOf(e, "")
}

type trashRequest struct {
	Number number `json:"number"`
	ID     string `json:"id"`
	Path   []byte `json:"path"`
	identity
	Owner *ownerID `json:"owner"`
}

// putInTrash moves one book. Whatever goes wrong, the book is in one of its two
// places, and the record leads to it.
func (m *Mover) putInTrash(q trashRequest) result {
	refuse := func(why reason) result { return result{q.Number, q.ID, stateNone, why} }
	if e, bad := m.find(q.Number); bad != nil {
		return *bad
	} else if e != nil {
		if e.ID != q.ID {
			return refuse(reasonNumber)
		}
		return m.lookup(q.Number)
	}
	if why := m.readHolder().relationTo(*q.Owner).refusal(); why != "" {
		return refuse(why)
	}
	rel := string(q.Path)
	if !validPath(rel, q.ID) {
		return refuse(reasonPath)
	}
	inTrash, lastDay, _ := m.counts()
	if inTrash >= m.cfg.TotalLimit {
		return refuse(reasonLimitTotal)
	}
	if lastDay >= m.cfg.DayLimit {
		return refuse(reasonLimitDay)
	}
	folder, name := splitPath(rel)
	parent, err := openFolder(m.library, folder)
	if err != nil {
		return refuse(reasonOf(err))
	}
	defer parent.Close()
	st, err := statBook(parent, name)
	if err != nil {
		return refuse(reasonOf(err))
	}
	if why := movable(&st, m.trash); why != "" {
		return refuse(why)
	}
	if identityOf(&st) != q.identity {
		return refuse(reasonChanged)
	}
	if lookAt(m.trash, q.Number.book(), q.identity) != seenAbsent {
		return refuse(reasonNumber)
	}
	step("checked")

	e := &entry{record: record{Path: q.Path, identity: q.identity,
		summary: summary{Version: recordVersion, Number: q.Number, ID: q.ID, Moved: m.stamp()}}}
	if err := m.save(e, stateMoving); err != nil {
		m.log.Warn("record not written, book not moved", "number", q.Number, "err", err)
		return m.unsaved(q, err)
	}
	step("recorded")
	if err := moveBook(parent, name, m.trash, q.Number.book()); err != nil {
		return m.failed(e, reasonOf(err), err)
	}
	step("moved")
	if err := syncBoth(m.trash, parent); err != nil {
		return m.failed(e, reasonOf(err), err)
	}
	step("moved for good")
	if lookAt(m.trash, q.Number.book(), q.identity) != seenSame {
		return m.putBack(e, parent, name)
	}
	if err := m.save(e, stateTrashed); err != nil {
		return m.failed(e, reasonOf(err), err)
	}
	m.log.Info("book moved to the trash", "number", q.Number)
	return m.resultOf(e, "")
}

// unsaved is for a record that could not be written. It may have reached its name
// all the same, and then says "moving" for a book that did not move.
func (m *Mover) unsaved(q trashRequest, cause error) result {
	raw, err := readOwn(m.trash, ownRecord(q.Number))
	if errors.Is(err, unix.ENOENT) {
		return result{q.Number, q.ID, stateNone, reasonOf(cause)}
	}
	var r record
	if err == nil {
		r, err = decodeRecord(raw, q.Number)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		m.unreadable[q.Number] = true
		return result{q.Number, q.ID, stateNone, checkRecord}
	}
	e := &entry{record: r, recorded: true}
	m.entries[q.Number] = e
	return result{e.Number, e.ID, e.State, reasonOf(cause)}
}

// failed looks where the book is now, and gives the reason of the failure.
func (m *Mover) failed(e *entry, why reason, cause error) result {
	m.log.Warn("book not moved as asked", "number", e.Number, "reason", why, "err", cause)
	if err := m.reconcile(e); err != nil {
		m.log.Warn("record not brought in line, trying again later", "number", e.Number, "err", err)
	}
	if e.check != "" {
		why = e.check
	}
	return m.resultOf(e, why)
}

// putBack is for a file that took the place of the book after it was checked.
func (m *Mover) putBack(e *entry, parent *os.File, name string) result {
	if err := moveBook(m.trash, e.Number.book(), parent, name); err != nil {
		return m.failed(e, reasonChanged, err) // stays in the trash, for a person
	}
	step("put back")
	err := syncBoth(parent, m.trash)
	if err == nil {
		err = m.save(e, stateRestored) // nothing of ours is in the trash
	}
	if err != nil {
		return m.failed(e, reasonChanged, err)
	}
	return m.resultOf(e, reasonChanged)
}

// restore puts one book back under the name it had, or leaves it in the trash.
func (m *Mover) restore(n number) result {
	e, bad := m.find(n)
	if bad != nil {
		return *bad
	}
	if e == nil {
		return result{Number: n, State: stateNone, Reason: reasonUnknown}
	}
	if err := m.reconcile(e); err != nil {
		return m.resultOf(e, reasonOf(err))
	}
	if e.State != stateTrashed || e.check != "" {
		return m.resultOf(e, "")
	}
	if lookAt(m.library, string(e.Path), e.identity) != seenAbsent {
		return m.resultOf(e, reasonOccupied)
	}
	step("checked")
	if err := m.save(e, stateRestoring); err != nil {
		return m.failed(e, reasonOf(err), err)
	}
	step("recorded")
	folder, name := splitPath(string(e.Path))
	parent, err := m.folderFor(folder, n)
	if err != nil {
		return m.failed(e, reasonNoFolder, err)
	}
	defer parent.Close()
	if err := moveBook(m.trash, n.book(), parent, name); err != nil {
		return m.failed(e, reasonOf(err), err)
	}
	step("moved")
	if err := syncBoth(parent, m.trash); err != nil {
		return m.failed(e, reasonOf(err), err)
	}
	step("moved for good")
	if err := m.reconcile(e); err != nil {
		return m.failed(e, reasonOf(err), err)
	}
	m.log.Info("book put back", "number", n)
	return m.resultOf(e, "")
}

// folderFor opens the folder a book came from, and makes what is missing of it.
func (m *Mover) folderFor(folder string, n number) (*os.File, error) {
	at, err := openFolder(m.library, ".")
	if err != nil || folder == "." {
		return at, err
	}
	for part := range strings.SplitSeq(folder, "/") {
		next, err := openFolder(at, part)
		if errors.Is(err, unix.ENOENT) {
			if err = makeFolder(at, part, n); err == nil {
				next, err = openFolder(at, part)
			}
		}
		_ = at.Close()
		if err != nil {
			return nil, err
		}
		at = next
	}
	return at, nil
}

// pack moves records that ended some time ago into one file, so that a start does
// not have to read every record there ever was.
func (m *Mover) pack() {
	now := m.stamp()
	var old []*entry
	lines := slices.Clone(m.finished)
	count := m.lines
	for _, e := range m.entries {
		if !e.recorded || !e.State.final() || (!e.packed && e.Ended.within(packAfter, now)) {
			continue
		}
		old = append(old, e)
		if !e.packed { // or its line is there from the last time
			lines = append(lines, encode(e.summary)...)
			count++
		}
	}
	if len(old) == 0 {
		return
	}
	step("pack")
	if count > m.lines {
		if err := writeOwn(m.trash, ownFinished, lines); err != nil {
			m.log.Warn("finished moves not packed, trying again later", "err", err)
			return
		}
	}
	m.mu.Lock()
	m.finished, m.lines = lines, count
	for _, e := range old {
		e.packed = true
	}
	m.mu.Unlock()
	step("packed")
	m.saveState()
	for _, e := range old {
		if err := removeOwn(m.trash, ownRecord(e.Number)); err != nil {
			m.log.Warn("packed record stays", "number", e.Number, "err", err)
			continue
		}
		m.mu.Lock()
		e.recorded = false
		m.mu.Unlock()
		step("record removed")
	}
	if err := m.trash.Sync(); err != nil {
		m.log.Warn("trash not synced", "err", err)
	}
}

func (m *Mover) saveTime() {
	if m.ready() != "" {
		return
	}
	if err := m.confirm(); err != nil {
		return
	}
	m.saveState()
}

func (m *Mover) saveState() {
	if err := writeOwn(m.trash, ownState, encode(savedState{recordVersion, m.contact.elapsed(), m.lines})); err != nil {
		m.log.Warn("time in touch not saved, trying again later", "err", err)
	}
}

func (m *Mover) ready() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.notReady
}

// Init makes the trash, once. It prints the number for MMV_MOVER_MARKER.
func Init(cfg Config, marker string, out io.Writer) error {
	n, err := parseNumber(marker)
	if err != nil {
		return err
	}
	if uid := os.Geteuid(); uid == 0 || uint32(uid) == cfg.ViewerUID { //nolint:gosec // user IDs have 32 bits
		return errors.New("mover init は、移動係と同じ利用者で実行します")
	}
	unix.Umask(0o077)
	lib, err := openLibrary(cfg.Library)
	if err != nil {
		return err
	}
	defer lib.Close()
	if _, err := journal(lib); err != nil {
		return err
	}
	var st unix.Stat_t
	err = unix.Fstatat(fd(lib), trashFolder, &st, unix.AT_SYMLINK_NOFOLLOW)
	if err == nil {
		return fmt.Errorf("%s はもうあります。何も変えずに終わります", trashFolder)
	}
	if !errors.Is(err, unix.ENOENT) {
		return err
	}
	made, err := makeTrash(lib, n)
	if !made {
		return fmt.Errorf("%s を作れません: %w", trashFolder, err)
	}
	if err != nil {
		err = fmt.Errorf("%s はできましたが、ディスクに届いたか確かめられません。ディスクを調べ、残っていれば上の番号で使えます: %w", trashFolder, err)
	}
	_, e := fmt.Fprintf(out, "MMV_MOVER_MARKER=%s\n", n)
	return errors.Join(err, e)
}

// ReturnAll puts every book back, before going back to a version without a trash.
// It prints numbers and reasons, never names.
func ReturnAll(cfg Config, log *slog.Logger, out io.Writer) error {
	m, err := open(cfg, log, true)
	if err != nil {
		return err
	}
	defer m.close()
	if err := m.confirm(); err != nil {
		return err
	}
	if err := m.load(false); err != nil {
		return err
	}
	back := 0
	left := map[string]bool{} // by number, whatever says that there may be a book
	for n := range m.unreadable {
		left[string(n)] = true
		_, _ = fmt.Fprintf(out, "%s: %s\n", n, reasonTexts[checkRecord])
	}
	for _, e := range m.unfinished() {
		if r := m.restore(e.Number); r.State == stateRestored {
			back++
		} else {
			left[string(e.Number)] = true
			_, _ = fmt.Fprintf(out, "%s: %s\n", r.Number, reasonTexts[r.Reason])
		}
	}
	// The records may be wrong. What counts is whether a book is still there.
	names, err := m.listTrash()
	if err != nil {
		return err
	}
	for _, name := range names {
		if n, ok := strings.CutSuffix(name, bookSuffix); ok && !left[n] {
			left[n] = true
			if _, err := parseNumber(n); err != nil {
				n = "番号でない名前" // not ours, and perhaps the name of a book
			}
			_, _ = fmt.Fprintf(out, "%s: %s\n", n, reasonTexts[checkStray])
		}
	}
	_, _ = fmt.Fprintf(out, "戻した本: %d 冊、残った本: %d 冊\n", back, len(left))
	if m.noJournal {
		_, _ = fmt.Fprintln(out, "journal がないので、2か所に残った本がないか、docs/mover.md の「journal のないディスクに、本が残っている」の順で確かめてください")
	}
	if len(left) > 0 {
		return ErrLeft
	}
	return nil
}
