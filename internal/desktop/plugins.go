package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lazygophers/aidog/internal/appctx"
)

// Filter is a file type filter of a dialog.
type Filter struct {
	Name       string   `json:"name"`
	Extensions []string `json:"extensions"`
}

// FileDialog is the options of the dialog plugin the frontend uses.
type FileDialog struct {
	Title       string   `json:"title"`
	DefaultPath string   `json:"defaultPath"`
	Directory   bool     `json:"directory"`
	Multiple    bool     `json:"multiple"`
	Filters     []Filter `json:"filters"`
}

// Window is one window as the page's window API sees it, in logical points.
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
	Relaunch()
	Quit()
}

// AssetHandler serves the logo files convertFileSrc points at, and nothing else (the asset
// protocol scope of tauri.conf.json: $HOME/.aidog/logos/**).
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

// plugin answers the Tauri plugin commands the frontend sends.
func (s *Service) plugin(cmd string, args []byte) (any, error) {
	var a struct {
		Options   json.RawMessage
		Event     string
		Payload   json.RawMessage
		Label     string
		Value     map[string]struct{ Width, Height, X, Y float64 }
		Text      string
		URL       string
		With      string
		Path      string
		Paths     []string
		Directory int
		OnEvent   string
		RID       int
		UpdateRID int
		BytesRID  int
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}
	options := func(v any) error {
		if a.Options == nil {
			return nil
		}
		return json.Unmarshal(a.Options, v)
	}
	switch cmd {
	case "plugin:event|emit":
		appctx.Publish(a.Event, a.Payload)
		return nil, nil
	case "plugin:app|version":
		return s.version, nil
	case "plugin:app|name":
		return "AiDog", nil
	case "plugin:resources|close":
		return nil, nil
	case "plugin:notification|is_permission_granted":
		return true, nil
	case "plugin:notification|request_permission":
		return "granted", nil
	case "plugin:path|resolve_directory":
		if a.Directory != 21 { // BaseDirectory.Home, the only one the frontend asks for
			return nil, fmt.Errorf("unsupported directory %d", a.Directory)
		}
		return os.UserHomeDir()
	case "plugin:updater|check", "plugin:updater|download", "plugin:updater|install", "plugin:updater|download_and_install":
		if s.Updater == nil {
			return nil, errNoShell
		}
		return s.update(cmd, a.OnEvent, a.RID, a.UpdateRID, a.BytesRID)
	}
	if s.UI == nil {
		return nil, errNoShell
	}
	switch cmd {
	case "plugin:dialog|open":
		var d FileDialog
		if err := options(&d); err != nil {
			return nil, err
		}
		paths, err := s.UI.OpenDialog(d)
		switch {
		case err != nil || len(paths) == 0:
			return nil, err
		case d.Multiple:
			return paths, nil
		}
		return paths[0], nil
	case "plugin:dialog|save":
		var d FileDialog
		if err := options(&d); err != nil {
			return nil, err
		}
		path, err := s.UI.SaveDialog(d)
		if err != nil || path == "" {
			return nil, err
		}
		return path, nil
	case "plugin:clipboard-manager|write_text":
		s.UI.WriteClipboard(a.Text)
		return nil, nil
	case "plugin:clipboard-manager|read_text":
		return s.UI.ReadClipboard(), nil
	case "plugin:opener|open_url":
		// The opener scope allows no program of the caller's choice.
		if a.With != "" {
			return nil, fmt.Errorf("Not allowed to open url %s with %s", a.URL, a.With)
		}
		return nil, s.UI.OpenURL(a.URL)
	case "plugin:opener|open_path":
		return nil, s.UI.OpenPath(a.Path)
	case "plugin:opener|reveal_item_in_dir":
		for _, p := range a.Paths {
			if err := s.UI.Reveal(p); err != nil {
				return nil, err
			}
		}
		return nil, nil
	case "plugin:notification|notify":
		var n struct{ Title, Body string }
		if err := options(&n); err != nil {
			return nil, err
		}
		s.UI.Notify(n.Title, n.Body)
		return nil, nil
	case "plugin:process|restart":
		s.UI.Relaunch()
		return nil, nil
	case "plugin:process|exit":
		s.UI.Quit()
		return nil, nil
	}
	op, ok := strings.CutPrefix(cmd, "plugin:window|")
	if !ok {
		return nil, fmt.Errorf("%s is not available", cmd)
	}
	w, ok := s.UI.Window(a.Label)
	if !ok {
		return nil, fmt.Errorf("window %s not found", a.Label)
	}
	// The window speaks logical points, so the scale factor the page divides by is 1.
	v := a.Value["Logical"]
	round := func(f float64) int { return int(math.Round(f)) }
	switch op {
	case "scale_factor":
		return 1, nil
	case "outer_position":
		x, y := w.Position()
		return map[string]int{"x": x, "y": y}, nil
	case "outer_size", "inner_size":
		width, height := w.Size()
		return map[string]int{"width": width, "height": height}, nil
	case "set_size":
		w.SetSize(round(v.Width), round(v.Height))
	case "set_position":
		w.SetPosition(round(v.X), round(v.Y))
	case "destroy":
		w.Destroy()
	default:
		return nil, fmt.Errorf("%s is not available", cmd)
	}
	return nil, nil
}

// update is the updater plugin; progress goes to the page's channel as "__channel__" events.
func (s *Service) update(cmd, onEvent string, rid, updateRID, bytesRID int) (any, error) {
	channel, _ := strconv.Atoi(strings.TrimPrefix(onEvent, "__CHANNEL__:"))
	progress := func(m any) { appctx.Publish("__channel__", map[string]any{"id": channel, "message": m}) }
	switch cmd {
	case "plugin:updater|check":
		info, err := s.Updater.Check()
		if info == nil {
			return nil, err
		}
		return info, err
	case "plugin:updater|download":
		return s.Updater.Download(rid, progress)
	case "plugin:updater|install":
		return nil, s.Updater.Install(updateRID, bytesRID)
	}
	n, err := s.Updater.Download(rid, progress)
	if err != nil {
		return nil, err
	}
	return nil, s.Updater.Install(rid, n)
}
