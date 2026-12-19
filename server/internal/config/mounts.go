package config

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
)

var ErrOverlap = errors.New("mounts overlap or contain an unresolved link")

// ValidateMounts probes in parallel. An inaccessible share cannot prevent
// independent local directories from being checked and used.
func ValidateMounts(ctx context.Context, mounts []Mount) map[string]error {
	type result struct {
		id, path string
		err      error
	}
	results := make(chan result, len(mounts))
	for _, m := range mounts {
		go func() {
			path, err := fsid.Bounded(ctx, "resolve:"+m.Path, 2*time.Second, nil, func(context.Context, func(struct{})) (string, error) {
				abs, err := filepath.Abs(m.Path)
				if err != nil {
					return "", err
				}
				return resolveMount(abs)
			})
			results <- result{m.ID, path, err}
		}()
	}
	issues := map[string]error{}
	paths := map[string]string{}
	for range mounts {
		r := <-results
		if r.err != nil {
			issues[r.id] = r.err
			continue
		}
		for id, p := range paths {
			if overlaps(p, r.path) {
				issues[r.id] = ErrOverlap
				issues[id] = ErrOverlap
			}
		}
		paths[r.id] = r.path
	}
	return issues
}
