package web

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed static
var staticFS embed.FS

// Assets serves the embedded web assets under /assets/ for both UIs.
func Assets() http.Handler {
	assets, _ := fs.Sub(staticFS, "static")
	return http.StripPrefix("/assets/", http.FileServerFS(assets))
}
