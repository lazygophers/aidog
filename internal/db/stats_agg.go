package db

// stats_agg_hourly writes.

import (
	"database/sql"
	"log/slog"
	"net/url"
	"strings"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	sqlite3 "github.com/mattn/go-sqlite3"

	"github.com/lazygophers/aidog/internal/db/ent/maindb"
	stats "github.com/lazygophers/aidog/internal/db/ent/maindb/statsagghourly"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb/group"
)

// AutoFromMap maps an auto group's group_key to its source platform id (load_auto_from_map).
func AutoFromMap(d *DB) (map[string]int64, error) {
	out := map[string]int64{}
	var rows []struct {
		Key string `json:"key"`
		ID  int64  `json:"id"`
	}
	err := d.Platform.Reader.Group.Query().Where(group.AutoFromPlatformNEQ(""), group.DeletedAt(0)).Modify(func(s *entsql.Selector) {
		s.SelectExpr(Col(s, group.FieldGroupKey, "key"), entsql.Raw("CAST("+s.C(group.FieldAutoFromPlatform)+" AS INTEGER) AS `id`"))
	}).Scan(Bg, &rows)
	if err != nil {
		return out, nil // no table means no mapping
	}
	for _, r := range rows {
		out[r.Key] = r.ID
	}
	return out, nil
}

// HourKey is the local hour bucket of a unix millisecond time.
func HourKey(ms int64) string { return time.UnixMilli(ms).Format("2006-01-02 15") + ":00:00" }

// IsCountTokens reports the /v1/messages/count_tokens sub-endpoint, which no statistic counts.
func IsCountTokens(url string) bool {
	i := strings.Index(url, "/proxy")
	if i >= 0 {
		url = url[i+len("/proxy"):]
	}
	return strings.HasSuffix(strings.TrimRight(url, "/"), "/v1/messages/count_tokens")
}

// StatsInput is one finished request as the hourly aggregate counts it.
type StatsInput struct {
	CreatedAt                                         int64
	Model, GroupKey                                   string
	PlatformID                                        int64
	Client, ReqModel, RequestClass                    string
	StatusCode, InputTokens, OutputTokens, CacheToken int64
	EstCost                                           float64
	DurationMs                                        int64
}

// CountRequest is UpsertStatsAgg for the log writer: a failure only warns.
func CountRequest(d *DB, in StatsInput) {
	if err := UpsertStatsAgg(d, in); err != nil {
		slog.Warn("stats_agg upsert failed", "model", in.Model, "error", err)
	}
}

// UpsertStatsAgg adds one request to its hour bucket. A zero platform id is traced back to the
// source platform of an auto group.
func UpsertStatsAgg(d *DB, in StatsInput) error {
	pid := in.PlatformID
	if pid == 0 {
		m, err := AutoFromMap(d)
		if err != nil {
			return err
		}
		pid = m[in.GroupKey]
	}
	var success, failed int64 = 0, 1
	if in.StatusCode >= 200 && in.StatusCode < 300 {
		success, failed = 1, 0
	}
	now := time.Now().UnixMilli()
	return d.Main.Writer.StatsAggHourly.Create().SetTimeHour(HourKey(in.CreatedAt)).SetModel(in.Model).SetGroupKey(in.GroupKey).
		SetPlatformID(pid).SetClient(in.Client).SetReqModel(in.ReqModel).SetRequestClass(in.RequestClass).
		SetRequestCount(1).SetSuccessCount(success).SetErrorCount(failed).SetSumInputTokens(in.InputTokens).
		SetSumOutputTokens(in.OutputTokens).SetSumCacheTokens(in.CacheToken).SetSumEstCost(in.EstCost).
		SetSumDurationMs(in.DurationMs).SetCreatedAt(now).SetUpdatedAt(now).
		OnConflictColumns(stats.FieldTimeHour, stats.FieldModel, stats.FieldGroupKey, stats.FieldPlatformID, stats.FieldClient,
			stats.FieldReqModel, stats.FieldRequestClass).
		Update(func(u *maindb.StatsAggHourlyUpsert) {
			u.AddRequestCount(1).AddSuccessCount(success).AddErrorCount(failed).AddSumInputTokens(in.InputTokens).
				AddSumOutputTokens(in.OutputTokens).AddSumCacheTokens(in.CacheToken).AddSumEstCost(in.EstCost).
				AddSumDurationMs(in.DurationMs).UpdateUpdatedAt()
		}).Exec(Bg)
}

// ForeignText reads one text value from another program's unencrypted SQLite file, read-only.
func ForeignText(path, query, arg string) (string, bool) {
	uri := (&url.URL{Scheme: "file", Path: path}).String() + "?mode=ro&_busy_timeout=200"
	d := sql.OpenDB(connector{drv: &sqlite3.SQLiteDriver{}, path: uri})
	defer d.Close()
	var s string
	return s, d.QueryRow(query, arg).Scan(&s) == nil
}
