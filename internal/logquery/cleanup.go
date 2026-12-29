package logquery

// Retention: the cleanup chain, its schedule, the settings and the one-time statistic repairs.

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/apicalllog"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/notification"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/proxylog"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/requestlog"
	"github.com/lazygophers/aidog/internal/db/ent/maindb"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/predicate"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/quotasnapshot"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/quotatiersnapshot"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/sessionnamecache"
	settingrow "github.com/lazygophers/aidog/internal/db/ent/maindb/setting"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/statsagghourly"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb/group"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb/groupplatform"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb/platform"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb/clientcall"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb/clientsession"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb/clientsessionhidden"
	"github.com/lazygophers/aidog/internal/router"
)

// RetentionUnit is hour, day (default) or week.
type RetentionUnit string

func (u RetentionUnit) secs(v uint32) int64 {
	switch u {
	case "hour":
		return 3600 * int64(v)
	case "week":
		return 604800 * int64(v)
	}
	return 86400 * int64(v)
}

// LogSettings is setting proxy/logging.
type LogSettings struct {
	LogUserRequest               bool          `json:"log_user_request"`
	LogUpstreamRequest           bool          `json:"log_upstream_request"`
	UserRequestRetentionDays     uint32        `json:"user_request_retention_days"`
	UpstreamRequestRetentionDays uint32        `json:"upstream_request_retention_days"`
	RetentionDays                uint32        `json:"retention_days"`
	UserRequestRetentionUnit     RetentionUnit `json:"user_request_retention_unit"`
	UpstreamRequestRetentionUnit RetentionUnit `json:"upstream_request_retention_unit"`
	RetentionUnit                RetentionUnit `json:"retention_unit"`
}

// StoredLogDefaults are what a stored value takes for its missing fields.
func StoredLogDefaults() LogSettings {
	return LogSettings{false, false, 7, 7, 90, "day", "day", "day"}
}

// GetLogSettings: nothing stored, or an unreadable value, means six hours everywhere.
func GetLogSettings(d *db.DB) LogSettings {
	s := setting(d, "proxy", "logging", LogSettings{false, false, 6, 6, 6, "hour", "hour", "hour"}, StoredLogDefaults())
	for _, u := range []RetentionUnit{s.UserRequestRetentionUnit, s.UpstreamRequestRetentionUnit, s.RetentionUnit} {
		if u != "hour" && u != "day" && u != "week" {
			return LogSettings{false, false, 6, 6, 6, "hour", "hour", "hour"}
		}
	}
	return s
}

var wake = make(chan struct{}, 1)

// SetLogSettings stores the settings, cleans up at once and restarts the schedule.
func SetLogSettings(d *db.DB, s LogSettings) error {
	if err := saveSetting(d, "proxy", "logging", s); err != nil {
		return err
	}
	RunRetention(d, s)
	select {
	case wake <- struct{}{}:
	default:
	}
	return nil
}

// Interval is a quarter of the shortest retention, between a minute and a day.
func (s LogSettings) Interval() time.Duration {
	var shortest int64
	for _, v := range []int64{s.UserRequestRetentionUnit.secs(s.UserRequestRetentionDays),
		s.UpstreamRequestRetentionUnit.secs(s.UpstreamRequestRetentionDays), s.RetentionUnit.secs(s.RetentionDays)} {
		if v > 0 && (shortest == 0 || v < shortest) {
			shortest = v
		}
	}
	if shortest == 0 {
		return 24 * time.Hour
	}
	return time.Duration(min(max(shortest/4, 60), 24*3600)) * time.Second
}

// batched repeats a statement until it changes nothing, so writers get in between.
func batched(step func() (int, error)) error {
	for {
		n, err := step()
		if err != nil || n == 0 {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// firstRows selects the first n rows of table that match, by id: DELETE and UPDATE have no LIMIT.
func firstRows(table string, n int, match ...func(*sql.Selector)) func(*sql.Selector) {
	return func(s *sql.Selector) {
		t := sql.Table(table)
		ids := sql.Select(t.C(proxylog.FieldID)).From(t)
		query(match).where(ids)
		s.Where(sql.In(s.C(proxylog.FieldID), ids.Limit(n)))
	}
}

// The raw columns of each side, as the catalog of internal/proxylog assigns them.
var (
	userRaw = []string{proxylog.FieldRequestHeaders, proxylog.FieldRequestBody, proxylog.FieldRequestURL, proxylog.FieldUserResponseHeaders,
		proxylog.FieldUserResponseBody}
	upstreamRaw = []string{proxylog.FieldUpstreamRequestHeaders, proxylog.FieldUpstreamRequestBody, proxylog.FieldResponseBody,
		proxylog.FieldUpstreamRequestURL, proxylog.FieldUpstreamResponseHeaders, proxylog.FieldFieldTrace}
)

// clearSide empties one side's raw columns of the rows older than cutoff.
func clearSide(d *db.DB, cutoff int64, columns []string) error {
	// stale picks 200 rows older than cutoff that still hold one of cols.
	stale := func(table string, cols []string) func(*sql.Selector) {
		return firstRows(table, 200, sql.FieldLT(proxylog.FieldCreatedAt, cutoff), func(s *sql.Selector) {
			held := make([]*sql.Predicate, len(cols))
			for i, c := range cols {
				held[i] = sql.NEQ(s.C(c), "")
			}
			s.Where(sql.Or(held...))
		})
	}
	empty := func(cols []string) func(*sql.UpdateBuilder) {
		return func(u *sql.UpdateBuilder) {
			for _, c := range cols {
				u.Set(c, "")
			}
		}
	}
	err := batched(func() (int, error) {
		return d.Log.Writer.ProxyLog.Update().Where(stale(proxylog.Table, columns)).Modify(empty(columns)).Save(db.Bg)
	})
	if err != nil {
		return err
	}
	// request_log has no field_trace.
	return batched(func() (int, error) {
		return d.Log.Writer.RequestLog.Update().Where(stale(requestlog.Table, columns[:5])).Modify(empty(columns[:5])).Save(db.Bg)
	})
}

func incrementalVacuum(h db.Handle, pages int) {
	warn("incremental_vacuum failed", h.IncrementalVacuum(pages))
}

// deleteBefore calls del with the time secs ago; 0 keeps everything. vacuum may be nil.
func deleteBefore(secs int64, vacuum *db.Handle, del func(cutoff int64) (int, error)) error {
	if secs == 0 {
		return nil
	}
	_, err := del(nowMs() - secs*1000)
	if err == nil && vacuum != nil {
		incrementalVacuum(*vacuum, 100)
	}
	return err
}

// CleanupClientUsage is one cleanup of client_usage.db with n days kept (0 = skip).
func CleanupClientUsage(d *db.DB, n uint32) error { return cleanupClientUsage(d, n) }

// noRow is true without a row of table that has the same client and session as the row of s.
func noRow(s *sql.Selector, table string) {
	t := sql.Table(table)
	s.Where(sql.NotExists(sql.Select(t.C(clientcall.FieldID)).From(t).Where(sql.And(
		sql.ColumnsEQ(t.C(clientcall.FieldClientCode), s.C(clientcall.FieldClientCode)),
		sql.ColumnsEQ(t.C(clientcall.FieldSessionID), s.C(clientcall.FieldSessionID))))))
}

func cleanupClientUsage(d *db.DB, n uint32) error {
	if n == 0 {
		return nil
	}
	cutoff := nowMs() - int64(n)*dayMs
	w := d.ClientUsage.Writer
	if _, err := w.ClientCall.Delete().Where(clientcall.CallTimeMsLT(cutoff)).Exec(db.Bg); err != nil {
		return err
	}
	if _, err := w.ClientSession.Delete().Where(func(s *sql.Selector) { noRow(s, clientcall.Table) }).Exec(db.Bg); err != nil {
		return err
	}
	_, err := w.ClientSessionHidden.Delete().Where(clientsessionhidden.HiddenAtLT(cutoff),
		func(s *sql.Selector) { noRow(s, clientsession.Table) }).Exec(db.Bg)
	return err
}

// RunRetention applies every retention rule; a failing step is logged and the rest still run.
// BeforeRetention runs first in every cleanup pass; the shell sets it to the plugin old-version cleanup.
var BeforeRetention func()

func RunRetention(d *db.DB, s LogSettings) {
	if BeforeRetention != nil {
		BeforeRetention()
	}
	if secs := s.UserRequestRetentionUnit.secs(s.UserRequestRetentionDays); secs > 0 {
		warn("cleanup user_request fields failed", clearSide(d, nowMs()-secs*1000, userRaw))
	}
	if secs := s.UpstreamRequestRetentionUnit.secs(s.UpstreamRequestRetentionDays); secs > 0 {
		warn("cleanup upstream_request fields failed", clearSide(d, nowMs()-secs*1000, upstreamRaw))
	}
	lw := d.Log.Writer
	if secs := s.RetentionUnit.secs(s.RetentionDays); secs > 0 {
		cutoff := nowMs() - secs*1000
		err := batched(func() (int, error) {
			return lw.ProxyLog.Delete().Where(firstRows(proxylog.Table, 1000, proxylog.CreatedAtLT(cutoff), proxylog.DeletedAt(0))).Exec(db.Bg)
		})
		if err == nil {
			err = batched(func() (int, error) {
				return lw.RequestLog.Delete().Where(firstRows(requestlog.Table, 1000, requestlog.CreatedAtLT(cutoff))).Exec(db.Bg)
			})
		}
		if err == nil {
			incrementalVacuum(d.Log.Handle, 100)
			_ = d.Log.Maintain("ANALYZE " + proxylog.Table)
		}
		warn("cleanup proxy_logs failed", err)
		warn("cleanup quota_snapshots failed", deleteBefore(secs, &d.Main.Handle, func(t int64) (int, error) {
			return d.Main.Writer.QuotaSnapshot.Delete().Where(quotasnapshot.CreatedAtLT(t)).Exec(db.Bg)
		}))
		warn("cleanup tier snapshots failed", deleteBefore(secs, nil, func(t int64) (int, error) {
			return d.Main.Writer.QuotaTierSnapshot.Delete().Where(quotatiersnapshot.QueriedAtLT(t)).Exec(db.Bg)
		}))
	}
	warn("cleanup api_call_log failed", deleteBefore(7*86400, nil, func(t int64) (int, error) {
		return lw.ApiCallLog.Delete().Where(apicalllog.CreatedAtLT(t)).Exec(db.Bg)
	}))
	warn("cleanup tool_log failed", cleanupToolLogs(d, ToolLogRetentionDays(d)))
	warn("cleanup client_usage failed", cleanupClientUsage(d, days(d, "client_usage", 90)))
	if err := batched(func() (int, error) {
		return lw.ProxyLog.Delete().Where(firstRows(proxylog.Table, 1000, proxylog.DeletedAtNEQ(0))).Exec(db.Bg)
	}); err != nil {
		warn("purge deleted proxy_logs failed", err)
	} else {
		incrementalVacuum(d.Log.Handle, 100)
	}
}

// CleanupEstimate is not generated: tsgen cannot write a blank doc line as ts-rs did.
type CleanupEstimate struct {
	// 超过整行保留期、下次清理会被物理删除的行数（保留期=0 时恒为 0）
	OverdueRows int64 `json:"overdue_rows"`
	// 上述行的四个 body 列字节总和（request/upstream_request/response/user_response）
	OverdueBodyBytes int64 `json:"overdue_body_bytes"`
	// log.db 当前大小（page_count × page_size，不含 WAL）
	DbSizeBytes int64 `json:"db_size_bytes"`
}

func EstimateCleanup(d *db.DB, s LogSettings) (e CleanupEstimate, err error) {
	if secs := s.RetentionUnit.secs(s.RetentionDays); secs > 0 {
		var rows []CleanupEstimate
		err = d.Log.Reader.ProxyLog.Query().Where(proxylog.CreatedAtLT(nowMs()-secs*1000), proxylog.DeletedAt(0)).Modify(func(q *sql.Selector) {
			size := func(col string) string { return "length(CAST(" + q.C(col) + " AS BLOB))" }
			q.SelectExpr(db.CountAll("overdue_rows"), sql.Raw("COALESCE(SUM("+size(proxylog.FieldRequestBody)+" + "+size(proxylog.FieldUpstreamRequestBody)+
				" + "+size(proxylog.FieldResponseBody)+" + "+size(proxylog.FieldUserResponseBody)+"), 0) AS `overdue_body_bytes`"))
		}).Scan(db.Bg, &rows)
		if err != nil {
			return e, fmt.Errorf("estimate cleanup: %w", err)
		}
		e = rows[0]
	}
	if e.DbSizeBytes, err = d.Log.Size(); err != nil {
		return e, fmt.Errorf("estimate cleanup: %w", err)
	}
	return e, nil
}

// 统计聚合表设置（settings 表 scope="stats" key="settings"）。
//
//tsgen:export
type StatsSettings struct {
	// stats_agg_hourly 聚合行保留天数；0 = 永久保留。默认 365。
	RetentionDays uint32 `json:"retention_days"`
}

func GetStatsSettings(d *db.DB) StatsSettings {
	def := StatsSettings{365}
	return setting(d, "stats", "settings", def, def)
}

func cleanupStatsAgg(d *db.DB, s StatsSettings) error {
	return deleteBefore(86400*int64(s.RetentionDays), &d.Main.Handle, func(t int64) (int, error) {
		return d.Main.Writer.StatsAggHourly.Delete().Where(statsagghourly.CreatedAtLT(t)).Exec(db.Bg)
	})
}

func SetStatsSettings(d *db.DB, s StatsSettings) error {
	if err := saveSetting(d, "stats", "settings", s); err != nil {
		return err
	}
	warn("cleanup stats_agg failed", cleanupStatsAgg(d, s))
	return nil
}

// ScheduledPass is one round of the periodic maintenance.
func ScheduledPass(d *db.DB) {
	// Soft-deleted rows older than three days.
	cutoff := nowMs() - 3*dayMs
	for _, t := range []struct {
		table string
		purge func() (int, error)
	}{
		{"setting", func() (int, error) {
			return d.Main.Writer.Setting.Delete().Where(settingrow.DeletedAtGT(0), settingrow.DeletedAtLT(cutoff)).Exec(db.Bg)
		}},
		{"platform", func() (int, error) {
			return d.Platform.Writer.Platform.Delete().Where(platform.DeletedAtGT(0), platform.DeletedAtLT(cutoff)).Exec(db.Bg)
		}},
		{`"group"`, func() (int, error) {
			return d.Platform.Writer.Group.Delete().Where(group.DeletedAtGT(0), group.DeletedAtLT(cutoff)).Exec(db.Bg)
		}},
		{"group_platform", func() (int, error) {
			return d.Platform.Writer.GroupPlatform.Delete().Where(groupplatform.DeletedAtGT(0), groupplatform.DeletedAtLT(cutoff)).Exec(db.Bg)
		}},
		{"proxy_log", func() (int, error) {
			return d.Log.Writer.ProxyLog.Delete().Where(proxylog.DeletedAtGT(0), proxylog.DeletedAtLT(cutoff)).Exec(db.Bg)
		}},
	} {
		_, err := t.purge()
		warn("purge soft deleted "+t.table, err)
	}
	inbox := struct {
		Days uint32 `json:"inbox_retention_days"`
	}{7}
	inbox = setting(d, "notification", "settings", inbox, inbox)
	warn("cleanup notifications failed", deleteBefore(86400*int64(inbox.Days), &d.Log.Handle, func(t int64) (int, error) {
		return d.Log.Writer.Notification.Delete().Where(notification.CreatedAtLT(t)).Exec(db.Bg)
	}))
	_, err := d.Main.Writer.SessionNameCache.Delete().Where(sessionnamecache.UpdatedAtLT(nowMs()/1000 - 30*86400)).Exec(db.Bg)
	warn("cleanup session_name_cache failed", err)
	warn("cleanup stats_agg failed", cleanupStatsAgg(d, GetStatsSettings(d)))
	RunRetention(d, GetLogSettings(d))
	for _, h := range []db.Handle{d.Main.Handle, d.Platform.Handle, d.Log.Handle} {
		warn("scheduled vacuum failed", h.VacuumByFreeRatio())
	}
}

// Run repairs the aggregate once, then keeps the schedule until ctx ends.
func Run(ctx context.Context, d *db.DB) {
	warn("stats_agg one-time rebuild failed", repairOnce(d, "agg_rebuild_v1", false))
	warn("stats_agg count_tokens correction failed", repairOnce(d, "agg_count_tokens_excluded_v1", true))
	for ctx.Err() == nil {
		timer := time.NewTimer(GetLogSettings(d).Interval())
		select {
		case <-ctx.Done():
		case <-wake: // only the period is recomputed
		case <-timer.C:
			ScheduledPass(d)
		}
		timer.Stop()
	}
}

func repairOnce(d *db.DB, key string, dropOrphans bool) error {
	if v, ok := router.RawSetting(d, "stats", key); ok && v == "true" {
		return nil
	}
	if err := Rebuild(d, dropOrphans); err != nil {
		return err
	}
	b, _ := json.Marshal(true)
	if err := db.SetSetting(d, "stats", key, string(b)); err != nil {
		return err
	}
	router.InvalidateSettings(d)
	return nil
}

type aggKey struct {
	hour, model, group      string
	platform                int64
	client, reqModel, class string
}

// Rebuild overwrites the buckets covered by proxy_log; dropOrphans also removes the others.
func Rebuild(d *db.DB, dropOrphans bool) error {
	auto, err := db.AutoFromMap(d)
	if err != nil {
		return fmt.Errorf("rebuild stats agg load auto_map: %w", err)
	}
	agg := map[aggKey]*sum{}
	var logs []struct {
		CreatedAt    int64   `json:"created_at"`
		Model        string  `json:"model"`
		GroupKey     string  `json:"group_key"`
		PlatformID   int64   `json:"platform_id"`
		StatusCode   int64   `json:"status_code"`
		InputTokens  int64   `json:"input_tokens"`
		OutputTokens int64   `json:"output_tokens"`
		CacheTokens  int64   `json:"cache_tokens"`
		EstCost      float64 `json:"est_cost"`
		DurationMs   int64   `json:"duration_ms"`
		Client       string  `json:"client"`
		ReqModel     string  `json:"req_model"`
		RequestClass string  `json:"request_class"`
	}
	err = d.Log.Reader.ProxyLog.Query().Where(proxylog.DeletedAt(0)).Modify(func(s *sql.Selector) {
		actual, model := s.C(proxylog.FieldActualModel), s.C(proxylog.FieldModel)
		s.Select(s.Columns(proxylog.FieldCreatedAt, proxylog.FieldGroupKey, proxylog.FieldPlatformID, proxylog.FieldStatusCode,
			proxylog.FieldInputTokens, proxylog.FieldOutputTokens, proxylog.FieldCacheTokens, proxylog.FieldEstCost, proxylog.FieldDurationMs,
			proxylog.FieldClient, proxylog.FieldRequestClass)...).AppendSelectExpr(
			sql.Raw("CASE WHEN "+actual+" != '' THEN "+actual+" ELSE "+model+" END AS `model`"), sql.Raw(model+" AS `req_model`"))
		s.Where(sql.Not(sql.Like(s.C(proxylog.FieldRequestURL), "%count_tokens%")))
	}).Scan(db.Bg, &logs)
	if err != nil {
		return fmt.Errorf("rebuild stats agg aggregate: %w", err)
	}
	for _, x := range logs {
		k := aggKey{model: x.Model, group: x.GroupKey, client: x.Client, reqModel: x.ReqModel, class: x.RequestClass}
		k.platform = lookup{auto: auto}.eff(x.PlatformID, k.group)
		k.hour = db.HourKey(x.CreatedAt)
		row := sum{req: 1, in: x.InputTokens, out: x.OutputTokens, cache: x.CacheTokens, cost: x.EstCost, dur: x.DurationMs}
		if x.StatusCode >= 200 && x.StatusCode < 300 {
			row.succ = 1
		} else {
			row.fail = 1
		}
		if agg[k] == nil {
			agg[k] = &sum{}
		}
		agg[k].add(row)
	}
	tx, err := d.Main.Writer.Tx(db.Bg)
	if err != nil {
		return fmt.Errorf("rebuild stats agg: %w", err)
	}
	defer tx.Rollback()
	bucket := func(k aggKey) predicate.StatsAggHourly {
		return statsagghourly.And(statsagghourly.TimeHour(k.hour), statsagghourly.Model(k.model), statsagghourly.GroupKey(k.group),
			statsagghourly.PlatformID(k.platform))
	}
	// Rows of the older shapes would be counted twice: drop them all before writing any new one.
	for k := range agg {
		if _, err := tx.StatsAggHourly.Delete().Where(bucket(k), statsagghourly.Or(
			statsagghourly.And(statsagghourly.Client(""), statsagghourly.ReqModel("")),
			statsagghourly.And(statsagghourly.Client(k.client), statsagghourly.ReqModel(k.reqModel), statsagghourly.RequestClass("")),
		)).Exec(db.Bg); err != nil {
			return fmt.Errorf("rebuild stats agg: %w", err)
		}
	}
	now := nowMs()
	for k, s := range agg {
		err := tx.StatsAggHourly.Create().SetTimeHour(k.hour).SetModel(k.model).SetGroupKey(k.group).SetPlatformID(k.platform).SetClient(k.client).
			SetReqModel(k.reqModel).SetRequestClass(k.class).SetRequestCount(s.req).SetSuccessCount(s.succ).SetErrorCount(s.fail).
			SetSumInputTokens(s.in).SetSumOutputTokens(s.out).SetSumCacheTokens(s.cache).SetSumEstCost(s.cost).SetSumDurationMs(s.dur).
			SetCreatedAt(now).SetUpdatedAt(now).SetDeletedAt(0).
			OnConflictColumns(statsagghourly.FieldTimeHour, statsagghourly.FieldModel, statsagghourly.FieldGroupKey, statsagghourly.FieldPlatformID,
				statsagghourly.FieldClient, statsagghourly.FieldReqModel, statsagghourly.FieldRequestClass).
			Update(func(u *maindb.StatsAggHourlyUpsert) {
				u.UpdateRequestCount().UpdateSuccessCount().UpdateErrorCount().UpdateSumInputTokens().UpdateSumOutputTokens().
					UpdateSumCacheTokens().UpdateSumEstCost().UpdateSumDurationMs().UpdateUpdatedAt()
			}).Exec(db.Bg)
		if err != nil {
			return fmt.Errorf("rebuild stats agg: %w", err)
		}
	}
	if dropOrphans {
		rows, err := tx.StatsAggHourly.Query().Select(statsagghourly.FieldTimeHour, statsagghourly.FieldModel, statsagghourly.FieldGroupKey,
			statsagghourly.FieldPlatformID, statsagghourly.FieldClient, statsagghourly.FieldReqModel, statsagghourly.FieldRequestClass).All(db.Bg)
		if err != nil {
			return fmt.Errorf("correct count_tokens agg: %w", err)
		}
		for _, r := range rows {
			k := aggKey{r.TimeHour, r.Model, r.GroupKey, r.PlatformID, r.Client, r.ReqModel, r.RequestClass}
			if agg[k] != nil {
				continue
			}
			if _, err := tx.StatsAggHourly.Delete().Where(bucket(k), statsagghourly.Client(k.client), statsagghourly.ReqModel(k.reqModel),
				statsagghourly.RequestClass(k.class)).Exec(db.Bg); err != nil {
				return fmt.Errorf("correct count_tokens agg: %w", err)
			}
		}
	}
	return tx.Commit()
}
