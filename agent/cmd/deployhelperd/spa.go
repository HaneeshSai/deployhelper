package main

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
)

// spaHandler serves the console's built files. The console is a single-page
// app, so a page like /apps or /databases isn't a file: refreshing it, or
// opening a link to it, must return index.html and let the app draw the page.
// A missing file that looks like an asset (it has an extension) is still a
// real 404, so a broken script path is obvious instead of returning HTML.
func spaHandler(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			files.ServeHTTP(w, r)
			return
		}
		clean := path.Clean("/" + r.URL.Path) // resolves any ../ before touching the disk
		if clean == "/" {
			files.ServeHTTP(w, r)
			return
		}
		full := filepath.Join(dir, filepath.FromSlash(clean))
		if fi, err := os.Stat(full); err == nil && !fi.IsDir() {
			files.ServeHTTP(w, r)
			return
		}
		if path.Ext(clean) != "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, filepath.Join(dir, "index.html"))
	})
}
