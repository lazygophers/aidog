package router

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/db"
)

// Setting decodes the JSON value of setting scope/key into v; v keeps its value when absent or invalid.
func Setting(d *db.DB, scope, key string, v any) {
	raw, ok := RawSetting(d, scope, key)
	if !ok {
		return
	}
	if err := json.Unmarshal([]byte(raw), v); err != nil {
		slog.Warn("read setting", "scope", scope, "key", key, "error", err)
	}
}

type stored struct {
	raw string
	ok  bool
}

// RawSetting is the stored JSON text of setting scope/key, false when there is none.
func RawSetting(d *db.DB, scope, key string) (string, bool) {
	s := Cached(d, CacheSettings, [2]string{scope, key}, func() (stored, bool) {
		var raw string
		err := d.Main.Read.QueryRow("SELECT value FROM setting WHERE scope = ? AND key = ? AND deleted_at = 0", scope, key).Scan(&raw)
		return stored{raw, err == nil}, err == nil || errors.Is(err, sql.ErrNoRows)
	})
	return s.raw, s.ok
}

// protocols are the wire names Rust's Protocol enum knows; anything else never routes.
var protocols = map[string]bool{}

func init() {
	for _, p := range strings.Fields(`anthropic openai openai_responses openai_completions gemini typesafe mock glm glm_coding glm_en glm_coding_en kimi kimi_coding kimi_en intern_inkstone minimax minimax_en minimax_coding codex cline cline_pass bailian bailian_us_global bailian_us_local bailian_hk_global bailian_hk_local bailian_coding bailian_en bailian_coding_en deepseek stepfun stepfun_en tencent_tokenhub tencent_tokenhub_intl tencent_coding doubao byteplus qianfan qianfan_coding xiaomi_mimo xiaomi_mimo_coding xiaomi_mimo_coding_en longcat sensenova sensenova_en openrouter siliconflow siliconflow_en aihubmix dmxapi modelscope shengsuanyun atlascloud novita therouter cherryin packycode cubence aigocode rightcode aicodemirror nvidia pateway ccsub apikeyfun sudocode claudeapi claudecn runapi relaxycode crazyrouter sssaicode compshare compshare_coding micu ctok eflowcode lemondata pipellm opencode opencode_zen tokenrhythm commandcode litellm meta mistral xai magpie newapi passthrough devin`) {
		protocols[p] = true
	}
}

func decodeName(raw string) string {
	var s string
	if json.Unmarshal([]byte(raw), &s) == nil {
		return s
	}
	return raw
}

// preset is the part of a platform_preset row routing reads.
type preset struct {
	Calendar  string            `json:"holiday_calendar"`
	Peak      []Window          `json:"peak"`
	Codes     map[string]string `json:"rate_limit_error_codes"`
	Models    map[string]any    `json:"models"`
	Endpoints struct {
		Default []Endpoint `json:"default"`
	} `json:"endpoints"`
}

type presetKey string

// readPreset is cached and shared: clone a slice before writing to it.
func readPreset(d *db.DB, code string) preset {
	return Cached(d, CachePresets, presetKey(code), func() (preset, bool) {
		var p preset
		var raw string
		err := d.Main.Read.QueryRow("SELECT preset_data FROM platform_preset WHERE code = ? AND deleted_at = 0", code).Scan(&raw)
		if err == nil {
			if err := json.Unmarshal([]byte(raw), &p); err != nil {
				slog.Warn("platform preset", "code", code, "error", err)
			}
		}
		return p, err == nil || errors.Is(err, sql.ErrNoRows)
	})
}

// CodeMeaning maps the upstream body's error code through the preset of a wire protocol.
func CodeMeaning(d *db.DB, wire, body string) string {
	var v map[string]any
	if json.Unmarshal([]byte(body), &v) != nil {
		return ""
	}
	o := v
	if e, ok := v["error"]; ok {
		o, _ = e.(map[string]any)
	}
	code := ""
	switch c := o["code"].(type) {
	case string:
		code = c
	case float64:
		b, _ := json.Marshal(c)
		code = string(b)
	default:
		return ""
	}
	return readPreset(d, wire).Codes[code]
}

