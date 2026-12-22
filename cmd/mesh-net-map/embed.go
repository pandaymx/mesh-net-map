package main

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var embeddedDist embed.FS

func getStaticFS() fs.FS {
	sub, err := fs.Sub(embeddedDist, "dist")
	if err != nil {
		return nil
	}
	return sub
}
