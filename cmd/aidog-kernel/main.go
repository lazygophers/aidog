// aidog-kernel: headless kernel entry. Opens and migrates the database, then serves the gateway.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/lazygophers/aidog/internal/aitools"
	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/maindb"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/setting"
	"github.com/lazygophers/aidog/internal/extconf"
	"github.com/lazygophers/aidog/internal/kernel"
	"github.com/lazygophers/aidog/internal/logquery"
	"github.com/lazygophers/aidog/internal/mgmt"
	"github.com/lazygophers/aidog/internal/notify/wire"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/plugin"
	"github.com/lazygophers/aidog/internal/proxy"
	"github.com/lazygophers/aidog/internal/proxylog"
	"github.com/lazygophers/aidog/internal/rest"
	"github.com/lazygophers/aidog/internal/rest2"
)

// version is injected at build time: go build -ldflags "-X main.version=$(cat .version)".
var version = "dev"

// defaultMemLimit is the soft heap limit shipped with the Go build; GOMEMLIMIT in the environment overrides it.
const defaultMemLimit = 150 << 20

// applyDefaultMemLimit sets the soft memory limit unless GOMEMLIMIT is set; reports whether it applied.
func applyDefaultMemLimit(getenv func(string) string) bool {
	if getenv("GOMEMLIMIT") != "" {
		return false
	}
	debug.SetMemoryLimit(defaultMemLimit)
	return true
}

func main() {
	applyDefaultMemLimit(os.Getenv)
	opts, code, done := parseArgs(os.Args[1:], os.Stdout, os.Stderr)
	if done {
		os.Exit(code)
	}
	os.Exit(serve(opts))
}

// serve runs the kernel; unlike main it returns, so the crash record is closed before the exit.
func serve(opts options) int {
	if home := os.Getenv("HOME"); home != "" {
		defer installCrash(home)()
	}
	defer applog.Recover("")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	appctx.Install(headless{})
	rest.Version = version
	switch err := run(ctx, opts); {
	case errors.Is(err, errRestart):
		return kernel.RestartExitCode
	case err != nil:
		fmt.Fprintln(os.Stderr, "aidog-kernel: fatal:", err)
		slog.Error("kernel: fatal", "error", err)
		return 1
	}
	return 0
}

// errRestart ends run after a confirmed update, so that everything is closed before the exit.
var errRestart = errors.New("restart for update")

type proxySettings struct {
	Port         int  `json:"port"`
	Autostart    bool `json:"autostart"`
	SilentLaunch bool `json:"silent_launch"`
	BindLan      bool `json:"bind_lan"`
}

// loadProxySettings reads setting proxy/settings, moving the old proxy_settings.json into it first.
func loadProxySettings(d *db.DB, dir string) (proxySettings, error) {
	s := proxySettings{Port: 9890, Autostart: true}
	row, err := d.Main.Reader.Setting.Query().Where(setting.Scope("proxy"), setting.Key("settings"), setting.DeletedAt(0)).
		Select(setting.FieldValue).First(db.Bg)
	if err == nil {
		if err := json.Unmarshal([]byte(row.Value), &s); err != nil {
			return s, fmt.Errorf("parse proxy settings: %w", err)
		}
		return s, nil
	}
	if !maindb.IsNotFound(err) {
		return s, err
	}
	file := filepath.Join(dir, "proxy_settings.json")
	content, err := os.ReadFile(file)
	if err != nil {
		return s, nil
	}
	old := s
	if json.Unmarshal(content, &old) != nil {
		return s, nil
	}
	value, err := json.Marshal(old)
	if err != nil {
		return s, err
	}
	now := time.Now().UnixMilli()
	err = d.Main.Writer.Setting.Create().SetScope("proxy").SetKey("settings").SetValue(string(value)).SetCreatedAt(now).SetUpdatedAt(now).
		SetDeletedAt(0).OnConflictColumns(setting.FieldScope, setting.FieldKey).
		Update(func(u *maindb.SettingUpsert) { u.UpdateValue().UpdateUpdatedAt().UpdateDeletedAt() }).Exec(db.Bg)
	if err != nil {
		slog.Warn("migrate proxy_settings.json", "error", err)
	} else if err := os.Remove(file); err != nil {
		slog.Debug("remove proxy_settings.json", "error", err)
	}
	return old, nil
}