// supported returns the protocols a model is limited to on a platform type, nil when unlimited.
func supported(d *db.DB, code, model string) []string {
	// Rust builds this index with the presets, not with the billing entries.
	return Cached(d, CachePresets, [2]string{code, model}, func() ([]string, bool) { return readSupported(d, code, model) })
}

func readSupported(d *db.DB, code, model string) ([]string, bool) {
	var raw string
	if err := d.Main.Read.QueryRow("SELECT price_data FROM model_entry WHERE platform_code = ? AND model_id = ? AND deleted_at = 0", code, model).Scan(&raw); err != nil {
		return nil, errors.Is(err, sql.ErrNoRows)
	}
	var v struct {
		Protocols []string `json:"supported_protocols"`
	}
	if json.Unmarshal([]byte(raw), &v) != nil {
		return nil, true
	}
	list := slices.DeleteFunc(v.Protocols, func(p string) bool { return !protocols[p] })
	var union []string
	for _, e := range readPreset(d, code).Endpoints.Default {
		if protocols[e.Protocol] && !slices.Contains(union, e.Protocol) {
			union = append(union, e.Protocol)
		}
	}
	// A list equal to the preset's endpoints constrains nothing.
	if len(union) > 0 && len(union) == len(list) && !slices.ContainsFunc(union, func(p string) bool { return !slices.Contains(list, p) }) {
		return nil, true
	}
	return list, true
}

// SupportedProtocols is supported for the forwarder's endpoint choice.
func SupportedProtocols(d *db.DB, code, model string) []string { return supported(d, code, model) }

// Inputs are the per-request stable reads; health is read afresh on every selection.
type Inputs struct {
	platforms      []Platform
	customDefs     []customDef
	decisionModels map[string]map[string]bool
	quota          map[int64]map[string]usageRow
}

// loadPlatforms returns the caller's own copy of the group's cached members.
func loadPlatforms(d *db.DB, group int64) ([]Platform, error) {
	var err error
	ps := slices.Clone(Cached(d, CachePlatforms, group, func() ([]Platform, bool) {
		var ps []Platform
		ps, err = readPlatforms(d, group)
		return ps, err == nil
	}))
	for i := range ps {
		ps[i].Endpoints = slices.Clone(ps[i].Endpoints)
	}
	return ps, err
}

