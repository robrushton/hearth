package main

import (
	"embed"
	"io/fs"
)

// The built web app, copied into webdist/ by build.ps1 so the release program
// is a single file. Development builds hold only a placeholder page and serve
// ../web/dist from disk instead (HEARTH_DEV=1 or WEB_DIR).
//
//go:embed all:webdist
var webEmbed embed.FS

func embeddedWeb() fs.FS {
	sub, err := fs.Sub(webEmbed, "webdist")
	if err != nil {
		panic(err)
	}
	return sub
}
