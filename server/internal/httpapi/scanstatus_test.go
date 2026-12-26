package httpapi

import (
	"errors"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

func TestScanStateLifecycle(t *testing.T) {
	t.Parallel()
	var s scanState
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	if st := s.snapshot(t0); st.Running || st.StartedAt != nil || st.DurationMs != nil {
		t.Fatalf("before any scan: %+v", st)
	}
	if !s.begin(t0) || s.begin(t0) {
		t.Fatal("only one scan may run at a time")
	}
	s.progress(library.ScanResult{Added: 3, Failed: 1})
	st := s.snapshot(t0.Add(5 * time.Second))
	if !st.Running || st.Seen != 4 || st.FinishedAt != nil || *st.DurationMs != 5000 {
		t.Fatalf("running: %+v", st)
	}
	s.end(t0.Add(9*time.Second), library.ScanResult{Added: 5}, errors.New("boom"))
	st = s.snapshot(t0.Add(time.Hour))
	if st.Running || st.Seen != 5 || *st.DurationMs != 9000 || *st.FinishedAt != "2026-01-01T00:00:09Z" || *st.Error != "boom" {
		t.Fatalf("finished: %+v", st)
	}
	if !s.begin(t0.Add(time.Hour)) {
		t.Fatal("a new scan may start after the last one ended")
	}
}
