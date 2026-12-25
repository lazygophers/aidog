package main

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/rest"
	"github.com/lazygophers/aidog/internal/router"
)

// initLogging applies setting app/logging, read once at start as the Rust kernel does.
func initLogging(d *db.DB, dir string) func() error {
	migrateLogSettings(d, dir)
	applog.Dev = version == "dev"
	s := rest.AppLog(d)
	return applog.Init(dir, applog.Settings{FileEnabled: s.FileEnabled, Level: s.Level, RetentionHours: s.RetentionHours})
}

// migrateLogSettings moves <dir>/log_settings.json of old versions into the database, unless a
// setting is stored there, and removes the file either way (as internal/desktop does).
func migrateLogSettings(d *db.DB, dir string) {
	file := filepath.Join(dir, "log_settings.json")
	content, err := os.ReadFile(file)
	if err != nil {
		return
	}
	s := rest.DefaultAppLog
	if _, stored := router.RawSetting(d, "app", "logging"); !stored && json.Unmarshal(content, &s) == nil {
		if err := rest.SetAppLog(d, s); err != nil {
			slog.Warn("migrate log_settings.json", "error", err)
		}
		router.InvalidateSettings(d)
	}
	if err := os.Remove(file); err != nil {
		slog.Debug("remove log_settings.json", "error", err)
	}
}

// installCrash records panics of the process in <home>/.aidog/logs/crash.txt; call the returned
// function at a normal exit.
func installCrash(home string) func() {
	done, err := applog.CrashOutput(filepath.Join(home, ".aidog", "logs"))
	if err != nil {
		slog.Warn("crash record not available", "error", err)
	}
	return done
}
