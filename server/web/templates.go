package web

// Templates and static assets are embedded so an instance is still one file.
// Page templates are split by surface under templates/; shared chrome and the
// diff component live in layout.html.

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static/*
var staticFS embed.FS

// Static serves the embedded stylesheet, favicon, and small scripts. Assets are
// compiled into the binary, so there is no directory to deploy beside it.
func Static() http.Handler {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err)
	}
	return http.StripPrefix("/static/", http.FileServerFS(sub))
}
