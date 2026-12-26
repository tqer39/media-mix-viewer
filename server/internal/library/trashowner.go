package library

import (
	"context"
	"errors"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
	"github.com/tqer39/media-mix-viewer/server/internal/moverclient"
	"github.com/tqer39/media-mix-viewer/server/internal/owner"
)

// The trash for books of the read-only library belongs to one database too. The mover
// remembers which, and has the last word. This server tells it every minute that it is
// at work, and asks for the trash only when a person says that this database is the one
// in use. Without a mover nothing here does anything.

// TrashState is how this database stands to the one the trash belongs to.
type TrashState string

const (
	TrashOwn     TrashState = "own"
	TrashOther   TrashState = "other"
	TrashUnset   TrashState = "unset"
	TrashBroken  TrashState = "broken"
	TrashUnsure  TrashState = "unsure"  // the database's disk cannot tell copies
	TrashNewer   TrashState = "newer"   // a later version of the mover wrote it
	TrashUnknown TrashState = "unknown" // the mover is not ready
	TrashStopped TrashState = "stopped" // the mover does not answer
	TrashVersion TrashState = "version" // the mover is of another version
)

// asks lists the states that a person can end by taking over.
func (t TrashState) asks() bool {
	return t == TrashUnset || t == TrashOther || t == TrashBroken
}

// OwnerTrash is what the mover said last. The times are in seconds.
type OwnerTrash struct {
	State TrashState `json:"state"`
	// Since is when the database that has the trash began to use it.
	Since string `json:"since,omitempty"`
	// LastContact is how long ago that database was heard of, if it was since the
	// mover became ready.
	LastContact *int64 `json:"lastContact,omitempty"`
	// Wait is how long it takes until another database can have it.
	Wait *int64 `json:"wait,omitempty"`

	seen   string
	status moverclient.Status
}

// TrashKeptError is why the trash still belongs to another database. Its text is shown.
type TrashKeptError struct{ Text string }

func (e TrashKeptError) Error() string { return e.Text }

var (
	keptActive  = TrashKeptError{"漫画のゴミ箱を使っている別の viewer が動いているので、切り替えませんでした。本番がそちらなら、何もしないでください。替えるなら、そちらを止め、2分待ってから、もう一度押してください。"}
	keptReady   = TrashKeptError{"ほかの viewer が漫画のゴミ箱を使っていないか確かめているので、まだ切り替えませんでした。2分待ってから、もう一度押してください。"}
	keptChanged = TrashKeptError{"確かめている間に、漫画のゴミ箱の状態が変わりました。「やめる」を押して、もう一度確かめてください。"}
	keptSilent  = TrashKeptError{"移動係から答えがありませんでした。「やめる」を押して、もう一度確かめてください。"}
	keptFailed  = TrashKeptError{"漫画のゴミ箱を切り替えられませんでした。移動係のログで理由を確かめてください。"}
)

// counts tells whether this server may take itself for the one in use. A place that
// did not answer in time may have another tag by now.
func (v *ownerSurvey) counts() bool {
	for _, p := range v.places {
		if p.State == PlaceOther || p.late {
			return false
		}
	}
	return true
}

// askMover must follow a look at the database's file that found it in place.
func (s *Store) askMover(ctx context.Context, count bool) OwnerTrash {
	me := s.owner.me.Load()
	if me == nil || me.id.File == "" {
		return OwnerTrash{State: TrashUnsure} // nothing to tell this database by
	}
	a, err := s.Mover.Hello(context.WithoutCancel(ctx), me.id, count)
	t := OwnerTrash{State: TrashState(a.Relation), LastContact: a.LastContact, Wait: a.Wait, seen: a.Seen, status: a.Status}
	if a.Since != nil {
		t.Since = time.Unix(a.Since.At, 0).UTC().Format(time.RFC3339)
	}
	switch {
	case errors.Is(err, moverclient.ErrVersion):
		return OwnerTrash{State: TrashVersion}
	case err != nil:
		s.logger().Debug("the mover does not answer", "err", err)
		return OwnerTrash{State: TrashStopped}
	}
	switch t.State {
	case TrashOwn, TrashOther, TrashUnset, TrashBroken, TrashUnsure, TrashNewer, TrashUnknown:
		return t
	}
	return OwnerTrash{State: TrashVersion}
}

// Greet tells the mover that this server is at work. The mover takes a server that it
// does not hear of for gone, so the greeting must not wait for a disk or for a busy
// database: after limit it goes out without the tags.
func (s *Store) Greet(ctx context.Context, limit time.Duration) OwnerTrash {
	me := s.owner.me.Load()
	if s.Mover == nil || me == nil {
		return OwnerTrash{State: TrashUnknown}
	}
	count, err := fsid.Bounded(ctx, "owner-greet:"+me.path, limit, nil, func(ctx context.Context, _ func(struct{})) (bool, error) {
		s.owner.mu.Lock()
		defer s.owner.mu.Unlock()
		v, err := s.survey(ctx, false)
		return err == nil && v.counts(), err
	})
	count = count && err == nil
	// After the tags, which may have taken long. Not to know is no reason for silence:
	// this server has the file open that it began with.
	replaced, err := fsid.Bounded(ctx, "owner-file:"+me.path, placeLimit, nil, func(context.Context, func(struct{})) (bool, error) {
		return me.replaced(), nil
	})
	if replaced || ctx.Err() != nil {
		return OwnerTrash{State: TrashUnknown}
	}
	return s.askMover(ctx, count && err == nil)
}

// TrashOwner is what a decision to take over is compared with. It is nil without a mover.
func (s *Store) TrashOwner(ctx context.Context) (*OwnerTrash, error) {
	if s.Mover == nil {
		return nil, nil
	}
	s.owner.mu.Lock()
	v, err := s.survey(ctx, false)
	s.owner.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if v.swapped {
		return nil, issueSwapped
	}
	t := s.askMover(ctx, v.counts())
	return &t, nil
}

// ClaimTrash asks the mover for the trash, after TakeOver and only if no place is left
// that belongs to another database: the trash never goes ahead of the tags.
func (s *Store) ClaimTrash(ctx context.Context, shown *OwnerTrash) error {
	if s.Mover == nil || shown == nil || !shown.State.asks() {
		return nil
	}
	s.owner.mu.Lock()
	v, err := s.survey(ctx, false)
	s.owner.mu.Unlock()
	switch {
	case err != nil:
		return err
	case v.swapped:
		return issueSwapped
	case v.any(func(p PlaceState) bool { return p == PlaceOther }):
		return ErrOwnerChanged
	}
	a, err := s.Mover.Claim(context.WithoutCancel(ctx), s.owner.me.Load().id, shown.seen)
	why := keptFailed
	switch {
	case err != nil:
		s.logger().Warn("no answer whether this database has the trash for the library now", "err", err)
		return keptSilent
	case a.Relation == string(TrashOwn) && a.Reason == "":
		s.logger().Info("this database has the trash for the library now")
		return nil
	case a.Reason == "owner_changed":
		why = keptChanged
	case a.Reason == "owner_active" && a.LastContact != nil:
		why = keptActive
	case a.Reason == "owner_active":
		why = keptReady
	}
	s.logger().Warn("the trash for the library stays with another database", "reason", a.Reason)
	return why
}

// databaseID is the file of the database as this server found it.
type databaseID struct {
	path string
	id   owner.ID
}

func (d *databaseID) replaced() bool {
	now, err := owner.Identify(d.path)
	return !errors.Is(err, errors.ErrUnsupported) && (err != nil || now != d.id)
}
