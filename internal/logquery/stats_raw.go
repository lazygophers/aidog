package logquery

// The minute paths over proxy_log, the latency and error enrichment, the scatter histogram and
// the query entry points.

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"time"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/proxylog"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/quotasnapshot"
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
	w.add(proxylog.DeletedAt(0), proxylog.CreatedAtGTE(start), proxylog.CreatedAtLTE(end))
	if group != nil {
		w.add(proxylog.GroupKey(*group))
	}
	if model != nil {
		w.add(proxylog.Or(proxylog.Model(*model), proxylog.ActualModel(*model)))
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
	rows, err := d.Log.Reader.ProxyLog.Query().Where(w.where).Select(proxylog.FieldCreatedAt, proxylog.FieldStatusCode, proxylog.FieldInputTokens,
		proxylog.FieldOutputTokens, proxylog.FieldCacheTokens, proxylog.FieldDurationMs, proxylog.FieldEstCost, proxylog.FieldPlatformID,
		proxylog.FieldGroupKey, proxylog.FieldActualModel, proxylog.FieldClient).All(db.Bg)
	if err != nil {
		return r, err
	}
	for _, x := range rows {
		group, model, c := x.GroupKey, x.ActualModel, x.Client
		eff := l.eff(x.PlatformID, group)
		if !filter.keep(eff) || !client(c) {
			continue
		}
		row := sum{req: 1, in: x.InputTokens, out: x.OutputTokens, cache: x.CacheTokens, dur: x.DurationMs, cost: x.EstCost}
		if x.StatusCode >= 200 && x.StatusCode < 300 {
			row.succ = 1
		} else {
			row.fail = 1
		}
		key := minuteKey(x.CreatedAt, five)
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
	rows, err = d.Log.Reader.ProxyLog.Query().Where(options.where).Select(proxylog.FieldPlatformID, proxylog.FieldGroupKey,
		proxylog.FieldActualModel, proxylog.FieldModel, proxylog.FieldClient).All(db.Bg)
	for _, x := range rows {
		if !filter.keep(l.eff(x.PlatformID, x.GroupKey)) {
			continue
		}
		c, actual := x.Client, x.ActualModel
		if c != "" {
			clients[c] = true
		}
		if client(c) {
			if actual == "" {
				actual = x.Model
			}
			models[actual] = true
		}
	}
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
			w.add(proxylog.PlatformID(id))
		}
	}
	if q.codingFilter() && l.coding != nil {
		w.coding(proxylog.FieldPlatformID, l.coding)
	}
	if q.FilterClients != nil && len(*q.FilterClients) > 0 {
		w.add(proxylog.ClientIn(*q.FilterClients...))
	}
	var all []float64
	byBucket := map[string][]float64{}
	// The newest successes, then those with a first-byte time.
	t := sql.Table(proxylog.Table)
	newest := sql.Select(t.C(proxylog.FieldCreatedAt)).From(t)
	newest.AppendSelectExprAs(sql.Raw(ttfbExpr(t.C(proxylog.FieldAttempts))), "t")
	w.where(newest)
	proxylog.StatusCodeGTE(200)(newest)
	proxylog.StatusCodeLT(300)(newest)
	newest.OrderBy(sql.Desc(t.C(proxylog.FieldCreatedAt))).Limit(200000).As("r")
	var rows []struct {
		CreatedAt int64   `json:"created_at"`
		T         float64 `json:"t"`
	}
	err := d.Log.Reader.ProxyLog.Query().Modify(func(s *sql.Selector) {
		s.From(newest).Select(newest.C(proxylog.FieldCreatedAt), newest.C("t")).Where(sql.GT(newest.C("t"), 0))
	}).Scan(db.Bg, &rows)
	if err != nil {
		return err
	}
	for _, x := range rows {
		var key string
		switch g := q.Granularity; {
		case g != nil && *g == "hourly":
			key = db.HourKey(x.CreatedAt)
		case g != nil && *g == "minute":
			key = minuteKey(x.CreatedAt, false)
		case g != nil && *g == "5min":
			key = minuteKey(x.CreatedAt, true)
		default:
			key = db.HourKey(x.CreatedAt)[:10]
		}
		all = append(all, x.T)
		byBucket[key] = append(byBucket[key], x.T)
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
	r.ErrorByStatus = []StatusErrorCount{}
	return d.Log.Reader.ProxyLog.Query().Modify(func(s *sql.Selector) {
		s.SelectExpr(db.Col(s, proxylog.FieldStatusCode, "code"), db.CountAll("count"))
		w.where(s)
		proxylog.StatusCodeGTE(400)(s)
		s.GroupBy(s.C(proxylog.FieldStatusCode)).OrderBy(sql.Desc("count"), sql.Asc(s.C(proxylog.FieldStatusCode)))
	}).Scan(db.Bg, &r.ErrorByStatus)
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
		w.add(proxylog.ClientIn(*q.FilterClients...))
	}
	filter := newPlatformFilter(q.FilterPlatform, coding, l)
	var points [][2]float64
	rows, err := d.Log.Reader.ProxyLog.Query().Where(w.where).
		Select(proxylog.FieldDurationMs, proxylog.FieldEstCost, proxylog.FieldPlatformID, proxylog.FieldGroupKey).All(db.Bg)
	if err != nil {
		return h, err
	}
	for _, x := range rows {
		if filter.keep(l.eff(x.PlatformID, x.GroupKey)) {
			points = append(points, [2]float64{float64(x.DurationMs), x.EstCost})
		}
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
	w.add(quotasnapshot.CreatedAtGTE(start), quotasnapshot.CreatedAtLTE(end))
	if q.PlatformID != nil {
		w.add(quotasnapshot.PlatformID(int64(*q.PlatformID)))
	}
	out := []QuotaSnapshot{}
	err := d.Main.Reader.QuotaSnapshot.Query().Where(w.where).Order(quotasnapshot.ByCreatedAt()).
		Select(quotasnapshot.FieldPlatformID, quotasnapshot.FieldEstBalanceRemaining, quotasnapshot.FieldCreatedAt).Scan(db.Bg, &out)
	if err != nil {
		return nil, err
	}
	return out, nil
}
