package logquery

// Breakdowns of one platform or group.

import (
	"fmt"
	"strconv"
	"time"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/logdb"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/proxylog"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/predicate"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/statsagghourly"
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
	bucket := expr(dayExpr)
	if hourly {
		bucket = column(statsagghourly.FieldTimeHour)
	}
	out := []PlatformUsageSeriesPoint{}
	err = d.Main.Reader.StatsAggHourly.Query().Where(ofPlatform(platform, since)).Modify(func(q *sql.Selector) {
		q.SelectExpr(as(bucket, q, "time"), db.Sum(q, statsagghourly.FieldRequestCount, "requests"), db.Sum(q, statsagghourly.FieldSuccessCount, "success"),
			db.Sum(q, statsagghourly.FieldSumInputTokens, "input_tokens"), db.Sum(q, statsagghourly.FieldSumOutputTokens, "output_tokens"),
			db.Sum(q, statsagghourly.FieldSumCacheTokens, "cache_tokens"), db.Sum(q, statsagghourly.FieldSumEstCost, "est_cost"),
			db.Sum(q, statsagghourly.FieldSumDurationMs, "duration_ms")).GroupBy("time").OrderBy("time")
	}).Scan(db.Bg, &out)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ofPlatform selects a platform's live aggregate rows from the hour of since on.
func ofPlatform(platform uint64, since *string) predicate.StatsAggHourly {
	w := query{}
	w.add(statsagghourly.PlatformID(int64(platform)), statsagghourly.DeletedAt(0))
	if since != nil {
		w.add(statsagghourly.TimeHourGTE(*since))
	}
	return w.where
}

// tokenSum is input + output + cache of the grouped rows.
func tokenSum(q *sql.Selector) sql.Querier {
	return sql.Raw("SUM(" + q.C(statsagghourly.FieldSumInputTokens) + " + " + q.C(statsagghourly.FieldSumOutputTokens) + " + " +
		q.C(statsagghourly.FieldSumCacheTokens) + ") AS `tokens`")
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
	out := []PlatformModelDistributionRow{}
	err = d.Main.Reader.StatsAggHourly.Query().Where(ofPlatform(platform, since)).Modify(func(q *sql.Selector) {
		q.SelectExpr(db.Col(q, statsagghourly.FieldModel, "model"), db.Sum(q, statsagghourly.FieldRequestCount, "requests"), tokenSum(q),
			db.Sum(q, statsagghourly.FieldSumEstCost, "est_cost")).GroupBy(q.C(statsagghourly.FieldModel)).OrderBy(sql.Desc("requests"), sql.Desc("tokens"))
	}).Scan(db.Bg, &out)
	if err != nil {
		return nil, err
	}
	return out, nil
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
	w := query{}
	w.add(statsagghourly.TimeHourGTE(since), statsagghourly.TimeHourLTE(end), statsagghourly.DeletedAt(0))
	if groupKey != nil {
		w.add(statsagghourly.GroupKey(*groupKey))
	}
	out := []FlowRow{}
	err := d.Main.Reader.StatsAggHourly.Query().Where(w.where).Modify(func(q *sql.Selector) {
		by := q.Columns(statsagghourly.FieldClient, statsagghourly.FieldGroupKey, statsagghourly.FieldReqModel, statsagghourly.FieldRequestClass,
			statsagghourly.FieldPlatformID, statsagghourly.FieldModel)
		q.Select(by...).AppendSelectExpr(db.Sum(q, statsagghourly.FieldRequestCount, "requests"), tokenSum(q),
			db.Sum(q, statsagghourly.FieldSumEstCost, "est_cost")).GroupBy(by...).OrderBy(sql.Desc("requests"))
	}).Scan(db.Bg, &out)
	if err != nil {
		return nil, err
	}
	return out, nil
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
	out := []GroupDailyBreakdown{}
	err := d.Main.Reader.StatsAggHourly.Query().
		Where(statsagghourly.GroupKey(groupKey), statsagghourly.TimeHourGTE(since), statsagghourly.DeletedAt(0)).
		Modify(func(q *sql.Selector) {
			q.SelectExpr(as(dayExpr, q, "day"), db.Col(q, statsagghourly.FieldPlatformID, "platform_id"),
				db.Sum(q, statsagghourly.FieldRequestCount, "requests"), db.Sum(q, statsagghourly.FieldSumEstCost, "est_cost")).
				GroupBy("day", q.C(statsagghourly.FieldPlatformID)).OrderBy("day", sql.Desc("requests"))
		}).Scan(db.Bg, &out)
	if err != nil {
		return nil, err
	}
	return out, nil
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
	row, err := d.Log.Reader.ProxyLog.Query().Where(proxylog.GroupKey(groupKey), proxylog.RoutingNEQ(""), proxylog.DeletedAt(0)).
		Order(proxylog.ByID(sql.OrderDesc())).
		Select(proxylog.FieldPlatformID, proxylog.FieldModel, proxylog.FieldActualModel, proxylog.FieldCreatedAt, proxylog.FieldRouting).First(db.Bg)
	if logdb.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("latest routing snapshot: %w", err)
	}
	r := LatestRouting{PlatformID: row.PlatformID, SourceModel: row.Model, ActualModel: row.ActualModel, CreatedAt: row.CreatedAt}
	if r.Snapshot = parseRouting(row.Routing); r.Snapshot == nil {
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
		// The whole column, cut after decompression: a substring of a zstd BLOB cannot be read.
		row, err := d.Log.Reader.ProxyLog.Query().Where(proxylog.GroupKey(key), proxylog.DeletedAt(0)).Order(proxylog.ByCreatedAt(sql.OrderDesc())).
			Select(proxylog.FieldStatusCode, proxylog.FieldCreatedAt, proxylog.FieldDurationMs, proxylog.FieldBlockedReason,
				proxylog.FieldAttempts, proxylog.FieldResponseBody).First(db.Bg)
		if logdb.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("group last requests: %w", err)
		}
		r := GroupLastRequest{ID: row.ID, StatusCode: int32(row.StatusCode), CreatedAt: row.CreatedAt, DurationMs: int32(row.DurationMs), BlockedReason: row.BlockedReason}
		attempts, body := row.Attempts, string(row.ResponseBody)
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
