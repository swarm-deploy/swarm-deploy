package ui

import (
	"embed"
	"io/fs"
)

// Vite can emit chunks whose names start with an underscore.
//
//go:embed all:dist
var embeddedFiles embed.FS

var FS fs.FS

func init() {
	dist, err := fs.Sub(embeddedFiles, "dist")
	if err != nil {
		panic(err)
	}

	FS = dist
}
