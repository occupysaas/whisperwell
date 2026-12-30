// Package web embeds the built web app. Run `npm run build` in this directory
// to fill dist/; without it the server starts but has no pages to serve.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the built web app, with index.html at its root.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // dist is a literal directory of the embed
	}
	return sub
}
