// Package server provides the HTTP interface: the API and the embedded UI.
package server

import (
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// New returns the handler for all requests. ui holds the built web app.
func New(ui fs.FS) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/", http.NotFound)
	mux.Handle("/", uiHandler(ui))
	return mux
}

// uiHandler serves built files. Any other path is a route inside the app, so
// it gets index.html.
func uiHandler(ui fs.FS) http.Handler {
	files := http.FileServerFS(ui)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if info, err := fs.Stat(ui, name); err == nil && !info.IsDir() && name != "index.html" {
			if strings.HasPrefix(name, "assets/") {
				// Vite puts a content hash in these names.
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			files.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(name, "assets/") {
			// A missing script must not be answered with a page.
			http.NotFound(w, r)
			return
		}
		index, err := fs.ReadFile(ui, "index.html")
		if errors.Is(err, fs.ErrNotExist) {
			http.Error(w, "The UI has not been built. Run: make build", http.StatusServiceUnavailable)
			return
		}
		if err != nil {
			http.Error(w, "cannot read the UI", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(index)
	})
}
