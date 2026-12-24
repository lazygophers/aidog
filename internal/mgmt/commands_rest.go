package mgmt

// Commands left over after the per-domain tickets (ticket 35).

import (
	"encoding/json"
	"errors"

	"github.com/lazygophers/aidog/internal/billing"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/extconf"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/rest"
)

func init() { domains = append(domains, restCommands) }

func setter[T any](def T, run func(T) error) func(any) (any, error) {
	return func(args any) (any, error) {
		s, err := rest.DecodeOver(Arg(args, "settings"), def)
		if err != nil {
			return nil, badArg("settings", err.Error())
		}
		return nil, run(s)
	}
}

func restCommands(d *db.DB) []Command {
	noArgs := func(run func() (any, error)) func(any) (any, error) {
		return func(any) (any, error) { return run() }
	}
	flag := func(arg string, run func(bool) error) func(any) (any, error) {
		return with1(arg, func(v bool) (any, error) { return nil, run(v) })
	}
	gatedArgs := func(feature string, run func(any) (any, error)) func(any) (any, error) {
		return func(args any) (any, error) {
			if err := rest.Gate(d, feature); err != nil {
				return nil, err
			}
			return run(args)
		}
	}
	autolaunch := errors.New("autolaunch is managed by the service manager (systemd/launchd) in kernel mode")
	edit := func(edit func(*rest.ProxySettings, bool)) func(bool) error {
		return func(v bool) error { return rest.EditProxy(d, func(s *rest.ProxySettings) { edit(s, v) }) }
	}
	return []Command{
		// Ordered: the stored key order reaches the files written from these settings.
		orderedCmd(query("settings_get", func(raw any) (any, error) {
			args, _ := decodeJSON(raw.(json.RawMessage))
			return with2("scope", "key", func(scope, key string) (any, error) {
				v, err := rest.SettingsGet(d, scope, key)
				if v == nil {
					return nil, err
				}
				return ordered(v, err)
			})(args)
		})),
		orderedCmd(mutate("settings_set", func(raw any) (any, error) {
			args, _ := decodeJSON(raw.(json.RawMessage))
			in, err := argument[rest.SetSettingInput](args, "input")
			if err != nil {
				return nil, err
			}
			input, _ := rawArg(raw, "input").(*extconf.Object)
			return nil, rest.SettingsSet(d, in, extconf.Compact(input.Get("value")))
		})),
		mutate("settings_delete", with2("scope", "key", func(scope, key string) (any, error) { return nil, rest.SettingsDelete(d, scope, key) })),
		query("settings_list", with1("scope", func(scope string) (any, error) { return rest.SettingsList(d, scope) })),
		query("custom_slot_usage_count", with1("name", func(n string) (any, error) { return rest.CustomSlotUsage(d, n) })),
		mutate("custom_slot_purge", with1("name", func(n string) (any, error) { return rest.CustomSlotPurge(d, n) })),

		query("scheduling_settings_get", noArgs(func() (any, error) { return rest.Scheduling(d), nil })),
		mutate("scheduling_settings_set", setter(rest.DefaultScheduling,
			func(s rest.SchedulingBreakerSettings) error { return rest.SetScheduling(d, s) })),
		query("price_sync_settings_get", noArgs(func() (any, error) { return rest.PriceSync(d), nil })),
		mutate("price_sync_settings_set", setter(rest.DefaultPriceSync,
			func(s rest.PriceSyncSettings) error { rest.SetPriceSync(d, s); return nil })),
		query("proxy_timeout_get", noArgs(func() (any, error) { return rest.ProxyTimeout(d), nil })),
		mutate("proxy_timeout_set", setter(rest.ProxyTimeoutSettings{},
			func(s rest.ProxyTimeoutSettings) error { return rest.SetProxyTimeout(d, s) })),
		query("proxy_client_get_settings", noArgs(func() (any, error) { return rest.ProxyClient(d), nil })),
		mutate("proxy_client_set_settings", setter(rest.DefaultProxyClient,
			func(s rest.ProxyClientSettings) error { return rest.SetProxyClient(d, s) })).
			restoring("settings", func(any) any { return storedSetting(d, "proxy", "proxy_client") }),
		query("app_log_settings_get", noArgs(func() (any, error) { return rest.AppLog(d), nil })),
		mutate("app_log_settings_set", setter(rest.DefaultAppLog,
			func(s rest.AppLogSettings) error { return rest.SetAppLog(d, s) })),
		mutate("app_log_frontend", with2("level", "message", func(level, message string) (any, error) {
			rest.LogFrontend(level, message)
			return nil, nil
		})),

		query("get_auto_update_enabled", noArgs(func() (any, error) { return rest.AutoUpdate(d), nil })),
		mutate("set_auto_update_enabled", flag("enabled", func(v bool) error { return rest.SetAutoUpdate(d, v) })),
		query("update_settings_get", noArgs(func() (any, error) { return rest.UpdateSettings(d), nil })),

		query("display_currency_get", noArgs(func() (any, error) { return rest.Currency(d), nil })),
		mutate("display_currency_set", func(args any) (any, error) {
			code, err := argument[string](args, "code")
			if err != nil {
				return nil, err
			}
			rates, err := rest.Rates(Arg(args, "rates"))
			if err != nil {
				return nil, badArg("rates", err.Error())
			}
			return rest.SetCurrency(d, code, rates)
		}),
		query("balance_currency_map", noArgs(func() (any, error) { return rest.BalanceCurrencies(d) })),

		// The kernel serves these commands on the proxy port, so the proxy is running whenever they are reached.
		query("proxy_status", noArgs(func() (any, error) { return true, nil })),
		mutate("proxy_start", with1("port", func(port uint16) (any, error) {
			return nil, &Error{500, map[string]any{"kind": "other", "port": port, "message": "proxy already running"}}
		})),
		query("proxy_get_settings", noArgs(func() (any, error) { return rest.Proxy(d) })),
		mutate("proxy_set_autostart", flag("enabled", edit(func(s *rest.ProxySettings, v bool) { s.Autostart = v }))),
		mutate("app_set_silent_launch", flag("enabled", edit(func(s *rest.ProxySettings, v bool) { s.SilentLaunch = v }))),
		query("app_get_autolaunch", noArgs(func() (any, error) { return nil, autolaunch })),
		mutate("app_set_autolaunch", flag("enabled", func(bool) error { return autolaunch })),

		query("workbench_enabled_get", with1("feature", func(f *string) (any, error) { return rest.WorkbenchEnabled(d, f) })),
		mutate("workbench_enabled_set", with2("enabled", "feature", func(on bool, f *string) (any, error) { return nil, rest.SetWorkbench(d, on, f) })),
		query("mcp_tools_settings_get", gatedArgs("tools", func(any) (any, error) { return rest.McpToolsSettings(d), nil })),

		query("model_entry_list", with1("platform_code", func(code *string) (any, error) { return rest.ModelEntries(d, code) })),
		query("model_entry_get", with2("platform_code", "model_id", func(code, model string) (any, error) { return rest.ModelEntryOf(d, code, model) })),
		query("model_prices_resolve", with2("platform_code", "model_ids", func(code string, models []string) (any, error) { return rest.ModelPrices(d, code, models) })),
		query("model_info_snapshot", noArgs(func() (any, error) { return rest.Snapshot(d) })),
		query("get_defaults_json", noArgs(func() (any, error) { return rest.DefaultsJSON(d) })),
		query("get_client_types_json", noArgs(func() (any, error) { return rest.ClientTypes(), nil })),
		query("get_client_vocab", noArgs(func() (any, error) { return rest.Vocab(), nil })),
		query("holiday_calendar_list", noArgs(func() (any, error) { return rest.Holidays(), nil })),
		query("holiday_calendar_get", with1("code", func(code string) (any, error) { return rest.Holiday(code) })),
		query("get_protocol_logo_path", with1("protocol", func(p string) (any, error) { return rest.LogoPath(p) })),
		query("get_protocol_logo_data_url", with1("protocol", func(p string) (any, error) { return rest.LogoDataURL(p) })),

		query("about_info", noArgs(func() (any, error) { return rest.About(), nil })),
		query("fs_autocomplete", with1("input", func(in string) (any, error) { return rest.Autocomplete(in) })),
		mutate("db_compact", func(any) (any, error) { return rest.Compact(d) }),
		query("tray_today_stats", noArgs(func() (any, error) { return platform.Today(d) })),
		query("simulator_est_cost", func(args any) (any, error) {
			id, err := argument[int64](args, "platform_id")
			if err != nil {
				return nil, err
			}
			model, err := argument[string](args, "model_name")
			if err != nil {
				return nil, err
			}
			var tokens [4]int64
			for i, name := range []string{"input_tokens", "output_tokens", "cache_tokens", "cache_write_tokens"} {
				n, err := argument[int32](args, name)
				if err != nil {
					return nil, err
				}
				tokens[i] = int64(n)
			}
			at, err := argument[*int64](args, "at_ms")
			if err != nil {
				return nil, err
			}
			return rest.Estimate(d, id, model, billing.Usage{Input: tokens[0], Output: tokens[1], CacheRead: tokens[2], CacheWrite: tokens[3]}, at)
		}),
	}
}
