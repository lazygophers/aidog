package logquery

// The minute paths over proxy_log, the latency and error enrichment, the scatter histogram and
// the query entry points.

import (
	"database/sql"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/lazygophers/aidog/internal/db"
)

func minuteKey(ms int64, five bool) string {
	secs := ms / 1000
	if five {
		secs = secs / 300 * 300
	}
	return time.Unix(secs, 0).Format("2006-01-02 15:04")
}

// rawWhere is the pushed-down part of a proxy_log query.
func rawWhere(start, end int64, group, model *string) query {
	w := query{}
	w.add("deleted_at = 0")
	w.add("created_at >= ?", start)
	w.add("created_at <= ?", end)
	if group != nil {
		w.add("group_key = ?", *group)
	}
	if model != nil {
		w.add("(model = ? OR actual_model = ?)", *model, *model)
	}
	return w
}

// platformFilter applies the filters that need the traced-back platform id.
type platformFilter struct {
	want   *int64
	coding []int64
}

func newPlatformFilter(platform *string, coding bool, l lookup) platformFilter {
	var f platformFilter
	if platform != nil {
		if id, err := strconv.ParseInt(*platform, 10, 64); err == nil {
			f.want = &id
		}
	}
	if coding {
		f.coding = l.coding
	}
	return f
}

func (f platformFilter) keep(id int64) bool {
	return (f.want == nil || id == *f.want) && (f.coding == nil || slices.Contains(f.coding, id))
}

func statsRaw(d *db.DB, q StatsQuery, l lookup) (r StatsResult, err error) {
	start, end := q.span()
	five := *q.Granularity == "5min"
	filter := newPlatformFilter(q.FilterPlatform, q.codingFilter(), l)
	client := func(c string) bool {
		return q.FilterClients == nil || len(*q.FilterClients) == 0 || slices.Contains(*q.FilterClients, c)
	}
	var total sum
	buckets := map[string]*sum{}
	dims := map[string]*sum{}
	series := map[string]map[string]*sum{}
	ids := map[string]int64{}
	dimKey := func(dim string, eff int64, group, model, c string) (string, bool) {
		switch dim {
		case "platform":
			k := strconv.FormatInt(eff, 10)
			ids[k] = eff
			return k, true
		case "model":
			return model, model != ""
		case "client":
			return c, true
		}
		return group, true
	}
	w := rawWhere(start, end, q.FilterGroup, q.FilterModel)
	_, err = collect(d.Log.Read, func(rows *sql.Rows) (struct{}, error) {
		var created, status, platform int64
		var row sum
		var group, model, c string
		if err := rows.Scan(&created, &status, &row.in, &row.out, &row.cache, &row.dur, &row.cost, &platform, &group, &model, &c); err != nil {
			return struct{}{}, err
		}
		eff := l.eff(platform, group)
		if !filter.keep(eff) || !client(c) {
			return struct{}{}, nil
		}
		row.req = 1
		if status >= 200 && status < 300 {
			row.succ = 1
		} else {
			row.fail = 1
		}
		key := minuteKey(created, five)
		total.add(row)
		if buckets[key] == nil {
			buckets[key] = &sum{}
		}
		buckets[key].add(row)
		if q.GroupBy != nil {
			if k, ok := dimKey(*q.GroupBy, eff, group, model, c); ok {
				if dims[k] == nil {
					dims[k] = &sum{}
				}
				dims[k].add(row)
			}
		}
		if dim := q.seriesDim(); dim != "" {
			if k, ok := dimKey(dim, eff, group, model, c); ok {
				put(series, k, key).add(row)
			}
		}
		return struct{}{}, nil
	}, "SELECT created_at, status_code, COALESCE(input_tokens,0), COALESCE(output_tokens,0), COALESCE(cache_tokens,0), COALESCE(duration_ms,0), "+
		"COALESCE(est_cost,0.0), platform_id, group_key, actual_model, client FROM proxy_log WHERE "+w.and(), w.args...)
	if err != nil {
		return r, err
	}
	r.StatsOverview = total.overview()
	r.Buckets = []Bucket{}
	for _, k := range slices.Sorted(maps.Keys(buckets)) {
		r.Buckets = append(r.Buckets, buckets[k].bucket(k))
	}
	r.DimensionData = []DimensionEntry{}
	for _, k := range slices.Sorted(maps.Keys(dims)) {
		name := k
		if q.GroupBy != nil && *q.GroupBy == "platform" {
			name = l.names[ids[k]]
		}
		r.DimensionData = append(r.DimensionData, dims[k].dimension(name))
	}
	slices.SortStableFunc(r.DimensionData, func(a, b DimensionEntry) int { return int(b.TotalRequests - a.TotalRequests) })
	r.DimensionData = r.DimensionData[:min(len(r.DimensionData), q.limit())]
	r.Series = makeSeries(series, q.seriesDim() == "platform", l.names, q.limit())

	// The option lists ignore the model and client filters.
	models, clients := map[string]bool{}, map[string]bool{}
	options := rawWhere(start, end, q.FilterGroup, nil)
	_, err = collect(d.Log.Read, func(rows *sql.Rows) (struct{}, error) {
		var platform int64
		var group, actual, model, c string
		if err := rows.Scan(&platform, &group, &actual, &model, &c); err != nil {
			return struct{}{}, err
		}
		if !filter.keep(l.eff(platform, group)) {
			return struct{}{}, nil
		}
		if c != "" {
			clients[c] = true
		}
		if client(c) {
			if actual == "" {
				actual = model
			}
			models[actual] = true
		}
		return struct{}{}, nil
	}, "SELECT platform_id, group_key, actual_model, model, client FROM proxy_log WHERE "+options.and(), options.args...)
	r.AvailableModels = slices.AppendSeq([]string{}, maps.Keys(models))
	r.AvailableClients = slices.AppendSeq([]string{}, maps.Keys(clients))
	slices.Sort(r.AvailableModels)
	slices.Sort(r.AvailableClients)
	return r, err
}

