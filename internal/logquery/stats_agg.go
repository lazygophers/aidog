package logquery

// The hourly and daily path of stats_query.

import (
	"database/sql"
	"strconv"

	"github.com/lazygophers/aidog/internal/db"
)

const aggSums = "COALESCE(SUM(request_count),0), COALESCE(SUM(success_count),0), COALESCE(SUM(error_count),0), COALESCE(SUM(sum_input_tokens),0), " +
	"COALESCE(SUM(sum_output_tokens),0), COALESCE(SUM(sum_cache_tokens),0), COALESCE(SUM(sum_duration_ms),0), COALESCE(SUM(sum_est_cost),0.0)"

func (s *sum) dest() []any {
	return []any{&s.req, &s.succ, &s.fail, &s.in, &s.out, &s.cache, &s.dur, &s.cost}
}

type aggRow struct {
	dim, key string
	sum      sum
}

// aggRows runs "SELECT dim, key, sums FROM stats_agg_hourly WHERE ... tail".
func aggRows(d *db.DB, dim, key, tail string, q query) ([]aggRow, error) {
	return collect(d.Main.Read, func(rows *sql.Rows) (r aggRow, err error) {
		return r, rows.Scan(append([]any{&r.dim, &r.key}, r.sum.dest()...)...)
	}, "SELECT "+dim+", "+key+", "+aggSums+" FROM stats_agg_hourly WHERE "+q.and()+" "+tail, q.args...)
}

func (q StatsQuery) aggWhere(l lookup, withModelAndClient bool) query {
	start, end := q.span()
	w := query{}
	w.add("deleted_at = 0")
	w.add("time_hour >= ?", db.HourKey(start))
	w.add("time_hour <= ?", db.HourKey(end))
	if q.FilterGroup != nil {
		w.add("group_key = ?", *q.FilterGroup)
	}
	if withModelAndClient && q.FilterModel != nil {
		w.add("model = ?", *q.FilterModel)
	}
	if q.FilterPlatform != nil {
		w.add("platform_id = CAST(? AS INTEGER)", *q.FilterPlatform)
	}
	if q.codingFilter() && l.coding != nil {
		w.coding(l.coding)
	}
	if withModelAndClient && q.FilterClients != nil && len(*q.FilterClients) > 0 {
		w.in("client", "IN", *q.FilterClients)
	}
	return w
}

func statsAgg(d *db.DB, q StatsQuery, l lookup) (r StatsResult, err error) {
	where := q.aggWhere(l, true)
	bucket := "substr(time_hour, 1, 10)"
	if q.Granularity != nil && *q.Granularity == "hourly" {
		bucket = "time_hour"
	}
	total, err := aggRows(d, "''", "''", "", where)
	if err != nil {
		return r, err
	}
	r.StatsOverview = total[0].sum.overview()
	rows, err := aggRows(d, "''", bucket, "GROUP BY 2 ORDER BY 2", where)
	if err != nil {
		return r, err
	}
	r.Buckets = []Bucket{}
	for _, x := range rows {
		r.Buckets = append(r.Buckets, x.sum.bucket(x.key))
	}
	column := func(dim string) (string, query) {
		col := map[string]string{"platform": "platform_id", "model": "model", "client": "client"}[dim]
		if col == "" {
			col = "group_key"
		}
		w := query{parts: append([]string(nil), where.parts...), args: append([]any(nil), where.args...)}
		if dim == "model" {
			w.add("model <> ''")
		}
		return col, w
	}
	r.DimensionData = []DimensionEntry{}
	if q.GroupBy != nil {
		col, w := column(*q.GroupBy)
		if rows, err = aggRows(d, col, "''", "GROUP BY 1 ORDER BY 3 DESC LIMIT "+strconv.Itoa(q.limit()), w); err != nil {
			return r, err
		}
		for _, x := range rows {
			name := x.dim
			if col == "platform_id" {
				id, _ := strconv.ParseInt(x.dim, 10, 64)
				name = l.names[id]
			}
			r.DimensionData = append(r.DimensionData, x.sum.dimension(name))
		}
	}
	r.Series = []Series{}
	if dim := q.seriesDim(); dim != "" {
		col, w := column(dim)
		if rows, err = aggRows(d, col, bucket, "GROUP BY 1, 2 ORDER BY 1, 2", w); err != nil {
			return r, err
		}
		m := map[string]map[string]*sum{}
		for _, x := range rows {
			put(m, x.dim, x.key).add(x.sum)
		}
		r.Series = makeSeries(m, col == "platform_id", l.names, q.limit())
	}
	// The option lists ignore the model and client filters.
	options := q.aggWhere(l, false)
	for col, out := range map[string]*[]string{"model": &r.AvailableModels, "client": &r.AvailableClients} {
		if *out, err = collect(d.Main.Read, oneString, "SELECT DISTINCT "+col+" FROM stats_agg_hourly WHERE "+options.and()+" AND "+col+" != '' ORDER BY "+col, options.args...); err != nil {
			return r, err
		}
	}
	return r, nil
}
