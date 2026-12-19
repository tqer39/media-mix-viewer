package fsid

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestStuckProbeCannotBlockOthersOrAccumulate(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	blocked := func(context.Context, func(int)) (int, error) { <-release; return 0, nil }
	if _, err := Bounded(t.Context(), "stuck", 10*time.Millisecond, nil, blocked); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	healthy := func(context.Context, func(int)) (int, error) { return 1, nil }
	if _, err := Bounded(t.Context(), "stuck", time.Second, nil, healthy); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if n, err := Bounded(t.Context(), "healthy", time.Second, nil, healthy); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}
