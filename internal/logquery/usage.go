package logquery

// Usage statistics of platforms and groups.

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/logdb"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/predicate"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/proxylog"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/requestlog"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/statsagghourly"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb/group"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb/platform"
	platformpredicate "github.com/lazygophers/aidog/internal/db/ent/platformdb/predicate"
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

// aggTotals are the all-time columns of a UsageStats.
func aggTotals(s *sql.Selector) []sql.Querier {
	return []sql.Querier{db.Sum(s, statsagghourly.FieldRequestCount, "total_requests"), db.Sum(s, statsagghourly.FieldSuccessCount, "success_count"),
		db.Sum(s, statsagghourly.FieldSumInputTokens, "total_input_tokens"), db.Sum(s, statsagghourly.FieldSumOutputTokens, "total_output_tokens"),
		db.Sum(s, statsagghourly.FieldSumCacheTokens, "total_cache_tokens"), db.Sum(s, statsagghourly.FieldSumEstCost, "total_cost")}
}

// sumSince sums value over the rows from the hour key since on.
func sumSince(s *sql.Selector, since, value, name string) sql.Querier {
	hour := s.C(statsagghourly.FieldTimeHour)
	return sql.ExprFunc(func(b *sql.Builder) {
		b.WriteString("COALESCE(SUM(CASE WHEN " + hour + " >= ").Arg(since).WriteString(" THEN " + value + " ELSE 0 END), 0) AS `" + name + "`")
	})
}

func todayCounts(s *sql.Selector, today string) []sql.Querier {
	return []sql.Querier{sumSince(s, today, s.C(statsagghourly.FieldRequestCount), "today_requests"),
		sumSince(s, today, s.C(statsagghourly.FieldSuccessCount), "today_success")}
}

// aggToday are the columns of today, tokens and cost included.
func aggToday(s *sql.Selector, today string) []sql.Querier {
	return append([]sql.Querier{sumSince(s, today, s.C(statsagghourly.FieldSumInputTokens)+" + "+s.C(statsagghourly.FieldSumOutputTokens), "today_tokens"),
		sumSince(s, today, s.C(statsagghourly.FieldSumEstCost), "today_cost")}, todayCounts(s, today)...)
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
	where := proxylog.PlatformID(int64(platform))
	if len(autoKeys) > 0 {
		where = proxylog.Or(where, proxylog.And(proxylog.PlatformID(0), proxylog.GroupKeyIn(autoKeys...)))
	}
	newest := func(more ...predicate.ProxyLog) *logdb.ProxyLogQuery {
		return d.Log.Reader.ProxyLog.Query().Where(proxylog.DeletedAt(0), where).Where(more...).Order(proxylog.ByCreatedAt(sql.OrderDesc()))
	}
	last, err := newest().Limit(5).Select(proxylog.FieldStatusCode).Ints(db.Bg)
	warn("recent health", err)
	s.RecentTotal, s.RecentFailures = int64(len(last)), 0
	for _, status := range last {
		if status < 200 || status >= 300 {
			s.RecentFailures++
		}
	}
	v := []float64{}
	// The + keeps SQLite off the status index: it would sort every success to find the newest 50.
	succeeded := func(s *sql.Selector) {
		s.Where(sql.ExprP("+" + s.C(proxylog.FieldStatusCode) + " BETWEEN 200 AND 299"))
	}
	err = newest(succeeded, proxylog.DurationMsGT(0)).Limit(50).
		Select(proxylog.FieldDurationMs).Scan(db.Bg, &v)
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
	autoKeys, err := d.Platform.Reader.Group.Query().
		Where(group.AutoFromPlatform(strconv.FormatUint(platform, 10)), group.DeletedAt(0)).Select(group.FieldGroupKey).Strings(db.Bg)
	if err != nil {
		return s, fmt.Errorf("platform usage stats load auto_keys: %w", err)
	}
	var rows []UsageStats
	err = d.Main.Reader.StatsAggHourly.Query().Where(ofPlatform(platform, since)).Modify(func(q *sql.Selector) {
		q.SelectExpr(append(aggTotals(q), aggToday(q, todayKey())...)...)
	}).Scan(db.Bg, &rows)
	if err != nil {
		return s, fmt.Errorf("platform usage stats agg: %w", err)
	}
	s = rows[0]
	s.rates()
	s.recent(d, platform, autoKeys)
	return s, nil
}

func GroupUsage(d *db.DB, groupKey string) (s UsageStats, err error) {
	var rows []UsageStats
	err = d.Main.Reader.StatsAggHourly.Query().Where(statsagghourly.GroupKey(groupKey), statsagghourly.DeletedAt(0)).Modify(func(q *sql.Selector) {
		q.SelectExpr(append(aggTotals(q), aggToday(q, todayKey())...)...)
	}).Scan(db.Bg, &rows)
	if err != nil {
		return s, fmt.Errorf("group usage stats: %w", err)
	}
	s = rows[0]
	s.rates()
	return s, nil
}

