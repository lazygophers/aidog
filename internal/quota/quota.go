// Package quota queries the balance and coding plan quota of a platform and aligns the stored
// estimates with the answer. Port of Rust aidog_adapter/src/quota, aidog_core
// platform_cmd/quota.rs and gateway/estimate (the calibration half).
package quota

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/billing"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/router"
)

// Result is Rust PlatformQuota.
type Result struct {
	Success      bool        `json:"success"`
	Error        *string     `json:"error"`
	QueriedAt    int64       `json:"queried_at"`
	Balance      *Balance    `json:"balance"`
	CodingPlan   *CodingPlan `json:"coding_plan"`
	NewAPIUserID *string     `json:"newapi_user_id,omitempty"`
}

// Balance is what a pay-as-you-go platform reports.
type Balance struct {
	Remaining float64  `json:"remaining"`
	Total     *float64 `json:"total"`
	Used      *float64 `json:"used"`
	Currency  string   `json:"currency"`
	IsValid   bool     `json:"is_valid"`
}

// CodingPlan is the quota of a subscription.
type CodingPlan struct {
	Tiers []Tier  `json:"tiers"`
	Level *string `json:"level"`
}

// Tier is one window of a coding plan.
type Tier struct {
	Name        string   `json:"name"`
	Utilization float64  `json:"utilization"`
	ResetsAt    *string  `json:"resets_at"`
	Limit       *float64 `json:"limit,omitempty"`
	Remaining   *float64 `json:"remaining,omitempty"`
	Unit        *string  `json:"unit,omitempty"`
}

// UserAgent is the simulated client user agent of a client type; the proxy installs it.
var UserAgent = func(clientType string) string { return "" }

func failed(msg string) Result {
	slog.Warn("quota query failed", "error", msg)
	return Result{Error: &msg, QueriedAt: time.Now().UnixMilli()}
}

// wire is the protocol name of a stored platform type; plugin codes are "unknown".
func wire(code string) string {
	if platform.KnownProtocol(code) {
		return code
	}
	return "unknown"
}

// stored is the platform row, nil without one.
func stored(d *db.DB, id uint64) *platform.Platform {
	if id == 0 {
		return nil
	}
	p, err := platform.Get(d, id)
	if err != nil {
		return nil
	}
	return p
}

// runScript runs the script that applies to the protocol; false when there is none.
func runScript(d *db.DB, code, baseURL, apiKey, extra, materialized string, platformID uint64) (Result, bool) {
	script, ok := resolveScript(d, code, extra, materialized)
	if !ok {
		return Result{}, false
	}
	return eval(d, scriptContext{baseURL, apiKey, extra, code}, script, platformID), true
}

// resolveScript is Rust resolve_quota_script: the stored script, the user's own, else the preset's.
func resolveScript(d *db.DB, code, extra, materialized string) (string, bool) {
	for _, s := range []string{materialized, platform.ExtraString(extra, "quota_custom_script")} {
		if strings.TrimSpace(s) != "" {
			return s, true
		}
	}
	return platform.PresetScript(d, code, platform.ExtraString(extra, "quota_script_id"))
}

// codeForURL is the first preset, by code, whose quota_url_match occurs in the lower-cased URL.
func codeForURL(d *db.DB, url string) (code string, ok bool) {
	err := d.Main.Read.QueryRow(`SELECT p.code FROM platform_preset p, json_each(p.preset_data, '$.quota_url_match') k
		WHERE p.deleted_at = 0 AND json_valid(p.preset_data) AND k.type = 'text' AND instr(?, k.value) > 0 ORDER BY p.code LIMIT 1`, url).Scan(&code)
	return code, err == nil
}

// queryByScripts is the automatic route: the row's protocol first, else the base URL keywords.
func queryByScripts(d *db.DB, baseURL, apiKey string, id uint64, draft map[string]string) Result {
	row := stored(d, id)
	if row != nil && draft != nil {
		var extra map[string]any
		if json.Unmarshal([]byte(row.Extra), &extra) == nil && extra != nil {
			for k, v := range draft {
				extra[k] = v
			}
			b, _ := json.Marshal(extra)
			row.Extra = string(b)
		}
	}
	if strings.TrimSpace(apiKey) == "" {
		return failed("API key is empty")
	}
	if row != nil {
		if r, ok := runScript(d, wire(row.PlatformType), baseURL, apiKey, row.Extra, row.QuotaScript, row.ID); ok {
			return r
		}
	}
	if code, ok := codeForURL(d, strings.ToLower(baseURL)); ok {
		if r, ok := runScript(d, code, baseURL, apiKey, "", "", id); ok {
			return r
		}
	}
	return failed("Unsupported base_url for quota query: " + baseURL)
}

// queryProtocol runs the script of one named protocol (New API and Devin entries).
func queryProtocol(d *db.DB, code, baseURL, apiKey, extra string, id uint64) Result {
	materialized := ""
	if row := stored(d, id); row != nil {
		materialized = row.QuotaScript
	}
	if r, ok := runScript(d, code, baseURL, apiKey, extra, materialized, id); ok {
		return r
	}
	return failed("Unsupported base_url for quota query: " + baseURL)
}

func idOf(p *uint64) uint64 {
	if p == nil {
		return 0
	}
	return *p
}

// persist aligns the stored estimates with a successful answer.
func persist(d *db.DB, id *uint64, r Result) Result {
	if r.Success && id != nil {
		Calibrate(d, int64(*id), r)
	}
	return r
}

