package mover

import (
	"sync"
	"time"
)

// contactGap is the longest pause between two requests that still counts as being
// in touch. The viewer asks every minute.
const contactGap = 2 * time.Minute

// contact adds up how long the viewer has been in touch. A later version waits by
// this clock too, so it must never run ahead of the truth: what is unclear is left out.
type contact struct {
	mu    sync.Mutex
	total time.Duration
	last  time.Time // with the monotonic reading, which a changed clock leaves alone
}

func (c *contact) heard(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if gap := now.Sub(c.last); !c.last.IsZero() && gap > 0 && gap <= contactGap {
		c.total += gap
	}
	c.last = now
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
