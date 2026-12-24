package platform

// The registry mirror: preset rows, quota script variants, startup seeding and the settings presets.

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

// presetDoc is the platform_preset row of a code; empty when none is installed.
func presetDoc(d *db.DB, code string) (p struct {
	Endpoints struct {
		Default []map[string]any `json:"default"`
	} `json:"endpoints"`
	QuotaScripts json.RawMessage `json:"quota_scripts"`
}) {
	var raw string
	if d.Main.Read.QueryRow("SELECT preset_data FROM platform_preset WHERE code = ? AND deleted_at = 0", code).Scan(&raw) == nil {
		_ = json.Unmarshal([]byte(raw), &p)
	}
	return p
}

// Platforms whose endpoints always come from the preset, not from the user.
var locked = strings.Fields("mock glm glm_coding glm_en glm_coding_en kimi kimi_en kimi_coding codex cline cline_pass bailian bailian_coding bailian_en bailian_coding_en deepseek stepfun stepfun_en doubao byteplus qianfan qianfan_coding xiaomi_mimo xiaomi_mimo_coding xiaomi_mimo_coding_en longcat sensenova sensenova_en devin passthrough")

func endpointsLocked(wire string) bool { return slices.Contains(locked, wire) }

func defaultEndpoints(d *db.DB, code string) []Endpoint {
	raw := presetDoc(d, code).Endpoints.Default
	for _, e := range raw {
		proto, _ := e["protocol"].(string)
		if ct, _ := e["client_type"].(string); ct == "" && proto != "" {
			switch proto {
			case "anthropic":
				e["client_type"] = "claude_code"
			case "openai", "openai_responses", "openai_completions":
				e["client_type"] = "codex_tui"
			default:
				e["client_type"] = "default"
			}
		}
	}
	return orEmpty(stored[[]Endpoint](string(marshal(raw))))
}

// ClientTypeFor is Rust derive_client_type_for_platform.
func ClientTypeFor(d *db.DB, code string) string {
	if eps := defaultEndpoints(d, code); len(eps) > 0 {
		return eps[0].ClientType
	}
	return cmp.Or(map[string]string{"anthropic": "claude_code", "newapi": "codex_tui", "openai": "codex_tui", "openai_responses": "codex_tui", "openai_completions": "codex_tui"}[code], "default")
}

type quotaVariant struct {
	ID     string            `json:"id" serde:"req"`
	Name   map[string]string `json:"name" serde:"-"`
	Script string            `json:"script" serde:"req"`
}

// quotaVariant picks the preset's script named by extra.quota_script_id, else the first.
func presetScript(d *db.DB, code, id string) (string, bool) {
	var list []quotaVariant
	if json.Unmarshal(presetDoc(d, code).QuotaScripts, &list) != nil || len(list) == 0 {
		return "", false
	}
	i := max(slices.IndexFunc(list, func(v quotaVariant) bool { return v.ID == id }), 0)
	return list[i].Script, true
}

func extraString(extra, key string) string {
	var m map[string]any
	_ = json.Unmarshal([]byte(extra), &m)
	s, _ := m[key].(string)
	return s
}

// KnownProtocol, PresetScript and ExtraString serve the quota queries.
func KnownProtocol(code string) bool                        { return slices.Contains(protocols, code) }
func PresetScript(d *db.DB, code, id string) (string, bool) { return presetScript(d, code, id) }
func ExtraString(extra, key string) string                  { return extraString(extra, key) }

// hasQuotaScript decides a new platform's default quota source.
func hasQuotaScript(d *db.DB, code, extra string) bool {
	if strings.TrimSpace(extraString(extra, "quota_custom_script")) != "" {
		return true
	}
	_, ok := presetScript(d, code, extraString(extra, "quota_script_id"))
	return ok
}

func materializeQuotaScript(d *db.DB, code, extra, current string, typeChanged bool) string {
	if s := extraString(extra, "quota_custom_script"); strings.TrimSpace(s) != "" {
		return s
	}
	id := extraString(extra, "quota_script_id")
	if id == "" && current != "" && !typeChanged {
		return current
	}
	s, _ := presetScript(d, code, id)
	return s
}

// The compiled registry has no platform of its own (plugins provide them); only its stamp is left.
//
//go:embed registry_index.json
var registryIndex []byte

// RegistryIndex is the compiled registry index.json.
func RegistryIndex() []byte { return registryIndex }

// Seed removes bundled mirror rows no longer compiled in, keeping the codes platforms use
// (price_sync.rs::seed_registry_from_bundled).
// shortcut: upserts nothing; add that once the compiled registry holds platforms again (a test checks).
func Seed(d *db.DB) error {
	var index struct {
		Stamp int64 `json:"last_updated"`
	}
	if err := json.Unmarshal(registryIndex, &index); err != nil {
		return err
	}
	settings := map[string]any{}
	if raw, ok := router.RawSetting(d, "pricing", "sync"); ok {
		if v, ok := jsonValue(raw); ok {
			if m, ok := v.(map[string]any); ok {
				settings = m
			}
		}
	}
	count := func(table string) (n int) {
		_ = d.Main.Read.QueryRow("SELECT COUNT(*) FROM " + table + " WHERE deleted_at = 0").Scan(&n)
		return n
	}
	if fmt.Sprint(settings["registry_last_updated"]) == fmt.Sprint(index.Stamp) && count("platform_preset") == 0 && count("model_entry") == 0 {
		return nil
	}
	rows, err := d.Platform.Read.Query("SELECT DISTINCT platform_type FROM platform WHERE deleted_at = 0")
	if err != nil {
		return err
	}
	used := []any{}
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			rows.Close()
			return err
		}
		used = append(used, strings.Trim(strings.TrimSpace(t), `"`))
	}
	rows.Close()
	keep := string(marshal(used))
	var pruned int64
	for _, q := range []string{
		"DELETE FROM model_entry WHERE source = 'bundled' AND deleted_at = 0 AND platform_code NOT IN (SELECT value FROM json_each(?))",
		"DELETE FROM platform_preset WHERE source = 'bundled' AND deleted_at = 0 AND code NOT IN (SELECT value FROM json_each(?))",
	} {
		res, err := d.Main.Write.Exec(q, keep)
		if err != nil {
			slog.Warn("registry seed: prune", "error", err)
			continue
		}
		n, _ := res.RowsAffected()
		pruned += n
	}
	router.InvalidatePresets(d)
	router.InvalidateModelEntries(d)
	settings["registry_last_updated"] = index.Stamp
	if err := db.SetSetting(d, "pricing", "sync", string(marshal(settings))); err != nil {
		slog.Warn("save price settings", "error", err)
	}
	router.InvalidateSettings(d)
	if pruned > 0 {
		appctx.Emit("registry-updated", nil)
	}
	return nil
}
