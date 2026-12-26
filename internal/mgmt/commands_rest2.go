package mgmt

import (
	"log/slog"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/extconf"
	"github.com/lazygophers/aidog/internal/rest"
	"github.com/lazygophers/aidog/internal/rest2"
	"github.com/lazygophers/aidog/internal/search"
)

// Rust aidog_core: search, settings overview, tray peak, sessions, proxy stop, sub2api reader.
func init() {
	domains = append(domains, restCommands2)
}

// startProxy opens the listener again with the stored bind address (proxy_start).
func startProxy(d *db.DB, port uint16) error {
	s, err := rest.Proxy(d)
	if err != nil {
		return err
	}
	if rest2.Gateway == nil {
		return &Error{500, map[string]any{"kind": "other", "port": port, "message": "proxy already running"}}
	}
	if err := rest2.Gateway.Start(port, s.BindLan); err != nil {
		return &Error{500, map[string]any{"kind": "other", "port": port, "message": err.Error()}}
	}
	// The group settings follow the port just opened, not the stored one.
	if _, err := extconf.Sync(d, int(port)); err != nil {
		slog.Warn("sync group settings failed", "error", err)
	}
	appctx.Emit("tray-refresh", nil)
	return nil
}

func stopProxy() {
	if rest2.Gateway != nil {
		rest2.Gateway.Stop()
	}
	appctx.Emit("tray-refresh", nil)
}

func restCommands2(d *db.DB) []Command {
	return []Command{
		query("search_sources", func(any) (any, error) { return rest2.SearchSources(), nil }),
		query("search_source_stats", func(any) (any, error) { return rest2.SearchSourceStats(d) }),
		query("search_searx_instances", func(any) (any, error) { return search.RefreshSearxInstances() }),
		query("search_searx_test", with1("url", func(url string) (any, error) { return search.ProbeInstance(url) })),

		query("settings_overview", func(any) (any, error) { return rest2.Overview(d) }),
		query("tray_peak_status", func(any) (any, error) { return rest2.TrayPeak(d) }),

		query("session_installed_clients", func(any) (any, error) { return rest2.InstalledClients(), nil }),
		mutate("session_resume", with3("client_code", "session_id", "workdir", func(client, sid, workdir string) (any, error) {
			return rest2.SessionResume(d, client, sid, workdir)
		})),
		mutate("session_open_terminal", with2("session_id", "group_key", func(sid, group string) (any, error) {
			return nil, rest2.OpenTerminal(sid, group)
		})),

		mutate("proxy_stop", func(any) (any, error) { stopProxy(); return nil, nil }),
		mutate("proxy_set_bind_lan", with1("enabled", func(v bool) (any, error) {
			if err := rest.EditProxy(d, func(s *rest.ProxySettings) { s.BindLan = v }); err != nil {
				return nil, err
			}
			// The address is read when binding, so a running proxy restarts.
			if rest2.Gateway == nil || !rest2.Gateway.Running() {
				return nil, nil
			}
			s, err := rest.Proxy(d)
			if err != nil {
				return nil, err
			}
			stopProxy()
			return nil, startProxy(d, s.Port)
		})),

		query("sub2api_parse", with1("json_text", func(text string) (any, error) { return rest2.ParseSub2API(text) })),
		query("sub2api_read_file", with1("path", func(path string) (any, error) { return rest2.ReadSub2APIFile(path) })),
	}
}