func readPlatforms(d *db.DB, group int64) ([]Platform, error) {
	rows, err := d.Platform.Read.Query(`SELECT p.id, p.name, p.platform_type, p.base_url, p.api_key, p.extra, p.status,
		p.last_error, p.est_coding_plan, p.models, p.available_models, p.endpoints, p.auto_disabled_until, p.expires_at,
		gp.priority, gp.weight, gp.level_priority
		FROM group_platform gp JOIN platform p ON p.id = gp.platform_id
		WHERE gp.group_id = ? AND gp.deleted_at = 0 AND p.deleted_at = 0 ORDER BY gp.priority, gp.id`, group)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Platform
	for rows.Next() {
		var p Platform
		var key, models, available, endpoints string
		if err := rows.Scan(&p.ID, &p.Name, &p.Type, &p.BaseURL, &key, &p.Extra, &p.Status, &p.LastError, &p.EstPlan,
			&models, &available, &endpoints, &p.AutoDisabledUntil, &p.ExpiresAt, &p.Priority, &p.Weight, &p.Level); err != nil {
			return nil, err
		}
		if p.Type = decodeName(p.Type); !protocols[p.Type] {
			p.Code, p.Type = p.Type, "unknown"
		}
		if p.APIKey, err = d.DecryptField(key); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(models), &p.Models)
		_ = json.Unmarshal([]byte(available), &p.Available)
		if err := json.Unmarshal([]byte(endpoints), &p.Endpoints); err != nil && endpoints != "" {
			slog.Warn("platform endpoints", "platform_id", p.ID, "error", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// disabledCodes is cached and shared: read only.
func disabledCodes(d *db.DB) (map[string]bool, error) {
	var err error
	codes := Cached(d, CacheDisabledCodes, struct{}{}, func() (map[string]bool, bool) {
		var codes map[string]bool
		codes, err = readDisabledCodes(d)
		return codes, err == nil
	})
	return codes, err
}

func readDisabledCodes(d *db.DB) (map[string]bool, error) {
	rows, err := d.Main.Read.Query(`SELECT DISTINCT e.code FROM plugin_entry e JOIN plugin_package p ON p.id = e.package_id
		WHERE e.kind = 'platform' AND e.code != '' AND p.enabled = 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		out[c] = true
	}
	return out, rows.Err()
}

// Load reads the group's members, leaving out platforms of disabled plugin packages.
func Load(d *db.DB, g Group, kind Kind) (*Inputs, *Fail) {
	read := func(err error) (*Inputs, *Fail) { return nil, &Fail{Reason: err.Error()} }
	ps, err := loadPlatforms(d, g.ID)
	if err != nil {
		return read(err)
	}
	disabled, err := disabledCodes(d)
	if err != nil {
		return read(err)
	}
	in := &Inputs{platforms: slices.DeleteFunc(ps, func(p Platform) bool { return disabled[cmp.Or(p.Code, p.Type)] })}
	switch kind {
	case Decision:
		in.decisionModels = map[string]map[string]bool{}
		rows, err := d.Main.Read.Query("SELECT platform_code, model_id FROM model_entry WHERE deleted_at = 0 AND capabilities LIKE '%\"decision\"%'")
		if err != nil {
			slog.Warn("decision routing: model entries unavailable, slot-only matching", "error", err)
			break
		}
		defer rows.Close()
		for rows.Next() {
			var code, model string
			if rows.Scan(&code, &model) == nil {
				if in.decisionModels[code] == nil {
					in.decisionModels[code] = map[string]bool{}
				}
				in.decisionModels[code][model] = true
			}
		}
	case Chat:
		var defs []any
		Setting(d, "model", "custom_model_slots", &defs)
		in.customDefs = parseCustomDefs(defs)
	}
	if kind == Chat || kind == Embedding || kind == Rerank || kind == Image {
		in.quota = map[int64]map[string]usageRow{}
		for _, p := range in.platforms {
			if len(parseQuota(p.Extra)) > 0 {
				if rows, err := usageRows(d.Platform.Read, p.ID); err == nil {
					in.quota[p.ID] = rows
				}
			}
		}
	}
	return in, nil
}

// IsProtocol reports whether name is a wire protocol name Rust's Protocol enum knows.
func IsProtocol(name string) bool { return protocols[name] }

// admit asks hook about the platforms outside the wire vocabulary.
func (in *Inputs) admit(hook func(*Platform) any) {
	if hook == nil {
		return
	}
	for i := range in.platforms {
		if p := &in.platforms[i]; p.Type == "unknown" && p.Code != "" {
			p.Plugin = hook(p)
		}
	}
}

// successCounts are the successful requests per platform in the last 24 hours.
func successCounts(d *db.DB, now int64) map[int64]int64 {
	out := map[int64]int64{}
	since := time.UnixMilli(now-86_400_000).Format("2006-01-02 15") + ":00:00"
	rows, err := d.Main.Read.Query(`SELECT platform_id, COALESCE(SUM(success_count), 0) FROM stats_agg_hourly
		WHERE deleted_at = 0 AND time_hour >= ? GROUP BY platform_id`, since)
	if err != nil {
		slog.Warn("usage routing: success counts query failed, falling back to weight order", "error", err)
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, n int64
		if rows.Scan(&id, &n) == nil && id > 0 {
			out[id] = n
		}
	}
	return out
}
