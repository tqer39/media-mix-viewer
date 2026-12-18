// Package webui embeds the built browser UI (web/dist, copied into ./ui at build
// time). When the UI has not been built, only a placeholder is embedded and the
// server answers with a short notice instead.
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:ui
var dist embed.FS

// FS returns the embedded UI files rooted at ui/.
func FS() fs.FS {
	sub, err := fs.Sub(dist, "ui")
	if err != nil {
		panic(err)
	}
	return sub
}
