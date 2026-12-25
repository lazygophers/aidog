//go:build embedui

package main

import (
	"embed"
	"io/fs"
)

// cmd/aidog/bundle.sh copies the built frontend (dist) here before building with -tags embedui.
//
//go:embed all:dist
var dist embed.FS

func frontend(string) (fs.FS, error) { return fs.Sub(dist, "dist") }
