package rest

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"sync"
	"time"

	"github.com/lazygophers/aidog/internal/aitools"
	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/billing"
	"github.com/lazygophers/aidog/internal/clientusage"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/router"
	"github.com/lazygophers/aidog/internal/search"
)

// Version is the app version the kernel was built with.
var Version = "dev"

// AboutInfo is about_info.
type AboutInfo struct {
	AppVersion   string `json:"app_version"`
	TauriVersion string `json:"tauri_version"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	Family       string `json:"family"`
	Profile      string `json:"profile"`
	GitCommit    string `json:"git_commit"`
	BuildTime    string `json:"build_time"`
}

// About is about_info; OS and architecture use the names macos / windows / linux and x86_64 / aarch64.
func About() AboutInfo {
	name := func(v string, m map[string]string) string {
		if n, ok := m[v]; ok {
			return n
		}
		return v
	}
	a := AboutInfo{AppVersion: Version, TauriVersion: "headless",
		OS:     name(runtime.GOOS, map[string]string{"darwin": "macos"}),
		Arch:   name(runtime.GOARCH, map[string]string{"amd64": "x86_64", "arm64": "aarch64", "386": "x86"}),
		Family: "unix", Profile: "release", GitCommit: "unknown", BuildTime: "0"}
	if runtime.GOOS == "windows" {
		a.Family = "windows"
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			switch {
			case s.Key == "vcs.revision" && len(s.Value) >= 9:
				a.GitCommit = s.Value[:9]
			case s.Key == "vcs.time":
				if t, err := time.Parse(time.RFC3339, s.Value); err == nil {
					// shortcut: commit time stands in for build time; inject with -ldflags if it matters.
					a.BuildTime = strconv.FormatInt(t.Unix(), 10)
				}
			}
		}
	}
	if exe, err := os.Executable(); err == nil && a.BuildTime == "0" {
		if i, err := os.Stat(exe); err == nil {
			a.BuildTime = strconv.FormatInt(i.ModTime().Unix(), 10)
		}
	}
	return a
}

// UpdateSettingsInfo is update_settings_get.
type UpdateSettingsInfo struct {
	AutoUpdateEnabled bool    `json:"auto_update_enabled"`
	AppVersion        string  `json:"app_version"`
	KernelVersion     string  `json:"kernel_version"`
	LastCheckAt       *int64  `json:"last_check_at"`
	PendingVersion    *string `json:"pending_version"`
}

// UpdateSettings is update_settings_get.
func UpdateSettings(d *db.DB) UpdateSettingsInfo {
	out := UpdateSettingsInfo{AutoUpdateEnabled: AutoUpdate(d), AppVersion: Version, KernelVersion: Version}
	v, _ := setting(d, "app", "last_update_check")
	if n, ok := v.(json.Number); ok {
		if i, err := n.Int64(); err == nil {
			out.LastCheckAt = &i
		}
	}
	v, _ = setting(d, "app", "pending_update_version")
	if s, ok := v.(string); ok {
		out.PendingVersion = &s
	}
	return out
}

var workbenchChange sync.Mutex

// SetWorkbench is workbench_enabled_set: one feature, or the whole switch and every feature.
func SetWorkbench(d *db.DB, enabled bool, feature *string) error {
	workbenchChange.Lock()
	defer workbenchChange.Unlock()
	keys := []string{"workbench_enabled"}
	if feature != nil {
		key, err := featureKey(*feature)
		if err != nil {
			return err
		}
		keys = []string{key}
	} else {
		for _, f := range features {
			keys = append(keys, "workbench_enabled_"+f)
		}
	}
	for _, k := range keys {
		if err := put(d, "global", k, enabled); err != nil {
			return err
		}
	}
	if !enabled && (feature == nil || *feature == "plugins") {
		aitools.StopPluginWatcher()
	}
	if feature == nil || *feature == "client_usage" {
		clientusage.SyncWatchers(d)
	}
	if feature != nil {
		appctx.Emit("workbench-feature-changed", map[string]any{"feature": *feature, "enabled": enabled})
	} else {
		appctx.Emit("workbench-enabled-changed", enabled)
	}
	return nil
}

type serviceConfig struct {
	Keys []string `json:"keys"`
}

type searchView struct {
	Enabled     bool                     `json:"enabled"`
	Sources     []string                 `json:"sources"`
	Mode        string                   `json:"mode"`
	Services    map[string]serviceConfig `json:"services"`
	SearxngURLs []string                 `json:"searxng_base_urls"`
}

type fetchView struct {
	Enabled bool   `json:"enabled"`
	Format  string `json:"format"`
}

// McpToolsView is mcp_tools/settings in the shape the UI reads.
type McpToolsView struct {
	Search searchView `json:"search"`
	Fetch  fetchView  `json:"fetch"`
}

// McpToolsSettings is mcp_tools_settings_get; an old search shape is migrated and written back.
func McpToolsSettings(d *db.DB) McpToolsView {
	raw, _ := router.RawSetting(d, "mcp_tools", "settings")
	s, migrated := search.ParseSettings(raw)
	if migrated != nil {
		if err := db.SetSetting(d, "mcp_tools", "settings", string(migrated)); err != nil {
			slog.Warn("write back migrated mcp_tools settings failed", "error", err)
		}
		router.InvalidateSettings(d)
	}
	c := s.Search
	v := McpToolsView{searchView{c.Enabled, append([]string{}, c.Sources...), "sequential", map[string]serviceConfig{}, append([]string{}, c.SearxngURLs...)},
		fetchView{s.FetchEnabled, s.FetchFormat}}
	if c.Parallel {
		v.Search.Mode = "parallel"
	}
	for id, keys := range c.Services {
		v.Search.Services[id] = serviceConfig{append([]string{}, keys...)}
	}
	return v
}

// CompactResult is db_compact.
type CompactResult struct {
	BeforeBytes int64 `json:"before_bytes"`
	AfterBytes  int64 `json:"after_bytes"`
}

func size(h *sql.DB) (int64, error) {
	var pages, page int64
	if err := h.QueryRow("PRAGMA page_count").Scan(&pages); err != nil {
		return 0, err
	}
	err := h.QueryRow("PRAGMA page_size").Scan(&page)
	return pages * page, err
}

// Compact is db_compact: VACUUM the main, platform and log databases.
func Compact(d *db.DB) (r CompactResult, err error) {
	for _, h := range []struct {
		name string
		db   db.Handle
	}{{"main", d.Main}, {"platform", d.Platform}, {"proxy_log", d.Log}} {
		before, err := size(h.db.Write)
		if err == nil {
			_, _ = h.db.Write.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
			_, err = h.db.Write.Exec("VACUUM")
		}
		var after int64
		if err == nil {
			_, _ = h.db.Write.Exec("ANALYZE")
			after, err = size(h.db.Write)
		}
		if err != nil {
			return r, fmt.Errorf("compact %s database: %w", h.name, err)
		}
		r.BeforeBytes += before
		r.AfterBytes += after
	}
	return r, nil
}

// SimulatorEstCost is the reply of simulator_est_cost.
type SimulatorEstCost struct {
	EstCost     Float  `json:"est_cost"`
	PriceSource string `json:"price_source"`
	IsPeak      bool   `json:"is_peak"`
	Multiplier  Float  `json:"multiplier"`
}

// Estimate is simulator_est_cost.
func Estimate(d *db.DB, platformID int64, model string, usage billing.Usage, at *int64) (*SimulatorEstCost, error) {
	p, err := platform.Get(d, uint64(platformID))
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, fmt.Errorf("platform %d not found", platformID)
	}
	now := time.Now().UnixMilli()
	if at != nil {
		now = *at
	}
	c := billing.EstCost(d, billing.Call{Model: model, PlatformType: platform.WireName(p.PlatformType), Extra: p.Extra,
		Usage: usage, PlatformID: platformID, CreatedAt: now})
	return &SimulatorEstCost{Float(c.Cost), c.Source, c.IsPeak, Float(c.Multiplier)}, nil
}