// enrich adds the first-byte percentiles and the errors by status code, read from proxy_log.
func enrich(d *db.DB, q StatsQuery, l lookup, r *StatsResult) error {
	start, end := q.span()
	w := rawWhere(start, end, q.FilterGroup, q.FilterModel)
	if q.FilterPlatform != nil {
		if id, err := strconv.ParseInt(*q.FilterPlatform, 10, 64); err == nil {
			w.add("platform_id = ?", id)
		}
	}
	if q.codingFilter() && l.coding != nil {
		w.coding(l.coding)
	}
	if q.FilterClients != nil && len(*q.FilterClients) > 0 {
		w.in("client", "IN", *q.FilterClients)
	}
	var all []float64
	byBucket := map[string][]float64{}
	_, err := collect(d.Log.Read, func(rows *sql.Rows) (struct{}, error) {
		var created int64
		var t float64
		if err := rows.Scan(&created, &t); err != nil {
			return struct{}{}, err
		}
		var key string
		switch g := q.Granularity; {
		case g != nil && *g == "hourly":
			key = db.HourKey(created)
		case g != nil && *g == "minute":
			key = minuteKey(created, false)
		case g != nil && *g == "5min":
			key = minuteKey(created, true)
		default:
			key = db.HourKey(created)[:10]
		}
		all = append(all, t)
		byBucket[key] = append(byBucket[key], t)
		return struct{}{}, nil
	}, "SELECT created_at, t FROM (SELECT created_at, "+ttfbExpr+" AS t FROM proxy_log WHERE "+w.and()+
		" AND status_code >= 200 AND status_code < 300 ORDER BY created_at DESC LIMIT 200000) WHERE t > 0", w.args...)
	if err != nil {
		return err
	}
	if len(all) > 0 {
		slices.Sort(all)
		p50, p95 := percentile(all, 0.5), percentile(all, 0.95)
		r.TtftP50Ms, r.TtftP95Ms = &p50, &p95
	}
	for i := range r.Buckets {
		if v := byBucket[r.Buckets[i].TimeBucket]; len(v) > 0 {
			slices.Sort(v)
			p := percentile(v, 0.5)
			r.Buckets[i].TtftP50Ms = &p
		}
	}
	r.ErrorByStatus, err = collect(d.Log.Read, func(rows *sql.Rows) (e StatusErrorCount, err error) {
		return e, rows.Scan(&e.Code, &e.Count)
	}, "SELECT status_code, COUNT(*) FROM proxy_log WHERE "+w.and()+" AND status_code >= 400 GROUP BY status_code ORDER BY COUNT(*) DESC, status_code ASC", w.args...)
	return err
}

// QueryStats answers a batch of statistics queries.
func QueryStats(d *db.DB, queries []StatsQuery) ([]StatsResult, error) {
	l := lookup{names: map[int64]string{}}
	var err error
	if l.auto, err = db.AutoFromMap(d); err != nil {
		return nil, fmt.Errorf("query_stats load auto_map: %w", err)
	}
	if err = platformNames(d, l.names); err != nil {
		return nil, fmt.Errorf("query_stats load platform_names: %w", err)
	}
	if slices.ContainsFunc(queries, StatsQuery.codingFilter) {
		if l.coding, err = codingPlanIDs(d); err != nil {
			return nil, fmt.Errorf("query_stats load coding_ids: %w", err)
		}
	}
	out := []StatsResult{}
	for _, q := range queries {
		run := statsAgg
		if q.fine() {
			run = statsRaw
		}
		r, err := run(d, q, l)
		if err != nil {
			return nil, err
		}
		if err := enrich(d, q, l, &r); err != nil {
			return nil, fmt.Errorf("stats enrich (ttft / error_by_status): %w", err)
		}
		out = append(out, r)
	}
	return out, nil
}

// ScatterQuery filters the latency / cost histogram.
type ScatterQuery struct {
	Start            *int64    `json:"start"`
	End              *int64    `json:"end"`
	FilterGroup      *string   `json:"filter_group"`
	FilterModel      *string   `json:"filter_model"`
	FilterPlatform   *string   `json:"filter_platform"`
	FilterCodingPlan *bool     `json:"filter_coding_plan"`
	FilterClients    *[]string `json:"filter_clients"`
}

