// Package web embeds the built UI.
package web

import (
	"embed"
	"io/fs"
)

// The directory always contains .gitkeep, so this compiles before the UI has
// been built.
//
//go:embed all:dist
var dist embed.FS

// Files returns the built UI with index.html at its root.
func Files() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // impossible: the path is constant and valid
	}
	return sub
}
