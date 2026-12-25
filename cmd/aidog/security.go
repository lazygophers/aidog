package main

import (
	"io/fs"
	"net/http"
	"slices"
	"strings"

	"github.com/egoist/mygo"
)

// contentSecurityPolicy is app.security.csp of the frozen tauri.conf.json with Tauri's own sources
// replaced: convertFileSrc gives aidog-asset: URLs, and the MyGo bridge posts to the page's own
// origin ('self'). It is for the desktop window only; /ui/ in a browser has none, as in Rust.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' aidog-asset: http://aidog-asset.localhost data: blob:; " +
	"font-src 'self' data:; connect-src 'self' http: https: ws: wss:"

// pageHandler serves the window's frontend with the policy. It replaces MyGo's own handler of the
// mygo scheme, which sends no headers of the app's.
func pageHandler(web fs.FS) http.Handler {
	files := mygo.FileServer(web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		files.ServeHTTP(w, r)
	})
}

// openerSchemes is the URL scope of the frozen capabilities/default.json: opener:default and
// x-apple.systempreferences:*.
var openerSchemes = []string{"mailto:", "tel:", "http://", "https://", "x-apple.systempreferences:"}

func urlAllowed(u string) bool {
	return slices.ContainsFunc(openerSchemes, func(p string) bool { return strings.HasPrefix(u, p) })
}
