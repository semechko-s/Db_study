// Package webui embeds only the public browser files.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed frontend/index.html frontend/app.js frontend/style.css
var assets embed.FS

func Frontend() http.Handler {
	files, err := fs.Sub(assets, "frontend")
	if err != nil {
		panic(err)
	}
	return http.FileServer(http.FS(files))
}
