package main

import (
	"fmt"
	"sync"

	"github.com/egoist/mygo"

	"github.com/lazygophers/aidog/internal/desktop"
)

// shell implements desktop.Shell with MyGo.
var _ desktop.Shell = (*shell)(nil)

func filters(in []desktop.Filter) []mygo.FileFilter {
	var out []mygo.FileFilter
	for _, f := range in {
		out = append(out, mygo.FileFilter{Name: f.Name, Extensions: f.Extensions})
	}
	return out
}

func (s *shell) parent() *mygo.Window {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.main
}

func (s *shell) OpenDialog(d desktop.FileDialog) ([]string, error) {
	return mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: s.parent(), Title: d.Title, DefaultPath: d.DefaultPath,
		Directory: d.Directory, Multiple: d.Multiple, Filters: filters(d.Filters)})
}

func (s *shell) SaveDialog(d desktop.FileDialog) (string, error) {
	return mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: s.parent(), Title: d.Title, DefaultPath: d.DefaultPath, Filters: filters(d.Filters)})
}

func (s *shell) ReadClipboard() string   { return mygo.Clipboard.ReadText() }
func (s *shell) WriteClipboard(v string) { mygo.Clipboard.WriteText(v) }
func (s *shell) OpenURL(u string) error {
	if !urlAllowed(u) {
		return fmt.Errorf("Not allowed to open url %s", u)
	}
	return mygo.Shell.OpenExternal(u)
}

// OpenPath always refuses: the frozen app granted no open_path permission.
func (s *shell) OpenPath(p string) error { return fmt.Errorf("Not allowed to open path %s", p) }
func (s *shell) Reveal(p string) error   { return mygo.Shell.RevealItem(p) }
func (s *shell) Relaunch()               { mygo.App.Relaunch() }
func (s *shell) Quit()                   { mygo.App.Quit() }

// notifications keeps the shown ones: a click on any of them opens the window.
var notifications sync.Mutex

func (s *shell) Notify(title, body string) bool {
	notifications.Lock()
	defer notifications.Unlock()
	if err := mygo.NewNotification(mygo.NotificationOptions{Title: title, Body: body}).Show(); err != nil {
		s.warn("notification not shown", err)
		return false
	}
	return true
}

type window struct {
	w       *mygo.Window
	destroy func()
}

func (w window) Position() (int, int) { return w.w.Position() }
func (w window) Size() (int, int)     { return w.w.Size() }
func (w window) SetSize(a, b int)     { w.w.SetSize(a, b) }
func (w window) SetPosition(a, b int) { w.w.SetPosition(a, b) }
func (w window) Destroy()             { w.destroy() }

func (s *shell) GuardClose(enabled bool) { s.guard.Enable(enabled) }

// Window resolves the "main" or "popover" label a page passes.
func (s *shell) Window(label string) (desktop.Window, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.main
	if label == "popover" {
		w = s.popover
	}
	if w == nil {
		return nil, false
	}
	return window{w, w.Destroy}, true
}
