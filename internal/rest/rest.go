// Package rest holds the management commands left over after the per-domain tickets (ticket 35).
package rest

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/billing"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/extconf"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/router"
)

// Float is an f64 written as serde writes it: always with a fraction or an exponent.
type Float float64

func (f Float) MarshalJSON() ([]byte, error) {
	b, err := json.Marshal(float64(f))
	if err == nil && !bytes.ContainsAny(b, ".eE") {
		b = append(b, ".0"...)
	}
	return b, err
}

// parse reads JSON keeping number literals; nil for an unreadable document.
func parse(raw string) any {
	if !json.Valid([]byte(raw)) {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var v any
	_ = dec.Decode(&v)
	return v
}

// compact is serde_json::to_string: struct fields in declaration order, no HTML escaping.
func compact(v any) (string, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	err := e.Encode(v)
	return strings.TrimSuffix(b.String(), "\n"), err
}

// ordered is a stored JSON text with its key order kept (serde_json preserve_order); nil when unreadable.
func ordered(raw string) any {
	v, err := extconf.Parse([]byte(raw))
	if err != nil {
		return nil
	}
	return v
}

// setting is db get_setting: the parsed value (null when unreadable) and whether the row exists.
func setting(d *db.DB, scope, key string) (any, bool) {
	raw, ok := router.RawSetting(d, scope, key)
	if !ok {
		return nil, false
	}
	return parse(raw), true
}

// put is db set_setting of any serialisable value.
func put(d *db.DB, scope, key string, v any) error {
	s, err := compact(v)
	if err != nil {
		return err
	}
	err = db.SetSetting(d, scope, key, s)
	router.InvalidateSettings(d)
	return err
}

// DecodeOver decodes v with the fields it omits taken from def (serde field defaults).
func DecodeOver[T any](v any, def T) (out T, err error) {
	if o, ok := v.(map[string]any); ok {
		base, err := compact(def)
		if err != nil {
			return out, err
		}
		merged := parse(base).(map[string]any)
		maps.Copy(merged, o)
		v = merged
	}
	err = platform.Decode(v, &out)
	return out, err
}

// load reads a settings struct: whole when missing or unreadable, field for the omitted fields.
func load[T any](d *db.DB, scope, key string, whole, field T) T {
	v, ok := setting(d, scope, key)
	if !ok {
		return whole
	}
	s, err := DecodeOver(v, field)
	if err != nil {
		return whole
	}
	return s
}

// SetSettingInput is the argument of settings_set.
type SetSettingInput struct {
	Scope string `json:"scope" serde:"req"`
	Key   string `json:"key" serde:"req"`
	Value any    `json:"value" serde:"req"`
}

const disabled = "The built-in workbench plugin is disabled"

// features are the built-in workbench features (workbench.rs).
var features = []string{"sessions", "client_usage", "skills", "mcp", "subagents", "context_compress", "variables", "plugins", "tools"}

func featureKey(feature string) (string, error) {
	for _, f := range features {
		if f == feature {
			return "workbench_enabled_" + f, nil
		}
	}
	return "", errors.New("Unknown workbench feature: " + feature)
}

// WorkbenchEnabled is read_enabled: the feature switch, else the whole one, unset = on.
func WorkbenchEnabled(d *db.DB, feature *string) (bool, error) {
	var v any
	ok := false
	if feature != nil {
		key, err := featureKey(*feature)
		if err != nil {
			return false, err
		}
		v, ok = setting(d, "global", key)
	}
	if !ok {
		v, ok = setting(d, "global", "workbench_enabled")
	}
	if !ok {
		return true, nil
	}
	if b, isBool := v.(bool); isBool {
		return b, nil
	}
	return false, errors.New("Invalid built-in workbench plugin setting")
}

// Gate refuses a command of a switched off built-in feature.
func Gate(d *db.DB, feature string) error {
	on, err := WorkbenchEnabled(d, &feature)
	if err == nil && !on {
		err = errors.New(disabled)
	}
	return err
}

// checkSetting keeps the generic settings commands away from switched off features.
func checkSetting(d *db.DB, scope, key string, write bool) error {
	if write && scope == "global" && (key == "workbench_enabled" || strings.HasPrefix(key, "workbench_enabled_")) {
		return errors.New("Use workbench_enabled_set to change the built-in workbench plugin setting")
	}
	feature := map[string]string{"client_usage": "client_usage", "mcp_tools": "tools", "tool_log": "tools",
		"subagents": "subagents", "claude_plugins": "plugins"}[scope]
	if scope == "global" {
		switch key {
		case "extension_variables", "variables_history", "variables_claude_applied", "variables_codex_applied":
			feature = "variables"
		}
	}
	if feature == "" {
		return nil
	}
	return Gate(d, feature)
}

// SettingsGet is settings_get.
func SettingsGet(d *db.DB, scope, key string) (any, error) {
	if err := checkSetting(d, scope, key, false); err != nil {
		return nil, err
	}
	raw, ok := router.RawSetting(d, scope, key)
	if !ok {
		return nil, nil
	}
	return ordered(raw), nil
}

// SettingsSet is settings_set: store, then rewrite the external tool configs. text is the value
// as sent, key order kept.
func SettingsSet(d *db.DB, in SetSettingInput, text string) error {
	if err := checkSetting(d, in.Scope, in.Key, true); err != nil {
		return err
	}
	localeChanged := false
	if in.Scope == "app" && in.Key == "locale" {
		old, ok := setting(d, "app", "locale")
		a, _ := compact(old)
		b, _ := compact(in.Value)
		localeChanged = !ok || a != b
	}
	err := db.SetSetting(d, in.Scope, in.Key, text)
	router.InvalidateSettings(d)
	if err != nil {
		return err
	}
	if localeChanged {
		appctx.Emit("tray-refresh", nil)
	}
	extconf.TrySync(d)
	return nil
}

// SettingsDelete is settings_delete (soft delete).
func SettingsDelete(d *db.DB, scope, key string) error {
	if err := checkSetting(d, scope, key, true); err != nil {
		return err
	}
	_, err := d.Main.Write.Exec("UPDATE setting SET deleted_at = ?1 WHERE scope = ?2 AND key = ?3", time.Now().UnixMilli(), scope, key)
	router.InvalidateSettings(d)
	return err
}

// SettingsList is settings_list: the live keys of a scope.
func SettingsList(d *db.DB, scope string) ([]string, error) {
	rows, err := d.Main.Read.Query("SELECT key FROM setting WHERE scope = ?1 AND deleted_at = 0 ORDER BY key", scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

type slotHit struct {
	id    int64
	extra *extconf.Object
}

// customSlot lists the platforms whose extra.custom_slots has name.
func customSlot(d *db.DB, name string) ([]slotHit, error) {
	rows, err := d.Platform.Read.Query(`SELECT id, extra FROM "platform"`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []slotHit
	for rows.Next() {
		var id int64
		var raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		extra, ok := ordered(raw).(*extconf.Object)
		if !ok {
			continue
		}
		if slots, ok := extra.Get("custom_slots").(*extconf.Object); ok && slots.Has(name) {
			out = append(out, slotHit{id, extra})
		}
	}
	return out, rows.Err()
}

// CustomSlotUsage is custom_slot_usage_count.
func CustomSlotUsage(d *db.DB, name string) (int, error) {
	hits, err := customSlot(d, name)
	return len(hits), err
}

// CustomSlotPurge removes the slot from every platform and reports how many had it.
func CustomSlotPurge(d *db.DB, name string) (int, error) {
	hits, err := customSlot(d, name)
	if err != nil {
		return 0, err
	}
	for _, h := range hits {
		h.extra.Get("custom_slots").(*extconf.Object).Del(name)
		s := extconf.Compact(h.extra)
		if _, err := d.Platform.Write.Exec(`UPDATE "platform" SET extra = ?1 WHERE id = ?2`, s, h.id); err != nil {
			return 0, err
		}
	}
	router.InvalidatePlatforms(d)
	return len(hits), nil
}

// SchedulingBreakerSettings is setting scheduling/settings.
type SchedulingBreakerSettings struct {
	DefaultRoutingMode      string `json:"default_routing_mode"`
	BreakerFailureThreshold uint32 `json:"breaker_failure_threshold"`
	BreakerHalfOpenMax      uint32 `json:"breaker_half_open_max"`
	Enabled                 bool   `json:"enabled"`
	CacheAffinity           bool   `json:"cache_affinity"`
}

// The values of absent fields, as the Rust Default impls (ProxyTimeoutSettings fields default to 0).
var (
	DefaultScheduling  = SchedulingBreakerSettings{"health_aware", 5, 2, true, false}
	DefaultPriceSync   = PriceSyncSettings{0, 3, 3}
	DefaultProxyClient = ProxyClientSettings{ProxyType: "socks5", Port: 7890, DNSOverProxy: true}
	DefaultAppLog      = AppLogSettings{true, "info", 24}
)

// PriceSyncSettings is setting pricing/sync.
type PriceSyncSettings struct {
	RegistryLastUpdated int64 `json:"registry_last_updated"`
	FallbackInputPrice  Float `json:"fallback_input_price"`
	FallbackOutputPrice Float `json:"fallback_output_price"`
}

// ProxyTimeoutSettings is setting proxy/timeout.
type ProxyTimeoutSettings struct {
	RequestTimeoutSecs uint64 `json:"request_timeout_secs"`
	ConnectTimeoutSecs uint64 `json:"connect_timeout_secs"`
}

// ProxyClientSettings is setting proxy/proxy_client.
type ProxyClientSettings struct {
	OthersEnabled bool   `json:"others_enabled"`
	ProxyType     string `json:"proxy_type"`
	Host          string `json:"host"`
	Port          uint16 `json:"port"`
	Username      string `json:"username"`
	Password      string `json:"password"`
	DNSOverProxy  bool   `json:"dns_over_proxy"`
	NoProxy       string `json:"no_proxy"`
}

// AppLogSettings is setting app/logging.
type AppLogSettings struct {
	FileEnabled    bool   `json:"file_enabled"`
	Level          string `json:"level"`
	RetentionHours uint32 `json:"retention_hours"`
}

// ProxySettings is setting proxy/settings.
type ProxySettings struct {
	Port         uint16 `json:"port" serde:"req"`
	Autostart    bool   `json:"autostart" serde:"req"`
	SilentLaunch bool   `json:"silent_launch"`
	BindLan      bool   `json:"bind_lan"`
}

// Scheduling is scheduling_settings_get.
func Scheduling(d *db.DB) SchedulingBreakerSettings {
	return load(d, "scheduling", "settings", DefaultScheduling, DefaultScheduling)
}

// SetScheduling is scheduling_settings_set.
func SetScheduling(d *db.DB, s SchedulingBreakerSettings) error {
	return put(d, "scheduling", "settings", s)
}

// PriceSync is price_sync_settings_get.
func PriceSync(d *db.DB) PriceSyncSettings {
	return load(d, "pricing", "sync", DefaultPriceSync, DefaultPriceSync)
}

// SetPriceSync is price_sync_settings_set; a failed write is only logged, as in Rust.
func SetPriceSync(d *db.DB, s PriceSyncSettings) {
	if err := put(d, "pricing", "sync", s); err != nil {
		slog.Error("persist price sync settings failed", "error", err)
	}
}

// ProxyTimeout is proxy_timeout_get.
func ProxyTimeout(d *db.DB) ProxyTimeoutSettings {
	return load(d, "proxy", "timeout", ProxyTimeoutSettings{300, 10}, ProxyTimeoutSettings{})
}

// SetProxyTimeout is proxy_timeout_set.
func SetProxyTimeout(d *db.DB, s ProxyTimeoutSettings) error { return put(d, "proxy", "timeout", s) }

// ProxyClient is proxy_client_get_settings.
func ProxyClient(d *db.DB) ProxyClientSettings {
	return load(d, "proxy", "proxy_client", DefaultProxyClient, DefaultProxyClient)
}

// SetProxyClient is proxy_client_set_settings.
func SetProxyClient(d *db.DB, s ProxyClientSettings) error {
	return put(d, "proxy", "proxy_client", s)
}

// AppLog is app_log_settings_get.
func AppLog(d *db.DB) AppLogSettings {
	return load(d, "app", "logging", DefaultAppLog, DefaultAppLog)
}

// SetAppLog is app_log_settings_set.
func SetAppLog(d *db.DB, s AppLogSettings) error { return put(d, "app", "logging", s) }

// LogFrontend is app_log_frontend: one line of the web UI into the app log.
func LogFrontend(level, message string) {
	if r := []rune(message); len(r) > 4000 {
		message = string(r[:4000]) + "…[truncated]"
	}
	l, ok := map[string]slog.Level{"error": slog.LevelError, "warn": slog.LevelWarn, "info": slog.LevelInfo}[level]
	if !ok {
		l = slog.LevelDebug
	}
	slog.Log(nil, l, message, "target", "frontend")
}

// AutoUpdate is get_auto_update_enabled: on unless stored as false.
func AutoUpdate(d *db.DB) bool {
	v, _ := setting(d, "app", "auto_update_enabled")
	b, ok := v.(bool)
	return !ok || b
}

// SetAutoUpdate is set_auto_update_enabled.
func SetAutoUpdate(d *db.DB, enabled bool) error {
	defer OnAutoUpdate()
	return put(d, "app", "auto_update_enabled", enabled)
}

// OnAutoUpdate lets the desktop recompute its update timer.
var OnAutoUpdate = func() {}

// Proxy is load_proxy_settings.
func Proxy(d *db.DB) (ProxySettings, error) {
	s := ProxySettings{Port: 9890, Autostart: true}
	v, ok := setting(d, "proxy", "settings")
	if !ok {
		return s, nil
	}
	var stored ProxySettings
	if err := platform.Decode(v, &stored); err != nil {
		return s, errors.New("parse proxy settings: " + err.Error())
	}
	return stored, nil
}

// EditProxy changes one field of the proxy settings.
func EditProxy(d *db.DB, edit func(*ProxySettings)) error {
	s, err := Proxy(d)
	if err != nil {
		return err
	}
	edit(&s)
	return put(d, "proxy", "settings", s)
}

type currencyDef struct {
	code, symbol string
	decimals     int
	rate         float64
}

var currencies = []currencyDef{{"USD", "$", 2, 1}, {"CNY", "¥", 2, billing.CNYPerUSD}, {"EUR", "€", 2, 0.8985}, {"JPY", "JP¥", 0, 158.06},
	{"GBP", "£", 2, 0.7509}, {"HKD", "HK$", 2, 7.8464}, {"CHF", "CHF ", 2, 0.8286}, {"RUB", "₽", 2, 80.6761}}

// CurrencyRow is one row of the currency table.
type CurrencyRow struct {
	Code        string `json:"code"`
	Symbol      string `json:"symbol"`
	Decimals    int    `json:"decimals"`
	DefaultRate Float  `json:"default_rate"`
	Rate        Float  `json:"rate"`
}

// DisplayCurrency is what the UI formats amounts with.
type DisplayCurrency struct {
	Code     string        `json:"code"`
	Symbol   string        `json:"symbol"`
	Decimals int           `json:"decimals"`
	Rate     Float         `json:"rate"`
	Table    []CurrencyRow `json:"table"`
}

func buildCurrency(code string, rates map[string]float64) DisplayCurrency {
	out := DisplayCurrency{}
	for _, c := range currencies {
		rate := c.rate
		if r := rates[c.code]; c.code != "USD" && r > 0 && !math.IsInf(r, 0) {
			rate = r
		}
		row := CurrencyRow{c.code, c.symbol, c.decimals, Float(c.rate), Float(rate)}
		out.Table = append(out.Table, row)
		if c.code == code || (out.Code == "" && c.code == "USD") {
			out.Code, out.Symbol, out.Decimals, out.Rate = row.Code, row.Symbol, row.Decimals, row.Rate
		}
	}
	return out
}

// Currency is display_currency_get.
func Currency(d *db.DB) DisplayCurrency {
	type stored struct {
		Code  string             `json:"code"`
		Rates map[string]float64 `json:"rates"`
	}
	var s stored
	if raw, ok := router.RawSetting(d, "display", "currency"); ok && json.Unmarshal([]byte(raw), &s) != nil {
		s = stored{}
	}
	return buildCurrency(s.Code, s.Rates)
}

// Rates reads the rates argument (BTreeMap<String, f64>).
func Rates(v any) (map[string]float64, error) {
	o, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("invalid type: " + jsonKind(v) + ", expected a map")
	}
	out := map[string]float64{}
	for k, x := range o {
		var f float64
		if err := platform.Decode(x, &f); err != nil {
			return nil, err
		}
		out[k] = f
	}
	return out, nil
}

func jsonKind(v any) string {
	switch v := v.(type) {
	case nil:
		return "null"
	case string:
		return "string " + strconv.Quote(v)
	case []any:
		return "sequence"
	case bool:
		return "boolean `" + strconv.FormatBool(v) + "`"
	}
	return "value"
}

// SetCurrency is display_currency_set.
func SetCurrency(d *db.DB, code string, rates map[string]float64) (DisplayCurrency, error) {
	known := func(c string) bool {
		for _, x := range currencies {
			if x.code == c {
				return true
			}
		}
		return false
	}
	if !known(code) {
		return DisplayCurrency{}, errors.New("unsupported currency code: " + code)
	}
	for _, k := range slices.Sorted(maps.Keys(rates)) {
		r := rates[k]
		switch {
		case !known(k):
			return DisplayCurrency{}, errors.New("unsupported currency code in rates: " + k)
		case k == "USD":
			return DisplayCurrency{}, errors.New("USD rate is fixed at 1")
		case r <= 0 || math.IsInf(r, 0):
			return DisplayCurrency{}, errors.New("invalid rate for " + k + ": must be finite and > 0")
		}
	}
	stored := map[string]Float{}
	for k, r := range rates {
		stored[k] = Float(r)
	}
	setting := struct {
		Code  string           `json:"code"`
		Rates map[string]Float `json:"rates"`
	}{code, stored}
	if err := put(d, "display", "currency", setting); err != nil {
		return DisplayCurrency{}, err
	}
	appctx.Emit("display-currency-updated", nil)
	appctx.Emit("tray-refresh", nil)
	return buildCurrency(code, rates), nil
}

// BalanceCurrencies is balance_currency_map: platform id to the currency of its balance.
func BalanceCurrencies(d *db.DB) (map[uint64]string, error) {
	keys, err := SettingsList(d, "balance_currency")
	out := map[uint64]string{}
	for _, k := range keys {
		id, e := strconv.ParseUint(k, 10, 64)
		v, _ := setting(d, "balance_currency", k)
		if s, ok := v.(string); ok && e == nil {
			out[id] = s
		}
	}
	return out, err
}
