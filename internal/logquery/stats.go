package logquery

// stats_query. Port of Rust aidog_stats/src/{query_stats,stats_log_enrich}.rs. Hourly and daily
// read stats_agg_hourly; minute and 5min read proxy_log.

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"
	"strconv"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

// StatsQuery is the filter and shape of one statistics request.
type StatsQuery struct {
	Start            *int64    `json:"start"`
	End              *int64    `json:"end"`
	Granularity      *string   `json:"granularity"`
	GroupBy          *string   `json:"group_by"`
	FilterGroup      *string   `json:"filter_group"`
	FilterModel      *string   `json:"filter_model"`
	FilterPlatform   *string   `json:"filter_platform"`
	FilterCodingPlan *bool     `json:"filter_coding_plan"`
	FilterClients    *[]string `json:"filter_clients"`
	SeriesBy         *string   `json:"series_by"`
	Limit            *uint32   `json:"limit"`
}

//tsgen:export
type StatsOverview struct {
	TotalRequests     int32   `json:"total_requests"`
	SuccessRate       float64 `json:"success_rate"`
	TotalInputTokens  int64   `json:"total_input_tokens"`
	TotalOutputTokens int64   `json:"total_output_tokens"`
	TotalCacheTokens  int64   `json:"total_cache_tokens"`
	CacheRate         float64 `json:"cache_rate"`
	AvgDurationMs     float64 `json:"avg_duration_ms"`
	TotalCost         float64 `json:"total_cost"`
}

type Bucket struct {
	TimeBucket    string   `json:"time_bucket"`
	TotalRequests int32    `json:"total_requests"`
	SuccessCount  int32    `json:"success_count"`
	ErrorCount    int32    `json:"error_count"`
	InputTokens   int64    `json:"input_tokens"`
	OutputTokens  int64    `json:"output_tokens"`
	CacheTokens   int64    `json:"cache_tokens"`
	AvgDurationMs float64  `json:"avg_duration_ms"`
	TotalCost     float64  `json:"total_cost"`
	TtftP50Ms     *float64 `json:"ttft_p50_ms"`
}

//tsgen:export
type DimensionEntry struct {
	Name          string  `json:"name"`
	TotalRequests int32   `json:"total_requests"`
	SuccessCount  int32   `json:"success_count"`
	InputTokens   int64   `json:"input_tokens"`
	OutputTokens  int64   `json:"output_tokens"`
	CacheTokens   int64   `json:"cache_tokens"`
	CacheRate     float64 `json:"cache_rate"`
	AvgDurationMs float64 `json:"avg_duration_ms"`
	TotalCost     float64 `json:"total_cost"`
}

type Series struct {
	Name    string   `json:"name"`
	Buckets []Bucket `json:"buckets"`
}

// 错误按状态码分布的一项（`StatsResult.error_by_status`）。
//
//tsgen:export
type StatusErrorCount struct {
	Code  int32  `json:"code"`
	Count uint32 `json:"count"`
}

type StatsResult struct {
	StatsOverview    StatsOverview      `json:"overview"`
	Buckets          []Bucket           `json:"buckets"`
	DimensionData    []DimensionEntry   `json:"dimension_data"`
	AvailableModels  []string           `json:"available_models"`
	Series           []Series           `json:"series"`
	AvailableClients []string           `json:"available_clients"`
	TtftP50Ms        *float64           `json:"ttft_p50_ms"`
	TtftP95Ms        *float64           `json:"ttft_p95_ms"`
	ErrorByStatus    []StatusErrorCount `json:"error_by_status"`
}

// sum accumulates rows or aggregate columns.
type sum struct {
	req, succ, fail, in, out, cache, dur int64
	cost                                 float64
}

func (s *sum) add(o sum) {
	s.req, s.succ, s.fail = s.req+o.req, s.succ+o.succ, s.fail+o.fail
	s.in, s.out, s.cache = s.in+o.in, s.out+o.out, s.cache+o.cache
	s.dur, s.cost = s.dur+o.dur, s.cost+o.cost
}

func ratio(a, b int64) float64 {
	if b <= 0 {
		return 0
	}
	return float64(a) / float64(b)
}

func (s sum) overview() StatsOverview {
	return StatsOverview{int32(s.req), ratio(s.succ, s.req) * 100, s.in, s.out, s.cache, ratio(s.cache, s.in+s.cache) * 100, ratio(s.dur, s.req), s.cost}
}

