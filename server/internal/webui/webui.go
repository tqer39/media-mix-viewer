// Package webui embeds the built browser UI (web/dist, copied into ./dist at build
// time). When the UI has not been built, only a placeholder is embedded and the
// server answers with a short notice instead.
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// FS returns the embedded UI files rooted at dist/.
func FS() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
