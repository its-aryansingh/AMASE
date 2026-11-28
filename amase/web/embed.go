package web

import (
	"embed"
	"io/fs"
)

// Content embeds the Vite build output for the single-binary server.
//
//go:embed all:dist
var Content embed.FS

func Dist() (fs.FS, error) {
	return fs.Sub(Content, "dist")
}
