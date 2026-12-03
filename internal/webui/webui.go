package webui

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed static/index.html static/assets/*
var staticFS embed.FS

const indexCSP = "default-src 'self'; img-src 'self' blob: data:; media-src 'self' blob:; style-src 'self'; script-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'none'"

// IndexHandler serves the embedded single-page Web UI shell at GET /.
func IndexHandler() http.Handler {
	indexHTML, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		panic("webui: missing embedded static/index.html: " + err.Error())
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", indexCSP)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(indexHTML)
	})
}

// AssetsHandler serves static CSS and ES module assets from the embedded filesystem.
func AssetsHandler() http.Handler {
	sub, err := fs.Sub(staticFS, "static/assets")
	if err != nil {
		panic("webui: missing embedded static/assets: " + err.Error())
	}
	fileServer := http.FileServerFS(sub)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-cache")
		fileServer.ServeHTTP(w, r)
	})
}
