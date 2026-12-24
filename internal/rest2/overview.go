package rest2

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"github.com/lazygophers/aidog/internal/db"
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
	if err := d.Main.Read.QueryRow("SELECT COUNT(*) FROM mcp_server").Scan(&o.McpServerCount); err != nil {
		return o, err
	}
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
	var id uint64
	err := d.Log.Read.QueryRow("SELECT platform_id FROM proxy_log WHERE deleted_at = 0 AND +platform_id > 0 ORDER BY created_at DESC LIMIT 1").Scan(&id)
	if isNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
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

func isNoRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }
