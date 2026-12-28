package mgmt

// Log, statistics and request record commands (internal/logquery).

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/logquery"
	"github.com/lazygophers/aidog/internal/router"
)

// serdeNames are the serde names of argument structs that differ here; error texts use them.
var serdeNames = map[string]string{"LogSettings": "ProxyLogSettings", "ScatterQuery": "ScatterHistogramQuery", "SnapshotQuery": "QuotaSnapshotsQuery"}

// decodeInto fills dst with serde semantics: absent struct fields keep their value,
// unknown ones are ignored, null is None for a pointer only.
func decodeInto(v any, dst reflect.Value) error {
	wrong := func(expected string) error { return errors.New(invalidType(v, expected)) }
	t := dst.Type()
	switch t.Kind() {
	case reflect.Pointer:
		if v == nil {
			dst.SetZero()
			return nil
		}
		p := reflect.New(t.Elem())
		if err := decodeInto(v, p.Elem()); err != nil {
			return err
		}
		dst.Set(p)
	case reflect.Bool:
		b, ok := v.(bool)
		if !ok {
			return wrong("a boolean")
		}
		dst.SetBool(b)
	case reflect.String:
		s, ok := v.(string)
		if !ok {
			return wrong("a string")
		}
		if t.Name() == "RetentionUnit" && s != "hour" && s != "day" && s != "week" {
			return fmt.Errorf("unknown variant `%s`, expected one of `hour`, `day`, `week`", s)
		}
		dst.SetString(s)
	case reflect.Int32, reflect.Int64, reflect.Uint32, reflect.Uint64:
		unsigned := t.Kind() == reflect.Uint32 || t.Kind() == reflect.Uint64
		name := map[reflect.Kind]string{reflect.Int32: "i32", reflect.Int64: "i64", reflect.Uint32: "u32", reflect.Uint64: "u64"}[t.Kind()]
		n, ok := v.(json.Number)
		if !ok || strings.ContainsAny(n.String(), ".eE") {
			return wrong(name)
		}
		if unsigned {
			u, err := strconv.ParseUint(n.String(), 10, t.Bits())
			if err != nil {
				return errors.New("invalid value: " + unexpected(v) + ", expected " + name)
			}
			dst.SetUint(u)
			return nil
		}
		i, err := strconv.ParseInt(n.String(), 10, t.Bits())
		if err != nil {
			return errors.New("invalid value: " + unexpected(v) + ", expected " + name)
		}
		dst.SetInt(i)
	case reflect.Float64:
		n, ok := v.(json.Number)
		if !ok {
			return wrong("f64")
		}
		f, err := n.Float64()
		if err != nil {
			return err
		}
		dst.SetFloat(f)
	case reflect.Slice:
		list, ok := v.([]any)
		if !ok {
			return wrong("a sequence")
		}
		out := reflect.MakeSlice(t, len(list), len(list))
		for i, x := range list {
			if err := decodeInto(x, out.Index(i)); err != nil {
				return err
			}
		}
		dst.Set(out)
	case reflect.Struct:
		o, ok := v.(map[string]any)
		if !ok {
			name := t.Name()
			if r := serdeNames[name]; r != "" {
				name = r
			}
			return wrong("struct " + name)
		}
		for i := range t.NumField() {
			key, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
			if x, ok := o[key]; ok {
				if err := decodeInto(x, dst.Field(i)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// argOver is the named argument decoded over def.
func argOver[T any](args any, name string, def T) (T, error) {
	if err := decodeInto(Arg(args, name), reflect.ValueOf(&def).Elem()); err != nil {
		return def, badArg(name, err.Error())
	}
	return def, nil
}

func logArg[T any](args any, name string) (T, error) {
	var zero T
	return argOver(args, name, zero)
}

func none[R any](f func() (R, error)) func(any) (any, error) {
	return func(any) (any, error) { return f() }
}

func one[A, R any](name string, f func(A) (R, error)) func(any) (any, error) {
	return func(args any) (any, error) {
		a, err := logArg[A](args, name)
		if err != nil {
			return nil, err
		}
		return f(a)
	}
}

func two[A, B, R any](n1, n2 string, f func(A, B) (R, error)) func(any) (any, error) {
	return func(args any) (any, error) {
		a, err := logArg[A](args, n1)
		if err != nil {
			return nil, err
		}
		b, err := logArg[B](args, n2)
		if err != nil {
			return nil, err
		}
		return f(a, b)
	}
}

func three[A, B, C, R any](n1, n2, n3 string, f func(A, B, C) (R, error)) func(any) (any, error) {
	return func(args any) (any, error) {
		a, err := logArg[A](args, n1)
		if err != nil {
			return nil, err
		}
		b, err := logArg[B](args, n2)
		if err != nil {
			return nil, err
		}
		c, err := logArg[C](args, n3)
		if err != nil {
			return nil, err
		}
		return f(a, b, c)
	}
}

// workbench refuses the command while the built-in feature is switched off.
func workbench(d *db.DB, feature string) error {
	for _, key := range []string{"workbench_enabled_" + feature, "workbench_enabled"} {
		if raw, ok := router.RawSetting(d, "global", key); ok {
			v, _ := decodeJSON([]byte(raw))
			on, isBool := v.(bool)
			if !isBool {
				return errors.New("Invalid built-in workbench plugin setting")
			}
			if !on {
				return errors.New("The built-in workbench plugin is disabled")
			}
			return nil
		}
	}
	return nil
}

func gated[R any](d *db.DB, feature string, f func() (R, error)) (any, error) {
	if err := workbench(d, feature); err != nil {
		return nil, err
	}
	return f()
}

func unit(err error) (any, error) { return nil, err }

func init() {
	domains = append(domains, logCommands)
}

func logCommands(d *db.DB) []Command {
	type filter = logquery.ProxyLogFilter
	type records = logquery.RequestLogFilter
	usage := func(f func(uint64) (any, error)) func(any) (any, error) { return one("platform_id", f) }
	return []Command{
		query("proxy_log_list", two("limit", "offset", func(l, o uint32) (any, error) { return logquery.ListProxyLogs(d, l, o) })),
		query("proxy_log_list_filtered", three("filter", "limit", "offset", func(f filter, l, o uint32) (any, error) { return logquery.ListProxyLogsFiltered(d, f, l, o) })),
		query("proxy_log_count_filtered", one("filter", func(f filter) (any, error) { return logquery.CountProxyLogsFiltered(d, f) })),
		query("proxy_log_count_by_status", one("filter", func(f filter) (any, error) { return logquery.CountByStatus(d, f) })),
		query("proxy_log_distinct_clients", one("filter", func(f filter) (any, error) { return logquery.DistinctClients(d, f) })),
		query("proxy_log_distinct_models", three("filter", "actual", "limit", func(f filter, actual bool, l uint32) (any, error) { return logquery.DistinctModels(d, f, actual, l) })),
		query("proxy_log_get", one("id", func(id string) (any, error) { return logquery.GetProxyLog(d, id) })),
		query("proxy_log_count", none(func() (uint32, error) { return logquery.CountProxyLogs(d) })),
		mutate("proxy_log_clear", func(any) (any, error) { return unit(logquery.ClearProxyLogs(d)) }),
		query("proxy_log_settings_get", func(any) (any, error) { return logquery.GetLogSettings(d), nil }),
		mutate("proxy_log_settings_set", func(args any) (any, error) {
			s, err := argOver(args, "settings", logquery.StoredLogDefaults())
			if err != nil {
				return nil, err
			}
			if Arg(args, "settings") == nil {
				return nil, badArg("settings", invalidType(nil, "struct ProxyLogSettings"))
			}
			return unit(logquery.SetLogSettings(d, s))
		}),
		mutate("proxy_log_cleanup_expired", func(any) (any, error) {
			logquery.RunRetention(d, logquery.GetLogSettings(d))
			return nil, nil
		}),
		query("proxy_log_cleanup_estimate", none(func() (logquery.CleanupEstimate, error) {
			return logquery.EstimateCleanup(d, logquery.GetLogSettings(d))
		})),
		query("session_stats", two("days", "clients", func(days *uint32, clients *[]string) (any, error) {
			return gated(d, "sessions", func() ([]logquery.SessionStats, error) { return logquery.GetSessionStats(d, days, clients) })
		})),
		query("request_log_list", three("filter", "limit", "offset", func(f records, l, o uint32) (any, error) { return logquery.ListRequestLogs(d, f, l, o) })),
		query("request_log_count", one("filter", func(f records) (any, error) { return logquery.CountRequestLogs(d, f) })),
		query("request_log_count_by_kind", one("filter", func(f records) (any, error) { return logquery.CountRequestLogsByKind(d, f) })),
		query("request_log_get", one("id", func(id string) (any, error) { return logquery.GetRequestLog(d, id) })),

		query("platform_usage_stats", two("platform_id", "window", func(id uint64, w *string) (any, error) { return logquery.PlatformUsage(d, id, w) })),
		query("platform_usage_series", two("platform_id", "window", func(id uint64, w *string) (any, error) { return logquery.UsageSeries(d, id, w) })),
		query("platform_model_distribution", two("platform_id", "window", func(id uint64, w *string) (any, error) { return logquery.ModelDistribution(d, id, w) })),
		query("platform_health_detail", usage(func(id uint64) (any, error) { return logquery.PlatformHealth(d, id) })),
		query("platform_quota_window_levels", usage(func(id uint64) (any, error) { return logquery.QuotaWindowLevels(d, id) })),
		query("platform_rate_occupancy", usage(func(id uint64) (any, error) { return logquery.RateOccupancy(id), nil })),
		query("get_last_test_result", usage(func(id uint64) (any, error) { return logquery.GetLastTest(d, id) })),
		query("group_usage_stats", one("group_key", func(k string) (any, error) { return logquery.GroupUsage(d, k) })),
		query("all_group_usage_stats", none(func() (map[string]logquery.UsageStats, error) { return logquery.AllGroupUsage(d) })),
		query("all_platform_usage_stats", none(func() (map[uint64]logquery.UsageStats, error) { return logquery.AllPlatformUsage(d) })),
		query("group_last_requests", one("group_keys", func(k []string) (any, error) { return logquery.LastRequests(d, k) })),
		query("group_daily_usage", one("group_key", func(k string) (any, error) { return logquery.DailyBreakdown(d, k) })),
		query("group_latest_routing", one("group_key", func(k string) (any, error) { return logquery.GetLatestRouting(d, k) })),
		query("stats_flow_breakdown", two("window", "group_key", func(w string, k *string) (any, error) { return logquery.FlowBreakdown(d, w, k) })),

		query("proxy_status_detail", func(any) (any, error) { return logquery.GetProxyStatus(d), nil }),
		query("daily_budget_get", func(any) (any, error) { return logquery.DailyBudget(d), nil }),
		mutate("daily_budget_set", one("value", func(v *float64) (any, error) { return unit(logquery.SetDailyBudget(d, v)) })),
		query("quota_overview", none(func() ([]logquery.QuotaOverviewItem, error) { return logquery.QuotaOverview(d) })),
		query("platform_live_all", none(func() ([]logquery.LiveItem, error) { return logquery.PlatformLiveAll(d) })),
		query("alerts_summary", none(func() (logquery.Alerts, error) { return logquery.AlertsSummary(d) })),

		query("tool_log_list", three("filter", "limit", "offset", func(f *logquery.ToolLogFilter, l, o *uint32) (any, error) {
			return gated(d, "tools", func() (logquery.ToolLogPage, error) {
				limit, offset := uint32(50), uint32(0)
				if l != nil {
					limit = min(max(*l, 1), 500)
				}
				if o != nil {
					offset = *o
				}
				return logquery.ListToolLogs(d, orZero(f), int64(limit), int64(offset))
			})
		})),
		query("tool_log_stats", one("filter", func(f *logquery.ToolLogFilter) (any, error) {
			return gated(d, "tools", func() (logquery.ToolLogStats, error) { return logquery.StatToolLogs(d, orZero(f)) })
		})),
		query("tool_log_get", one("id", func(id int64) (any, error) {
			return gated(d, "tools", func() (*logquery.ToolLog, error) { return logquery.GetToolLog(d, id) })
		})),
		query("tool_log_retention_get", func(any) (any, error) {
			return gated(d, "tools", func() (uint32, error) { return logquery.ToolLogRetentionDays(d), nil })
		}),
		mutate("tool_log_retention_set", one("days", func(days uint32) (any, error) {
			return gated(d, "tools", func() (any, error) { return unit(logquery.SetToolLogRetentionDays(d, days)) })
		})),

		query("stats_query", one("query", func(q logquery.StatsQuery) (any, error) {
			r, err := logquery.QueryStats(d, []logquery.StatsQuery{q})
			if err != nil {
				return nil, err
			}
			return r[0], nil
		})),
		query("stats_query_batch", one("queries", func(q []logquery.StatsQuery) (any, error) { return logquery.QueryStats(d, q) })),
		query("scatter_histogram", one("query", func(q logquery.ScatterQuery) (any, error) { return logquery.Scatter(d, q) })),
		query("quota_snapshots", one("query", func(q logquery.SnapshotQuery) (any, error) { return logquery.QuotaSnapshots(d, q) })),
		query("stats_settings_get", func(any) (any, error) { return logquery.GetStatsSettings(d), nil }),
		mutate("stats_settings_set", func(args any) (any, error) {
			s, err := argOver(args, "settings", logquery.StatsSettings{RetentionDays: 365})
			if err != nil {
				return nil, err
			}
			if Arg(args, "settings") == nil {
				return nil, badArg("settings", invalidType(nil, "struct StatsSettings"))
			}
			return unit(logquery.SetStatsSettings(d, s))
		}),
		mutate("stats_rebuild_from_logs", func(any) (any, error) { return unit(logquery.Rebuild(d, false)) }),
	}
}

// orZero is an absent optional struct as its default.
func orZero[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}
