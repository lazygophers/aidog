package mgmt

import (
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// ui hands a /ui/ request to the UI handler with the prefix removed.
func (s *Server) ui(_ http.ResponseWriter, r *http.Request) response {
	sub := r.Clone(r.Context())
	sub.URL.Path = strings.TrimPrefix(r.URL.Path, "/ui")
	sub.URL.RawPath = strings.TrimPrefix(r.URL.RawPath, "/ui")
	// The UI handler writes itself; the status only matters for api_call_log, which skips /ui.
	return response{status: 200, stream: func(w http.ResponseWriter) { s.UI.ServeHTTP(w, sub) }}
}

// mimeTypes follows Rust's mime_guess for the files a web build has.
var mimeTypes = map[string]string{
	"css": "text/css", "html": "text/html", "htm": "text/html", "js": "text/javascript", "mjs": "text/javascript",
	"json": "application/json", "map": "application/json", "svg": "image/svg+xml", "png": "image/png",
	"jpg": "image/jpeg", "jpeg": "image/jpeg", "gif": "image/gif", "webp": "image/webp", "ico": "image/x-icon",
	"woff": "font/woff", "woff2": "font/woff2", "ttf": "font/ttf", "otf": "font/otf", "wasm": "application/wasm",
	"txt": "text/plain", "xml": "text/xml", "webmanifest": "application/manifest+json", "pdf": "application/pdf",
}

// DirUI serves the web UI from a directory, falling back to index.html (tower-http ServeDir + ServeFile).
func DirUI(dir string) http.Handler {
	serve := func(w http.ResponseWriter, r *http.Request, file string) bool {
		f, err := os.Open(file)
		if err != nil {
			return false
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || info.IsDir() {
			return false
		}
		t := mimeTypes[strings.ToLower(strings.TrimPrefix(filepath.Ext(file), "."))]
		if t == "" {
			t = "application/octet-stream"
		}
		w.Header().Set("content-type", t)
		http.ServeContent(w, r, "", info.ModTime(), f)
		return true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("allow", "GET,HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !slices.Contains(strings.Split(r.URL.Path, "/"), "..") {
			file := filepath.Join(dir, filepath.FromSlash(path.Clean("/"+r.URL.Path)))
			if info, err := os.Stat(file); err == nil && info.IsDir() {
				if !strings.HasSuffix(r.URL.Path, "/") {
					loc := (&url.URL{Path: r.URL.Path + "/", RawQuery: r.URL.RawQuery}).String()
					w.Header().Set("location", loc)
					w.WriteHeader(http.StatusTemporaryRedirect)
					return
				}
				file = filepath.Join(file, "index.html")
			}
			if serve(w, r, file) {
				return
			}
		}
		if !serve(w, r, filepath.Join(dir, "index.html")) {
			w.WriteHeader(http.StatusNotFound)
		}
	})
}
