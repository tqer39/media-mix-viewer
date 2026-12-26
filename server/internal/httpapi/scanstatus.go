package httpapi

import (
	"sync"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

// ScanStatus is the JSON shape of GET /api/v1/scan (see api/openapi.yaml).
type ScanStatus struct {
	Admin      bool    `json:"admin"`
	CanScan    bool    `json:"canScan"`
	Running    bool    `json:"running"`
	StartedAt  *string `json:"startedAt"`
	FinishedAt *string `json:"finishedAt"`
	DurationMs *int64  `json:"durationMs"`
	// ScanCounts include hidden books; nil leaves them out of the answer.
	*ScanCounts
	Error *string `json:"error"`
	// CanDelete tells administrators that a mover is connected.
	CanDelete bool `json:"canDelete,omitempty"`
	// PageEditIssues is for administrators only.
	PageEditIssues []library.UnfinishedEdit `json:"pageEditIssues,omitempty"`
}

// ScanCounts are the numbers of archives a scan looked at.
type ScanCounts struct {
	Seen      int `json:"seen"`
	Added     int `json:"added"`
	Updated   int `json:"updated"`
	Unchanged int `json:"unchanged"`
	Removed   int `json:"removed"`
	Failed    int `json:"failed"`
}

// scanState tracks the current or last scan.
type scanState struct {
	mu         sync.Mutex
	publishing int
	running    bool
	started    time.Time
	finished   time.Time
	res        library.ScanResult
	err        error
}

func (s *scanState) begin(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running || s.publishing > 0 {
		return false
	}
	s.running, s.started, s.finished, s.res, s.err = true, now, time.Time{}, library.ScanResult{}, nil
	return true
}

// Reserve against scans without holding the status lock during file I/O.
func (s *scanState) reservePublish() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return false
	}
	s.publishing++
	return true
}
func (s *scanState) releasePublish() {
	s.mu.Lock()
	s.publishing--
	s.mu.Unlock()
}

func (s *scanState) isRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

func (s *scanState) progress(res library.ScanResult) {
	s.mu.Lock()
	s.res = res
	s.mu.Unlock()
}

func (s *scanState) end(now time.Time, res library.ScanResult, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running, s.finished, s.res, s.err = false, now, res, err
}

func (s *scanState) snapshot(now time.Time) ScanStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := ScanStatus{
		Running: s.running,
		ScanCounts: &ScanCounts{
			Seen: s.res.Seen(), Added: s.res.Added, Updated: s.res.Updated,
			Unchanged: s.res.Unchanged, Removed: s.res.Removed, Failed: s.res.Failed,
		},
	}
	if s.started.IsZero() {
		return st
	}
	ts := func(t time.Time) *string { v := t.UTC().Format(time.RFC3339); return &v }
	st.StartedAt = ts(s.started)
	end := now
	if !s.running {
		st.FinishedAt = ts(s.finished)
		end = s.finished
	}
	d := end.Sub(s.started).Milliseconds()
	st.DurationMs = &d
	if s.err != nil {
		msg := s.err.Error()
		st.Error = &msg
	}
	return st
}
