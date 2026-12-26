// Package desktop is the part of the desktop shell that needs no window: the in-process backend,
// the channel between the page and the commands, the Tauri plugin commands and the updater.
package desktop

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/aitools"
	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/desktop/autostart"
	"github.com/lazygophers/aidog/internal/extconf"
	"github.com/lazygophers/aidog/internal/logquery"
	"github.com/lazygophers/aidog/internal/mgmt"
	"github.com/lazygophers/aidog/internal/notify/wire"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/plugin"
	"github.com/lazygophers/aidog/internal/proxy"
	"github.com/lazygophers/aidog/internal/proxylog"
	"github.com/lazygophers/aidog/internal/quota"
	"github.com/lazygophers/aidog/internal/rest"
	"github.com/lazygophers/aidog/internal/rest2"
	"github.com/lazygophers/aidog/internal/rest3"
	"github.com/lazygophers/aidog/internal/rest4"
	"github.com/lazygophers/aidog/internal/router"
	"github.com/lazygophers/aidog/internal/uistate"
)

// Prepare keeps the smoke check (AIDOG_SAMPLE_SMOKE=1) away from the user's data and running app:
// with a real HOME it moves to a temporary one and keeps the database key in a file there (no system
// keychain). It returns the port to listen on instead of the stored one: AIDOG_SAMPLE_PORT, else
// 19750; never 9890. A normal start returns 0 and touches nothing.
func Prepare() (uint16, error) {
	if os.Getenv("AIDOG_SAMPLE_SMOKE") != "1" {
		return 0, nil
	}
	u, err := user.Current()
	if err != nil {
		return 0, err
	}
	return prepare(os.LookupEnv,
		func(k, v string) { os.Setenv(k, v) },
		func(k string) { os.Unsetenv(k) },
		u.HomeDir,
		func() (string, error) { return os.MkdirTemp("", "aidog-desktop-") })
}

func prepare(get func(string) (string, bool), set func(string, string), unset func(string), realHome string, tempHome func() (string, error)) (uint16, error) {
	port := uint64(19750)
	if v, ok := get("AIDOG_SAMPLE_PORT"); ok {
		var err error
		if port, err = strconv.ParseUint(v, 10, 16); err != nil {
			return 0, fmt.Errorf("AIDOG_SAMPLE_PORT: %w", err)
		}
	}
	if port == 9890 || port == 0 {
		return 0, errors.New("the sample must not use port 9890, the installed app's")
	}
	if v, _ := get("AIDOG_SAMPLE_REAL"); v == "1" {
		return uint16(port), nil
	}
	home, _ := get("HOME")
	if home == "" || filepath.Clean(home) == filepath.Clean(realHome) {
		tmp, err := tempHome()
		if err != nil {
			return 0, err
		}
		home = tmp
		set("HOME", home)
	}
	unset("CLAUDE_CONFIG_DIR")
	unset("CODEX_HOME")
	if _, ok := get("AIDOG_DB_MASTER_KEY_FILE"); !ok {
		set("AIDOG_DB_MASTER_KEY_FILE", filepath.Join(home, ".aidog", "master.key"))
	}
	return uint16(port), nil
}

// Reply is the answer of Desktop.Invoke.
type Reply struct {
	OK   bool   `json:"ok"`
	Body string `json:"body"`
}

// Service is what the page may call.
type Service struct {
	mgmt    *mgmt.Server
	version string
	db      *db.DB
	UI      Shell
	Updater *Updater
}

// Invoke runs one command; Tauri plugin and desktop-only commands are answered here.
func (s *Service) Invoke(cmd, args string) Reply {
	if strings.HasPrefix(cmd, "plugin:") {
		v, err := s.plugin(cmd, []byte(args))
		if err != nil {
			v = err.Error()
			slog.Debug("desktop plugin call failed", "command", cmd, "error", err)
		}
		b, errJSON := json.Marshal(v)
		if errJSON != nil {
			return Reply{false, strconv.Quote(errJSON.Error())}
		}
		return Reply{err == nil, string(b)}
	}
	if r, ok := s.own(cmd); ok {
		return r
	}
	ok, body := s.mgmt.Invoke(cmd, []byte(args))
	if !ok {
		slog.Debug("desktop invoke rejected", "command", cmd, "reply", string(body))
	}
	return Reply{ok, string(body)}
}

// shell is the desktop's AppCtx: events go to the hub (windows, /api/events, /api/ws), popups are
// system notifications, and start-at-login is real.
type shell struct{ ui Shell }

func (shell) Emit(event string, payload any) { appctx.Publish(event, payload) }

func (s shell) ShowPopup(title, body string) bool { return s.ui.Notify(title, body) }

func (shell) AutolaunchEnabled() (bool, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return false, err
	}
	return autostart.Enabled(home), nil
}

func (shell) SetAutolaunch(enabled bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if !enabled {
		if err := autostart.Disable(home); err != nil {
			return fmt.Errorf("disable autolaunch: %w", err)
		}
		return nil
	}
	exe, err := os.Executable()
	if err == nil {
		err = autostart.Enable(home, exe)
	}
	if err != nil {
		return fmt.Errorf("enable autolaunch: %w", err)
	}
	return nil
}

// Options is what the entry hands to Start.
type Options struct {
	Version  string
	Web      fs.FS // the built frontend, for /ui/ on the management API
	UI       Shell
	UIExists func() bool
	Port     uint16 // overrides the stored port; the smoke check only
	Offline  bool   // no startup work that reaches the network; the smoke check only
}

// Backend is the in-process core: database, commands and the gateway.
type Backend struct {
	Service  *Service
	Notices  *Notices
	Settings rest.ProxySettings
	db       *db.DB
	port     uint16
	gateway  interface{ Close() }
	startErr error
	closeLog func() error
}

// Start opens $HOME/.aidog, runs the startup work of the Rust desktop (app_setup.rs) and starts the
// gateway when the settings say so.
func Start(ctx context.Context, o Options) (*Backend, error) {
	appctx.Install(shell{o.UI})
	rest.Version = o.Version
	dir := filepath.Join(os.Getenv("HOME"), ".aidog")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create ~/.aidog: %w", err)
	}
	d, err := db.OpenAll(dir)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := d.Migrate(); err != nil {
		return nil, err
	}
	closeLog := initLogging(d, dir)
	if err := platform.Seed(d); err != nil {
		slog.Warn("registry seed", "error", err)
	}
	uistate.Migrate(d, uistate.DefaultRoots())
	applog.GoKeep(func() {
		if _, err := d.MigrateAutoVacuum(); err != nil {
			slog.Warn("db auto_vacuum migration failed on startup, will retry next launch", "error", err)
		}
	})
	if err := proxylog.SweepIncomplete(d); err != nil {
		slog.Warn("sweep interrupted requests", "error", err)
	}
	go func() {
		defer applog.Task()()
		for t := time.NewTicker(time.Hour); ; {
			if _, err := d.RedactionCleanup(time.Now().Unix()); err != nil {
				slog.Warn("failed to clean up expired redaction records", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	plugins := plugin.New(d)
	logquery.BeforeRetention = func() {
		if _, err := plugins.CleanupRetired(time.Now().Unix()); err != nil {
			slog.Warn("plugin version cleanup failed", "error", err)
		}
	}
	if err := errors.Join(plugins.InstallBuiltinMiddleware(), plugins.LoadHooks()); err != nil {
		return nil, fmt.Errorf("built-in middleware plugins: %w", err)
	}
	applog.GoKeep(func() {
		_ = plugins.InstallBuiltin()
		if !o.Offline {
			plugins.StartupTasks()
		}
	})
	applog.GoKeep(func() {
		extconf.TrySync(d)
		aitools.EnsureCodingDefaults(d)
	})
	if !o.Offline {
		applog.GoKeep(func() {
			if _, err := aitools.SyncRecommended(d, proxy.SystemClient(d), aitools.RecommendedBases); err != nil {
				slog.Warn("mcp recommended prefetch", "error", err)
			}
		})
	}
	settings, err := loadProxySettings(d, dir)
	if err != nil {
		return nil, err
	}
	applog.Go(func() { logquery.Run(ctx, d) })
	wire.Start(ctx, d, o.Version)

	gateway := proxy.New(d)
	if o.Web != nil {
		if ui, err := fs.Sub(o.Web, "ui"); err == nil {
			gateway.Admin.UI = mgmt.FSUI(ui)
		}
	}
	server := &http.Server{Handler: gateway, ReadHeaderTimeout: 30 * time.Second}
	rest2.Gateway = rest2.NewListener(server)
	b := &Backend{db: d, gateway: gateway, Settings: settings, port: cmp.Or(o.Port, settings.Port), closeLog: closeLog}
	b.Notices = &Notices{D: d, UIExists: o.UIExists, Popup: o.UI.Notify, Emit: appctx.Publish}
	b.Service = &Service{mgmt: mgmt.New(d), version: o.Version, db: d, UI: o.UI, Updater: &Updater{
		Current: o.Version, Exe: os.Executable, Quit: o.UI.Quit, Args: os.Args[1:]}}
	if settings.Autostart {
		if err := rest2.Gateway.Start(b.port, settings.BindLan); err != nil {
			slog.Error("autostart: proxy start failed", "port", b.port, "error", err)
			b.startErr = err
		}
	}
	// After the listener: both are background work that may reach the network.
	if !o.Offline {
		applog.GoKeep(func() { quota.ColdStart(d) })
		applog.GoKeep(func() { syncLogos(ctx, d, dir) })
	}
	return b, nil
}

// ReportStartError notifies a proxy that could not listen at start.
func (b *Backend) ReportStartError() {
	if b.startErr != nil {
		b.Notices.ProxyStartFailed(b.port, b.startErr)
	}
}

// syncLogos fills ~/.aidog/logos for every preset (Rust sync_all_logos).
func syncLogos(ctx context.Context, d *db.DB, dir string) {
	rows, err := d.Main.Read.QueryContext(ctx, "SELECT code FROM platform_preset WHERE deleted_at = 0 ORDER BY code")
	if err != nil {
		slog.Warn("logos sync: read registry presets failed", "error", err)
		return
	}
	var codes []string
	for rows.Next() {
		var code string
		if rows.Scan(&code) == nil {
			codes = append(codes, code)
		}
	}
	rows.Close()
	for _, code := range codes {
		if ctx.Err() != nil {
			return
		}
		if err := rest3.SyncLogo(d, dir, code); err != nil {
			slog.Debug("logos sync: all sources failed, leave uncached", "protocol", code, "error", err)
		}
	}
}

// loadProxySettings reads setting proxy/settings, moving the old proxy_settings.json into it first
// (as cmd/aidog-kernel does).
func loadProxySettings(d *db.DB, dir string) (rest.ProxySettings, error) {
	file := filepath.Join(dir, "proxy_settings.json")
	if _, stored := router.RawSetting(d, "proxy", "settings"); !stored {
		if content, err := os.ReadFile(file); err == nil {
			old := rest.ProxySettings{Port: 9890, Autostart: true}
			if json.Unmarshal(content, &old) == nil {
				value, err := json.Marshal(old)
				if err == nil {
					err = db.SetSetting(d, "proxy", "settings", string(value))
				}
				if err != nil {
					slog.Warn("migrate proxy_settings.json", "error", err)
					return old, nil
				}
				router.InvalidateSettings(d)
				if err := os.Remove(file); err != nil {
					slog.Debug("remove proxy_settings.json", "error", err)
				}
			}
		}
	}
	return rest.Proxy(d)
}

// RunUpdateChecks checks once a day, first 30 seconds after start so that the page can listen.
func (b *Backend) RunUpdateChecks(ctx context.Context) {
	wake := make(chan struct{}, 1)
	rest.OnAutoUpdate = func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	check := func() (string, error) {
		info, err := b.Service.Updater.Check()
		if info == nil {
			return "", err
		}
		return info.Version, err
	}
	delay, on := 30*time.Second, true
	for {
		var timer <-chan time.Time
		if on {
			timer = time.After(delay)
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-timer:
		}
		b.Notices.DailyCheck(time.Now().UnixMilli(), check)
		delay, on = b.Notices.NextCheckDelay(time.Now().UnixMilli())
	}
}

// MenuBar is the state the status item draws.
func (b *Backend) MenuBar() rest4.MenuBarState { return rest4.MenuBar(b.db, rest2.Gateway.Running()) }

// HasCountdown reports whether the menu bar must be redrawn every minute.
func (b *Backend) HasCountdown() bool {
	c, err := platform.TrayConfigGet(b.db)
	return err == nil && HasCountdown(c)
}

// ToggleProxy starts or stops the listener.
func (b *Backend) ToggleProxy() {
	if rest2.Gateway.Running() {
		rest2.Gateway.Stop()
	} else {
		s, err := rest.Proxy(b.db)
		if err != nil {
			s = rest.ProxySettings{Port: 9890}
		}
		port := cmp.Or(s.Port, b.port)
		if err := rest2.Gateway.Start(port, s.BindLan); err != nil {
			slog.Error("menubar: proxy start failed", "error", err)
			b.Notices.ProxyStartFailed(s.Port, err)
		} else if _, err := extconf.Sync(b.db, int(port)); err != nil {
			// proxy_start syncs the group settings to the port it opened; the menubar toggle goes through it.
			slog.Warn("sync group settings failed", "error", err)
		}
	}
	appctx.Emit("tray-refresh", nil)
}

// Close stops listening and closes the database.
func (b *Backend) Close() {
	rest2.Gateway.Stop()
	b.gateway.Close()
	b.db.Close()
	b.closeLog()
}

// Forward hands every event to sink until ctx ends.
func Forward(ctx context.Context, sink func(event, payload string)) {
	ch, cancel := appctx.Subscribe()
	go func() {
		defer applog.Task()()
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case e := <-ch:
				sink(e.Name, string(e.Payload))
			}
		}
	}()
}
