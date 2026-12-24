// Package backup ports aidog_backup: scheduled full exports into ~/.aidog/backups.
package backup

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/notify"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/router"
)

// Version goes into the manifest; the kernel sets its own.
var Version = "dev"

const defaultsVersion = 1

// Settings is setting backup/settings.
type Settings struct {
	Enabled         bool   `json:"enabled"`
	IntervalHours   int64  `json:"interval_hours"`
	RetentionDays   int64  `json:"retention_days"`
	LastBackupAt    int64  `json:"last_backup_at"`
	LastBackupError string `json:"last_backup_error"`
	DefaultsVersion uint32 `json:"defaults_version"`
}

// ParseSettings reads a settings value (numbers as json.Number) with the serde rules.
func ParseSettings(v any) (Settings, error) {
	s := Settings{IntervalHours: 24, RetentionDays: 7}
	type BackupSettings Settings // the name serde puts in "expected struct" errors
	err := platform.Decode(v, (*BackupSettings)(&s))
	return s, err
}

func fresh() Settings {
	return Settings{Enabled: true, IntervalHours: 24, RetentionDays: 7, DefaultsVersion: defaultsVersion}
}

// Load is the stored settings. Rows older than the defaults version turn backups on once.
func Load(d *db.DB) Settings {
	s := fresh()
	if raw, ok := router.RawSetting(d, "backup", "settings"); ok {
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.UseNumber()
		var v any
		if dec.Decode(&v) == nil {
			if p, err := ParseSettings(v); err == nil {
				s = p
			}
		}
	}
	if s.DefaultsVersion < defaultsVersion {
		s.Enabled, s.DefaultsVersion = true, defaultsVersion
		warn("backup: save settings", save(d, s))
	}
	return s
}

func save(d *db.DB, s Settings) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err := db.SetSetting(d, "backup", "settings", string(b)); err != nil {
		return err
	}
	router.InvalidateSettings(d)
	return nil
}

func (s Settings) sanitized() Settings {
	if s.IntervalHours < 1 {
		s.IntervalHours = 24
	}
	if s.RetentionDays < 1 || s.RetentionDays > 90 {
		s.RetentionDays = 7
	}
	return s
}

// Get is what backup_settings_get returns.
func Get(d *db.DB) Settings { return Load(d).sanitized() }

// Set stores the user's choice and wakes the scheduler.
func Set(d *db.DB, s Settings) (Settings, error) {
	s.DefaultsVersion = defaultsVersion
	s = s.sanitized()
	if err := save(d, s); err != nil {
		return s, err
	}
	select {
	case wake <- struct{}{}:
	default:
	}
	return s, nil
}

// Result answers backup_run_now.
type Result struct {
	OK        bool    `json:"ok"`
	Path      *string `json:"path"`
	Error     *string `json:"error"`
	Timestamp int64   `json:"timestamp"`
}

var running atomic.Bool

// Backup writes one container, records the outcome and removes expired files.
func Backup(d *db.DB) (string, error) {
	var path string
	err := errors.New("backup already running")
	if !running.Swap(true) {
		path, err = export(d)
		running.Store(false)
	}
	s := Load(d)
	if err == nil {
		s.LastBackupAt, s.LastBackupError = time.Now().UnixMilli(), ""
		warn("backup: save settings", save(d, s))
		cleanup(filepath.Dir(path), s.RetentionDays)
		slog.Info("backup: ok", "path", path)
	} else {
		s.LastBackupError = err.Error()
		warn("backup: save settings", save(d, s))
		slog.Error("backup: failed", "error", err)
		message := err.Error()
		warn("backup: notify", notify.Enqueue(d, false, nil, "error", &message, map[string]string{}))
	}
	appctx.Emit("backup-completed", nil)
	return path, err
}

// RunNow ignores the interval.
func RunNow(d *db.DB) Result {
	r := Result{Timestamp: time.Now().UnixMilli()}
	path, err := Backup(d)
	if err != nil {
		message := err.Error()
		r.Error = &message
		return r
	}
	r.OK, r.Path = true, &path
	return r
}

func export(d *db.DB) (string, error) {
	plain, err := payload(d)
	if err != nil {
		return "", err
	}
	sealed, err := encrypt(plain)
	if err != nil {
		return "", err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New("cannot resolve home directory")
	}
	dir := filepath.Join(home, ".aidog", "backups")
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return "", errors.New("create backup dir: " + err.Error())
	}
	path := filepath.Join(dir, "aidog-backup-"+time.Now().UTC().Format("20060102-150405")+".aidogx")
	if err := os.WriteFile(path, sealed, 0o666); err != nil {
		return "", errors.New("write backup file: " + err.Error())
	}
	return path, nil
}

// cleanup removes containers whose modification time is older than days; it counts them.
func cleanup(dir string, days int64) (removed int) {
	cutoff := time.Now().Unix() - days*86400
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || filepath.Ext(e.Name()) != ".aidogx" || e.Name() == ".aidogx" || info.ModTime().Unix() >= cutoff {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
			warn("backup: cleanup", err)
			continue
		}
		removed++
	}
	return removed
}

var wake = make(chan struct{}, 1)

// nextWake sleeps until the next backup is due; a due first round waits a minute after start.
func nextWake(s Settings, now int64, first bool) time.Duration {
	if !s.Enabled {
		return 0
	}
	var delay time.Duration
	if s.LastBackupAt > 0 {
		delay = time.Duration(max(s.LastBackupAt+s.IntervalHours*3_600_000-now, 0)) * time.Millisecond
	}
	if first && delay == 0 {
		return time.Minute
	}
	return delay
}

// wait reports true when a settings change or the end of ctx cut the wait short.
func wait(ctx context.Context, delay time.Duration) bool {
	select {
	case <-time.After(delay):
		return false
	case <-wake:
	case <-ctx.Done():
	}
	return true
}

// Run is the scheduler loop; it returns when ctx ends.
func Run(ctx context.Context, d *db.DB) {
	for first := true; ctx.Err() == nil; first = false {
		s := Load(d).sanitized()
		if !s.Enabled {
			select {
			case <-wake:
			case <-ctx.Done():
			}
			continue
		}
		if wait(ctx, nextWake(s, time.Now().UnixMilli(), first)) {
			continue
		}
		s = Load(d).sanitized()
		if !s.Enabled || s.LastBackupAt > 0 && time.Now().UnixMilli()-s.LastBackupAt < s.IntervalHours*3_600_000 {
			continue
		}
		if _, err := Backup(d); err != nil {
			warn("backup: scheduled run", err)
			wait(ctx, time.Minute)
		}
	}
}

func warn(what string, err error) {
	if err != nil {
		slog.Warn(what, "error", err)
	}
}

// Exports for the import / export commands (internal/importexport).
func Plaintext(d *db.DB) ([]byte, error)   { return payload(d) }
func Encrypt(plain []byte) ([]byte, error) { return encrypt(plain) }
func Canonical(raw []byte) ([]byte, error) { return canonical(raw) }
