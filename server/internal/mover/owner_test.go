package mover

import (
	"strings"
	"testing"
	"time"
)

// The names OwnA1 to OwnA18 are those of the conditions for the owner of the trash.
// docs/mover.md lists them.

var (
	theOwner = ownerID{"1001", "1700000000.5"} // the database of these tests
	aCopy    = ownerID{"1002", "1700009999.7"}
)

const (
	brokenOwner = `{"v":1,"file":"10`
	newerOwner  = `{"v":2,"file":"1001","born":"1700000000.5","since":{"at":0,"elapsed":0},"more":[1]}`
)

func ownedBy(id ownerID) []byte { return encode(savedOwner{ownerVersion, id, stamp{5, 6}}) }

func TestOwnA1Relations(t *testing.T) {
	undated := ownerID{File: theOwner.File}
	for _, c := range []struct {
		name   string
		h      holder
		asking ownerID
		want   relation
		why    reason
		claim  reason // of one who has seen it, when the owner has been silent for long
		early  reason // and when it has not
	}{
		{"not read", holder{}, theOwner, relUnknown, reasonOwnerUnsure, reasonOwnerUnsure, reasonOwnerUnsure},
		{"newer", decodeOwner([]byte(newerOwner)), theOwner, relNewer, reasonOwnerNewer, reasonOwnerNewer, reasonOwnerNewer},
		{"newer, no date", decodeOwner([]byte(newerOwner)), undated, relNewer, reasonOwnerNewer, reasonOwnerNewer, reasonOwnerNewer},
		{"none, no date", noHolder, undated, relUnsure, reasonOwnerUnsure, reasonOwnerUnsure, reasonOwnerUnsure},
		{"broken, no date", unreadableHolder, undated, relUnsure, reasonOwnerUnsure, reasonOwnerUnsure, reasonOwnerUnsure},
		{"dated file, no date", decodeOwner(ownedBy(theOwner)), undated, relUnsure, reasonOwnerUnsure, reasonOwnerUnsure, reasonOwnerUnsure},
		{"no date on both sides", decodeOwner(ownedBy(undated)), undated, relUnsure, reasonOwnerUnsure, reasonOwnerUnsure, reasonOwnerUnsure},
		{"none", noHolder, theOwner, relUnset, reasonOwnerUnset, "", ""},
		{"cannot be read", unreadableHolder, theOwner, relBroken, reasonOwnerBroken, "", ""},
		{"undated file", decodeOwner(ownedBy(undated)), theOwner, relBroken, reasonOwnerBroken, "", ""},
		{"own", decodeOwner(ownedBy(theOwner)), theOwner, relOwn, "", "", ""},
		{"number used again", decodeOwner(ownedBy(theOwner)), ownerID{theOwner.File, aCopy.Born}, relOther, reasonOwnerOther, "", reasonOwnerActive},
		{"copy", decodeOwner(ownedBy(theOwner)), aCopy, relOther, reasonOwnerOther, "", reasonOwnerActive},
	} {
		got := c.h.relationTo(c.asking)
		if got != c.want || got.refusal() != c.why {
			t.Errorf("%s: %s %q", c.name, got, got.refusal())
		}
		if why := c.h.refuseClaim(c.asking, c.h.seen, 0); why != c.claim {
			t.Errorf("%s: claimed late: %q", c.name, why)
		}
		if why := c.h.refuseClaim(c.asking, c.h.seen, time.Second); why != c.early {
			t.Errorf("%s: claimed early: %q", c.name, why)
		}
		if why := c.h.refuseClaim(c.asking, c.h.seen+"x", 0); why != reasonOwnerChanged {
			t.Errorf("%s: claimed unseen: %q", c.name, why)
		}
		wait := got.wait(time.Second)
		if can := c.claim == "" && c.want != relOwn; (wait != nil) != can {
			t.Errorf("%s: wait %v", c.name, wait)
		}
	}
	// Unsure is for Linux alone, where a copy always gets a new date.
	if got := decodeOwner(ownedBy(theOwner)).relationTo(ownerID{"7", theOwner.Born}); got != relUnsure && got != relOther {
		t.Error("the date of another file:", got)
	}
}

