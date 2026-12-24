package db

// stats_agg_hourly writes. Port of Rust aidog_stats/src/stats_agg.rs::upsert_stats_agg.

import (
	"database/sql"
	"log/slog"
	"net/url"
	"strings"
	"time"

	sqlite3 "github.com/mattn/go-sqlite3"
)

// AutoFromMap maps an auto group's group_key to its source platform id (load_auto_from_map).
func AutoFromMap(d *DB) (map[string]int64, error) {
	out := map[string]int64{}
	rows, err := d.Platform.Read.Query(`SELECT group_key, CAST(auto_from_platform AS INTEGER) FROM "group" WHERE auto_from_platform != '' AND deleted_at = 0`)
	if err != nil {
		return out, nil // as Rust: no table means no mapping
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var id int64
		if err := rows.Scan(&k, &id); err != nil {
			return nil, err
		}
		out[k] = id
	}
	return out, rows.Err()
}

// HourKey is the local hour bucket of a unix millisecond time.
func HourKey(ms int64) string { return time.UnixMilli(ms).Format("2006-01-02 15") + ":00:00" }

// IsCountTokens reports the /v1/messages/count_tokens sub-endpoint, which no statistic counts.
func IsCountTokens(url string) bool {
	i := strings.Index(url, "/proxy")
	if i >= 0 {
		url = url[i+len("/proxy"):]
	}
	return strings.HasSuffix(strings.TrimRight(url, "/"), "/v1/messages/count_tokens")
}

// StatsInput is one finished request as the hourly aggregate counts it.
type StatsInput struct {
	CreatedAt                                         int64
	Model, GroupKey                                   string
	PlatformID                                        int64
	Client, ReqModel, RequestClass                    string
	StatusCode, InputTokens, OutputTokens, CacheToken int64
	EstCost                                           float64
	DurationMs                                        int64
}

// CountRequest is UpsertStatsAgg for the log writer: a failure only warns.
func CountRequest(d *DB, in StatsInput) {
	if err := UpsertStatsAgg(d, in); err != nil {
		slog.Warn("stats_agg upsert failed", "model", in.Model, "error", err)
	}
}

// UpsertStatsAgg adds one request to its hour bucket. A zero platform id is traced back to the
// source platform of an auto group.
func UpsertStatsAgg(d *DB, in StatsInput) error {
	pid := in.PlatformID
	if pid == 0 {
		m, err := AutoFromMap(d)
		if err != nil {
			return err
		}
		pid = m[in.GroupKey]
	}
	success, failed := 0, 1
	if in.StatusCode >= 200 && in.StatusCode < 300 {
		success, failed = 1, 0
	}
	_, err := d.Main.Write.Exec(`INSERT INTO stats_agg_hourly
		(time_hour, model, group_key, platform_id, client, req_model, request_class, request_count, success_count, error_count,
		 sum_input_tokens, sum_output_tokens, sum_cache_tokens, sum_est_cost, sum_duration_ms, created_at, updated_at, deleted_at)
		VALUES (strftime('%Y-%m-%d %H:00:00', ?1/1000, 'unixepoch', 'localtime'), ?2, ?3, ?4, ?13, ?14, ?15, 1, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?12, 0)
		ON CONFLICT(time_hour, model, group_key, platform_id, client, req_model, request_class) DO UPDATE SET
		 request_count = request_count + 1, success_count = success_count + ?5, error_count = error_count + ?6,
		 sum_input_tokens = sum_input_tokens + ?7, sum_output_tokens = sum_output_tokens + ?8,
		 sum_cache_tokens = sum_cache_tokens + ?9, sum_est_cost = sum_est_cost + ?10,
		 sum_duration_ms = sum_duration_ms + ?11, updated_at = ?12`,
		in.CreatedAt, in.Model, in.GroupKey, pid, success, failed, in.InputTokens, in.OutputTokens, in.CacheToken, in.EstCost, in.DurationMs,
		time.Now().UnixMilli(), in.Client, in.ReqModel, in.RequestClass)
	return err
}

// ForeignText reads one text value from another program's unencrypted SQLite file, read-only.
func ForeignText(path, query, arg string) (string, bool) {
	uri := (&url.URL{Scheme: "file", Path: path}).String() + "?mode=ro&_busy_timeout=200"
	d := sql.OpenDB(connector{drv: &sqlite3.SQLiteDriver{}, path: uri})
	defer d.Close()
	var s string
	return s, d.QueryRow(query, arg).Scan(&s) == nil
}
