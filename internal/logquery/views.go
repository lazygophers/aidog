package logquery

// Breakdowns of one platform or group. Port of Rust aidog_stats/src/usage_stats.rs.

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

func seriesWindow(window *string) (since *string, hourly bool, err error) {
	w := "all"
	if window != nil {
		w = *window
	}
	since, ok := windowSince(w)
	if !ok {
		return nil, false, fmt.Errorf("unknown window %s", strconv.Quote(w))
	}
	return since, w == "today", nil
}

// 平台×时间用量序列点（`platform_usage_series`）。`time` = 桶键：today 窗口为本地小时键
// （`YYYY-MM-DD HH:00:00`，与 `stats_agg_hourly.time_hour` 同形），其余窗口为本地日键
// （`YYYY-MM-DD`，`substr(time_hour,1,10)`）。
//
//tsgen:export
type PlatformUsageSeriesPoint struct {
	Time         string  `json:"time"`
	Requests     int64   `json:"requests"`
	Success      int64   `json:"success"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CacheTokens  int64   `json:"cache_tokens"`
	EstCost      float64 `json:"est_cost"`
	DurationMs   int64   `json:"duration_ms"`
}

func UsageSeries(d *db.DB, platform uint64, window *string) ([]PlatformUsageSeriesPoint, error) {
	since, hourly, err := seriesWindow(window)
	if err != nil {
		return nil, fmt.Errorf("platform usage series: %w", err)
	}
	bucket := "substr(time_hour, 1, 10)"
	if hourly {
		bucket = "time_hour"
	}
	return collect(d.Main.Read, func(rows *sql.Rows) (p PlatformUsageSeriesPoint, err error) {
		return p, rows.Scan(&p.Time, &p.Requests, &p.Success, &p.InputTokens, &p.OutputTokens, &p.CacheTokens, &p.EstCost, &p.DurationMs)
	}, "SELECT "+bucket+", COALESCE(SUM(request_count), 0), COALESCE(SUM(success_count), 0), COALESCE(SUM(sum_input_tokens), 0), "+
		"COALESCE(SUM(sum_output_tokens), 0), COALESCE(SUM(sum_cache_tokens), 0), COALESCE(SUM(sum_est_cost), 0.0), COALESCE(SUM(sum_duration_ms), 0) "+
		"FROM stats_agg_hourly WHERE platform_id = ?1 AND deleted_at = 0 AND (?2 IS NULL OR time_hour >= ?2) GROUP BY "+bucket+" ORDER BY 1",
		int64(platform), since)
}

// 平台×模型分布行（`platform_model_distribution`）。窗口内按请求数降序、token 次序降序。
//
//tsgen:export
type PlatformModelDistributionRow struct {
	Model    string  `json:"model"`
	Requests int64   `json:"requests"`
	Tokens   int64   `json:"tokens"`
	EstCost  float64 `json:"est_cost"`
}

func ModelDistribution(d *db.DB, platform uint64, window *string) ([]PlatformModelDistributionRow, error) {
	since, _, err := seriesWindow(window)
	if err != nil {
		return nil, fmt.Errorf("platform model distribution: %w", err)
	}
	return collect(d.Main.Read, func(rows *sql.Rows) (m PlatformModelDistributionRow, err error) {
		return m, rows.Scan(&m.Model, &m.Requests, &m.Tokens, &m.EstCost)
	}, "SELECT model, COALESCE(SUM(request_count), 0), COALESCE(SUM(sum_input_tokens + sum_output_tokens + sum_cache_tokens), 0), "+
		"COALESCE(SUM(sum_est_cost), 0.0) FROM stats_agg_hourly WHERE platform_id = ?1 AND deleted_at = 0 AND (?2 IS NULL OR time_hour >= ?2) "+
		"GROUP BY model ORDER BY 2 DESC, 3 DESC", int64(platform), since)
}

// 请求流向聚合行（请求流向票 03）：stats_agg_hourly 按 (client, group_key, req_model, platform_id, model) GROUP BY。
// 旧数据 client / req_model 为空串，前端显示「未知」。
//
//tsgen:export
type FlowRow struct {
	Client   string `json:"client"`
	GroupKey string `json:"group_key"`
	ReqModel string `json:"req_model"`
	// Claude Code 请求类型（main / subagent ...）；旧数据为空串。
	RequestClass string `json:"request_class"`
	PlatformID   int64  `json:"platform_id"`
	Model        string `json:"model"`
	Requests     int64  `json:"requests"`
	// input + output + cache
	Tokens  int64   `json:"tokens"`
	EstCost float64 `json:"est_cost"`
}

func FlowBreakdown(d *db.DB, window string, groupKey *string) ([]FlowRow, error) {
	now := nowMs()
	end := db.HourKey(now)
	var since string
	switch window {
	case "24h":
		since = db.HourKey(now - dayMs)
	case "7d":
		since = db.HourKey(now - 7*dayMs)
	case "today":
		since = end[:10] + " 00:00:00"
	default:
		return nil, fmt.Errorf("stats_flow_breakdown: unknown window %s", strconv.Quote(window))
	}
	return collect(d.Main.Read, func(rows *sql.Rows) (f FlowRow, err error) {
		return f, rows.Scan(&f.Client, &f.GroupKey, &f.ReqModel, &f.RequestClass, &f.PlatformID, &f.Model, &f.Requests, &f.Tokens, &f.EstCost)
	}, "SELECT client, group_key, req_model, request_class, platform_id, model, SUM(request_count), "+
		"SUM(sum_input_tokens + sum_output_tokens + sum_cache_tokens), SUM(sum_est_cost) FROM stats_agg_hourly "+
		"WHERE time_hour >= ?1 AND time_hour <= ?2 AND deleted_at = 0 AND (?3 IS NULL OR group_key = ?3) "+
		"GROUP BY client, group_key, req_model, request_class, platform_id, model ORDER BY 7 DESC", since, end, groupKey)
}

// 分组页 7 天趋势行（详情页右栏趋势卡）：stats_agg_hourly 按天（本地日期）× 平台 GROUP BY。
//
//tsgen:export
type GroupDailyBreakdown struct {
	// 本地日期（time_hour 前 10 位，YYYY-MM-DD）。
	Day        string  `json:"day"`
	PlatformID int64   `json:"platform_id"`
	Requests   int64   `json:"requests"`
	EstCost    float64 `json:"est_cost"`
}

// DailyBreakdown covers the last seven days.
func DailyBreakdown(d *db.DB, groupKey string) ([]GroupDailyBreakdown, error) {
	since := time.UnixMilli(nowMs()-7*dayMs).Format("2006-01-02") + " 00:00:00"
	return collect(d.Main.Read, func(rows *sql.Rows) (r GroupDailyBreakdown, err error) {
		return r, rows.Scan(&r.Day, &r.PlatformID, &r.Requests, &r.EstCost)
	}, "SELECT substr(time_hour, 1, 10), platform_id, SUM(request_count), SUM(sum_est_cost) FROM stats_agg_hourly "+
		"WHERE group_key = ?1 AND time_hour >= ?2 AND deleted_at = 0 GROUP BY substr(time_hour, 1, 10), platform_id ORDER BY 1, 3 DESC",
		groupKey, since)
}

// LatestRouting is the newest routing snapshot of a group.
type LatestRouting struct {
	PlatformID  int64            `json:"platform_id"`
	SourceModel string           `json:"source_model"`
	ActualModel string           `json:"actual_model"`
	CreatedAt   int64            `json:"created_at"`
	Snapshot    *router.Snapshot `json:"snapshot"`
}

func GetLatestRouting(d *db.DB, groupKey string) (*LatestRouting, error) {
	var r LatestRouting
	var routing string
	err := d.Log.Read.QueryRow("SELECT platform_id, model, actual_model, created_at, routing FROM proxy_log WHERE group_key = ? AND routing != '' AND deleted_at = 0 ORDER BY id DESC LIMIT 1",
		groupKey).Scan(&r.PlatformID, &r.SourceModel, &r.ActualModel, &r.CreatedAt, &routing)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("latest routing snapshot: %w", err)
	}
	if r.Snapshot = parseRouting(routing); r.Snapshot == nil {
		return nil, nil
	}
	return &r, nil
}

// 分组「最后一次请求」摘要（分组列表卡片 / 详情页）：proxy_log 该 group_key 最新一条
// （排除 test/quota/fetch-models，与 Logs 主页同口径）。
//
//tsgen:export
type GroupLastRequest struct {
	// proxy_log.id，供跳转日志详情。
	ID         string `json:"id"`
	StatusCode int32  `json:"status_code"`
	CreatedAt  int64  `json:"created_at"`
	DurationMs int32  `json:"duration_ms"`
	// 拦截原因（proxy_log.blocked_reason，空 = 未被拦截）。
	BlockedReason string `json:"blocked_reason"`
	// 失败摘要：最后一次带 error 的 attempt.error，否则响应体前 200 字符；成功为空。
	Error string `json:"error"`
}

func LastRequests(d *db.DB, keys []string) (map[string]GroupLastRequest, error) {
	out := map[string]GroupLastRequest{}
	for _, key := range keys {
		var r GroupLastRequest
		var attempts, body string
		// The whole column, cut after decompression: a substring of a zstd BLOB cannot be read.
		err := d.Log.Read.QueryRow("SELECT id, status_code, created_at, duration_ms, blocked_reason, attempts, response_body FROM proxy_log WHERE group_key = ? AND deleted_at = 0 ORDER BY created_at DESC LIMIT 1",
			key).Scan(&r.ID, &r.StatusCode, &r.CreatedAt, &r.DurationMs, &r.BlockedReason, &attempts, large{&body})
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("group last requests: %w", err)
		}
		if r.StatusCode < 200 || r.StatusCode >= 300 {
			r.Error = firstRunes(body, 200)
			list := parseAttempts(attempts)
			for i := len(list) - 1; i >= 0; i-- {
				if list[i].Error != "" {
					r.Error = list[i].Error
					break
				}
			}
		}
		out[key] = r
	}
	return out, nil
}
