// Package uistate moves the interface state the Tauri app kept in webview localStorage into the
// main database, once. The frontend then reads it with settings_get (src/utils/uiState.ts).
package uistate

import (
	"encoding/json"
	"log/slog"
	"os"
	"runtime"
	"slices"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

// Scope is the settings scope of the moved items; the keys are the old localStorage keys.
const Scope = "ui"

const marker = "webview_migrated"

// Keys are the items to move (keep in step with UI_KEYS in src/utils/uiState.ts).
var Keys = []string{
	"aidog.sidebar.collapsed",
	"aidog.lastNav",
	"aidog.platforms.view",
	"aidog.plugins.marketIntroDismissed",
	"aidog.home.startHidden",
	"aidog-popover-config-cache",
}

// Roots are the directories the old webview storage hangs off.
type Roots struct {
	GOOS, Home, XDGDataHome, LocalAppData string
}

// DefaultRoots reads them from the environment of this process.
func DefaultRoots() Roots {
	return Roots{runtime.GOOS, os.Getenv("HOME"), os.Getenv("XDG_DATA_HOME"), os.Getenv("LOCALAPPDATA")}
}

// Migrate copies the old values into d, one time. It never stops the start: failures are logged.
// A value already in the database is kept.
func Migrate(d *db.DB, r Roots) {
	if _, done := router.RawSetting(d, Scope, marker); done {
		return
	}
	defer router.InvalidateSettings(d)
	for k, v := range read(r) {
		text, _ := json.Marshal(v)
		if err := db.InsertSettingIfAbsent(d, Scope, k, string(text)); err != nil {
			slog.Warn("interface state not moved, retried at the next start", "key", k, "error", err)
			return
		}
	}
	if err := db.InsertSettingIfAbsent(d, Scope, marker, "true"); err != nil {
		slog.Warn("interface state marker not written", "error", err)
	}
}

// read collects the items from every old store, first value wins: the current identifier before
// com.aidog.app (used until commit b0a51e931), and in one identifier the newest file first.
func read(r Roots) map[string]string {
	out := map[string]string{}
	for _, id := range []string{"com.aidog.desktop", "com.aidog.app"} {
		for _, src := range sources(r, id) {
			items, err := src.items()
			if err != nil {
				slog.Warn("old webview storage not readable", "path", src.path, "error", err)
				continue
			}
			for k, v := range items {
				if _, have := out[k]; !have && slices.Contains(Keys, k) {
					out[k] = v
				}
			}
		}
	}
	return out
}
