package rest2

import (
	"bytes"
	"encoding/json"
	"reflect"
	"time"

	entsql "entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/logdb"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/proxylog"
	"github.com/lazygophers/aidog/internal/extconf"
	"github.com/lazygophers/aidog/internal/logquery"
	"github.com/lazygophers/aidog/internal/mwpkg"
	"github.com/lazygophers/aidog/internal/notify"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/rest"
	"github.com/lazygophers/aidog/internal/router"
)

// BackupOverview is the backup part of the settings overview (no version migration).
type BackupOverview struct {
	Enabled         bool   `json:"enabled"`
	LastBackupAt    int64  `json:"last_backup_at"`
	LastBackupError string `json:"last_backup_error"`
}

// SettingsOverview is settings_overview.
type SettingsOverview struct {
	Proxy                  logquery.ProxyStatusDetail `json:"proxy"`
	AutoUpdateEnabled      bool                       `json:"auto_update_enabled"`
	Backup                 BackupOverview             `json:"backup"`
	ClaudeDeviationCount   uint32                     `json:"claude_deviation_count"`
	PlatformCount          uint32                     `json:"platform_count"`
	GroupCount             uint32                     `json:"group_count"`
	McpServerCount         uint32                     `json:"mcp_server_count"`
	MiddlewareEnabledCount uint32                     `json:"middleware_enabled_count"`
	UnreadNotifications    uint32                     `json:"unread_notifications"`
	DailyBudget            *float64                   `json:"daily_budget"`
}

// plain turns ordered JSON into maps, so that comparison ignores key order as serde_json does.
func plain(v any) any {
	d := json.NewDecoder(bytes.NewReader([]byte(extconf.Compact(v))))
	d.UseNumber()
	var out any
	_ = d.Decode(&out)
	return out
}

// deviation counts the top level keys that differ between the stored configuration and the preset;
// nothing stored counts as not customised.
func deviation(cfg, preset any) (n uint32) {
	c, ok1 := cfg.(map[string]any)
	p, ok2 := preset.(map[string]any)
	if !ok1 || !ok2 || len(c) == 0 {
		return 0
	}
	for k, v := range c {
		if w, ok := p[k]; !ok || !reflect.DeepEqual(v, w) {
			n++
		}
	}
	for k := range p {
		if _, ok := c[k]; !ok {
			n++
		}
	}
	return n
}

func backupOverview(d *db.DB) (o BackupOverview) {
	raw, ok := router.RawSetting(d, "backup", "settings")
	if !ok {
		return o
	}
	var v map[string]any
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.UseNumber()
	_ = dec.Decode(&v)
	o.Enabled, _ = v["enabled"].(bool)
	if n, ok := v["last_backup_at"].(json.Number); ok {
		o.LastBackupAt, _ = n.Int64()
	}
	o.LastBackupError, _ = v["last_backup_error"].(string)
	return o
}

// Overview is settings_overview.
func Overview(d *db.DB) (SettingsOverview, error) {
	o := SettingsOverview{
		Proxy:             logquery.GetProxyStatus(d),
		AutoUpdateEnabled: rest.AutoUpdate(d),
		Backup:            backupOverview(d),
		DailyBudget:       logquery.DailyBudget(d),
	}
	if v, ok := extconf.GetSetting(d, "global", "claude_code"); ok {
		o.ClaudeDeviationCount = deviation(plain(v), plain(extconf.OSSPreset()))
	}
	rules, err := mwpkg.List(d)
	if err != nil {
		return o, err
	}
	for _, r := range rules {
		if r.Enabled {
			o.MiddlewareEnabledCount++
		}
	}
	platforms, err := platform.List(d)
	if err != nil {
		return o, err
	}
	groups, err := platform.ListGroups(d)
	if err != nil {
		return o, err
	}
	o.PlatformCount, o.GroupCount = uint32(len(platforms)), uint32(len(groups))
	servers, err := d.Main.Reader.McpServer.Query().Count(db.Bg)
	if err != nil {
		return o, err
	}
	o.McpServerCount = uint32(servers)
	unread, err := notify.Unread(d)
	o.UnreadNotifications = uint32(max(unread, 0))
	return o, err
}

// TrayPeakStatus is tray_peak_status.
type TrayPeakStatus struct {
	PlatformName string     `json:"platform_name"`
	InPeak       bool       `json:"in_peak"`
	Multiplier   rest.Float `json:"multiplier"`
}

// TrayPeak is the peak state of the platform that served the last request; nil when there is none.
func TrayPeak(d *db.DB) (*TrayPeakStatus, error) {
	// The unary plus keeps SQLite on the created_at order instead of the platform_id index.
	row, err := d.Log.Reader.ProxyLog.Query().Where(proxylog.DeletedAt(0), func(s *entsql.Selector) {
		s.Where(entsql.P(func(b *entsql.Builder) { b.WriteString("+").Ident(s.C(proxylog.FieldPlatformID)).WriteString(" > 0") }))
	}).Order(proxylog.ByCreatedAt(entsql.OrderDesc())).Select(proxylog.FieldPlatformID).First(db.Bg)
	if logdb.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	id := uint64(row.PlatformID)
	p, err := platform.Get(d, id)
	if err != nil || p == nil {
		return nil, nil
	}
	return peakStatus(d, p, time.Now().UnixMilli()), nil
}

func peakStatus(d *db.DB, p *platform.Platform, now int64) *TrayPeakStatus {
	windows := router.PeakFor(d, string(p.PlatformType), p.Extra)
	s := &TrayPeakStatus{PlatformName: p.Name, InPeak: router.InWindow(windows, now, ""), Multiplier: 1}
	if s.InPeak {
		s.Multiplier = rest.Float(router.Multiplier(windows, now, ""))
	}
	return s
}
