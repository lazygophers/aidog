// Package rest2 holds the second batch of swept commands: search sources, settings overview,
// tray peak status, session commands, proxy start / stop and the sub2api reader.
package rest2

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/search"
)

// SearchSource is one entry of search_sources.
type SearchSource struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	NeedsKey  bool   `json:"needs_key"`
	DefaultOn bool   `json:"default_on"`
	Billing   string `json:"billing"`
}

// SearchSources lists the key services, then the keyless engines in merge order.
func SearchSources() []SearchSource {
	out := []SearchSource{}
	for _, id := range search.KeyServices {
		out = append(out, SearchSource{id, "keyed", true, false, "per_request"})
	}
	for _, e := range search.Engines {
		out = append(out, SearchSource{e.ID, "engine", false, e.DefaultOn, "free"})
	}
	return out
}

// SearchSourceStat is one entry of search_source_stats.
type SearchSourceStat struct {
	ID      string   `json:"id"`
	Calls   int64    `json:"calls_7d"`
	HitRate *float64 `json:"hit_rate_7d"`
	P50     *int64   `json:"p50_ms"`
}

// SourceStats sums the tool_log engines columns per source; unreadable rows are skipped.
func SourceStats(rows, ids []string) []SearchSourceStat {
	type acc struct {
		calls, hits int64
		lat         []int64
	}
	sum := map[string]*acc{}
	for _, row := range rows {
		var items []any
		if json.Unmarshal([]byte(row), &items) != nil {
			continue
		}
		for _, item := range items {
			o, _ := item.(map[string]any)
			id, ok := o["engine"].(string)
			if !ok {
				continue
			}
			a := sum[id]
			if a == nil {
				a = &acc{}
				sum[id] = a
			}
			a.calls++
			if e, _ := o["error"].(string); e != "" {
				continue
			}
			if n, ok := o["count"].(float64); ok && n > 0 && n == float64(int64(n)) {
				a.hits++
			}
			if ms, ok := o["latency_ms"].(float64); ok && ms == float64(int64(ms)) {
				a.lat = append(a.lat, int64(ms))
			}
		}
	}
	out := make([]SearchSourceStat, len(ids))
	for i, id := range ids {
		out[i] = SearchSourceStat{ID: id}
		a := sum[id]
		if a == nil {
			continue
		}
		rate := float64(a.hits) / float64(a.calls)
		out[i].Calls, out[i].HitRate = a.calls, &rate
		if len(a.lat) > 0 {
			slices.Sort(a.lat)
			out[i].P50 = &a.lat[(len(a.lat)-1)/2]
		}
	}
	return out
}

// SearchSourceStats is search_source_stats: the last 7 days of web_search calls.
func SearchSourceStats(d *db.DB) ([]SearchSourceStat, error) {
	rows, err := d.Log.Read.Query("SELECT engines FROM tool_log WHERE tool = 'web_search' AND created_at >= ?1 AND engines <> ''",
		time.Now().UnixMilli()-7*24*3600*1000)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var engines []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		engines = append(engines, s)
	}
	var ids []string
	for _, s := range SearchSources() {
		ids = append(ids, s.ID)
	}
	return SourceStats(engines, ids), rows.Err()
}
