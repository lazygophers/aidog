// aidog: desktop entry. Ticket 39 sample of the MyGo shell: in-process commands, single instance,
// main window, menu bar columns and the popover. Ticket 40 builds the complete shell.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"github.com/lazygophers/aidog/internal/desktop"
	"github.com/lazygophers/aidog/internal/desktop/menubar"
)

// version is injected at build time: go build -ldflags "-X main.version=$(cat .version)".
var version = "dev"

// event carries every backend event to the pages; the preload script fans them out by name.
type backendEvent struct {
	Event   string `json:"event"`
	Payload string `json:"payload"`
}

var toPage = mygo.NewEvent[backendEvent]("aidog")

func main() {
	v := flag.Bool("version", false, "print version and exit")
	uiDir := flag.String("ui-dir", "dist", "built frontend, unless compiled in with -tags embedui")
	flag.Parse()
	if *v {
		fmt.Println(version)
		return
	}
	if err := run(*uiDir); err != nil {
		fmt.Fprintln(os.Stderr, "aidog: fatal:", err)
		os.Exit(1)
	}
}

func run(uiDir string) error {
	port, err := desktop.Prepare()
	if err != nil {
		return err
	}
	slog.Info("desktop sample", "home", os.Getenv("HOME"), "port", port)
	web, err := frontend(uiDir)
	if err != nil {
		return err
	}
	mygo.App.SetName("AiDog")
	if !mygo.App.RequestSingleInstanceLock() {
		return nil // the running instance gets OnSecondInstance
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	backend, err := desktop.Start(ctx, port, version)
	if err != nil {
		return err
	}
	defer backend.Close()
	mygo.SetFrontend(web)
	mygo.BindAs("Desktop", backend.Service)

	s := &shell{backend: backend}
	mygo.App.OnSecondInstance(func([]string, string) { s.showMain() })
	mygo.App.OnWindowAllClosed(func() {}) // the menu bar keeps the app running
	mygo.App.WhenReady(func() {
		smoke := os.Getenv("AIDOG_SAMPLE_SMOKE") == "1"
		if !smoke {
			s.showMain()
		}
		desktop.Forward(ctx, func(name, payload string) {
			if err := toPage.Broadcast(backendEvent{name, payload}); err != nil {
				slog.Debug("event not delivered", "event", name, "error", err)
			}
			if name == "tray-refresh" {
				s.render()
			}
		})
		mygo.RunOnMain(func() {
			menubar.Install(menubar.Actions{
				Click: s.togglePopover,
				ToggleProxy: func() {
					if err := backend.ToggleProxy(); err != nil {
						slog.Error("toggle proxy", "error", err)
					}
					s.render()
				},
				Show: s.showMain,
				Quit: mygo.App.Quit,
			})
		})
		go func() {
			// shortcut: polled; ticket 40 refreshes on the same events and wakeups as Rust.
			for t := time.NewTicker(5 * time.Second); ; {
				s.render()
				select {
				case <-ctx.Done():
					return
				case <-t.C:
				}
			}
		}()
		if smoke {
			go s.smoke()
		}
	})
	return mygo.App.Run()
}

type shell struct {
	backend *desktop.Backend

	mu            sync.Mutex
	main, popover *mygo.Window
	popoverClosed time.Time
}

func (s *shell) render() {
	state := s.backend.MenuBar()
	mygo.RunOnMain(func() { menubar.Render(state) })
}

func page(url string) mygo.WindowOptions {
	return mygo.WindowOptions{URL: url, Page: mygo.PageOptions{PreloadScript: desktop.PreloadScript}}
}

// showMain shows the main window; closing it only hides it, as the Tauri app.
func (s *shell) showMain() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.main == nil {
		o := page("/ui/")
		o.Title, o.Width, o.Height, o.Maximized = "AiDog", 1026, 759, true
		w := mygo.NewWindow(o)
		w.OnClose(func(e *mygo.CloseEvent) {
			if !e.Quitting {
				e.PreventDefault()
				w.Hide()
			}
		})
		s.main = w
	}
	s.main.Show()
	s.main.Focus()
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
	o.Position = &mygo.Point{X: int(x + width/2 - w/2), Y: int(y + height)}
	o.Frameless, o.Transparent, o.AlwaysOnTop, o.SkipTaskbar = true, true, true, true
	p := mygo.NewWindow(o)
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
}
