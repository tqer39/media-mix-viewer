package mover

import (
	"path"
	"strings"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

// validPath accepts only what a scan of the library would have found under this ID.
// Names are bytes: they need not be UTF-8.
func validPath(rel, id string) bool {
	if rel == "" || len(rel) > 4096 || strings.IndexByte(rel, 0) >= 0 || !strings.EqualFold(path.Ext(rel), ".cbz") {
		return false
	}
	for part := range strings.SplitSeq(rel, "/") {
		if part == "" || part[0] == '.' { // also "..", our own folder and the tag of a place
			return false
		}
	}
	return library.ID("book", library.RootLibrary, rel) == id
}
