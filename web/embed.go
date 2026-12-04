// Package web embeds the PWA shell into the Copyquay binary.
package web

import (
	"embed"
	"net/http"
	"strings"
)

//go:embed *.html *.css *.js *.webmanifest fonts/*.woff2 fonts/*.txt icons/*
var shell embed.FS

func Handler() http.Handler {
	files := http.FileServerFS(shell)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			name := strings.TrimPrefix(r.URL.Path, "/")
			info, err := shell.Open(name)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			stat, err := info.Stat()
			_ = info.Close()
			if err != nil || stat.IsDir() {
				http.NotFound(w, r)
				return
			}
		}
		if r.URL.Path == "/manifest.webmanifest" {
			w.Header().Set("Content-Type", "application/manifest+json")
		}
		files.ServeHTTP(w, r)
	})
}