func run(ctx context.Context, opts options) error {
	home, ok := os.LookupEnv("HOME")
	if !ok {
		return errors.New("HOME not set")
	}
	dir := filepath.Join(home, ".aidog")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create ~/.aidog: %w", err)
	}
	// Before the database: a second instance would cache separately and run the cleanups twice.
	lock, existing, err := acquireLock(dir)
	if err != nil {
		return err
	}
	if lock == nil {
		if existing == "" {
			fmt.Println("aidog-kernel: another instance is already running (pure mode)")
		} else {
			fmt.Println("aidog-kernel: another instance is already running\n" + existing)
		}
		return nil
	}
	defer lock.Close()
	d, err := db.OpenAll(dir)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer d.Close()
	if err := d.Migrate(); err != nil {
		return err
	}
	defer initLogging(d, dir)()
	slog.Info("aidog kernel starting", "version", version, "ui", opts.ui, "data_dir", dir)
	if err := platform.Seed(d); err != nil {
		slog.Warn("registry seed", "error", err)
	}
	applog.GoKeep(func() {
		if _, err := d.MigrateAutoVacuum(); err != nil {
			slog.Warn("db auto_vacuum migration failed on startup, will retry next launch", "error", err)
		}
	})
	// Expired redaction originals are dropped hourly, first pass at start.
	applog.Go(func() {
		for t := time.NewTicker(time.Hour); ; <-t.C {
			if _, err := d.RedactionCleanup(time.Now().Unix()); err != nil {
				slog.Warn("failed to clean up expired redaction records", "error", err)
			}
		}
	})
	plugins := plugin.New(d)
	logquery.BeforeRetention = func() {
		if _, err := plugins.CleanupRetired(time.Now().Unix()); err != nil {
			slog.Warn("plugin version cleanup failed", "error", err)
		}
	}
	if err := errors.Join(plugins.InstallBuiltinMiddleware(), plugins.LoadHooks()); err != nil {
		return fmt.Errorf("built-in middleware plugins: %w", err)
	}
	applog.GoKeep(func() { _ = plugins.InstallBuiltin(); plugins.StartupTasks() })
	// Settings files and scripts follow this version from the start.
	applog.GoKeep(func() {
		extconf.TrySync(d)
		aitools.EnsureCodingDefaults(d)
	})
	applog.GoKeep(func() {
		if _, err := aitools.SyncRecommended(d, proxy.SystemClient(d), aitools.RecommendedBases); err != nil {
			slog.Warn("mcp recommended prefetch", "error", err)
		}
	})
	if err := proxylog.SweepIncomplete(d); err != nil {
		slog.Warn("sweep interrupted requests", "error", err)
	}
	settings, err := loadProxySettings(d, dir)
	if err != nil {
		return err
	}
	applog.Go(func() { logquery.Run(ctx, d) })
	wire.Start(ctx, d, version)
	// --ui needs the management API: with the switch off the UI could only answer "disabled".
	if opts.ui && !mgmt.LoadKernelSettings(d).APIEnabled {
		return errors.New("--ui needs the management API, which is disabled in settings (enable it in 设置 → API first)")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var restarting atomic.Bool
	updater := kernel.New(version, dir)
	updater.Restart = func() {
		restarting.Store(true)
		cancel()
	}
	var server *http.Server
	var failed <-chan error
	if settings.Autostart {
		gateway := proxy.New(d)
		defer gateway.Close()
		gateway.Admin.Routes = updater.Routes()
		if opts.ui {
			gateway.Admin.UI = webUI(opts.uiDir)
		}
		server = &http.Server{Handler: gateway, ReadHeaderTimeout: 30 * time.Second}
		rest2.Gateway = rest2.NewListener(server)
		failed = rest2.Gateway.Failed
		// A port that cannot be bound is reported and the background work goes on.
		if err := rest2.Gateway.Start(uint16(settings.Port), settings.BindLan); err != nil {
			slog.Error("kernel: proxy autostart failed", "port", settings.Port, "error", err)
		}
	} else {
		slog.Info("proxy autostart disabled in settings, not starting")
	}
	if opts.ui {
		// Shells that start the kernel as a child read this line, the next instance reads it from the lock.
		line := fmt.Sprintf("AIDOG_KERNEL_LISTEN=http://127.0.0.1:%d/ui/", settings.Port)
		fmt.Println(line)
		recordListenAddr(lock, line)
	}
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	if server != nil {
		shutdown, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if server.Shutdown(shutdown) != nil {
			_ = server.Close()
		}
	}
	slog.Info("kernel: shutdown signal received, exiting")
	if restarting.Load() {
		return errRestart
	}
	return nil
}
