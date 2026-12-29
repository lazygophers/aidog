package router

import (
	"cmp"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	me "github.com/lazygophers/aidog/internal/db/ent/maindb/modelentry"
	pp "github.com/lazygophers/aidog/internal/db/ent/maindb/platformpreset"
	pe "github.com/lazygophers/aidog/internal/db/ent/maindb/pluginentry"
	pk "github.com/lazygophers/aidog/internal/db/ent/maindb/pluginpackage"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/setting"
	sh "github.com/lazygophers/aidog/internal/db/ent/maindb/statsagghourly"
	gpt "github.com/lazygophers/aidog/internal/db/ent/platformdb/groupplatform"
	pt "github.com/lazygophers/aidog/internal/db/ent/platformdb/platform"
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
		raws, err := d.Main.Reader.Setting.Query().Where(setting.Scope(scope), setting.Key(key), setting.DeletedAt(0)).
			Select(setting.FieldValue).Strings(db.Bg)
		if err != nil || len(raws) == 0 {
			return stored{}, err == nil
		}
		return stored{raws[0], true}, true
	})
	return s.raw, s.ok
}

// protocols are the known wire protocol names; anything else never routes.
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
		raws, err := d.Main.Reader.PlatformPreset.Query().Where(pp.ID(code), pp.DeletedAt(0)).Select(pp.FieldPresetData).Strings(db.Bg)
		if err == nil && len(raws) > 0 {
			if err := json.Unmarshal([]byte(raws[0]), &p); err != nil {
				slog.Warn("platform preset", "code", code, "error", err)
			}
		}
		return p, err == nil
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
	// This index is built with the presets, not with the billing entries.
	return Cached(d, CachePresets, [2]string{code, model}, func() ([]string, bool) { return readSupported(d, code, model) })
}

func readSupported(d *db.DB, code, model string) ([]string, bool) {
	raws, err := d.Main.Reader.ModelEntry.Query().Where(me.PlatformCode(code), me.ModelID(model), me.DeletedAt(0)).
		Select(me.FieldPriceData).Strings(db.Bg)
	if err != nil || len(raws) == 0 {
		return nil, err == nil
	}
	raw := raws[0]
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
	var rows []struct {
		ID                int64  `sql:"id"`
		Name              string `sql:"name"`
		Type              string `sql:"platform_type"`
		BaseURL           string `sql:"base_url"`
		APIKey            string `sql:"api_key"`
		Extra             string `sql:"extra"`
		Status            string `sql:"status"`
		LastError         string `sql:"last_error"`
		EstPlan           string `sql:"est_coding_plan"`
		Models            string `sql:"models"`
		Available         string `sql:"available_models"`
		Endpoints         string `sql:"endpoints"`
		AutoDisabledUntil int64  `sql:"auto_disabled_until"`
		ExpiresAt         int64  `sql:"expires_at"`
		Priority          int    `sql:"priority"`
		Weight            int    `sql:"weight"`
		Level             int    `sql:"level_priority"`
	}
	err := d.Platform.Reader.GroupPlatform.Query().Where(gpt.GroupID(group), gpt.DeletedAt(0)).Modify(func(s *sql.Selector) {
		p := sql.Table(pt.Table)
		s.Join(p).On(p.C(pt.FieldID), s.C(gpt.FieldPlatformID))
		s.Where(sql.EQ(p.C(pt.FieldDeletedAt), 0))
		s.Select(p.C(pt.FieldID), p.C(pt.FieldName), p.C(pt.FieldPlatformType), p.C(pt.FieldBaseURL), p.C(pt.FieldAPIKey),
			p.C(pt.FieldExtra), p.C(pt.FieldStatus), p.C(pt.FieldLastError), p.C(pt.FieldEstCodingPlan), p.C(pt.FieldModels),
			p.C(pt.FieldAvailableModels), p.C(pt.FieldEndpoints), p.C(pt.FieldAutoDisabledUntil), p.C(pt.FieldExpiresAt),
			s.C(gpt.FieldPriority), s.C(gpt.FieldWeight), s.C(gpt.FieldLevelPriority)).
			OrderBy(s.C(gpt.FieldPriority), s.C(gpt.FieldID))
	}).Scan(db.Bg, &rows)
	if err != nil {
		return nil, err
	}
	var out []Platform
	for _, r := range rows {
		p := Platform{ID: r.ID, Name: r.Name, Type: r.Type, BaseURL: r.BaseURL, Extra: r.Extra, Status: r.Status, LastError: r.LastError,
			EstPlan: r.EstPlan, AutoDisabledUntil: r.AutoDisabledUntil, ExpiresAt: r.ExpiresAt, Priority: r.Priority, Weight: r.Weight,
			Level: r.Level}
		if p.Type = decodeName(p.Type); !protocols[p.Type] {
			p.Code, p.Type = p.Type, "unknown"
		}
		if p.APIKey, err = d.DecryptField(r.APIKey); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(r.Models), &p.Models)
		_ = json.Unmarshal([]byte(r.Available), &p.Available)
		if err := json.Unmarshal([]byte(r.Endpoints), &p.Endpoints); err != nil && r.Endpoints != "" {
			slog.Warn("platform endpoints", "platform_id", p.ID, "error", err)
		}
		out = append(out, p)
	}
	return out, nil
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
	codes, err := d.Main.Reader.PluginEntry.Query().Where(pe.Kind("platform"), pe.CodeNEQ(""), func(s *sql.Selector) {
		t := sql.Table(pk.Table)
		s.Where(sql.In(s.C(pe.FieldPackageID), sql.Select(t.C(pk.FieldID)).From(t).Where(sql.EQ(t.C(pk.FieldEnabled), false))))
	}).Unique(true).Select(pe.FieldCode).Strings(db.Bg)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, c := range codes {
		out[c] = true
	}
	return out, nil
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
		rows, err := d.Main.Reader.ModelEntry.Query().Where(me.DeletedAt(0), func(s *sql.Selector) {
			s.Where(sql.Like(s.C(me.FieldCapabilities), `%"decision"%`))
		}).Select(me.FieldPlatformCode, me.FieldModelID).All(db.Bg)
		if err != nil {
			slog.Warn("decision routing: model entries unavailable, slot-only matching", "error", err)
			break
		}
		for _, r := range rows {
			if in.decisionModels[r.PlatformCode] == nil {
				in.decisionModels[r.PlatformCode] = map[string]bool{}
			}
			in.decisionModels[r.PlatformCode][r.ModelID] = true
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
				if rows, err := usageRows(d.Platform.Reader.QuotaWindowUsage, p.ID); err == nil {
					in.quota[p.ID] = rows
				}
			}
		}
	}
	return in, nil
}

// IsProtocol reports whether name is a known wire protocol name.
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
	var rows []struct {
		ID int64 `sql:"platform_id"`
		N  int64 `sql:"n"`
	}
	err := d.Main.Reader.StatsAggHourly.Query().Where(sh.DeletedAt(0), sh.TimeHourGTE(since)).Modify(func(s *sql.Selector) {
		s.SelectExpr(db.Col(s, sh.FieldPlatformID, "platform_id"), db.Sum(s, sh.FieldSuccessCount, "n")).GroupBy(s.C(sh.FieldPlatformID))
	}).Scan(db.Bg, &rows)
	if err != nil {
		slog.Warn("usage routing: success counts query failed, falling back to weight order", "error", err)
		return out
	}
	for _, r := range rows {
		if r.ID > 0 {
			out[r.ID] = r.N
		}
	}
	return out
}
