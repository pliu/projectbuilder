// Package server provides the HTTP interface: the API and the embedded UI.
package server

import (
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/pliu/projectbuilder/internal/control"
)

// Deps is what the server works with.
type Deps struct {
	Control *control.Service
	UI      fs.FS // the built web app
	Log     *slog.Logger
	Port    int             // that the server listens on
	Done    <-chan struct{} // closed when the server shuts down, which ends event streams
}

// New returns the handler for all requests.
func New(d Deps) http.Handler {
	mux := http.NewServeMux()
	(&api{d}).routes(mux)
	mux.Handle("/", uiHandler(d.UI))
	return guard(strconv.Itoa(d.Port), mux)
}

// contentPolicy keeps the page from loading anything from elsewhere, whatever is in
// the documents that agents write. Mermaid allows images in diagrams, and only this
// policy stops remote ones. Diagrams have inline styles.
const contentPolicy = "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; " +
	"object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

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
		isAsset := strings.HasPrefix(name, "assets/")
		if info, err := fs.Stat(ui, name); err == nil && !info.IsDir() && name != "index.html" {
			if isAsset {
				// Vite puts a content hash in these names.
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			files.ServeHTTP(w, r)
			return
		}
		if isAsset {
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
		w.Header().Set("Content-Security-Policy", contentPolicy)
		w.Write(index)
	})
}