func TestOwnA1File(t *testing.T) {
	good := string(ownedBy(theOwner))
	if h := decodeOwner([]byte(good)); h.state != holdSet || h.id != theOwner || h.since != (stamp{5, 6}) {
		t.Fatalf("%+v", h)
	}
	seen := map[string]string{noHolder.seen: "none", unreadableHolder.seen: "unreadable", decodeOwner([]byte(good)).seen: "good"}
	for name, raw := range map[string]string{
		"empty": "", "cut": brokenOwner, "two": good + good, "text": "owner", "list": "[]", "null": "null",
		"earlier":       strings.Replace(good, `"v":1`, `"v":0`, 1),
		"no version":    strings.Replace(good, `"v":1,`, ``, 1),
		"unknown field": strings.Replace(good, `"v":1`, `"v":1,"x":1`, 1),
		"no number":     strings.Replace(good, `"1001"`, `""`, 1),
		"long number":   strings.Replace(good, `1001`, strings.Repeat("1", 65), 1),
		"no date":       strings.Replace(good, theOwner.Born, ``, 1),
		"negative":      strings.Replace(good, `"elapsed":6`, `"elapsed":-6`, 1),
	} {
		h := decodeOwner([]byte(raw))
		if h.state != holdBroken {
			t.Errorf("%s: %+v", name, h)
		}
		if before, ok := seen[h.seen]; ok {
			t.Errorf("%s looks like %s", name, before)
		}
		seen[h.seen] = name
		if strings.Contains(h.seen, theOwner.File+`"`) {
			t.Errorf("%s: seen tells the number", name)
		}
	}
	if h := decodeOwner([]byte(newerOwner)); h.state != holdNewer {
		t.Errorf("%+v", h)
	}
}

// Two minutes since the last greeting, and since the mover became ready.
func TestOwnA6Quiet(t *testing.T) {
	if ownerQuiet != 2*time.Minute { // the rest goes by the variable
		t.Fatalf("an owner that greets every minute can be replaced after %s", ownerQuiet)
	}
	h, start := decodeOwner(ownedBy(theOwner)), time.Now()
	var c contact
	at := func(d time.Duration, want reason) {
		t.Helper()
		quiet, _ := c.quiet(start.Add(d))
		if got := h.refuseClaim(aCopy, h.seen, quiet); got != want {
			t.Errorf("after %s: %q, want %q", d, got, want)
		}
		for name, h := range map[string]holder{"none": noHolder, "broken": unreadableHolder} {
			if got := h.refuseClaim(aCopy, h.seen, quiet); got != "" {
				t.Errorf("%s has to wait: %q", name, got)
			}
		}
	}
	c.watch(start)
	at(0, reasonOwnerActive)
	at(ownerQuiet-time.Second, reasonOwnerActive)
	at(ownerQuiet, "")
	at(ownerQuiet+time.Second, "")

	const later = 10 * time.Minute
	for _, counts := range []bool{true, false} {
		c.watch(start)
		c.heard(start.Add(later), counts)
		at(later+ownerQuiet-time.Second, reasonOwnerActive)
		at(later+ownerQuiet, "")
	}
	c.watch(start.Add(2 * later)) // ready again: the silence before says nothing
	at(2*later+ownerQuiet-time.Second, reasonOwnerActive)
	at(2*later+ownerQuiet, "")
	if _, ago := c.quiet(start.Add(3 * later)); ago != nil {
		t.Error("heard of before it was ready:", *ago)
	}
	c.changed(start.Add(3 * later)) // the new owner is as safe as the one before
	at(3*later+ownerQuiet-time.Second, reasonOwnerActive)
	at(3*later+ownerQuiet, "")
}

func TestOwnA9Time(t *testing.T) {
	var c contact
	at := time.Now()
	hear := func(d time.Duration, counts bool, want int64) {
		t.Helper()
		at = at.Add(d)
		if c.heard(at, counts); c.elapsed() != want {
			t.Fatal(c.elapsed(), want)
		}
	}
	hear(0, false, 0)
	hear(time.Minute, false, 0)
	hear(time.Minute, true, 0) // the first that counts
	hear(time.Minute, true, 60)
	hear(time.Minute, false, 60)
	hear(time.Minute, true, 60) // what lies around one that does not count is unclear
	hear(time.Minute, true, 120)
	c.changed(at.Add(30 * time.Second))
	hear(time.Minute, true, 120)
	hear(time.Minute, true, 180)
	c.watch(at)
	hear(time.Minute, true, 180)
}
