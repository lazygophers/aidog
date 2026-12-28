package desktop

// The desktop_* commands: what only the desktop window can do for its page.

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/lazygophers/aidog/internal/appctx"
)

// Filter is a file type filter of a dialog.
type Filter struct {
	Name       string   `json:"name"`
	Extensions []string `json:"extensions"`
}

// FileDialog is the options of the open and save dialogs.
type FileDialog struct {
	Title       string   `json:"title"`
	DefaultPath string   `json:"defaultPath"`
	Directory   bool     `json:"directory"`
	Multiple    bool     `json:"multiple"`
	Filters     []Filter `json:"filters"`
}

// Window is one window as the page sees it, in logical points.
type Window interface {
	Position() (x, y int)
	Size() (width, height int)
	SetSize(width, height int)
	SetPosition(x, y int)
	Destroy()
}

// Shell is what needs the real desktop; cmd/aidog implements it with MyGo.
type Shell interface {
	OpenDialog(FileDialog) ([]string, error)
	SaveDialog(FileDialog) (string, error)
	ReadClipboard() string
	WriteClipboard(string)
	OpenURL(string) error
	OpenPath(string) error
	Reveal(string) error
	Notify(title, body string) bool
	Window(label string) (Window, bool)
	// GuardClose makes closing the main window ask the page first.
	GuardClose(enabled bool)
	Relaunch()
	Quit()
}

// AssetHandler serves the logo files the page's aidog-asset: URLs point at, and nothing else:
// $HOME/.aidog/logos/**.
func AssetHandler(home string) http.Handler {
	root := filepath.Join(home, ".aidog", "logos")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The path is the absolute file path the page encoded into one segment.
		file, err := filepath.EvalSymlinks(filepath.FromSlash(strings.TrimPrefix(r.URL.Path, "/")))
		base, errRoot := filepath.EvalSymlinks(root)
		if err != nil || errRoot != nil || !filepath.IsAbs(file) || !strings.HasPrefix(file, base+string(filepath.Separator)) {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, file)
	})
}

var errNoShell = errors.New("no desktop to do that")

// page answers the desktop_* commands.
func (s *Service) page(cmd string, args []byte) (any, error) {
	var a struct {
		Event   string
		Payload json.RawMessage
		Enabled bool
		Label   string
		Text    string
		URL     string
		Path    string
		Title   string
		Body    string

		X, Y, Width, Height *float64
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}
	switch cmd {
	case "desktop_emit":
		appctx.Publish(a.Event, a.Payload)
		return nil, nil
	case "desktop_app_version":
		return s.version, nil
	case "desktop_home_dir":
		return os.UserHomeDir()
	case "desktop_update_check":
		if s.Updater == nil {
			return nil, errNoShell
		}
		info, err := s.Updater.Check()
		if info == nil {
			return nil, err
		}
		return info, err
	case "desktop_update_download":
		if s.Updater == nil {
			return nil, errNoShell
		}
		return nil, s.Updater.DownloadLatest(func(e any) { appctx.Publish("update-progress", e) })
	case "desktop_update_install":
		if s.Updater == nil {
			return nil, errNoShell
		}
		return nil, s.Updater.InstallDownloaded()
	}
	if s.UI == nil {
		return nil, errNoShell
	}
	switch cmd {
	case "desktop_dialog_open", "desktop_dialog_save":
		var d FileDialog
		if err := json.Unmarshal(args, &d); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
		if cmd == "desktop_dialog_save" {
			path, err := s.UI.SaveDialog(d)
			if err != nil || path == "" {
				return nil, err
			}
			return path, nil
		}
		paths, err := s.UI.OpenDialog(d)
		switch {
		case err != nil || len(paths) == 0:
			return nil, err
		case d.Multiple:
			return paths, nil
		}
		return paths[0], nil
	case "desktop_clipboard_read":
		return s.UI.ReadClipboard(), nil
	case "desktop_clipboard_write":
		s.UI.WriteClipboard(a.Text)
		return nil, nil
	case "desktop_open_url":
		return nil, s.UI.OpenURL(a.URL)
	case "desktop_open_path":
		return nil, s.UI.OpenPath(a.Path)
	case "desktop_reveal":
		return nil, s.UI.Reveal(a.Path)
	case "desktop_notify":
		s.UI.Notify(a.Title, a.Body)
		return nil, nil
	case "desktop_restart":
		s.UI.Relaunch()
		return nil, nil
	case "desktop_quit":
		s.UI.Quit()
		return nil, nil
	case "desktop_close_guard":
		s.UI.GuardClose(a.Enabled)
		return nil, nil
	case "desktop_window_get", "desktop_window_set", "desktop_window_destroy":
	default:
		return nil, fmt.Errorf("%s is not available", cmd)
	}
	w, ok := s.UI.Window(a.Label)
	if !ok {
		return nil, fmt.Errorf("window %s not found", a.Label)
	}
	round := func(f float64) int { return int(math.Round(f)) }
	switch cmd {
	case "desktop_window_get":
		x, y := w.Position()
		width, height := w.Size()
		return map[string]int{"x": x, "y": y, "width": width, "height": height}, nil
	case "desktop_window_set":
		if a.X != nil && a.Y != nil {
			w.SetPosition(round(*a.X), round(*a.Y))
		}
		if a.Width != nil && a.Height != nil {
			w.SetSize(round(*a.Width), round(*a.Height))
		}
	default:
		w.Destroy()
	}
	return nil, nil
}
