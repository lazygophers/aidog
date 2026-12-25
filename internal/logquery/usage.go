package logquery

// Usage statistics of platforms and groups. Port of Rust aidog_stats/src/usage_stats.rs.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/lazygophers/aidog/internal/db"
)

// dayStart is local midnight of the day of now.
func dayStart(now int64) int64 {
	t := time.UnixMilli(now)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local).UnixMilli()
}

func todayKey() string { return time.UnixMilli(nowMs()).Format("2006-01-02") + " 00:00:00" }

// percentile is the nearest-rank value of a sorted, non-empty list.
func percentile(sorted []float64, p float64) float64 {
	i := int(math.Ceil(p * float64(len(sorted))))
	return sorted[min(max(i, 1), len(sorted))-1]
}

// UsageStats are the totals of one platform or group.
type UsageStats struct {
	TotalRequests     int64    `json:"total_requests"`
	SuccessCount      int64    `json:"success_count"`
	TotalInputTokens  int64    `json:"total_input_tokens"`
	TotalOutputTokens int64    `json:"total_output_tokens"`
	TotalCacheTokens  int64    `json:"total_cache_tokens"`
	CacheRate         float64  `json:"cache_rate"`
	RecentFailures    int64    `json:"recent_failures"`
	RecentTotal       int64    `json:"recent_total"`
	TotalCost         float64  `json:"total_cost"`
	TodayTokens       int64    `json:"today_tokens"`
	TodayCost         float64  `json:"today_cost"`
	TodayRequests     int64    `json:"today_requests"`
	TodaySuccess      int64    `json:"today_success"`
	LatencyP50Ms      *float64 `json:"latency_p50_ms"`
	TodayFailRate     float64  `json:"today_fail_rate"`
}

const aggTotals = "COALESCE(SUM(request_count), 0), COALESCE(SUM(success_count), 0), COALESCE(SUM(sum_input_tokens), 0), " +
	"COALESCE(SUM(sum_output_tokens), 0), COALESCE(SUM(sum_cache_tokens), 0), COALESCE(SUM(sum_est_cost), 0.0)"

// aggToday binds today's hour key four times.
const aggToday = "COALESCE(SUM(CASE WHEN time_hour >= ?1 THEN sum_input_tokens + sum_output_tokens ELSE 0 END), 0), " +
	"COALESCE(SUM(CASE WHEN time_hour >= ?1 THEN sum_est_cost ELSE 0.0 END), 0.0), " +
	"COALESCE(SUM(CASE WHEN time_hour >= ?1 THEN request_count ELSE 0 END), 0), " +
	"COALESCE(SUM(CASE WHEN time_hour >= ?1 THEN success_count ELSE 0 END), 0)"

func (s *UsageStats) dest() []any {
	return []any{&s.TotalRequests, &s.SuccessCount, &s.TotalInputTokens, &s.TotalOutputTokens, &s.TotalCacheTokens, &s.TotalCost,
		&s.TodayTokens, &s.TodayCost, &s.TodayRequests, &s.TodaySuccess}
}

func (s *UsageStats) rates() {
	if in := s.TotalInputTokens + s.TotalCacheTokens; in > 0 {
		s.CacheRate = float64(s.TotalCacheTokens) / float64(in) * 100
	}
	if s.TodayRequests > 0 {
		s.TodayFailRate = float64(max(s.TodayRequests-s.TodaySuccess, 0)) / float64(s.TodayRequests) * 100
	}
}

// recent fills the last-five health and the median latency of the last 50 successes; a platform's
// auto groups contribute their rows without a platform id.
func (s *UsageStats) recent(d *db.DB, platform uint64, autoKeys []string) {
	where, args := "platform_id = ?", []any{int64(platform)}
	if len(autoKeys) > 0 {
		where += " OR (platform_id = 0 AND group_key IN (" + marks(len(autoKeys)) + "))"
		args = append(args, anys(autoKeys)...)
	}
	where = "deleted_at = 0 AND (" + where + ")"
	var total, failed sql.NullInt64
	err := d.Log.Read.QueryRow("SELECT COUNT(*), SUM(CASE WHEN status_code < 200 OR status_code >= 300 THEN 1 ELSE 0 END) FROM (SELECT status_code FROM proxy_log WHERE "+
		where+" ORDER BY created_at DESC LIMIT 5)", args...).Scan(&total, &failed)
	warn("recent health", err)
	s.RecentTotal, s.RecentFailures = total.Int64, failed.Int64
	v, err := collect(d.Log.Read, func(rows *sql.Rows) (f float64, err error) { return f, rows.Scan(&f) },
		"SELECT duration_ms FROM proxy_log WHERE "+where+" AND status_code >= 200 AND status_code < 300 AND duration_ms > 0 ORDER BY created_at DESC LIMIT 50", args...)
	warn("recent latency", err)
	if len(v) > 0 {
		slices.Sort(v)
		p := percentile(v, 0.5)
		s.LatencyP50Ms = &p
	}
}

