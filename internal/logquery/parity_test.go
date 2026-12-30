package logquery

// Every query here is compared with the hand-written SQL it replaced, on the same seeded files.

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/db"
)

func parityRows(t *testing.T, h db.Handle, q string, args ...any) []string {
	t.Helper()
	rows, err := h.Read.Query(q, args...)
	if err != nil {
		t.Fatal(err, q)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	out := []string{}
	for rows.Next() {
		v := make([]any, len(cols))
		p := make([]any, len(cols))
		for i := range v {
			p[i] = &v[i]
		}
		if err := rows.Scan(p...); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprint(v...))
	}
	return out
}

func lines[T any](v []T, f func(T) []any) []string {
	out := []string{}
	for _, x := range v {
		out = append(out, fmt.Sprint(f(x)...))
	}
	return out
}

func same(t *testing.T, name string, old, got []string) {
	t.Helper()
	if !slices.Equal(old, got) {
		t.Errorf("%s:\n old %q\n new %q", name, old, got)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestProxyLogQueriesMatchSQL(t *testing.T) {
	d := paritySeed(t)
	l := d.Log.Handle
	id := func(s ProxyLogSummary) []any {
		return []any{s.ID, s.GroupKey, s.StatusCode, s.EstCost, s.TtfbMs, s.BlockedReason}
	}
	const cols = "SELECT id, group_key, status_code, COALESCE(est_cost, 0.0), CASE WHEN json_valid(attempts) THEN COALESCE(json_extract(attempts, '$[#-1].ttfb_ms'), 0) ELSE 0 END, blocked_reason FROM proxy_log "
	for _, limit := range []uint32{0, 3, 100} {
		same(t, "list", parityRows(t, l, cols+"WHERE deleted_at = 0 ORDER BY created_at DESC LIMIT ? OFFSET 2", limit), lines(must(ListProxyLogs(d, limit, 2)), id))
	}
	s, yes := func(v string) *string { return &v }, true
	ok, other, one := int32(200), int32(-1), int32(429)
	platform, from, to := uint64(1), parityNow-7_200_000, parityNow-60_000
	for _, c := range []struct {
		f     ProxyLogFilter
		where string
		args  []any
	}{
		{ProxyLogFilter{}, "1", nil},
		{ProxyLogFilter{PlatformID: &platform, GroupKey: s("gk")}, "platform_id = 1 AND group_key = 'gk'", nil},
		{ProxyLogFilter{Status: &ok}, "status_code >= 200 AND status_code < 300", nil},
		{ProxyLogFilter{Status: &other}, "(status_code < 200 OR status_code >= 300)", nil},
		{ProxyLogFilter{Status: &one, Observed: &yes}, "status_code = 429 AND blocked_reason = 'observe'", nil},
		{ProxyLogFilter{TimeStart: &from, TimeEnd: &to}, "created_at >= ? AND created_at <= ?", []any{from, to}},
		{ProxyLogFilter{Model: s("m"), ActualModel: s("am")}, "model = 'm' AND actual_model = 'am'", nil},
		{ProxyLogFilter{Path: s(" _y% ")}, "request_url LIKE '%_y%%'", nil},
		{ProxyLogFilter{Sources: &[]string{"test", "openai"}, ExcludeSources: &[]string{"test"}}, "source_protocol IN ('test','openai') AND source_protocol NOT IN ('test')", nil},
		{ProxyLogFilter{SessionKey: s(" s1 "), PromptID: s("pr1"), SessionID: s("sid1")}, "session_key = 's1' AND prompt_id = 'pr1' AND session_id = 'sid1'", nil},
		{ProxyLogFilter{Clients: &[]string{"codex", "claude_code"}}, "client IN ('codex','claude_code')", nil},
		{ProxyLogFilter{Model: s("nothing")}, "model = 'nothing'", nil},
	} {
		where := "deleted_at = 0 AND " + c.where
		page := must(ListProxyLogsFiltered(d, c.f, 5, 1))
		old := parityRows(t, l, cols+"WHERE "+where+" ORDER BY created_at DESC LIMIT 6 OFFSET 1", c.args...)
		if page.HasMore != (len(old) > 5) {
			t.Error("has_more", c.where)
		}
		same(t, "filtered "+c.where, old[:min(len(old), 5)], lines(page.Items, id))
		same(t, "count "+c.where, parityRows(t, l, "SELECT COUNT(*) FROM proxy_log WHERE "+where, c.args...), []string{fmt.Sprint(must(CountProxyLogsFiltered(d, c.f)))})
		if c.f.Status == nil {
			n := must(CountByStatus(d, c.f))
			same(t, "by status "+c.where, parityRows(t, l, "SELECT COUNT(*), COALESCE(SUM(CASE WHEN status_code >= 200 AND status_code < 300 THEN 1 ELSE 0 END), 0) FROM proxy_log WHERE "+where, c.args...),
				[]string{fmt.Sprint(n.Total, n.Success)})
		}
		str := func(v string) []any { return []any{v} }
		same(t, "clients "+c.where, parityRows(t, l, "SELECT DISTINCT client FROM (SELECT client FROM proxy_log WHERE "+where+" ORDER BY created_at DESC LIMIT 5000) WHERE client != '' ORDER BY client", c.args...),
			lines(must(DistinctClients(d, c.f)), str))
		for _, limit := range []uint32{0, 3, 100} {
			same(t, "models "+c.where, parityRows(t, l, "SELECT DISTINCT actual_model FROM (SELECT actual_model FROM proxy_log WHERE "+where+" ORDER BY created_at DESC LIMIT "+fmt.Sprint(limit)+") WHERE actual_model != '' ORDER BY actual_model", c.args...),
				lines(must(DistinctModels(d, c.f, true, limit)), str))
		}
	}
}

func TestRequestAndToolLogsMatchSQL(t *testing.T) {
	d := paritySeed(t)
	l := d.Log.Handle
	failed := int32(-1)
	for _, c := range []struct {
		f     RequestLogFilter
		where string
	}{{RequestLogFilter{}, "1"}, {RequestLogFilter{Status: &failed}, "(status_code < 200 OR status_code >= 300)"}} {
		for _, limit := range []uint32{0, 4, 100} {
			same(t, "requests", parityRows(t, l, "SELECT id, status_code, substr(response_body, 1, 2000) FROM request_log WHERE "+c.where+" ORDER BY created_at DESC LIMIT ? OFFSET 1", limit),
				lines(must(ListRequestLogs(d, c.f, limit, 1)), func(r RequestLogSummary) []any {
					var body any
					if err := l.Read.QueryRow("SELECT substr(response_body, 1, 2000) FROM request_log WHERE id = ?", r.ID).Scan(&body); err != nil {
						t.Fatal(err)
					}
					if r.RequestLogResultSummary != resultSummary(r.StatusCode, sqlText(body)) {
						t.Error("summary", r.ID)
					}
					return []any{r.ID, r.StatusCode, body}
				}))
		}
		same(t, "request count", parityRows(t, l, "SELECT COUNT(*) FROM request_log WHERE "+c.where), []string{fmt.Sprint(must(CountRequestLogs(d, c.f)))})
		same(t, "by kind", parityRows(t, l, "SELECT kind, COUNT(*) FROM request_log WHERE "+c.where+" GROUP BY kind ORDER BY COUNT(*) DESC, kind ASC"),
			lines(must(CountRequestLogsByKind(d, c.f)), func(k RequestLogKindCount) []any { return []any{k.Kind, k.Count} }))
	}
	yes, web := true, "web_search"
	today := dayStart(parityNow)
	for _, c := range []struct {
		f     ToolLogFilter
		where string
	}{{ToolLogFilter{}, "1"}, {ToolLogFilter{Tool: &web}, "tool = 'web_search'"}, {ToolLogFilter{Success: &yes}, "success = 1"}} {
		for _, limit := range []int64{-1, 0, 4} {
			page := must(ListToolLogs(d, c.f, limit, 1))
			same(t, "tool count", parityRows(t, l, "SELECT COUNT(*) FROM tool_log WHERE "+c.where), []string{fmt.Sprint(page.Total)})
			same(t, "tools", parityRows(t, l, "SELECT id, created_at, tool, success FROM tool_log WHERE "+c.where+" ORDER BY created_at DESC, id DESC LIMIT ? OFFSET 1", limit),
				lines(page.Rows, func(r ToolLog) []any {
					ok := 0
					if r.Success {
						ok = 1
					}
					return []any{r.ID, r.CreatedAt, r.Tool, ok}
				}))
		}
		c.f.Success = nil
		where := c.where
		if where == "success = 1" {
			where = "1"
		}
		n := must(StatToolLogs(d, c.f))
		same(t, "tool stats", parityRows(t, l, "SELECT COALESCE(SUM(created_at >= ?), 0), COALESCE(SUM(created_at >= ? AND success = 0), 0), COUNT(*) FROM tool_log WHERE "+where, today, today),
			[]string{fmt.Sprint(n.TodayCalls, n.TodayFailed, n.Total)})
	}
}

func sqlText(v any) string {
	if b, ok := v.([]byte); ok {
		return string(b)
	}
	s, _ := v.(string)
	return s
}

func TestCompressedRequestBodySummary(t *testing.T) {
	d := paritySeed(t)
	message := strings.Repeat("错误 ", 3000)
	if _, err := d.Log.Write.Exec("INSERT INTO request_log (id, status_code, response_body, created_at) VALUES ('z', 500, ?, ?)",
		db.CompressCol("response_body", message), parityNow+1); err != nil {
		t.Fatal(err)
	}
	if got := must(ListRequestLogs(d, RequestLogFilter{}, 1, 0))[0].RequestLogResultSummary.Detail; got != firstRunes(message, 120) {
		t.Errorf("detail = %q", got)
	}
}

func TestStatisticsMatchSQL(t *testing.T) {
	d := paritySeed(t)
	m := d.Main.Handle
	const sums = "COALESCE(SUM(request_count),0), COALESCE(SUM(success_count),0), COALESCE(SUM(sum_input_tokens),0), COALESCE(SUM(sum_output_tokens),0), COALESCE(SUM(sum_cache_tokens),0), COALESCE(SUM(sum_est_cost),0.0)"
	gran, by, group := "hourly", "model", "gk"
	q := StatsQuery{Granularity: &gran, GroupBy: &by, SeriesBy: &by}
	start, end := q.span()
	where := "WHERE deleted_at = 0 AND time_hour >= '" + db.HourKey(start) + "' AND time_hour <= '" + db.HourKey(end) + "'"
	r := must(QueryStats(d, []StatsQuery{q}))[0]
	o := r.StatsOverview
	same(t, "overview", parityRows(t, m, "SELECT COALESCE(SUM(request_count),0), COALESCE(SUM(sum_input_tokens),0), COALESCE(SUM(sum_output_tokens),0), COALESCE(SUM(sum_cache_tokens),0), COALESCE(SUM(sum_est_cost),0.0) FROM stats_agg_hourly "+where),
		[]string{fmt.Sprint(o.TotalRequests, o.TotalInputTokens, o.TotalOutputTokens, o.TotalCacheTokens, o.TotalCost)})
	same(t, "buckets", parityRows(t, m, "SELECT time_hour, SUM(request_count), SUM(success_count), SUM(error_count), SUM(sum_est_cost) FROM stats_agg_hourly "+where+" GROUP BY 1 ORDER BY 1"),
		lines(r.Buckets, func(b Bucket) []any {
			return []any{b.TimeBucket, b.TotalRequests, b.SuccessCount, b.ErrorCount, b.TotalCost}
		}))
	same(t, "dimension", parityRows(t, m, "SELECT model, "+sums+" FROM stats_agg_hourly "+where+" AND model <> '' GROUP BY 1 ORDER BY 2 DESC LIMIT 50"),
		lines(r.DimensionData, func(e DimensionEntry) []any {
			return []any{e.Name, e.TotalRequests, e.SuccessCount, e.InputTokens, e.OutputTokens, e.CacheTokens, e.TotalCost}
		}))
	var series []string
	slices.SortFunc(r.Series, func(a, b Series) int { return strings.Compare(a.Name, b.Name) })
	for _, s := range r.Series {
		for _, b := range s.Buckets {
			series = append(series, fmt.Sprint(s.Name, b.TimeBucket, b.TotalRequests, b.TotalCost))
		}
	}
	same(t, "series", parityRows(t, m, "SELECT model, time_hour, SUM(request_count), SUM(sum_est_cost) FROM stats_agg_hourly "+where+" AND model <> '' GROUP BY 1, 2 ORDER BY 1, 2"), series)
	str := func(v string) []any { return []any{v} }
	same(t, "models", parityRows(t, m, "SELECT DISTINCT model FROM stats_agg_hourly "+where+" AND model != '' ORDER BY model"), lines(r.AvailableModels, str))
	same(t, "clients", parityRows(t, m, "SELECT DISTINCT client FROM stats_agg_hourly "+where+" AND client != '' ORDER BY client"), lines(r.AvailableClients, str))
	platform := "1"
	day := "daily"
	r = must(QueryStats(d, []StatsQuery{{Granularity: &day, FilterGroup: &group, FilterPlatform: &platform, FilterClients: &[]string{"codex"}}}))[0]
	same(t, "filtered", parityRows(t, m, "SELECT substr(time_hour, 1, 10), SUM(request_count), SUM(sum_est_cost) FROM stats_agg_hourly "+where+" AND group_key = 'gk' AND platform_id = CAST('1' AS INTEGER) AND client IN ('codex') GROUP BY 1 ORDER BY 1"),
		lines(r.Buckets, func(b Bucket) []any { return []any{b.TimeBucket, b.TotalRequests, b.TotalCost} }))

	errs := []string{}
	for _, e := range r.ErrorByStatus {
		errs = append(errs, fmt.Sprint(e.Code, e.Count))
	}
	raw := fmt.Sprintf("deleted_at = 0 AND created_at >= %d AND created_at <= %d AND group_key = 'gk' AND platform_id = 1 AND client IN ('codex')", start, end)
	same(t, "errors", parityRows(t, d.Log.Handle, "SELECT status_code, COUNT(*) FROM proxy_log WHERE "+raw+" AND status_code >= 400 GROUP BY status_code ORDER BY COUNT(*) DESC, status_code ASC"), errs)
	// First-byte percentiles of all successes with one.
	all := fmt.Sprintf("deleted_at = 0 AND created_at >= %d AND created_at <= %d", start, end)
	var ttfb []float64
	for _, v := range parityRows(t, d.Log.Handle, "SELECT t FROM (SELECT created_at, CASE WHEN json_valid(attempts) THEN COALESCE(json_extract(attempts, '$[#-1].ttfb_ms'), 0) ELSE 0 END AS t FROM proxy_log WHERE "+all+" AND status_code >= 200 AND status_code < 300 ORDER BY created_at DESC LIMIT 200000) WHERE t > 0 ORDER BY t") {
		var f float64
		fmt.Sscan(v, &f)
		ttfb = append(ttfb, f)
	}
	r = must(QueryStats(d, []StatsQuery{{}}))[0]
	if len(ttfb) == 0 || *r.TtftP50Ms != percentile(ttfb, 0.5) || *r.TtftP95Ms != percentile(ttfb, 0.95) {
		t.Error("ttfb percentiles", ttfb, r.TtftP50Ms, r.TtftP95Ms)
	}
	same(t, "snapshots", parityRows(t, m, "SELECT platform_id, est_balance_remaining, created_at FROM quota_snapshot WHERE created_at >= ? AND created_at <= ? AND platform_id = 1 ORDER BY created_at", parityNow-30*dayMs, parityNow),
		lines(must(QuotaSnapshots(d, SnapshotQuery{PlatformID: func() *uint64 { v := uint64(1); return &v }()})), func(s QuotaSnapshot) []any { return []any{s.PlatformID, s.Remaining, s.CreatedAt} }))
}

func TestViewsAndUsageMatchSQL(t *testing.T) {
	d := paritySeed(t)
	m, l := d.Main.Handle, d.Log.Handle
	today := todayKey()
	for _, w := range []string{"today", "7d", "30d", "all"} {
		since, _ := windowSince(w)
		from := ""
		if since != nil {
			from = *since
		}
		bucket := "substr(time_hour, 1, 10)"
		if w == "today" {
			bucket = "time_hour"
		}
		for _, p := range []uint64{1, 3, 9} {
			of := fmt.Sprintf(" FROM stats_agg_hourly WHERE platform_id = %d AND deleted_at = 0 AND time_hour >= '%s'", p, from)
			same(t, "series", parityRows(t, m, "SELECT "+bucket+", SUM(request_count), SUM(success_count), SUM(sum_input_tokens), SUM(sum_output_tokens), SUM(sum_cache_tokens), SUM(sum_est_cost), SUM(sum_duration_ms)"+of+" GROUP BY 1 ORDER BY 1"),
				lines(must(UsageSeries(d, p, &w)), func(x PlatformUsageSeriesPoint) []any {
					return []any{x.Time, x.Requests, x.Success, x.InputTokens, x.OutputTokens, x.CacheTokens, x.EstCost, x.DurationMs}
				}))
			same(t, "distribution", parityRows(t, m, "SELECT model, SUM(request_count), SUM(sum_input_tokens + sum_output_tokens + sum_cache_tokens), SUM(sum_est_cost)"+of+" GROUP BY model ORDER BY 2 DESC, 3 DESC"),
				lines(must(ModelDistribution(d, p, &w)), func(x PlatformModelDistributionRow) []any { return []any{x.Model, x.Requests, x.Tokens, x.EstCost} }))
			u := must(PlatformUsage(d, p, &w))
			same(t, "platform usage", parityRows(t, m, "SELECT COALESCE(SUM(request_count), 0), COALESCE(SUM(success_count), 0), COALESCE(SUM(sum_input_tokens), 0), COALESCE(SUM(sum_output_tokens), 0), COALESCE(SUM(sum_cache_tokens), 0), COALESCE(SUM(sum_est_cost), 0.0), "+
				"COALESCE(SUM(CASE WHEN time_hour >= ?1 THEN sum_input_tokens + sum_output_tokens ELSE 0 END), 0), COALESCE(SUM(CASE WHEN time_hour >= ?1 THEN sum_est_cost ELSE 0.0 END), 0.0), "+
				"COALESCE(SUM(CASE WHEN time_hour >= ?1 THEN request_count ELSE 0 END), 0), COALESCE(SUM(CASE WHEN time_hour >= ?1 THEN success_count ELSE 0 END), 0)"+of, today),
				[]string{fmt.Sprint(u.TotalRequests, u.SuccessCount, u.TotalInputTokens, u.TotalOutputTokens, u.TotalCacheTokens, u.TotalCost, u.TodayTokens, u.TodayCost, u.TodayRequests, u.TodaySuccess)})
		}
	}
	totals := func(u UsageStats) []any {
		return []any{u.TotalRequests, u.SuccessCount, u.TotalInputTokens, u.TotalOutputTokens, u.TotalCacheTokens, u.TotalCost, u.TodayRequests, u.TodaySuccess}
	}
	const cols = "SUM(request_count), SUM(success_count), SUM(sum_input_tokens), SUM(sum_output_tokens), SUM(sum_cache_tokens), SUM(sum_est_cost), " +
		"SUM(CASE WHEN time_hour >= ?1 THEN request_count ELSE 0 END), SUM(CASE WHEN time_hour >= ?1 THEN success_count ELSE 0 END)"
	groups := must(AllGroupUsage(d))
	got := []string{}
	for _, k := range []string{"gk", "gk2", "gk3", "z"} {
		got = append(got, fmt.Sprint(append([]any{k}, totals(groups[k])...)...))
		same(t, "group usage", []string{parityRows(t, m, "SELECT "+cols+" FROM stats_agg_hourly WHERE group_key = ?2 AND deleted_at = 0", today, k)[0]},
			[]string{fmt.Sprint(totals(must(GroupUsage(d, k)))...)})
	}
	same(t, "all groups", parityRows(t, m, "SELECT group_key, "+cols+" FROM stats_agg_hourly WHERE deleted_at = 0 AND group_key <> '' GROUP BY group_key ORDER BY group_key", today), got)
	platforms := must(AllPlatformUsage(d))
	got = []string{}
	for _, p := range []uint64{1, 3, 9} {
		got = append(got, fmt.Sprint(append([]any{p}, totals(platforms[p])...)...))
	}
	same(t, "all platforms", parityRows(t, m, "SELECT platform_id, "+cols+" FROM stats_agg_hourly WHERE deleted_at = 0 AND platform_id > 0 GROUP BY platform_id ORDER BY platform_id", today), got)

	// Recent health and latency; platform 1 also owns the rows of its auto group gk without a platform.
	const mine = "deleted_at = 0 AND (platform_id = 1 OR (platform_id = 0 AND group_key IN ('gk')))"
	u := platforms[1]
	same(t, "health", parityRows(t, l, "SELECT COUNT(*), SUM(CASE WHEN status_code < 200 OR status_code >= 300 THEN 1 ELSE 0 END) FROM (SELECT status_code FROM proxy_log WHERE "+mine+" ORDER BY created_at DESC LIMIT 5)"),
		[]string{fmt.Sprint(u.RecentTotal, u.RecentFailures)})
	var dur []float64
	for _, v := range parityRows(t, l, "SELECT duration_ms FROM proxy_log WHERE "+mine+" AND status_code >= 200 AND status_code < 300 AND duration_ms > 0 ORDER BY created_at DESC LIMIT 50") {
		var f float64
		fmt.Sscan(v, &f)
		dur = append(dur, f)
	}
	slices.Sort(dur)
	if u.LatencyP50Ms == nil || *u.LatencyP50Ms != percentile(dur, 0.5) {
		t.Error("latency", u.LatencyP50Ms, dur)
	}

	for _, key := range []*string{nil, func() *string { s := "gk"; return &s }()} {
		same(t, "flow", parityRows(t, m, "SELECT client, group_key, req_model, request_class, platform_id, model, SUM(request_count), SUM(sum_input_tokens + sum_output_tokens + sum_cache_tokens), SUM(sum_est_cost) FROM stats_agg_hourly "+
			"WHERE time_hour >= ?1 AND time_hour <= ?2 AND deleted_at = 0 AND (?3 IS NULL OR group_key = ?3) GROUP BY client, group_key, req_model, request_class, platform_id, model ORDER BY 7 DESC", db.HourKey(parityNow-7*dayMs), db.HourKey(parityNow), key),
			lines(must(FlowBreakdown(d, "7d", key)), func(f FlowRow) []any {
				return []any{f.Client, f.GroupKey, f.ReqModel, f.RequestClass, f.PlatformID, f.Model, f.Requests, f.Tokens, f.EstCost}
			}))
	}
	same(t, "daily", parityRows(t, m, "SELECT substr(time_hour, 1, 10), platform_id, SUM(request_count), SUM(sum_est_cost) FROM stats_agg_hourly WHERE group_key = 'gk' AND time_hour >= ? AND deleted_at = 0 GROUP BY 1, platform_id ORDER BY 1, 3 DESC",
		nowDay()), lines(must(DailyBreakdown(d, "gk")), func(x GroupDailyBreakdown) []any { return []any{x.Day, x.PlatformID, x.Requests, x.EstCost} }))
	latest := must(GetLatestRouting(d, "gk"))
	want := parityRows(t, l, "SELECT platform_id, model, actual_model, created_at, routing FROM proxy_log WHERE group_key = 'gk' AND routing != '' AND deleted_at = 0 ORDER BY id DESC LIMIT 1")
	if latest != nil {
		same(t, "routing", []string{fmt.Sprint(latest.PlatformID, latest.SourceModel, latest.ActualModel, latest.CreatedAt)},
			[]string{parityRows(t, l, "SELECT platform_id, model, actual_model, created_at FROM proxy_log WHERE group_key = 'gk' AND routing != '' AND deleted_at = 0 ORDER BY id DESC LIMIT 1")[0]})
	} else if len(want) != 0 && parseRouting(want[0]) != nil {
		t.Error("routing missing", want)
	}
	for k, r := range must(LastRequests(d, []string{"gk", "gk2", "gk3", "no"})) {
		same(t, "last "+k, parityRows(t, l, "SELECT id, status_code, created_at, duration_ms, blocked_reason FROM proxy_log WHERE group_key = ? AND deleted_at = 0 ORDER BY created_at DESC LIMIT 1", k),
			[]string{fmt.Sprint(r.ID, r.StatusCode, r.CreatedAt, r.DurationMs, r.BlockedReason)})
	}
	rate, ok := GroupHourlyRate(d, "gk")
	var total float64
	fmt.Sscan(parityRows(t, m, "SELECT COALESCE(SUM(sum_est_cost), 0.0) FROM stats_agg_hourly WHERE time_hour >= ? AND deleted_at = 0 AND group_key = 'gk'", db.HourKey(parityNow-7*dayMs))[0], &total)
	if !ok || rate <= 0 || total <= 0 {
		t.Error("hourly rate", rate, ok, total)
	}
	same(t, "cost since", parityRows(t, m, "SELECT COALESCE(SUM(sum_est_cost), 0.0) FROM stats_agg_hourly WHERE time_hour >= ? AND deleted_at = 0 AND platform_id = 1", db.HourKey(parityNow-dayMs)),
		[]string{fmt.Sprint(CostSince(d, 1, parityNow-dayMs))})
}

func nowDay() string { return time.UnixMilli(parityNow-7*dayMs).Format("2006-01-02") + " 00:00:00" }

func writeSession(t *testing.T, home, sid, title string) {
	t.Helper()
	dir := filepath.Join(home, ".claude", "projects", "p")
	err := os.MkdirAll(dir, 0o755)
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, sid+".jsonl"), []byte(`{"type":"custom-title","customTitle":"`+title+`"}`), 0o644)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestSessionsMatchSQL(t *testing.T) {
	d := paritySeed(t)
	l := d.Log.Handle
	list := must(GetSessionStats(d, nil, nil))
	const where = "FROM proxy_log WHERE deleted_at = 0 AND session_key != '' AND created_at >= ?"
	since := parityNow - 7*dayMs
	same(t, "sessions", parityRows(t, l, "SELECT session_key, COUNT(*), SUM(input_tokens), SUM(output_tokens), SUM(cache_tokens), SUM(est_cost), MIN(created_at), MAX(created_at) "+where+" GROUP BY session_key ORDER BY MAX(created_at) DESC LIMIT 200", since),
		lines(list, func(s SessionStats) []any {
			return []any{s.SessionKey, s.Requests, s.InputTokens, s.OutputTokens, s.CacheTokens, s.EstCost, s.FirstCreatedAt, s.LastCreatedAt}
		}))
	for _, s := range list {
		var raw any
		if err := l.Read.QueryRow("SELECT request_body "+where+" AND session_key = ? AND request_body != '' ORDER BY created_at ASC LIMIT 1", since, s.SessionKey).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		body := must(db.DecodeLarge(raw))
		if s.Title != firstRunes(body, titleRunes) {
			t.Errorf("title of %s = %q, want the start of %q", s.SessionKey, s.Title, body)
		}
	}
}

func TestRebuildUpsertMatchesSQL(t *testing.T) {
	d := paritySeed(t)
	m := d.Main.Handle
	const cols = "SELECT time_hour, model, group_key, platform_id, client, req_model, request_class, request_count, success_count, error_count, sum_input_tokens, sum_output_tokens, sum_cache_tokens, sum_est_cost, sum_duration_ms, created_at, updated_at, deleted_at FROM stats_agg_hourly ORDER BY 1,2,3,4,5,6,7"
	if err := Rebuild(d, false); err != nil {
		t.Fatal(err)
	}
	// Overwrite a rebuilt row, then rebuild again: the conflict restores the sums and keeps created_at and deleted_at.
	if _, err := m.Write.Exec("UPDATE stats_agg_hourly SET request_count = 99, created_at = 5, updated_at = 5, deleted_at = 3 WHERE request_count = 1 AND updated_at = ?", parityNow); err != nil {
		t.Fatal(err)
	}
	if err := Rebuild(d, false); err != nil {
		t.Fatal(err)
	}
	if n := parityRows(t, m, "SELECT COUNT(*) FROM stats_agg_hourly WHERE request_count = 99 AND model != 'am'"); n[0] != "0" {
		t.Error("sums not overwritten", n)
	}
	if n := parityRows(t, m, "SELECT COUNT(*) FROM stats_agg_hourly WHERE created_at = 5 AND (deleted_at != 3 OR updated_at != ?)", parityNow); n[0] != "0" {
		t.Error("upsert changed created_at/deleted_at", n)
	}
	if n := parityRows(t, m, "SELECT COUNT(*) > 0 FROM stats_agg_hourly WHERE created_at = 5 AND deleted_at = 3"); n[0] != "1" {
		t.Error("no conflicting row exercised", n, parityRows(t, m, cols))
	}
}

func TestCleanupMatchesSQL(t *testing.T) {
	d := paritySeed(t)
	l := d.Log.Handle
	cutoff := parityNow - 5*3_600_000
	const ids = "SELECT id FROM proxy_log ORDER BY id"
	kept := parityRows(t, l, "SELECT id FROM proxy_log WHERE deleted_at = 0 AND created_at >= ? ORDER BY id", cutoff)
	requests := parityRows(t, l, "SELECT id FROM request_log WHERE created_at >= ? ORDER BY id", cutoff)
	var rows, size int64
	if err := l.Read.QueryRow("SELECT COUNT(*), COALESCE(SUM(length(CAST(request_body AS BLOB)) + length(CAST(upstream_request_body AS BLOB)) + length(CAST(response_body AS BLOB)) + length(CAST(user_response_body AS BLOB))), 0) FROM proxy_log WHERE created_at < ? AND deleted_at = 0", cutoff).Scan(&rows, &size); err != nil {
		t.Fatal(err)
	}
	s := LogSettings{RetentionDays: 5, RetentionUnit: "hour"}
	if e := must(EstimateCleanup(d, s)); e.OverdueRows != rows || e.OverdueBodyBytes != size || e.DbSizeBytes == 0 {
		t.Error("estimate", e, rows, size)
	}
	emptied := parityRows(t, l, "SELECT id, CASE WHEN created_at < ?1 THEN '' ELSE request_url END, CASE WHEN created_at < ?1 THEN '' ELSE field_trace END, CASE WHEN created_at < ?1 THEN 0 ELSE length(response_body) END FROM proxy_log ORDER BY id", parityNow-2*3_600_000)
	RunRetention(d, LogSettings{UserRequestRetentionDays: 2, UserRequestRetentionUnit: "hour", UpstreamRequestRetentionDays: 2, UpstreamRequestRetentionUnit: "hour"})
	// RetentionDays 0 keeps the live rows; soft-deleted ones are purged.
	live := parityRows(t, l, ids)
	var want []string
	for _, row := range emptied {
		if slices.ContainsFunc(live, func(id string) bool { return strings.HasPrefix(row, id) }) {
			want = append(want, row)
		}
	}
	same(t, "emptied", want, parityRows(t, l, "SELECT id, request_url, field_trace, length(response_body) FROM proxy_log ORDER BY id"))
	RunRetention(d, s)
	same(t, "proxy_log kept", kept, parityRows(t, l, ids))
	same(t, "request_log kept", requests, parityRows(t, l, "SELECT id FROM request_log ORDER BY id"))
}

func TestSessionNameCacheUpsert(t *testing.T) {
	d := paritySeed(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	writeSession(t, home, "zzz", "new name")
	for range 2 {
		if got := sessionName(d, "claude_code", "zzz"); got != "new name" {
			t.Fatal(got)
		}
	}
	same(t, "cache", []string{fmt.Sprint("{\"name\":\"new name\",\"offset\":0,\"source\":\"\"}", parityNow/1000, 1)},
		parityRows(t, d.Main.Handle, "SELECT value, updated_at, (SELECT COUNT(*) FROM session_name_cache WHERE session_id = 'zzz') FROM session_name_cache WHERE session_id = 'zzz'"))
}
