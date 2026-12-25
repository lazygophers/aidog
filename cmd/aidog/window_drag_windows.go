//go:build windows && (amd64 || arm64)

package main

import (
	"log/slog"

	"github.com/egoist/mygo"

	"github.com/lazygophers/aidog/internal/desktop/native"
)

// hookDrag highlights files dragged over the page as the Tauri app did. The child windows of the
// web view exist once a page loaded; the drop then comes from here too, not from OnFileDrop.
func (s *shell) hookDrag(w *mygo.Window) {
	w.Page().OnDOMReady(func() {
		mygo.RunOnMain(func() {
			hooked := native.HookWindowDrag(w.NativeHandle(), native.ControllerOf(w), func(d native.Drag) {
				name, payload := d.Event()
				s.event(name, payload)
			})
			if !hooked {
				slog.Warn("dragged files are not highlighted: web view not hooked")
			}
		})
	})
}
