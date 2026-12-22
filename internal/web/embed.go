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

// AppIcon returns the PNG used by the native desktop window.
func AppIcon() []byte {
	icon, _ := staticFS.ReadFile("static/icon-512.png")
	return icon
}
