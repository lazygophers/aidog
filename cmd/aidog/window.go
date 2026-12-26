package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/desktop"
	"github.com/lazygophers/aidog/internal/desktop/native"
)

type shell struct {
	backend  *desktop.Backend
	quitting atomic.Bool
	inbox    desktop.Inbox
	guard    desktop.CloseGuard

	mu            sync.Mutex
	main, popover *mygo.Window
	popoverClosed time.Time
	pending       *time.Timer // the debounced tray redraw
	opening       sync.Mutex  // one main window; held across NewWindow, so never taken on the main thread
}

func (s *shell) warn(what string, err error) { slog.Warn(what, "error", err) }

func (s *shell) exists() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.main != nil
}

// event gets every backend event: it goes to the pages, and some are for the shell itself.
func (s *shell) event(name, payload string) {
	if err := toPage.Broadcast(backendEvent{name, payload}); err != nil {
		slog.Debug("event not delivered", "event", name, "error", err)
	}
	switch name {
	case "tray-refresh":
		s.refresh()
	case "aidog-ui-ready":
		s.inbox.Ready(s.emitLink)
		s.backend.Notices.FlushPending()
	case "aidog-ui-closing":
		s.inbox.Closed()
	case "aidog-update-ack":
		s.backend.Notices.Ack()
	case "aidog-close-ack":
		s.guard.Ack()
	case "aidog-close-listeners":
		n, _ := strconv.ParseInt(payload, 10, 64)
		s.guard.Listeners(n)
	}
}

func (s *shell) emitLink(l desktop.DeepLink) { appctx.Publish("aidog-deep-link", l) }

func (s *shell) links(ctx context.Context, links <-chan string) {
	defer applog.Recover(crashLogs)
	for {
		select {
		case <-ctx.Done():
			return
		case raw := <-links:
			l, ok := desktop.ParseDeepLink(raw)
			if !ok {
				slog.Warn("deep-link: skipped malformed/non-aidog url")
				continue
			}
			s.inbox.Deliver(l, s.showMain, s.emitLink)
		}
	}
}

// refresh redraws the tray 200ms after the last tray-refresh of a burst.
func (s *shell) refresh() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending != nil {
		s.pending.Stop()
	}
	s.pending = time.AfterFunc(200*time.Millisecond, s.render)
}

func (s *shell) render() {
	defer applog.Keep() // runs on its own goroutine or timer
	renderTray(s, s.backend.MenuBar())
}

// redraw draws the title at start, then when it changes by itself: each minute with a reset
// countdown, else at midnight.
func (s *shell) redraw(ctx context.Context) {
	defer applog.Recover(crashLogs)
	ch, cancel := appctx.Subscribe()
	defer cancel()
	s.render()
	for {
		now := time.Now()
		y, m, d := now.Date()
		midnight := time.Date(y, m, d+1, 0, 0, 1, 0, now.Location())
		timer := time.NewTimer(desktop.TrayDelay(s.backend.HasCountdown(), now.Second(), midnight.Sub(now)))
		for wait := true; wait; {
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case e := <-ch: // a saved tray config changes the cadence
				wait = e.Name != "tray-refresh"
			case <-timer.C:
				s.render()
				wait = false
			}
		}
		timer.Stop()
	}
}

func (s *shell) toggleProxy() { s.backend.ToggleProxy() }

func page(url string) mygo.WindowOptions {
	return mygo.WindowOptions{URL: url, Page: mygo.PageOptions{PreloadScript: desktop.PreloadScript}}
}

// mainOptions is the main window of tauri.conf.json: it opens maximized (the work area of the screen,
// not macOS full screen) and unmaximizes to 1026x759.
func mainOptions() mygo.WindowOptions {
	o := page("/ui/")
	o.Title, o.Width, o.Height, o.Maximized = "AiDog", 1026, 759, true
	return o
}

// showMain shows the main window, creating it again when it was closed: closing destroys it and
// leaves the app in the tray (ui_window.rs).
func (s *shell) showMain() {
	s.opening.Lock()
	defer s.opening.Unlock()
	mygo.App.Dock.Show()
	s.mu.Lock()
	w := s.main
	s.mu.Unlock()
	if w == nil {
		s.guard.Listeners(0) // the new page reports its own
		w = mygo.NewWindow(mainOptions())
		w.OnClose(func(e *mygo.CloseEvent) {
			if e.Quitting || s.quitting.Load() || !s.guard.Listening() {
				return
			}
			// The page asks about unsaved changes, then destroys the window itself.
			e.PreventDefault()
			s.event("tauri://close-requested", "null")
			s.guard.Request(3*time.Second, w.Destroy)
		})
		w.OnClosed(s.closed)
		w.OnMinimize(func() {
			w.Restore()
			w.Hide()
			mygo.App.Dock.Hide()
		})
		w.OnFileDrop(func(e *mygo.FileDropEvent) {
			b, _ := json.Marshal(map[string]any{"paths": e.Paths, "position": map[string]int{"x": e.X, "y": e.Y}})
			s.event("tauri://drag-drop", string(b))
		})
		s.hookDrag(w)
		// Enter, over and leave of dragged files; MyGo only reports the drop.
		mygo.RunOnMain(func() {
			hooked := native.HookFileDrag("MyGoWebView", func(d native.Drag) {
				name, payload := d.Event()
				s.event(name, payload) // in order; these names only go to the pages
			})
			if !hooked && runtime.GOOS == "darwin" {
				slog.Warn("dragged files are not highlighted: web view not hooked")
			}
		})
		s.mu.Lock()
		s.main = w
		s.mu.Unlock()
	}
	w.Show()
	w.Focus()
}

func (s *shell) closed() {
	s.inbox.Closed()
	s.mu.Lock()
	s.main = nil
	s.mu.Unlock()
	mygo.App.Dock.Hide()
	if s.quitting.Load() {
		return
	}
	// Links that arrived between letting the window close and its end need a new one.
	if s.inbox.HasPending() {
		applog.GoKeep(s.showMain)
		return
	}
	applog.GoKeep(s.backend.Notices.FirstTrayClose)
}

// togglePopover builds the popover on demand and destroys it on the next click or blur.
func (s *shell) togglePopover(x, y, width, height float64) {
	const w, h = 300, 420
	s.mu.Lock()
	open, closed := s.popover, s.popoverClosed
	s.mu.Unlock()
	if open != nil {
		open.Close()
		return
	}
	// The click that blurred the popover away must not reopen it.
	if time.Since(closed) < 200*time.Millisecond {
		return
	}
	o := page("/ui/popover.html")
	o.Width, o.Height = w, h
	top := int(y + height)
	if runtime.GOOS == "windows" { // the notification area is at the bottom
		top = int(y) - h
	}
	o.Position = &mygo.Point{X: int(x + width/2 - w/2), Y: top}
	o.Frameless, o.Transparent, o.AlwaysOnTop, o.SkipTaskbar = true, true, true, true
	p := mygo.NewWindow(o)
	// Deactivating the app does not always blur the popover (popover_window.rs).
	mygo.RunOnMain(func() { native.HideOnDeactivate(p.NativeHandle()) })
	p.OnBlur(p.Close)
	p.OnClosed(func() {
		s.mu.Lock()
		s.popover, s.popoverClosed = nil, time.Now()
		s.mu.Unlock()
	})
	s.mu.Lock()
	s.popover = p
	s.mu.Unlock()
	p.Show()
	p.Focus()
	s.event("popover-shown", "null")
}