// windowSince is the first hour key of a window; nil means everything.
func windowSince(window string) (*string, bool) {
	var since string
	switch window {
	case "today":
		since = todayKey()
	case "7d":
		since = db.HourKey(nowMs() - 7*dayMs)
	case "30d":
		since = db.HourKey(nowMs() - 30*dayMs)
	case "all":
		return nil, true
	default:
		return nil, false
	}
	return &since, true
}

func PlatformUsage(d *db.DB, platform uint64, window *string) (s UsageStats, err error) {
	w := "all"
	if window != nil {
		w = *window
	}
	since, ok := windowSince(w)
	if !ok {
		return s, fmt.Errorf("platform usage stats: unknown window %s", strconv.Quote(w))
	}
	autoKeys, err := collect(d.Platform.Read, oneString, `SELECT group_key FROM "group" WHERE auto_from_platform = ? AND deleted_at = 0`,
		strconv.FormatUint(platform, 10))
	if err != nil {
		return s, fmt.Errorf("platform usage stats load auto_keys: %w", err)
	}
	err = d.Main.Read.QueryRow("SELECT "+aggTotals+", "+aggToday+" FROM stats_agg_hourly WHERE platform_id = ?2 AND deleted_at = 0 AND (?3 IS NULL OR time_hour >= ?3)",
		todayKey(), int64(platform), since).Scan(s.dest()...)
	if err != nil {
		return s, fmt.Errorf("platform usage stats agg: %w", err)
	}
	s.rates()
	s.recent(d, platform, autoKeys)
	return s, nil
}

func GroupUsage(d *db.DB, groupKey string) (s UsageStats, err error) {
	err = d.Main.Read.QueryRow("SELECT "+aggTotals+", "+aggToday+" FROM stats_agg_hourly WHERE group_key = ?2 AND deleted_at = 0",
		todayKey(), groupKey).Scan(s.dest()...)
	if err != nil {
		return s, fmt.Errorf("group usage stats: %w", err)
	}
	s.rates()
	return s, nil
}

// AllGroupUsage has no today token and cost columns, as Rust.
func AllGroupUsage(d *db.DB) (map[string]UsageStats, error) {
	out := map[string]UsageStats{}
	_, err := collect(d.Main.Read, func(rows *sql.Rows) (struct{}, error) {
		var key string
		var s UsageStats
		err := rows.Scan(&key, &s.TotalRequests, &s.SuccessCount, &s.TotalInputTokens, &s.TotalOutputTokens, &s.TotalCacheTokens,
			&s.TotalCost, &s.TodayRequests, &s.TodaySuccess)
		s.rates()
		out[key] = s
		return struct{}{}, err
	}, "SELECT group_key, "+aggTotals+", COALESCE(SUM(CASE WHEN time_hour >= ?1 THEN request_count ELSE 0 END), 0), "+
		"COALESCE(SUM(CASE WHEN time_hour >= ?1 THEN success_count ELSE 0 END), 0) FROM stats_agg_hourly WHERE deleted_at = 0 AND group_key <> '' GROUP BY group_key", todayKey())
	if err != nil {
		return nil, fmt.Errorf("all group usage stats: %w", err)
	}
	return out, nil
}

func AllPlatformUsage(d *db.DB) (map[uint64]UsageStats, error) {
	auto, err := db.AutoFromMap(d)
	if err != nil {
		return nil, fmt.Errorf("all platform usage stats load auto_map: %w", err)
	}
	keys := map[int64][]string{}
	for k, id := range auto {
		keys[id] = append(keys[id], k)
	}
	found := map[uint64]UsageStats{}
	_, err = collect(d.Main.Read, func(rows *sql.Rows) (struct{}, error) {
		var id int64
		var s UsageStats
		err := rows.Scan(append([]any{&id}, s.dest()...)...)
		if id > 0 {
			s.rates()
			found[uint64(id)] = s
		}
		return struct{}{}, err
	}, "SELECT platform_id, "+aggTotals+", "+aggToday+" FROM stats_agg_hourly WHERE deleted_at = 0 GROUP BY platform_id", todayKey())
	if err != nil {
		return nil, fmt.Errorf("all platform usage stats agg: %w", err)
	}
	for id, s := range found {
		s.recent(d, id, keys[int64(id)])
		found[id] = s
	}
	return found, nil
}