// Query is platform_query_quota: scripts, or the plugin's quota contract when the platform has
// no script of its own.
func Query(d *db.DB, baseURL, apiKey string, platformID *uint64, draft map[string]string) (Result, error) {
	if row := stored(d, idOf(platformID)); row != nil && usesPlugin(d, row) {
		r, ok, err := pluginQuery(d, row, apiKey)
		if err != nil {
			return Result{}, err
		}
		if ok {
			return persist(d, platformID, r), nil
		}
	}
	return persist(d, platformID, queryByScripts(d, baseURL, apiKey, idOf(platformID), draft)), nil
}

// QueryNewAPI is platform_query_quota_newapi.
func QueryNewAPI(d *db.DB, baseURL, apiKey, extra string, platformID *uint64) (Result, error) {
	return persist(d, platformID, queryProtocol(d, "newapi", baseURL, apiKey, extra, idOf(platformID))), nil
}

// QueryDevin is platform_query_quota_devin.
func QueryDevin(d *db.DB, baseURL, apiKey, extra string, platformID *uint64) (Result, error) {
	return persist(d, platformID, queryProtocol(d, "devin", baseURL, apiKey, extra, idOf(platformID))), nil
}

// MagpieNames are the account names of a Magpie quota selector.
func MagpieNames(d *db.DB, baseURL, apiKey string) ([]string, error) {
	if strings.TrimSpace(apiKey) == "" {
		return nil, errors.New("API key is empty")
	}
	base := strings.TrimSuffix(strings.TrimRight(baseURL, "/"), "/v1")
	if base == "" {
		return nil, errors.New("Missing Magpie base URL")
	}
	text, err := request(d, client(d, nil), "GET", base+"/v1/magpie/quotas?kept=1", "",
		[]header{{"Authorization", "Bearer " + apiKey}}, 0)
	if err != nil {
		return nil, err
	}
	var body struct {
		Data json.RawMessage `json:"data"`
	}
	_ = json.Unmarshal([]byte(text), &body)
	var items []any
	if len(body.Data) == 0 || body.Data[0] != '[' || json.Unmarshal(body.Data, &items) != nil {
		return nil, errors.New("Magpie response has no data array")
	}
	names, seen := []string{}, map[string]bool{}
	for _, item := range items {
		o, _ := item.(map[string]any)
		name, _ := o["name"].(string)
		if strings.TrimSpace(name) == "" {
			return nil, errors.New("Magpie response contains an item without a name")
		}
		if seen[name] {
			return nil, fmt.Errorf("Magpie returned duplicate name: %s", name)
		}
		seen[name] = true
		names = append(names, name)
	}
	return names, nil
}

func hasScript(d *db.DB, p *platform.Platform) bool {
	if p.QuotaSource == "manual" {
		return false
	}
	_, ok := resolveScript(d, wire(p.PlatformType), p.Extra, p.QuotaScript)
	return ok
}

const coldStartBatch = 4

// ColdStart queries every enabled platform whose estimates are older than ten minutes. Rust runs
// it in the desktop shell only; the headless kernel does not call it.
func ColdStart(d *db.DB) {
	list, err := platform.List(d)
	if err != nil {
		return
	}
	stale := time.Now().UnixMilli() - 10*60_000
	var targets []platform.Platform
	for i := range list {
		p := &list[i]
		if !p.Enabled {
			continue
		}
		script, plugged := hasScript(d, p), usesPlugin(d, p)
		if !script && !plugged {
			seedPlan(d, p)
		}
		if strings.TrimSpace(p.APIKey) != "" && p.LastRealQueryAt < stale && (script || plugged) {
			targets = append(targets, *p)
		}
	}
	for start := 0; start < len(targets); start += coldStartBatch {
		var wg sync.WaitGroup
		for _, p := range targets[start:min(start+coldStartBatch, len(targets))] {
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer applog.Keep()
				id := p.ID
				if r, err := Query(d, p.BaseURL, p.APIKey, &id, nil); err == nil && r.Success {
					appctx.Emit("tray-refresh", nil)
				}
			}()
		}
		wg.Wait()
	}
}

// seedPlan stores the preset's official quotas for a platform that has nothing to query.
func seedPlan(d *db.DB, p *platform.Platform) {
	plan, ok := billing.PlanAnchorsJSON(d, wire(p.PlatformType))
	if !ok {
		return
	}
	var raw string
	_ = d.Platform.Read.QueryRow("SELECT est_coding_plan FROM platform WHERE id = ?", p.ID).Scan(&raw)
	if len(parsePlan(raw).Tiers) > 0 {
		return
	}
	if _, err := d.Platform.Write.Exec("UPDATE platform SET est_balance_remaining = 0, est_coding_plan = ?, last_real_query_at = ?, estimate_count = 0 WHERE id = ?",
		plan, time.Now().UnixMilli(), p.ID); err != nil {
		slog.Warn("seed plan quotas", "platform_id", p.ID, "error", err)
		return
	}
	router.InvalidatePlatforms(d)
}

// Install connects calibration to billing and to the scheduler.
func Install() {
	billing.AfterSettle = func(d *db.DB, platform int64, baseURL, apiKey string) {
		applog.GoKeep(func() { afterSettle(d, platform, baseURL, apiKey) })
	}
	router.QuotaExhausted = func(d *db.DB, id, until int64) {
		if p := stored(d, uint64(id)); p != nil {
			refreshAt(d, id, p.BaseURL, p.APIKey, until)
		}
	}
}
