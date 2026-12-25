package main

import (
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

// Every document of the window carries the policy of the frozen tauri.conf.json, with Tauri's own
// sources replaced: asset: and http://ipc.localhost by aidog-asset:, and ipc: by nothing, because
// the MyGo bridge posts to the page's own origin.
func TestWindowPagesCarryContentSecurityPolicy(t *testing.T) {
	const want = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' aidog-asset: http://aidog-asset.localhost data: blob:; " +
		"font-src 'self' data:; connect-src 'self' http: https: ws: wss:"
	h := pageHandler(fstest.MapFS{"ui/index.html": {Data: []byte("<p>")}, "index.html": {Data: []byte("<p>")}, "ui/popover.html": {Data: []byte("<p>")}})
	for _, p := range []string{"/ui/", "/ui/popover.html", "/ui/settings/api"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "mygo://localhost"+p, nil))
		if got := w.Header().Get("Content-Security-Policy"); got != want {
			t.Errorf("%s (%d): policy %q", p, w.Code, got)
		}
	}
}

// The opener scope of the frozen app: opener:default plus x-apple.systempreferences:*, and no
// open_path permission.
func TestOpenerScope(t *testing.T) {
	for _, u := range []string{"https://github.com/a/b?c=1", "http://127.0.0.1/x", "mailto:a@b.c", "tel:1", "x-apple.systempreferences:com.apple.preference.notifications"} {
		if !urlAllowed(u) {
			t.Errorf("%q refused", u)
		}
	}
	for _, u := range []string{"file:///etc/passwd", "/Applications/Calculator.app", "javascript:alert(1)", "HTTPS://x", "https:x", "ssh://h", " https://x", ""} {
		if urlAllowed(u) {
			t.Errorf("%q allowed", u)
		}
	}
	if t.Failed() {
		return // the calls below would reach the system
	}
	s := &shell{}
	if err := s.OpenURL("file:///tmp"); err == nil || err.Error() != "Not allowed to open url file:///tmp" {
		t.Errorf("OpenURL: %v", err)
	}
	if err := s.OpenPath("/tmp"); err == nil {
		t.Error("OpenPath allowed")
	}
}