type Histogram struct {
	DurationBins []float64 `json:"duration_bins"`
	CostBins     []float64 `json:"cost_bins"`
	Counts       [][]int64 `json:"counts"`
}

func binEdges(lo, hi float64, target int) []float64 {
	step := 1.0
	if raw := (hi - lo) / float64(target); raw > 0 && !math.IsInf(raw, 0) {
		base := math.Pow(10, math.Floor(math.Log10(raw)))
		switch frac := raw / base; {
		case frac <= 1:
			step = base
		case frac <= 2:
			step = 2 * base
		case frac <= 5:
			step = 5 * base
		default:
			step = 10 * base
		}
	}
	start := math.Floor(lo/step) * step
	n := max(int(math.Ceil(max(hi-start, 0)/step)), 1)
	out := make([]float64, n+1)
	for i := range out {
		out[i] = start + float64(i)*step
	}
	return out
}

func histogram(points [][2]float64) Histogram {
	h := Histogram{[]float64{}, []float64{}, [][]int64{}}
	if len(points) == 0 {
		return h
	}
	lo, hi := points[0], points[0]
	for _, p := range points {
		for i := range p {
			lo[i], hi[i] = min(lo[i], p[i]), max(hi[i], p[i])
		}
	}
	h.DurationBins, h.CostBins = binEdges(lo[0], hi[0], 24), binEdges(lo[1], hi[1], 16)
	index := func(v float64, bins []float64) int {
		return min(max(int((v-bins[0])/(bins[1]-bins[0])), 0), len(bins)-2)
	}
	for range len(h.DurationBins) - 1 {
		h.Counts = append(h.Counts, make([]int64, len(h.CostBins)-1))
	}
	for _, p := range points {
		h.Counts[index(p[0], h.DurationBins)][index(p[1], h.CostBins)]++
	}
	return h
}

func Scatter(d *db.DB, q ScatterQuery) (Histogram, error) {
	var h Histogram
	l := lookup{}
	var err error
	if l.auto, err = db.AutoFromMap(d); err != nil {
		return h, fmt.Errorf("scatter_histogram load auto_map: %w", err)
	}
	coding := q.FilterCodingPlan != nil && *q.FilterCodingPlan
	if coding {
		if l.coding, err = codingPlanIDs(d); err != nil {
			return h, fmt.Errorf("scatter_histogram load coding_ids: %w", err)
		}
	}
	start, end := StatsQuery{Start: q.Start, End: q.End}.span()
	w := rawWhere(start, end, q.FilterGroup, q.FilterModel)
	if q.FilterClients != nil && len(*q.FilterClients) > 0 {
		w.in("client", "IN", *q.FilterClients)
	}
	filter := newPlatformFilter(q.FilterPlatform, coding, l)
	var points [][2]float64
	_, err = collect(d.Log.Read, func(rows *sql.Rows) (struct{}, error) {
		var dur, platform int64
		var cost float64
		var group string
		err := rows.Scan(&dur, &cost, &platform, &group)
		if err == nil && filter.keep(l.eff(platform, group)) {
			points = append(points, [2]float64{float64(dur), cost})
		}
		return struct{}{}, err
	}, "SELECT COALESCE(duration_ms,0), COALESCE(est_cost,0.0), platform_id, group_key FROM proxy_log WHERE "+w.and(), w.args...)
	if err != nil {
		return h, err
	}
	return histogram(points), nil
}

// 单条配额快照（chart-engine D4 / #34）：真实余额查询成功时的 `est_balance_remaining` 落库值。
//
//tsgen:export
type QuotaSnapshot struct {
	PlatformID int64   `json:"platform_id"`
	Remaining  float64 `json:"est_balance_remaining"`
	// 毫秒 Unix 时间戳。
	CreatedAt int64 `json:"created_at"`
}

// SnapshotQuery defaults to the last 30 days.
type SnapshotQuery struct {
	Start      *int64  `json:"start"`
	End        *int64  `json:"end"`
	PlatformID *uint64 `json:"platform_id"`
}

func QuotaSnapshots(d *db.DB, q SnapshotQuery) ([]QuotaSnapshot, error) {
	end := nowMs()
	if q.End != nil {
		end = *q.End
	}
	start := end - 30*dayMs
	if q.Start != nil {
		start = *q.Start
	}
	w := query{}
	w.add("created_at >= ? AND created_at <= ?", start, end)
	if q.PlatformID != nil {
		w.add("platform_id = ?", int64(*q.PlatformID))
	}
	return collect(d.Main.Read, func(rows *sql.Rows) (s QuotaSnapshot, err error) {
		return s, rows.Scan(&s.PlatformID, &s.Remaining, &s.CreatedAt)
	}, "SELECT platform_id, est_balance_remaining, created_at FROM quota_snapshot WHERE "+w.and()+" ORDER BY created_at", w.args...)
}
