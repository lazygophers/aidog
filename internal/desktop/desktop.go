// Package desktop is the part of the desktop shell that needs no window: environment isolation of
// the sample, the in-process backend, and the channel between the page and the commands.
package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/logquery"
	"github.com/lazygophers/aidog/internal/mgmt"
	"github.com/lazygophers/aidog/internal/notify/wire"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/plugin"
	"github.com/lazygophers/aidog/internal/proxy"
	"github.com/lazygophers/aidog/internal/rest"
	"github.com/lazygophers/aidog/internal/rest2"
	"github.com/lazygophers/aidog/internal/rest4"
	"github.com/lazygophers/aidog/internal/uistate"
)

// Prepare keeps the sample away from the user's data and running app. With a real HOME it moves to
// a temporary one and keeps the database key in a file there (no system keychain).
// AIDOG_SAMPLE_REAL=1 leaves HOME and keychain alone, for the manual drill in a separate account.
// It returns the proxy port: AIDOG_SAMPLE_PORT, else 19750; never 9890.
func Prepare() (uint16, error) {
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
}

// Invoke runs one command; Tauri plugin calls are answered here or refused.
func (s *Service) Invoke(cmd, args string) Reply {
	switch {
	case cmd == "plugin:event|emit":
		var e struct {
			Event   string          `json:"event"`
			Payload json.RawMessage `json:"payload"`
		}
		if err := json.Unmarshal([]byte(args), &e); err != nil {
			return Reply{false, strconv.Quote(err.Error())}
		}
		appctx.Publish(e.Event, e.Payload)
		return Reply{OK: true, Body: "null"}
	case cmd == "plugin:app|version":
		return Reply{true, strconv.Quote(s.version)}
	case strings.HasPrefix(cmd, "plugin:"):
		slog.Info("desktop sample: plugin call refused", "command", cmd)
		return Reply{false, strconv.Quote(cmd + " is not wired into the desktop sample yet")}
	}
	ok, body := s.mgmt.Invoke(cmd, []byte(args))
	if !ok {
		slog.Debug("desktop invoke rejected", "command", cmd, "reply", string(body))
	}
	return Reply{ok, string(body)}
}

// shell is the desktop's AppCtx: events go to the hub, which feeds windows, /api/events and /api/ws.
type shell struct{}

func (shell) Emit(event string, payload any) { appctx.Publish(event, payload) }

func (h shell) ShowPopup(title, body string) bool {
	h.Emit("notif-popup", map[string]string{"title": title, "body": body})
	return true
}

// Backend is the in-process core: database, commands and the gateway.
type Backend struct {
	Service *Service
	db      *db.DB
	port    uint16
	gateway interface{ Close() }
}

// Start opens $HOME/.aidog and listens on 127.0.0.1:port.
// shortcut: the startup list of cmd/aidog-kernel is repeated in part; ticket 40 shares one.
func Start(ctx context.Context, port uint16, version string) (*Backend, error) {
	appctx.Install(shell{})
	rest.Version = version
	d, err := db.OpenAll(filepath.Join(os.Getenv("HOME"), ".aidog"))
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := d.Migrate(); err != nil {
		return nil, err
	}
	if err := platform.Seed(d); err != nil {
		slog.Warn("registry seed", "error", err)
	}
	uistate.Migrate(d, uistate.DefaultRoots())
	plugins := plugin.New(d)
	if err := errors.Join(plugins.InstallBuiltinMiddleware(), plugins.LoadHooks()); err != nil {
		return nil, fmt.Errorf("built-in middleware plugins: %w", err)
	}
	go logquery.Run(ctx, d)
	wire.Start(ctx, d, version)
	gateway := proxy.New(d)
	server := &http.Server{Handler: gateway, ReadHeaderTimeout: 30 * time.Second}
	rest2.Gateway = rest2.NewListener(server)
	if err := rest2.Gateway.Start(port, false); err != nil {
		return nil, fmt.Errorf("start proxy: %w", err)
	}
	return &Backend{Service: &Service{mgmt.New(d), version}, db: d, port: port, gateway: gateway}, nil
}

// MenuBar is the state the status item draws.
func (b *Backend) MenuBar() rest4.MenuBarState { return rest4.MenuBar(b.db, rest2.Gateway.Running()) }

// ToggleProxy starts or stops the listener.
func (b *Backend) ToggleProxy() error {
	if rest2.Gateway.Running() {
		rest2.Gateway.Stop()
		return nil
	}
	return rest2.Gateway.Start(b.port, false)
}

// Close stops listening and closes the database.
func (b *Backend) Close() {
	rest2.Gateway.Stop()
	b.gateway.Close()
	b.db.Close()
}

// Forward hands every event to sink until ctx ends.
func Forward(ctx context.Context, sink func(event, payload string)) {
	ch, cancel := appctx.Subscribe()
	go func() {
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
