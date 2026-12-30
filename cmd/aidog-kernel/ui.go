package main

import (
	"log/slog"
	"net/http"
	"os"
	"path/filepath"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/mgmt"
)

// headless is the kernel's shell: events go to /api/events and /api/ws.
type headless struct{}

func (headless) Emit(event string, payload any) { appctx.Publish(event, payload) }

// ShowPopup hands the request to whoever listens; the kernel cannot know whether it was shown.
func (h headless) ShowPopup(title, body string) bool {
	h.Emit("notif-popup", map[string]string{"title": title, "body": body})
	return true
}

// uiDirectory is --ui-dir, AIDOG_UI_DIR, <executable dir>/ui, then ./dist.
func uiDirectory(flag *string) string {
	if flag != nil {
		return *flag
	}
	if d, ok := os.LookupEnv("AIDOG_UI_DIR"); ok {
		return d
	}
	if exe, err := os.Executable(); err == nil {
		if d := filepath.Join(filepath.Dir(exe), "ui"); isDir(d) {
			return d
		}
	}
	return "dist"
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// webUI is the /ui handler; a missing directory only warns so the management API keeps working.
func webUI(flag *string) http.Handler {
	dir := uiDirectory(flag)
	if !isDir(dir) {
		slog.Warn("web UI asset directory not found, /ui/ unavailable", "dir", dir)
		return nil
	}
	return mgmt.DirUI(dir)
}
