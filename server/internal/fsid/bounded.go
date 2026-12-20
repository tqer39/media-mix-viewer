package fsid

import (
	"context"
	"sync"
	"time"
)

var active sync.Map

// TryReserve shares a worker slot with Bounded. The caller must release
// the slot only when its filesystem operations have finished.
func TryReserve(key string) (release func(), ok bool) {
	if _, busy := active.LoadOrStore(key, true); busy {
		return nil, false
	}
	return func() { active.Delete(key) }, true
}

// Bounded limits waiting on non-cancellable filesystem calls. A stuck system
// call retains its slot until it returns, so retries cannot leak more workers.
// Progress is delivered only by the waiting caller, never after timeout.
func Bounded[T, P any](ctx context.Context, key string, idle time.Duration, progress func(P), work func(context.Context, func(P)) (T, error)) (T, error) {
	var zero T
	release, ok := TryReserve(key)
	if !ok {
		return zero, context.DeadlineExceeded
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	updates := make(chan P, 1)
	go func() {
		value, err := work(ctx, func(p P) {
			select {
			case updates <- p:
			default:
			}
		})
		release()
		done <- result{value, err}
	}()
	timer := time.NewTimer(idle)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-timer.C:
			return zero, context.DeadlineExceeded
		case p := <-updates:
			timer.Reset(idle)
			if progress != nil {
				progress(p)
			}
		case r := <-done:
			return r.value, r.err
		}
	}
}