func (s sum) bucket(key string) Bucket {
	return Bucket{TimeBucket: key, TotalRequests: int32(s.req), SuccessCount: int32(s.succ), ErrorCount: int32(s.fail),
		InputTokens: s.in, OutputTokens: s.out, CacheTokens: s.cache, AvgDurationMs: ratio(s.dur, s.req), TotalCost: s.cost}
}

func (s sum) dimension(name string) DimensionEntry {
	return DimensionEntry{name, int32(s.req), int32(s.succ), s.in, s.out, s.cache, ratio(s.cache, s.in+s.cache) * 100, ratio(s.dur, s.req), s.cost}
}

// lookup are the cross-database reads a query needs.
type lookup struct {
	names  map[int64]string
	auto   map[string]int64
	coding []int64 // nil unless the coding plan filter is on
}

func (l lookup) eff(platform int64, group string) int64 {
	if platform != 0 {
		return platform
	}
	return l.auto[group]
}

// codingPlanIDs are the platforms with a coding plan endpoint.
func codingPlanIDs(d *db.DB) ([]int64, error) {
	ids := []int64{}
	_, err := collect(d.Platform.Read, func(rows *sql.Rows) (struct{}, error) {
		var id int64
		var raw string
		err := rows.Scan(&id, &raw)
		var eps []router.Endpoint
		if json.Unmarshal([]byte(raw), &eps) == nil && slices.ContainsFunc(eps, func(e router.Endpoint) bool { return e.CodingPlan }) {
			ids = append(ids, id)
		}
		return struct{}{}, err
	}, "SELECT id, endpoints FROM platform")
	return ids, err
}

func platformNames(d *db.DB, out map[int64]string) error {
	_, err := collect(d.Platform.Read, func(rows *sql.Rows) (struct{}, error) {
		var id int64
		var name string
		err := rows.Scan(&id, &name)
		out[id] = name
		return struct{}{}, err
	}, "SELECT id, name FROM platform")
	return err
}

func (q StatsQuery) fine() bool {
	return q.Granularity != nil && (*q.Granularity == "minute" || *q.Granularity == "5min")
}

func (q StatsQuery) span() (int64, int64) {
	end, start := nowMs(), nowMs()-7*dayMs
	if q.End != nil {
		end = *q.End
	}
	if q.Start != nil {
		start = *q.Start
	}
	return start, end
}

func (q StatsQuery) limit() int {
	if q.Limit != nil {
		return int(*q.Limit)
	}
	return 50
}

func (q StatsQuery) seriesDim() string {
	if q.SeriesBy != nil && slices.Contains([]string{"platform", "model", "group", "client"}, *q.SeriesBy) {
		return *q.SeriesBy
	}
	return ""
}

func (q StatsQuery) codingFilter() bool { return q.FilterCodingPlan != nil && *q.FilterCodingPlan }

func (q *query) coding(ids []int64) {
	if len(ids) == 0 {
		q.add("1=0")
		return
	}
	q.add("platform_id IN ("+marks(len(ids))+")", anys(ids)...)
}

// series keeps the largest dimensions, by total requests, and names platform ids.
func makeSeries(m map[string]map[string]*sum, platform bool, names map[int64]string, limit int) []Series {
	total := func(k string) (n int64) {
		for _, s := range m[k] {
			n += s.req
		}
		return n
	}
	dims := slices.SortedFunc(maps.Keys(m), func(a, b string) int { return cmp.Or(cmp.Compare(total(b), total(a)), cmp.Compare(a, b)) })
	dims = dims[:min(len(dims), limit)]
	out := []Series{}
	for _, dim := range dims {
		s := Series{Name: dim, Buckets: []Bucket{}}
		if platform {
			id, _ := strconv.ParseInt(dim, 10, 64)
			s.Name = names[id]
		}
		for _, key := range slices.Sorted(maps.Keys(m[dim])) {
			s.Buckets = append(s.Buckets, m[dim][key].bucket(key))
		}
		out = append(out, s)
	}
	return out
}

func put(m map[string]map[string]*sum, dim, key string) *sum {
	if m[dim] == nil {
		m[dim] = map[string]*sum{}
	}
	if m[dim][key] == nil {
		m[dim][key] = &sum{}
	}
	return m[dim][key]
}