// AllGroupUsage has no today token and cost columns.
func AllGroupUsage(d *db.DB) (map[string]UsageStats, error) {
	var rows []struct {
		GroupKey string `json:"group_key"`
		UsageStats
	}
	err := d.Main.Reader.StatsAggHourly.Query().Where(statsagghourly.DeletedAt(0), statsagghourly.GroupKeyNEQ("")).Modify(func(q *sql.Selector) {
		key := q.C(statsagghourly.FieldGroupKey)
		q.Select(key).AppendSelectExpr(append(aggTotals(q), todayCounts(q, todayKey())...)...).GroupBy(key)
	}).Scan(db.Bg, &rows)
	if err != nil {
		return nil, fmt.Errorf("all group usage stats: %w", err)
	}
	out := map[string]UsageStats{}
	for _, r := range rows {
		r.rates()
		out[r.GroupKey] = r.UsageStats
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
	var rows []struct {
		PlatformID int64 `json:"platform_id"`
		UsageStats
	}
	err = d.Main.Reader.StatsAggHourly.Query().Where(statsagghourly.DeletedAt(0)).Modify(func(q *sql.Selector) {
		id := q.C(statsagghourly.FieldPlatformID)
		q.Select(id).AppendSelectExpr(append(aggTotals(q), aggToday(q, todayKey())...)...).GroupBy(id)
	}).Scan(db.Bg, &rows)
	if err != nil {
		return nil, fmt.Errorf("all platform usage stats agg: %w", err)
	}
	found := map[uint64]UsageStats{}
	for _, r := range rows {
		if r.PlatformID > 0 {
			r.rates()
			found[uint64(r.PlatformID)] = r.UsageStats
		}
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
func GetLastTest(d *db.DB, id uint64) (*LastTestResult, error) {
	extra, err := platformExtra(d, platform.ID(int64(id)))
	if err != nil {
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
	row, err := d.Log.Reader.RequestLog.Query().Where(requestlog.PlatformID(int64(id)), requestlog.Kind("test")).
		Order(requestlog.ByCreatedAt(sql.OrderDesc())).
		Select(requestlog.FieldStatusCode, requestlog.FieldDurationMs, requestlog.FieldCreatedAt, requestlog.FieldResponseBody).First(db.Bg)
	if logdb.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("last test result: %w", err)
	}
	r := NewLastTest(int32(row.StatusCode), int32(row.DurationMs), row.CreatedAt, string(row.ResponseBody))
	return &r, nil
}

// platformExtra is platform.extra of the first match, empty without one.
func platformExtra(d *db.DB, where ...platformpredicate.Platform) (string, error) {
	p, err := d.Platform.Reader.Platform.Query().Where(where...).Select(platform.FieldExtra).First(db.Bg)
	if platformdb.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return p.Extra, nil
}

// GroupHourlyRate is the average spend per hour of a group over at most seven days, false without
// any (get_group_hourly_rate).
func GroupHourlyRate(d *db.DB, groupKey string) (float64, bool) {
	const minSpan, maxSpan = 5 * 60_000, 7 * dayMs
	now := nowMs()
	var rows []struct {
		First *string `json:"first"`
		Total float64 `json:"total"`
	}
	err := d.Main.Reader.StatsAggHourly.Query().
		Where(statsagghourly.TimeHourGTE(db.HourKey(now-maxSpan)), statsagghourly.DeletedAt(0), statsagghourly.GroupKey(groupKey)).
		Modify(func(q *sql.Selector) {
			q.SelectExpr(sql.Raw("MIN(CASE WHEN "+q.C(statsagghourly.FieldSumEstCost)+" > 0 THEN "+q.C(statsagghourly.FieldTimeHour)+" END) AS `first`"),
				db.Sum(q, statsagghourly.FieldSumEstCost, "total"))
		}).Scan(db.Bg, &rows)
	if err != nil || rows[0].First == nil || rows[0].Total <= 0 {
		return 0, false
	}
	first, total := *rows[0].First, rows[0].Total
	start := now
	if t, err := time.ParseInLocation("2006-01-02 15:04:05", first, time.Local); err == nil {
		start = t.UnixMilli()
	}
	return total / (float64(min(max(now-start, minSpan), maxSpan)) / 3_600_000), true
}

// CostSince is a platform's spend from the hour of since on; 0 without a start.
func CostSince(d *db.DB, platform uint64, since int64) (total float64) {
	if since > 0 {
		var rows []struct {
			Total float64 `json:"total"`
		}
		from := db.HourKey(since)
		err := d.Main.Reader.StatsAggHourly.Query().Where(ofPlatform(platform, &from)).Modify(func(q *sql.Selector) {
			q.SelectExpr(db.Sum(q, statsagghourly.FieldSumEstCost, "total"))
		}).Scan(db.Bg, &rows)
		warn("sum est cost since", err)
		if err == nil {
			total = rows[0].Total
		}
	}
	return total
}
