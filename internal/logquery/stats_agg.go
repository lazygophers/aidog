package logquery

// The hourly and daily path of stats_query.

import (
	"slices"
	"strconv"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/statsagghourly"
)

// expr is one SQL expression over stats_agg_hourly.
type expr func(*sql.Selector) string

func noExpr(*sql.Selector) string { return "''" }

func column(col string) expr { return func(s *sql.Selector) string { return s.C(col) } }

// dayExpr is the local date of the hour key.
func dayExpr(s *sql.Selector) string {
	return "substr(" + s.C(statsagghourly.FieldTimeHour) + ", 1, 10)"
}

func as(e expr, s *sql.Selector, name string) sql.Querier {
	return sql.Raw(e(s) + " AS `" + name + "`")
}

type aggRow struct {
	Dim   string  `json:"dim"`
	Key   string  `json:"k"`
	Req   int64   `json:"req"`
	Succ  int64   `json:"succ"`
	Fail  int64   `json:"fail"`
	In    int64   `json:"in"`
	Out   int64   `json:"out"`
	Cache int64   `json:"cache"`
	Dur   int64   `json:"dur"`
	Cost  float64 `json:"cost"`
}

func (r aggRow) sum() sum { return sum{r.Req, r.Succ, r.Fail, r.In, r.Out, r.Cache, r.Dur, r.Cost} }

// aggRows sums stats_agg_hourly by dim and key; tail groups, orders and limits.
func aggRows(d *db.DB, dim, key expr, q query, tail func(*sql.Selector)) (rows []aggRow, err error) {
	err = d.Main.Reader.StatsAggHourly.Query().Modify(func(s *sql.Selector) {
		s.SelectExpr(as(dim, s, "dim"), as(key, s, "k"), db.Sum(s, statsagghourly.FieldRequestCount, "req"), db.Sum(s, statsagghourly.FieldSuccessCount, "succ"),
			db.Sum(s, statsagghourly.FieldErrorCount, "fail"), db.Sum(s, statsagghourly.FieldSumInputTokens, "in"), db.Sum(s, statsagghourly.FieldSumOutputTokens, "out"),
			db.Sum(s, statsagghourly.FieldSumCacheTokens, "cache"), db.Sum(s, statsagghourly.FieldSumDurationMs, "dur"), db.Sum(s, statsagghourly.FieldSumEstCost, "cost"))
		q.where(s)
		tail(s)
	}).Scan(db.Bg, &rows)
	return rows, err
}

func (q StatsQuery) aggWhere(l lookup, withModelAndClient bool) query {
	start, end := q.span()
	w := query{}
	w.add(statsagghourly.DeletedAt(0), statsagghourly.TimeHourGTE(db.HourKey(start)), statsagghourly.TimeHourLTE(db.HourKey(end)))
	if q.FilterGroup != nil {
		w.add(statsagghourly.GroupKey(*q.FilterGroup))
	}
	if withModelAndClient && q.FilterModel != nil {
		w.add(statsagghourly.Model(*q.FilterModel))
	}
	if q.FilterPlatform != nil {
		want := *q.FilterPlatform
		w.add(func(s *sql.Selector) {
			s.Where(sql.P(func(b *sql.Builder) {
				b.Ident(s.C(statsagghourly.FieldPlatformID)).WriteString(" = CAST(").Arg(want).WriteString(" AS INTEGER)")
			}))
		})
	}
	if q.codingFilter() && l.coding != nil {
		w.coding(statsagghourly.FieldPlatformID, l.coding)
	}
	if withModelAndClient && q.FilterClients != nil && len(*q.FilterClients) > 0 {
		w.add(statsagghourly.ClientIn(*q.FilterClients...))
	}
	return w
}

func statsAgg(d *db.DB, q StatsQuery, l lookup) (r StatsResult, err error) {
	where := q.aggWhere(l, true)
	bucket := expr(dayExpr)
	if q.Granularity != nil && *q.Granularity == "hourly" {
		bucket = column(statsagghourly.FieldTimeHour)
	}
	total, err := aggRows(d, noExpr, noExpr, where, func(*sql.Selector) {})
	if err != nil {
		return r, err
	}
	r.StatsOverview = total[0].sum().overview()
	rows, err := aggRows(d, noExpr, bucket, where, func(s *sql.Selector) { s.GroupBy("k").OrderBy("k") })
	if err != nil {
		return r, err
	}
	r.Buckets = []Bucket{}
	for _, x := range rows {
		r.Buckets = append(r.Buckets, x.sum().bucket(x.Key))
	}
	dimension := func(dim string) (string, query) {
		col := map[string]string{"platform": statsagghourly.FieldPlatformID, "model": statsagghourly.FieldModel, "client": statsagghourly.FieldClient}[dim]
		if col == "" {
			col = statsagghourly.FieldGroupKey
		}
		w := slices.Clone(where)
		if dim == "model" {
			w.add(statsagghourly.ModelNEQ(""))
		}
		return col, w
	}
	r.DimensionData = []DimensionEntry{}
	if q.GroupBy != nil {
		col, w := dimension(*q.GroupBy)
		rows, err = aggRows(d, column(col), noExpr, w, func(s *sql.Selector) { s.GroupBy("dim").OrderBy(sql.Desc("req")).Limit(q.limit()) })
		if err != nil {
			return r, err
		}
		for _, x := range rows {
			name := x.Dim
			if col == statsagghourly.FieldPlatformID {
				id, _ := strconv.ParseInt(x.Dim, 10, 64)
				name = l.names[id]
			}
			r.DimensionData = append(r.DimensionData, x.sum().dimension(name))
		}
	}
	r.Series = []Series{}
	if dim := q.seriesDim(); dim != "" {
		col, w := dimension(dim)
		if rows, err = aggRows(d, column(col), bucket, w, func(s *sql.Selector) { s.GroupBy("dim", "k").OrderBy("dim", "k") }); err != nil {
			return r, err
		}
		m := map[string]map[string]*sum{}
		for _, x := range rows {
			put(m, x.Dim, x.Key).add(x.sum())
		}
		r.Series = makeSeries(m, col == statsagghourly.FieldPlatformID, l.names, q.limit())
	}
	// The option lists ignore the model and client filters.
	options := q.aggWhere(l, false)
	for col, out := range map[string]*[]string{statsagghourly.FieldModel: &r.AvailableModels, statsagghourly.FieldClient: &r.AvailableClients} {
		values := []string{}
		err = d.Main.Reader.StatsAggHourly.Query().Modify(func(s *sql.Selector) {
			s.Select(s.C(col)).Distinct().OrderBy(s.C(col))
			options.where(s)
			s.Where(sql.NEQ(s.C(col), ""))
		}).Scan(db.Bg, &values)
		if err != nil {
			return r, err
		}
		*out = values
	}
	return r, nil
}
