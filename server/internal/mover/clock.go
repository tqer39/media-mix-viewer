package mover

import (
	"sync"
	"time"
)

// contactGap is the longest pause between two greetings of the owner that still
// counts as being in touch. The viewer greets every minute.
const contactGap = 2 * time.Minute

// ownerQuiet is how long the owner must have been silent before another database can
// take its place. A greeting may get lost without making it look gone.
var ownerQuiet = 2 * time.Minute

// contact adds up how long the owner has been in touch. A later version waits by
// this clock too, so it must never run ahead of the truth: what is unclear is left out.
//
// Apart from that it knows when the owner was last heard of at all, which tells
// whether it is at work. All times have the monotonic reading, which a changed clock
// leaves alone.
type contact struct {
	mu      sync.Mutex
	total   time.Duration
	last    time.Time // the last greeting that counted
	heardOf time.Time // the last greeting of any kind
	watched time.Time // since when a greeting of this owner would have been noticed
}

// heard is for a greeting of the owner, and of nobody else. counts is false for an
// owner that finds its own folders in the hands of another database.
func (c *contact) heard(now time.Time, counts bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.heardOf = now
	if !counts {
		c.last = time.Time{}
		return
	}
	if gap := now.Sub(c.last); !c.last.IsZero() && gap > 0 && gap <= contactGap {
		c.total += gap
	}
	c.last = now
}

// watch begins anew: nothing is known about the owner before now.
func (c *contact) watch(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last, c.heardOf, c.watched = time.Time{}, time.Time{}, now
}

// changed is for a new owner, which has just been heard of.
func (c *contact) changed(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last, c.heardOf, c.watched = time.Time{}, now, now
}

// quiet is what is left of ownerQuiet. ago is how long ago the owner was heard of, or
// nil if it was not since watch.
func (c *contact) quiet(now time.Time) (left time.Duration, ago *time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	left = ownerQuiet - now.Sub(c.watched)
	if !c.heardOf.IsZero() {
		d := max(now.Sub(c.heardOf), 0)
		left, ago = max(left, ownerQuiet-d), &d
	}
	return max(left, 0), ago
}

func (c *contact) elapsed() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return int64(c.total / time.Second)
}

// resume starts from a saved total, or keeps a larger one of this run.
func (c *contact) resume(seconds int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.total = max(c.total, time.Duration(seconds)*time.Second)
	c.last = time.Time{}
}
