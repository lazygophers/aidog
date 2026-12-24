package logquery

// Retention: the cleanup chain, its schedule, the settings and the one-time statistic repairs.
// Port of Rust proxy_cmd/proxy_log.rs, aidog_db/src/maintenance.rs and aidog_stats/src/stats_agg.rs.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

// RetentionUnit is hour, day (default) or week.
type RetentionUnit string

func (u RetentionUnit) secs(v uint32) int64 {
	switch u {
	case "hour":
		return 3600 * int64(v)
	case "week":
		return 604800 * int64(v)
	}
	return 86400 * int64(v)
}

// LogSettings is setting proxy/logging.
type LogSettings struct {
	LogUserRequest               bool          `json:"log_user_request"`
	LogUpstreamRequest           bool          `json:"log_upstream_request"`
	UserRequestRetentionDays     uint32        `json:"user_request_retention_days"`
	UpstreamRequestRetentionDays uint32        `json:"upstream_request_retention_days"`
	RetentionDays                uint32        `json:"retention_days"`
	UserRequestRetentionUnit     RetentionUnit `json:"user_request_retention_unit"`
	UpstreamRequestRetentionUnit RetentionUnit `json:"upstream_request_retention_unit"`
	RetentionUnit                RetentionUnit `json:"retention_unit"`
}

// StoredLogDefaults are what a stored value takes for its missing fields.
func StoredLogDefaults() LogSettings {
	return LogSettings{false, false, 7, 7, 90, "day", "day", "day"}
}

// GetLogSettings: nothing stored, or an unreadable value, means six hours everywhere.
func GetLogSettings(d *db.DB) LogSettings {
	s := setting(d, "proxy", "logging", LogSettings{false, false, 6, 6, 6, "hour", "hour", "hour"}, StoredLogDefaults())
	for _, u := range []RetentionUnit{s.UserRequestRetentionUnit, s.UpstreamRequestRetentionUnit, s.RetentionUnit} {
		if u != "hour" && u != "day" && u != "week" {
			return LogSettings{false, false, 6, 6, 6, "hour", "hour", "hour"}
		}
	}
	return s
}

var wake = make(chan struct{}, 1)

// SetLogSettings stores the settings, cleans up at once and restarts the schedule.
func SetLogSettings(d *db.DB, s LogSettings) error {
	if err := saveSetting(d, "proxy", "logging", s); err != nil {
		return err
	}
	RunRetention(d, s)
	select {
	case wake <- struct{}{}:
	default:
	}
	return nil
}

// Interval is a quarter of the shortest retention, between a minute and a day.
func (s LogSettings) Interval() time.Duration {
	var shortest int64
	for _, v := range []int64{s.UserRequestRetentionUnit.secs(s.UserRequestRetentionDays),
		s.UpstreamRequestRetentionUnit.secs(s.UpstreamRequestRetentionDays), s.RetentionUnit.secs(s.RetentionDays)} {
		if v > 0 && (shortest == 0 || v < shortest) {
			shortest = v
		}
	}
	if shortest == 0 {
		return 24 * time.Hour
	}
	return time.Duration(min(max(shortest/4, 60), 24*3600)) * time.Second
}

