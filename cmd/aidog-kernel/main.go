// aidog-kernel: headless kernel entry. Opens and migrates the database, then serves the gateway.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"syscall"
	"time"

	"github.com/lazygophers/aidog/internal/aitools"
	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/extconf"
	"github.com/lazygophers/aidog/internal/logquery"
	"github.com/lazygophers/aidog/internal/mgmt"
	"github.com/lazygophers/aidog/internal/notify/wire"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/plugin"
	"github.com/lazygophers/aidog/internal/proxy"
	"github.com/lazygophers/aidog/internal/proxylog"
	"github.com/lazygophers/aidog/internal/rest"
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
	v := flag.Bool("version", false, "print version and exit")
	ui := flag.Bool("ui", false, "serve the web UI")
	uiDir := flag.String("ui-dir", "", "web UI asset directory")
	flag.Parse()
	if *v {
		fmt.Println(version)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	appctx.Install(headless{})
	rest.Version = version
	if err := run(ctx, *ui, *uiDir); err != nil {
		fmt.Fprintln(os.Stderr, "aidog-kernel: fatal:", err)
		os.Exit(1)
	}
}

type proxySettings struct {
	Port         int  `json:"port"`
	Autostart    bool `json:"autostart"`
	SilentLaunch bool `json:"silent_launch"`
	BindLan      bool `json:"bind_lan"`
}

// loadProxySettings reads setting proxy/settings, moving the old proxy_settings.json into it first.
func loadProxySettings(d *db.DB, dir string) (proxySettings, error) {
	s := proxySettings{Port: 9890, Autostart: true}
	var raw string
	err := d.Main.Read.QueryRow("SELECT value FROM setting WHERE scope = 'proxy' AND key = 'settings' AND deleted_at = 0").Scan(&raw)
	if err == nil {
		if err := json.Unmarshal([]byte(raw), &s); err != nil {
			return s, fmt.Errorf("parse proxy settings: %w", err)
		}
		return s, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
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
	_, err = d.Main.Write.Exec(`INSERT INTO setting (scope, key, value, created_at, updated_at) VALUES ('proxy', 'settings', ?, ?, ?)
		ON CONFLICT(scope, key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at, deleted_at = 0`, string(value), now, now)
	if err != nil {
		slog.Warn("migrate proxy_settings.json", "error", err)
	} else if err := os.Remove(file); err != nil {
		slog.Debug("remove proxy_settings.json", "error", err)
	}
	return old, nil
}

func run(ctx context.Context, ui bool, uiDir string) error {
	home, ok := os.LookupEnv("HOME")
	if !ok {
		return errors.New("HOME not set")
	}
	dir := filepath.Join(home, ".aidog")
	d, err := db.OpenAll(dir)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer d.Close()
	if err := d.Migrate(); err != nil {
		return err
	}
	if err := platform.Seed(d); err != nil {
		slog.Warn("registry seed", "error", err)
	}
	// Expired redaction originals are dropped hourly, first pass at start (Rust run_redaction_cleanup).
	go func() {
		for t := time.NewTicker(time.Hour); ; <-t.C {
			if _, err := d.RedactionCleanup(time.Now().Unix()); err != nil {
				slog.Warn("failed to clean up expired redaction records", "error", err)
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
		return fmt.Errorf("built-in middleware plugins: %w", err)
	}
	go func() { _ = plugins.InstallBuiltin(); plugins.StartupTasks() }()
	// Settings files and scripts follow this version from the start (Rust try_sync_settings).
	go func() {
		extconf.TrySync(d)
		aitools.EnsureCodingDefaults(d)
	}()
	go func() {
		if _, err := aitools.SyncRecommended(d, proxy.SystemClient(d), aitools.RecommendedBases); err != nil {
			slog.Warn("mcp recommended prefetch", "error", err)
		}
	}()
	if err := proxylog.SweepIncomplete(d); err != nil {
		slog.Warn("sweep interrupted requests", "error", err)
	}
	settings, err := loadProxySettings(d, dir)
	if err != nil {
		return err
	}
	go logquery.Run(ctx, d)
	wire.Start(ctx, d, version)
	// --ui needs the management API: with the switch off the UI could only answer "disabled".
	if ui && !mgmt.LoadKernelSettings(d).APIEnabled {
		return errors.New("--ui needs the management API, which is disabled in settings (enable it in 设置 → API first)")
	}
	if !settings.Autostart {
		slog.Info("proxy autostart disabled in settings, not starting")
		<-ctx.Done()
		return nil
	}
	host := "127.0.0.1"
	if settings.BindLan {
		host = "0.0.0.0"
	}
	lis, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(settings.Port)))
	if err != nil {
		return fmt.Errorf("start proxy: %w", err)
	}
	logquery.MarkStarted(settings.Port)
	gateway := proxy.New(d)
	defer gateway.Close()
	if ui {
		gateway.Admin.UI = webUI(uiDir)
		// Shells that start the kernel as a child read the address from this line.
		fmt.Printf("AIDOG_KERNEL_LISTEN=http://127.0.0.1:%d/ui/\n", settings.Port)
	}
	server := &http.Server{Handler: gateway, ReadHeaderTimeout: 30 * time.Second}
	served := make(chan error, 1)
	go func() { served <- server.Serve(lis) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	drain, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if server.Shutdown(drain) != nil {
		_ = server.Close()
	}
	return nil
}
