package mover

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/owner"
)

// A copy of the database runs as the same user as the original, so the system cannot
// tell the two viewers apart. The trash therefore remembers the file of the one
// database that may put books in, as .mmv-owner does for folders the viewer writes to.
// Everything here only thinks: it touches no disk and is given the time.

const ownerVersion = 1

// ownerID is owner.ID as it is sent and saved.
type ownerID struct {
	File string `json:"file"`
	Born string `json:"born"`
}

// valid is about the form alone. A place that knows no time of creation sends none.
func (o *ownerID) valid() bool {
	return o != nil && o.File != "" && len(o.File) <= 64 && len(o.Born) <= 64
}

type savedOwner struct {
	Version int `json:"v"`
	ownerID
	Since stamp `json:"since"`
}

type holding string

const (
	holdUnknown holding = "unknown" // not read yet
	holdUnset   holding = "unset"
	holdBroken  holding = "broken"
	holdNewer   holding = "newer" // written by a later version
	holdSet     holding = "set"
)

// holder is what owner.json says. seen stands for exactly what is there, whole or
// not, and never tells the numbers.
type holder struct {
	state holding
	id    ownerID
	since stamp
	seen  string
}

var (
	noHolder         = holder{state: holdUnset, seen: "none"}
	unreadableHolder = holder{state: holdBroken, seen: "unreadable"}
)

func decodeOwner(raw []byte) holder {
	sum := sha256.Sum256(raw)
	h := holder{state: holdBroken, seen: hex.EncodeToString(sum[:])}
	// Only the version keeps its form in later ones.
	var form struct {
		Version int `json:"v"`
	}
	if json.Unmarshal(raw, &form) == nil && form.Version > ownerVersion {
		h.state = holdNewer
		return h
	}
	var s savedOwner
	if strict(raw, &s) != nil || s.Version != ownerVersion || !s.valid() || s.Born == "" || s.Since.Elapsed < 0 {
		return h
	}
	h.state, h.id, h.since = holdSet, s.ownerID, s.Since
	return h
}

// relation is how the one who asks stands to the holder.
type relation string

const (
	relUnknown relation = "unknown"
	relNewer   relation = "newer"
	relUnsure  relation = "unsure"
	relUnset   relation = "unset"
	relBroken  relation = "broken"
	relOwn     relation = "own"
	relOther   relation = "other"
)

func (h holder) relationTo(asking ownerID) relation {
	switch {
	case h.state == holdNewer:
		return relNewer
	case h.state != holdUnset && h.state != holdBroken && h.state != holdSet:
		return relUnknown
	case asking.Born == "":
		// Before all comparing: Compare would say Other, and the trash could be given to
		// one that can never prove to be the owner.
		return relUnsure
	case h.state == holdUnset:
		return relUnset
	case h.state == holdBroken:
		return relBroken
	}
	switch owner.Compare(owner.ID(h.id), owner.ID(asking)) {
	case owner.Own:
		return relOwn
	case owner.Unsure:
		return relUnsure
	}
	return relOther
}

// refusal is why one of this relation may not put books in the trash, or "".
func (r relation) refusal() reason {
	switch r {
	case relOwn:
		return ""
	case relNewer:
		return reasonOwnerNewer
	case relUnset:
		return reasonOwnerUnset
	case relBroken:
		return reasonOwnerBroken
	case relOther:
		return reasonOwnerOther
	}
	return reasonOwnerUnsure
}

// wait is how long one of this relation has to wait before it can become the holder,
// where quiet is what is left of the time that the holder must have been silent. It
// is nil if waiting does not help.
func (r relation) wait(quiet time.Duration) *time.Duration {
	switch r {
	case relUnset, relBroken: // nobody could be at work
		quiet = 0
	case relOther:
	default:
		return nil
	}
	return &quiet
}

// refuseClaim says why the trash does not get another holder, or "". seen is what the
// one who asks has been shown.
func (h holder) refuseClaim(asking ownerID, seen string, quiet time.Duration) reason {
	r := h.relationTo(asking)
	wait := r.wait(quiet)
	switch {
	case seen != h.seen:
		return reasonOwnerChanged
	case wait == nil:
		return r.refusal()
	case *wait > 0:
		return reasonOwnerActive
	}
	return ""
}