// batched repeats a statement until it changes nothing, so writers get in between.
func batched(h *sql.DB, q string, args ...any) error {
	for {
		res, err := h.Exec(q, args...)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// The raw columns of each side, as the catalog of internal/proxylog assigns them.
var (
	userRaw     = []string{"request_headers", "request_body", "request_url", "user_response_headers", "user_response_body"}
	upstreamRaw = []string{"upstream_request_headers", "upstream_request_body", "response_body", "upstream_request_url", "upstream_response_headers", "field_trace"}
)

// clearSide empties one side's raw columns of the rows older than cutoff.
func clearSide(d *db.DB, cutoff int64, columns []string) error {
	clear := func(table string, cols []string) error {
		return batched(d.Log.Write, "UPDATE "+table+" SET "+strings.Join(cols, " = '', ")+" = '' WHERE rowid IN (SELECT rowid FROM "+table+
			" WHERE created_at < ? AND ("+strings.Join(cols, " != '' OR ")+" != '') LIMIT 200)", cutoff)
	}
	if err := clear("proxy_log", columns); err != nil {
		return err
	}
	// request_log has no field_trace.
	return clear("request_log", columns[:5])
}

// incrementalVacuum returns up to pages free pages (0 = all); the pragma frees one per step.
func incrementalVacuum(h *sql.DB, pages int) {
	rows, err := h.Query(fmt.Sprintf("PRAGMA incremental_vacuum(%d)", pages))
	if err == nil {
		for rows.Next() {
		}
		err = rows.Err()
		rows.Close()
	}
	warn("incremental_vacuum failed", err)
}

func exec(h *sql.DB, q string, args ...any) error {
	_, err := h.Exec(q, args...)
	return err
}

// deleteBefore deletes the rows older than secs; 0 keeps everything.
func deleteBefore(h *sql.DB, table, column string, secs int64, vacuum bool) error {
	if secs == 0 {
		return nil
	}
	err := exec(h, "DELETE FROM "+table+" WHERE "+column+" < ?", nowMs()-secs*1000)
	if err == nil && vacuum {
		incrementalVacuum(h, 100)
	}
	return err
}

// CleanupClientUsage is one cleanup of client_usage.db with n days kept (0 = skip).
func CleanupClientUsage(d *db.DB, n uint32) error { return cleanupClientUsage(d, n) }

func cleanupClientUsage(d *db.DB, n uint32) error {
	if n == 0 {
		return nil
	}
	cutoff := nowMs() - int64(n)*dayMs
	h := d.ClientUsage.Write
	if err := exec(h, "DELETE FROM client_call WHERE call_time_ms < ?", cutoff); err != nil {
		return err
	}
	if err := exec(h, "DELETE FROM client_session WHERE NOT EXISTS (SELECT 1 FROM client_call c WHERE c.client_code = client_session.client_code AND c.session_id = client_session.session_id)"); err != nil {
		return err
	}
	return exec(h, "DELETE FROM client_session_hidden WHERE hidden_at < ? AND NOT EXISTS (SELECT 1 FROM client_session s WHERE s.client_code = client_session_hidden.client_code AND s.session_id = client_session_hidden.session_id)", cutoff)
}

// RunRetention applies every retention rule; a failing step is logged and the rest still run.
// BeforeRetention runs first in every cleanup pass; the shell sets it to the plugin old-version cleanup (Rust run_retention_cleanup).
var BeforeRetention func()

func RunRetention(d *db.DB, s LogSettings) {
	if BeforeRetention != nil {
		BeforeRetention()
	}
	if secs := s.UserRequestRetentionUnit.secs(s.UserRequestRetentionDays); secs > 0 {
		warn("cleanup user_request fields failed", clearSide(d, nowMs()-secs*1000, userRaw))
	}
	if secs := s.UpstreamRequestRetentionUnit.secs(s.UpstreamRequestRetentionDays); secs > 0 {
		warn("cleanup upstream_request fields failed", clearSide(d, nowMs()-secs*1000, upstreamRaw))
	}
	if secs := s.RetentionUnit.secs(s.RetentionDays); secs > 0 {
		cutoff := nowMs() - secs*1000
		err := batched(d.Log.Write, "DELETE FROM proxy_log WHERE rowid IN (SELECT rowid FROM proxy_log WHERE created_at < ? AND deleted_at = 0 LIMIT 1000)", cutoff)
		if err == nil {
			err = batched(d.Log.Write, "DELETE FROM request_log WHERE rowid IN (SELECT rowid FROM request_log WHERE created_at < ? LIMIT 1000)", cutoff)
		}
		if err == nil {
			incrementalVacuum(d.Log.Write, 100)
			_ = exec(d.Log.Write, "ANALYZE proxy_log")
		}
		warn("cleanup proxy_logs failed", err)
		warn("cleanup quota_snapshots failed", deleteBefore(d.Main.Write, "quota_snapshot", "created_at", secs, true))
		warn("cleanup tier snapshots failed", deleteBefore(d.Main.Write, "quota_tier_snapshot", "queried_at", secs, false))
	}
	warn("cleanup api_call_log failed", deleteBefore(d.Log.Write, "api_call_log", "created_at", 7*86400, false))
	warn("cleanup tool_log failed", cleanupToolLogs(d, ToolLogRetentionDays(d)))
	warn("cleanup client_usage failed", cleanupClientUsage(d, days(d, "client_usage", 90)))
	if err := batched(d.Log.Write, "DELETE FROM proxy_log WHERE rowid IN (SELECT rowid FROM proxy_log WHERE deleted_at != 0 LIMIT 1000)"); err != nil {
		warn("purge deleted proxy_logs failed", err)
	} else {
		incrementalVacuum(d.Log.Write, 100)
	}
}

// CleanupEstimate is not generated: tsgen cannot write a blank doc line as ts-rs did.
type CleanupEstimate struct {
	// 超过整行保留期、下次清理会被物理删除的行数（保留期=0 时恒为 0）
	OverdueRows int64 `json:"overdue_rows"`
	// 上述行的四个 body 列字节总和（request/upstream_request/response/user_response）
	OverdueBodyBytes int64 `json:"overdue_body_bytes"`
	// log.db 当前大小（page_count × page_size，不含 WAL）
	DbSizeBytes int64 `json:"db_size_bytes"`
}

func EstimateCleanup(d *db.DB, s LogSettings) (e CleanupEstimate, err error) {
	if secs := s.RetentionUnit.secs(s.RetentionDays); secs > 0 {
		err = d.Log.Read.QueryRow("SELECT COUNT(*), COALESCE(SUM(length(CAST(request_body AS BLOB)) + length(CAST(upstream_request_body AS BLOB)) "+
			"+ length(CAST(response_body AS BLOB)) + length(CAST(user_response_body AS BLOB))), 0) FROM proxy_log WHERE created_at < ? AND deleted_at = 0",
			nowMs()-secs*1000).Scan(&e.OverdueRows, &e.OverdueBodyBytes)
		if err != nil {
			return e, fmt.Errorf("estimate cleanup: %w", err)
		}
	}
	var pages, size int64
	if err = d.Log.Read.QueryRow("PRAGMA page_count").Scan(&pages); err == nil {
		err = d.Log.Read.QueryRow("PRAGMA page_size").Scan(&size)
	}
	if err != nil {
		return e, fmt.Errorf("estimate cleanup: %w", err)
	}
	e.DbSizeBytes = pages * size
	return e, nil
}

// 统计聚合表设置（settings 表 scope="stats" key="settings"）。
//
//tsgen:export
type StatsSettings struct {
	// stats_agg_hourly 聚合行保留天数；0 = 永久保留。默认 365。
	RetentionDays uint32 `json:"retention_days"`
}

func GetStatsSettings(d *db.DB) StatsSettings {
	def := StatsSettings{365}
	return setting(d, "stats", "settings", def, def)
}

func cleanupStatsAgg(d *db.DB, s StatsSettings) error {
	return deleteBefore(d.Main.Write, "stats_agg_hourly", "created_at", 86400*int64(s.RetentionDays), true)
}

func SetStatsSettings(d *db.DB, s StatsSettings) error {
	if err := saveSetting(d, "stats", "settings", s); err != nil {
		return err
	}
	warn("cleanup stats_agg failed", cleanupStatsAgg(d, s))
	return nil
}

// vacuumByFreeRatio rebuilds a file a quarter of which is free, else returns its free pages.
func vacuumByFreeRatio(h *sql.DB) error {
	var free, pages int64
	if err := h.QueryRow("PRAGMA freelist_count").Scan(&free); err != nil {
		return err
	}
	if err := h.QueryRow("PRAGMA page_count").Scan(&pages); err != nil {
		return err
	}
	if pages > 0 && float64(free) >= float64(pages)*0.25 {
		_ = exec(h, "PRAGMA wal_checkpoint(TRUNCATE)")
		if err := exec(h, "VACUUM"); err != nil {
			return err
		}
		_ = exec(h, "ANALYZE")
		return nil
	}
	incrementalVacuum(h, 0)
	return nil
}

// ScheduledPass is one round of the periodic maintenance.
func ScheduledPass(d *db.DB) {
	// Soft-deleted rows older than three days.
	cutoff := nowMs() - 3*dayMs
	for _, t := range []struct {
		h     *sql.DB
		table string
	}{{d.Main.Write, "setting"}, {d.Platform.Write, "platform"}, {d.Platform.Write, `"group"`}, {d.Platform.Write, "group_platform"}, {d.Log.Write, "proxy_log"}} {
		warn("purge soft deleted "+t.table, exec(t.h, "DELETE FROM "+t.table+" WHERE deleted_at > 0 AND deleted_at < ?", cutoff))
	}
	inbox := struct {
		Days uint32 `json:"inbox_retention_days"`
	}{7}
	inbox = setting(d, "notification", "settings", inbox, inbox)
	warn("cleanup notifications failed", deleteBefore(d.Log.Write, "notification", "created_at", 86400*int64(inbox.Days), true))
	warn("cleanup session_name_cache failed", exec(d.Main.Write, "DELETE FROM session_name_cache WHERE updated_at < ?", nowMs()/1000-30*86400))
	warn("cleanup stats_agg failed", cleanupStatsAgg(d, GetStatsSettings(d)))
	RunRetention(d, GetLogSettings(d))
	for _, h := range []*sql.DB{d.Main.Write, d.Platform.Write, d.Log.Write} {
		warn("scheduled vacuum failed", vacuumByFreeRatio(h))
	}
}

// Run repairs the aggregate once, then keeps the schedule until ctx ends.
func Run(ctx context.Context, d *db.DB) {
	warn("stats_agg one-time rebuild failed", repairOnce(d, "agg_rebuild_v1", false))
	warn("stats_agg count_tokens correction failed", repairOnce(d, "agg_count_tokens_excluded_v1", true))
	for ctx.Err() == nil {
		timer := time.NewTimer(GetLogSettings(d).Interval())
		select {
		case <-ctx.Done():
		case <-wake: // only the period is recomputed
		case <-timer.C:
			ScheduledPass(d)
		}
		timer.Stop()
	}
}

func repairOnce(d *db.DB, key string, dropOrphans bool) error {
	if v, ok := router.RawSetting(d, "stats", key); ok && v == "true" {
		return nil
	}
	if err := Rebuild(d, dropOrphans); err != nil {
		return err
	}
	b, _ := json.Marshal(true)
	if err := db.SetSetting(d, "stats", key, string(b)); err != nil {
		return err
	}
	router.InvalidateSettings(d)
	return nil
}

type aggKey struct {
	hour, model, group      string
	platform                int64
	client, reqModel, class string
}

// Rebuild overwrites the buckets covered by proxy_log; dropOrphans also removes the others.
func Rebuild(d *db.DB, dropOrphans bool) error {
	auto, err := db.AutoFromMap(d)
	if err != nil {
		return fmt.Errorf("rebuild stats agg load auto_map: %w", err)
	}
	agg := map[aggKey]*sum{}
	_, err = collect(d.Log.Read, func(rows *sql.Rows) (struct{}, error) {
		var k aggKey
		var row sum
		var created, status int64
		err := rows.Scan(&created, &k.model, &k.group, &k.platform, &status, &row.in, &row.out, &row.cache, &row.cost, &row.dur, &k.client, &k.reqModel, &k.class)
		if err != nil {
			return struct{}{}, err
		}
		k.platform = lookup{auto: auto}.eff(k.platform, k.group)
		k.hour = db.HourKey(created)
		row.req = 1
		if status >= 200 && status < 300 {
			row.succ = 1
		} else {
			row.fail = 1
		}
		if agg[k] == nil {
			agg[k] = &sum{}
		}
		agg[k].add(row)
		return struct{}{}, nil
	}, "SELECT created_at, CASE WHEN actual_model != '' THEN actual_model ELSE model END, group_key, platform_id, status_code, "+
		"COALESCE(input_tokens, 0), COALESCE(output_tokens, 0), COALESCE(cache_tokens, 0), COALESCE(est_cost, 0.0), COALESCE(duration_ms, 0), "+
		"client, model, request_class FROM proxy_log WHERE deleted_at = 0 AND request_url NOT LIKE '%count_tokens%'")
	if err != nil {
		return fmt.Errorf("rebuild stats agg aggregate: %w", err)
	}
	tx, err := d.Main.Write.Begin()
	if err != nil {
		return fmt.Errorf("rebuild stats agg: %w", err)
	}
	defer tx.Rollback()
	// Rows of the older shapes would be counted twice: drop them all before writing any new one.
	for k := range agg {
		if _, err := tx.Exec("DELETE FROM stats_agg_hourly WHERE time_hour = ?1 AND model = ?2 AND group_key = ?3 AND platform_id = ?4 "+
			"AND ((client = '' AND req_model = '') OR (client = ?5 AND req_model = ?6 AND request_class = ''))",
			k.hour, k.model, k.group, k.platform, k.client, k.reqModel); err != nil {
			return fmt.Errorf("rebuild stats agg: %w", err)
		}
	}
	now := nowMs()
	for k, s := range agg {
		if _, err := tx.Exec(`INSERT INTO stats_agg_hourly (time_hour, model, group_key, platform_id, client, req_model, request_class,
			request_count, success_count, error_count, sum_input_tokens, sum_output_tokens, sum_cache_tokens, sum_est_cost, sum_duration_ms,
			created_at, updated_at, deleted_at) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11,?12,?13,?14,?15,?16,?16,0)
			ON CONFLICT(time_hour, model, group_key, platform_id, client, req_model, request_class) DO UPDATE SET
			request_count = excluded.request_count, success_count = excluded.success_count, error_count = excluded.error_count,
			sum_input_tokens = excluded.sum_input_tokens, sum_output_tokens = excluded.sum_output_tokens,
			sum_cache_tokens = excluded.sum_cache_tokens, sum_est_cost = excluded.sum_est_cost,
			sum_duration_ms = excluded.sum_duration_ms, updated_at = excluded.updated_at`,
			k.hour, k.model, k.group, k.platform, k.client, k.reqModel, k.class, s.req, s.succ, s.fail, s.in, s.out, s.cache, s.cost, s.dur, now); err != nil {
			return fmt.Errorf("rebuild stats agg: %w", err)
		}
	}
	if dropOrphans {
		rows, err := tx.Query("SELECT time_hour, model, group_key, platform_id, client, req_model, request_class FROM stats_agg_hourly")
		if err != nil {
			return fmt.Errorf("correct count_tokens agg: %w", err)
		}
		var orphans []aggKey
		for rows.Next() {
			var k aggKey
			if err := rows.Scan(&k.hour, &k.model, &k.group, &k.platform, &k.client, &k.reqModel, &k.class); err != nil {
				rows.Close()
				return fmt.Errorf("correct count_tokens agg: %w", err)
			}
			if agg[k] == nil {
				orphans = append(orphans, k)
			}
		}
		rows.Close()
		for _, k := range orphans {
			if _, err := tx.Exec("DELETE FROM stats_agg_hourly WHERE time_hour = ? AND model = ? AND group_key = ? AND platform_id = ? AND client = ? AND req_model = ? AND request_class = ?",
				k.hour, k.model, k.group, k.platform, k.client, k.reqModel, k.class); err != nil {
				return fmt.Errorf("correct count_tokens agg: %w", err)
			}
		}
	}
	return tx.Commit()
}