// 平台「最近一次测试结果」（来自 proxy_log 中 source_protocol='test' 的最新一条）。
// 供 PlatformCard 常驻徽章消费：ok/fail + 耗时 + 时间。
//
//tsgen:export
type LastTestResult struct {
	// status_code ∈ [200, 300) → true
	Success    bool  `json:"success"`
	StatusCode int32 `json:"status_code"`
	DurationMs int32 `json:"duration_ms"`
	// proxy_log.created_at（毫秒 epoch）
	CreatedAt int64 `json:"created_at"`
	// 失败时取 response_body 截断 ~200 字符；成功为空串（徽章 title 短摘要用）
	Error string `json:"error"`
	// 测试响应正文（成功/失败均带），截断 ~4000 字符；供前端 JSON 解析结构化展示。
	ResponseBody string `json:"response_body"`
}

// NewLastTest is the result of one test request: a 2xx succeeded, a failure keeps the first 200
// characters of the body as its error, and the body is cut to 4000 characters.
func NewLastTest(status, durationMs int32, createdAt int64, body string) LastTestResult {
	r := LastTestResult{Success: status >= 200 && status < 300, StatusCode: status, DurationMs: durationMs, CreatedAt: createdAt}
	if !r.Success {
		r.Error = firstRunes(body, 200)
	}
	r.ResponseBody = firstRunes(body, 4000)
	return r
}

// GetLastTest prefers platform.extra.last_test, which log cleanup does not remove.
func GetLastTest(d *db.DB, platform uint64) (*LastTestResult, error) {
	var extra string
	err := d.Platform.Read.QueryRow("SELECT extra FROM platform WHERE id = ?", int64(platform)).Scan(&extra)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("last test result: %w", err)
	}
	var stored struct {
		Last *struct {
			Success      *bool   `json:"success"`
			StatusCode   *int32  `json:"status_code"`
			DurationMs   *int32  `json:"duration_ms"`
			CreatedAt    *int64  `json:"created_at"`
			Error        *string `json:"error"`
			ResponseBody *string `json:"response_body"`
		} `json:"last_test"`
	}
	if json.Unmarshal([]byte(extra), &stored) == nil {
		if l := stored.Last; l != nil && l.Success != nil && l.StatusCode != nil && l.DurationMs != nil && l.CreatedAt != nil && l.Error != nil && l.ResponseBody != nil {
			return &LastTestResult{*l.Success, *l.StatusCode, *l.DurationMs, *l.CreatedAt, *l.Error, *l.ResponseBody}, nil
		}
	}
	var r LastTestResult
	err = d.Log.Read.QueryRow("SELECT status_code, duration_ms, created_at, response_body FROM request_log WHERE platform_id = ? AND kind = 'test' ORDER BY created_at DESC LIMIT 1",
		int64(platform)).Scan(&r.StatusCode, &r.DurationMs, &r.CreatedAt, &r.ResponseBody)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("last test result: %w", err)
	}
	r = NewLastTest(r.StatusCode, r.DurationMs, r.CreatedAt, r.ResponseBody)
	return &r, nil
}

// GroupHourlyRate is the average spend per hour of a group over at most seven days, false without
// any (get_group_hourly_rate).
func GroupHourlyRate(d *db.DB, groupKey string) (float64, bool) {
	const minSpan, maxSpan = 5 * 60_000, 7 * dayMs
	now := nowMs()
	var first sql.NullString
	var total float64
	err := d.Main.Read.QueryRow("SELECT MIN(CASE WHEN sum_est_cost > 0 THEN time_hour END), COALESCE(SUM(sum_est_cost), 0.0) FROM stats_agg_hourly "+
		"WHERE time_hour >= ? AND deleted_at = 0 AND group_key = ?", db.HourKey(now-maxSpan), groupKey).Scan(&first, &total)
	if err != nil || !first.Valid || total <= 0 {
		return 0, false
	}
	start := now
	if t, err := time.ParseInLocation("2006-01-02 15:04:05", first.String, time.Local); err == nil {
		start = t.UnixMilli()
	}
	return total / (float64(min(max(now-start, minSpan), maxSpan)) / 3_600_000), true
}

// CostSince is a platform's spend from the hour of since on; 0 without a start.
func CostSince(d *db.DB, platform uint64, since int64) (total float64) {
	if since > 0 {
		warn("sum est cost since", d.Main.Read.QueryRow("SELECT COALESCE(SUM(sum_est_cost), 0.0) FROM stats_agg_hourly WHERE time_hour >= ? AND deleted_at = 0 AND platform_id = ?",
			db.HourKey(since), int64(platform)).Scan(&total))
	}
	return total
}
