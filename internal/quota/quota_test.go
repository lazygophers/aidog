package quota

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/billing"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/plugin"
	"github.com/lazygophers/aidog/internal/router"
)

// TestMain keeps every quota call on this machine: a script not retargeted fails, it does not
// reach the real vendor.
func TestMain(m *testing.M) {
	local := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if !strings.HasPrefix(addr, "127.0.0.1:") {
			return nil, errors.New("test: outbound " + addr)
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}
	plugin.HTTPClient = func(*db.DB, *string) *http.Client { return &http.Client{Transport: local} }
	UserAgent = func(t string) string { return t + "-agent" }
	os.Exit(m.Run())
}

func open(t *testing.T) *db.DB {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME")) // os.UserHomeDir on Windows
	d, err := db.OpenAll(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	return d
}

func addPlatform(t *testing.T, d *db.DB, code, baseURL, extra, source string) uint64 {
	t.Helper()
	res, err := d.Platform.Write.Exec(`INSERT INTO platform (name, platform_type, base_url, api_key, extra, models, available_models,
		endpoints, enabled, created_at, updated_at, quota_script, quota_source) VALUES (?,?,?,'sk-test-key',?,'{}','[]','[]',1,1,1,'',?)`,
		code, code, baseURL, extra, source)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	router.InvalidatePlatforms(d)
	return uint64(id)
}

type hit struct{ path, auth, ua, body string }

type upstream struct {
	*httptest.Server
	mu   sync.Mutex
	hits []hit
}

// fake answers by path prefix, first match wins.
func fake(t *testing.T, routes ...[3]string) *upstream {
	u := &upstream{}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		u.mu.Lock()
		u.hits = append(u.hits, hit{r.URL.RequestURI(), r.Header.Get("authorization"), r.Header.Get("user-agent"), string(body)})
		u.mu.Unlock()
		for _, route := range routes {
			if strings.HasPrefix(r.URL.Path, route[0]) {
				status := map[string]int{"200": 200, "401": 401, "500": 500}[route[1]]
				w.WriteHeader(status)
				io.WriteString(w, route[2])
				return
			}
		}
		w.WriteHeader(404)
	}))
	t.Cleanup(u.Close)
	return u
}

func custom(script string) string {
	b, _ := json.Marshal(map[string]string{"quota_custom_script": script})
	return string(b)
}

// run evaluates one custom script through the New API command (no platform row).
func run(t *testing.T, d *db.DB, base, script string) Result {
	t.Helper()
	r, err := QueryNewAPI(d, base, "sk-test-key", custom(script), nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func message(r Result) string {
	if r.Error == nil {
		return ""
	}
	return *r.Error
}

func TestScriptResults(t *testing.T) {
	d := open(t)
	u := fake(t, [3]string{"/ok", "200", `{"left":"1.5"}`}, [3]string{"/no", "401", `{"message":"bad key"}`}, [3]string{"/text", "200", "nope"})
	r := run(t, d, u.URL, `var x = http.get(ctx.baseUrl+"/ok", {"Authorization":"Bearer "+ctx.apiKey});
		return {success:true, balance:{remaining:Number(x.left), currency:"CNY", is_valid:true},
		coding_plan:{level:"pro", tiers:[{name:"five_hour", utilization:42, limit:100}]}, newapi_user_id:"42"};`)
	if !r.Success || r.Balance == nil || r.Balance.Remaining != 1.5 || r.Balance.Total != nil || r.CodingPlan == nil ||
		*r.CodingPlan.Tiers[0].Limit != 100 || r.NewAPIUserID == nil || *r.NewAPIUserID != "42" || r.QueriedAt == 0 {
		t.Fatalf("result %+v %s", r, message(r))
	}
	if u.hits[0].auth != "Bearer sk-test-key" || u.hits[0].ua != "codex_tui-agent" {
		t.Fatalf("hit %+v", u.hits[0])
	}
	// A balance with a missing required field is dropped, not defaulted.
	if r = run(t, d, u.URL, `return {success:true, balance:{remaining:1}}`); !r.Success || r.Balance != nil {
		t.Fatalf("partial balance %+v", r)
	}
	for script, want := range map[string]string{
		`return {success:false, error:"quota exceeded"}`: "quota exceeded",
		`return {success:false}`:                         "script returned success=false",
		`return 7`:                                       "script must return an object, got: 7",
		`throw new Error("boom")`:                        "script error: Error: boom",
		`http.get(ctx.baseUrl+"/no")`:                    `script error: Error: HTTP 401: {"message":"bad key"}`,
		`http.get(ctx.baseUrl+"/text")`:                  "script error: Error: JSON parse: ",
		`http.get("://invalid")`:                         "script error: Error: builder error",
		`try { http.get(ctx.baseUrl+"/no") } catch (e) { return {success:false, error:e.message} }`: `HTTP 401: {"message":"bad key"}`,
	} {
		if got := message(run(t, d, u.URL, script)); !strings.HasPrefix(got, want) {
			t.Errorf("%s: got %q want %q", script, got, want)
		}
	}
}

// builtinScript is the first quota script of a built-in package entry, its host pointed at url.
func builtinScript(t *testing.T, pkg, code, host, url string) string {
	t.Helper()
	raw, err := os.ReadFile("../plugin/builtin/" + pkg + "/package.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Entries []struct {
			Code   string
			Preset struct {
				Scripts []struct{ Script string } `json:"quota_scripts"`
			}
		}
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, e := range m.Entries {
		if e.Code == code {
			s := e.Preset.Scripts[0].Script
			out := strings.ReplaceAll(s, host, url)
			if out == s {
				t.Fatalf("script of %s does not name %s", code, host)
			}
			return out
		}
	}
	t.Fatalf("no entry %s", code)
	return ""
}

func TestBuiltinScripts(t *testing.T) {
	d := open(t)
	u := fake(t, [3]string{"/user/balance", "200", `{"is_available":true,"balance_infos":[{"total_balance":"10.5","currency":"CNY"},{"total_balance":4.5,"currency":"CNY"}]}`},
		[3]string{"/api/monitor", "200", `{"success":true,"data":{"level":"Max","limits":[{"type":"TOKENS_LIMIT","unit":3,"percentage":42.0,"nextResetTime":1750000000123}]}}`})
	r := run(t, d, u.URL, builtinScript(t, "deepseek", "deepseek", "https://api.deepseek.com", u.URL))
	if !r.Success || r.Balance == nil || r.Balance.Remaining != 15 || r.Balance.Currency != "CNY" {
		t.Fatalf("deepseek %+v %s", r, message(r))
	}
	glm := strings.ReplaceAll(builtinScript(t, "zhipu", "glm_coding", "https://open.bigmodel.cn", u.URL), "https://api.z.ai", u.URL)
	r = run(t, d, u.URL, glm)
	if !r.Success || r.CodingPlan == nil || *r.CodingPlan.Tiers[0].ResetsAt != "2025-06-15T15:06:40.123+00:00" {
		t.Fatalf("glm %+v %s", r, message(r))
	}
}

func TestOpenCodeGoUsage(t *testing.T) {
	d := open(t)
	script := func(u *upstream) string {
		return builtinScript(t, "../../../plugins/opencode", "opencode", "https://opencode.ai", u.URL)
	}
	u := fake(t, [3]string{"/inference/go/v1/usage", "200", `{"usage":{"rolling":{"status":"ok","percent":30,"resetsAt":"2026-11-21T15:00:00.000Z"},
		"weekly":{"status":"rate-limited","percent":100,"resetsAt":"2026-11-23T00:00:00.000Z"},"monthly":{"status":"ok","percent":0,"resetsAt":"2026-12-01T00:00:00.000Z"}}}`})
	r := run(t, d, u.URL, script(u))
	if !r.Success || r.CodingPlan == nil || len(r.CodingPlan.Tiers) != 3 {
		t.Fatalf("usage %+v %s", r, message(r))
	}
	for i, want := range []Tier{{Name: "five_hour", Utilization: 30}, {Name: "weekly_limit", Utilization: 100}, {Name: "monthly", Utilization: 0}} {
		if got := r.CodingPlan.Tiers[i]; got.Name != want.Name || got.Utilization != want.Utilization || got.ResetsAt == nil {
			t.Errorf("tier %d: %+v", i, got)
		}
	}
	if u.hits[0].auth != "Bearer sk-test-key" {
		t.Errorf("auth %q", u.hits[0].auth)
	}
	u = fake(t, [3]string{"/inference/go/v1/usage", "401", `{"error":{"message":"Unauthorized"}}`})
	if r = run(t, d, u.URL, script(u)); r.Success || !strings.Contains(message(r), "HTTP 401") {
		t.Errorf("bad key %+v %s", r, message(r))
	}
	u = fake(t, [3]string{"/inference/go/v1/usage", "200", `{}`})
	if r = run(t, d, u.URL, script(u)); r.Success {
		t.Errorf("empty answer %+v", r)
	}
}

func scalar[T any](t *testing.T, h db.Handle, q string, args ...any) (v T) {
	t.Helper()
	if err := h.Read.QueryRow(q, args...).Scan(&v); err != nil {
		t.Fatal(q, err)
	}
	return v
}

func TestQueryCalibratesBalance(t *testing.T) {
	d := open(t)
	u := fake(t, [3]string{"/bal", "200", `{}`})
	if err := db.SetSetting(d, "proxy", "logging", `{"log_user_request":true,"log_upstream_request":true}`); err != nil {
		t.Fatal(err)
	}
	id := addPlatform(t, d, "custom-x", u.URL, custom(`http.get(ctx.baseUrl+"/bal?key="+ctx.apiKey, {"Authorization":"Bearer "+ctx.apiKey});
		return {success:true, balance:{remaining:3.5, currency:"cny", is_valid:true}}`), "auto")
	r, err := Query(d, u.URL, "sk-test-key", &id, nil)
	if err != nil || !r.Success {
		t.Fatal(err, message(r))
	}
	if v := scalar[float64](t, d.Platform.Handle, "SELECT est_balance_remaining FROM platform WHERE id=?", id); v != 3.5 {
		t.Fatal("balance", v)
	}
	if scalar[int64](t, d.Platform.Handle, "SELECT last_real_query_at FROM platform WHERE id=?", id) == 0 {
		t.Fatal("last_real_query_at")
	}
	if v := scalar[float64](t, d.Main.Handle, "SELECT est_balance_remaining FROM quota_snapshot WHERE platform_id=?", id); v != 3.5 {
		t.Fatal("snapshot", v)
	}
	if v := scalar[string](t, d.Main.Handle, "SELECT value FROM setting WHERE scope='balance_currency' AND key=?", id); v != `"CNY"` {
		t.Fatal("currency", v)
	}
	row := scalar[string](t, d.Log.Handle, "SELECT group_key||'|'||kind||'|'||platform_id||'|'||upstream_request_url||'|'||upstream_request_headers FROM request_log")
	if !strings.HasPrefix(row, "[quota:script]|quota|") || strings.Contains(row, "sk-test-key") || !strings.Contains(row, "REDACTED") {
		t.Fatal("log", row)
	}
}

func TestManualSourceKeepsBudget(t *testing.T) {
	d := open(t)
	id := addPlatform(t, d, "custom-x", "http://127.0.0.1:1", "{}", "manual")
	Calibrate(d, int64(id), Result{Success: true, Balance: &Balance{Remaining: 9, Currency: "USD"}})
	if v := scalar[float64](t, d.Platform.Handle, "SELECT est_balance_remaining FROM platform WHERE id=?", id); v != 0 {
		t.Fatal("manual overwritten", v)
	}
}

func TestCalibrateCodingPlanAndVerdict(t *testing.T) {
	d := open(t)
	router.NewState(d)
	u := fake(t)
	id := addPlatform(t, d, "custom-x", u.URL, "{}", "auto")
	reset := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	Calibrate(d, int64(id), Result{Success: true, QueriedAt: 77, CodingPlan: &CodingPlan{Tiers: []Tier{{Name: "five_hour", Utilization: 100, ResetsAt: &reset}}}})
	plan := scalar[string](t, d.Platform.Handle, "SELECT est_coding_plan FROM platform WHERE id=?", id)
	if !strings.Contains(plan, `"est_utilization":100`) || !strings.Contains(plan, `"unit":"tokens"`) || strings.Contains(plan, `"window_start":0`) {
		t.Fatal("plan", plan)
	}
	snaps, err := TierSnapshots(d, id)
	if err != nil || len(snaps) != 1 || snaps[0].QueriedAt != 77 || snaps[0].ResetsAt != reset {
		t.Fatal(err, snaps)
	}
	at, _ := time.Parse(time.RFC3339, reset)
	if got := router.LiveHealth()[int64(id)][0]; got != at.UnixMilli() {
		t.Fatal("cooldown", got)
	}
	// Recovery lifts it, and ends the backoff chain.
	Calibrate(d, int64(id), Result{Success: true, QueriedAt: 78, CodingPlan: &CodingPlan{Tiers: []Tier{{Name: "five_hour", Utilization: 1}}}})
	if got := router.LiveHealth()[int64(id)][0]; got != 0 {
		t.Fatal("cooldown after recovery", got)
	}
	if empty, _ := TierSnapshots(d, 999); empty == nil || len(empty) != 0 {
		t.Fatal("empty list", empty)
	}
}

func TestQueryByBaseURL(t *testing.T) {
	d := open(t)
	u := fake(t, [3]string{"/user/balance", "200", `{}`})
	q := func(base, key string) string {
		r, err := Query(d, base, key, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return message(r)
	}
	if got := q("https://x.invalid", " "); got != "API key is empty" {
		t.Fatal(got)
	}
	if got := q("https://x.invalid", "k"); got != "Unsupported base_url for quota query: https://x.invalid" {
		t.Fatal(got)
	}
	preset, _ := json.Marshal(map[string]any{"quota_url_match": []string{"127.0.0.1"}, "quota_scripts": []any{map[string]any{"id": "a",
		"script": `http.get(ctx.baseUrl+"/user/balance"); return {success:false, error:"ran"}`}}})
	if _, err := d.Main.Write.Exec("INSERT INTO platform_preset (code, preset_data) VALUES ('deepseek', ?)", string(preset)); err != nil {
		t.Fatal(err)
	}
	if got := q(u.URL, "k"); got != "ran" {
		t.Fatal(got)
	}
}

func TestDraftRequires(t *testing.T) {
	d := open(t)
	id := addPlatform(t, d, "custom-x", "http://127.0.0.1:1", custom(`return {success:false, error:JSON.parse(ctx.extra).panel_url}`), "auto")
	r, err := Query(d, "http://127.0.0.1:1", "k", &id, map[string]string{"panel_url": "drafted"})
	if err != nil || message(r) != "drafted" {
		t.Fatal(err, message(r))
	}
}

func TestMagpieNames(t *testing.T) {
	d := open(t)
	u := fake(t, [3]string{"/v1/magpie/quotas", "200", `{"data":[{"name":"a"},{"name":"b"}]}`})
	names, err := MagpieNames(d, u.URL+"/v1/", "k")
	if err != nil || strings.Join(names, ",") != "a,b" || u.hits[0].path != "/v1/magpie/quotas?kept=1" || u.hits[0].auth != "Bearer k" {
		t.Fatal(names, err, u.hits)
	}
	for base, want := range map[string]string{"": "Missing Magpie base URL"} {
		if _, err := MagpieNames(d, base, "k"); err == nil || err.Error() != want {
			t.Fatal(err)
		}
	}
	for body, want := range map[string]string{`{}`: "Magpie response has no data array", `{"data":[{"name":" "}]}`: "Magpie response contains an item without a name",
		`{"data":[{"name":"a"},{"name":"a"}]}`: "Magpie returned duplicate name: a"} {
		s := fake(t, [3]string{"/", "200", body})
		if _, err := MagpieNames(d, s.URL, "k"); err == nil || err.Error() != want {
			t.Fatal(body, err)
		}
	}
}

func TestPluginQuotaContract(t *testing.T) {
	var auth string
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("authorization")
		io.WriteString(w, "4.25")
	}))
	t.Cleanup(s.Close)
	old := plugin.HTTPClient
	plugin.HTTPClient = func(*db.DB, *string) *http.Client { return s.Client() }
	t.Cleanup(func() { plugin.HTTPClient = old })
	d := open(t)
	manifest, _ := json.Marshal(map[string]any{"id": "p-pkg", "name": "p", "version": "1.0.0", "author": "t", "description": "d",
		"engines": map[string]string{"aidog": ">=0.1.0"}, "permissions": []any{},
		"entries": []any{map[string]any{"id": "e", "kind": "platform", "version": "1.0.0", "code": "plugonly",
			"preset": map[string]any{"endpoints": map[string]any{"default": []any{map[string]any{"protocol": "openai", "base_url": "https://127.0.0.1:1/api"}}},
				"name": map[string]string{"zh-Hans": "p", "en-US": "p"}},
			"models": []any{map[string]any{"model_id": "m", "price": map[string]any{"input": 1, "output": 2}}},
			"quota": map[string]any{"script": `var v = host.call("quota_http", 0, "GET", "");
				return {success:true, queried_at:5, balance:{remaining:Number(v), currency:"USD", is_valid:true}}`,
				"endpoints": []string{s.URL + "/quota"}}}}})
	if _, err := d.Main.Write.Exec("INSERT INTO plugin_package (id, version, manifest_json, enabled) VALUES ('p-pkg','1.0.0',?,1)", string(manifest)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Main.Write.Exec("INSERT INTO plugin_entry (package_id, entry_id, kind, status, code) VALUES ('p-pkg','e','platform','active','plugonly')"); err != nil {
		t.Fatal(err)
	}
	id := addPlatform(t, d, "plugonly", "http://127.0.0.1:1", "{}", "auto")
	r, err := Query(d, "http://127.0.0.1:1", "secret", &id, nil)
	if err != nil || !r.Success || r.Balance == nil || r.Balance.Remaining != 4.25 || r.QueriedAt != 5 || auth != "Bearer secret" {
		t.Fatal(err, r, message(r), auth)
	}
	for _, ep := range []string{"http://127.0.0.1:9/q", "https://example.com/q?x=1", "https://u:p@example.com/q", "https://example.com/q#f", "https://example.com"} {
		if _, err := pluginHTTP(d, "{}", []string{ep}, 0, "GET", "", "secret", time.Second); err == nil || err.Error() != "quota endpoint denied" {
			t.Fatal(ep, err)
		}
	}
	if _, err := pluginHTTP(d, "{}", []string{s.URL + "/quota"}, 0, "GET", "", "4.25", time.Second); err == nil || err.Error() != "quota response rejected" {
		t.Fatal(err)
	}
}

func TestSettleCalibrates(t *testing.T) {
	d := open(t)
	Install()
	t.Cleanup(func() { billing.AfterSettle = func(*db.DB, int64, string, string) {} })
	u := fake(t, [3]string{"/b", "200", "{}"})
	id := addPlatform(t, d, "custom-x", u.URL, custom(`http.get(ctx.baseUrl+"/b"); return {success:true, balance:{remaining:8, currency:"USD", is_valid:true}}`), "auto")
	billing.Settle(d, billing.Settlement{Call: billing.Call{PlatformType: "custom-x", PlatformID: int64(id), Model: "m", Usage: billing.Usage{Input: 10}},
		BaseURL: u.URL, APIKey: "k"})
	deadline := time.Now().Add(5 * time.Second)
	for scalar[float64](t, d.Platform.Handle, "SELECT est_balance_remaining FROM platform WHERE id=?", id) != 8 {
		if time.Now().After(deadline) {
			t.Fatal("not calibrated after settle")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestColdStart(t *testing.T) {
	d := open(t)
	u := fake(t, [3]string{"/b", "200", "{}"})
	queried := addPlatform(t, d, "custom-x", u.URL, custom(`http.get(ctx.baseUrl+"/b"); return {success:true, balance:{remaining:2, currency:"USD", is_valid:true}}`), "auto")
	preset := `{"plan_quotas":[{"budgets":[{"unit":"count","amount":90,"window_hours":5,"window_unit":"hour"}]}]}`
	if _, err := d.Main.Write.Exec("INSERT INTO platform_preset (code, preset_data) VALUES ('bailian_coding', ?)", preset); err != nil {
		t.Fatal(err)
	}
	seeded := addPlatform(t, d, "bailian_coding", u.URL, "{}", "auto")
	ColdStart(d)
	if v := scalar[float64](t, d.Platform.Handle, "SELECT est_balance_remaining FROM platform WHERE id=?", queried); v != 2 {
		t.Fatal("not queried", v)
	}
	if v := scalar[string](t, d.Platform.Handle, "SELECT est_coding_plan FROM platform WHERE id=?", seeded); !strings.Contains(v, `"limit":90`) {
		t.Fatal("not seeded", v)
	}
	// Queried less than ten minutes ago: left alone.
	n := len(u.hits)
	ColdStart(d)
	if len(u.hits) != n {
		t.Fatal("queried again")
	}
}

func TestBackoffDelay(t *testing.T) {
	for attempt, want := range map[int]time.Duration{0: 30 * time.Second, 1: time.Minute, 5: 16 * time.Minute, 6: 30 * time.Minute, 40: 30 * time.Minute} {
		if got := backoffDelay(attempt); got != want {
			t.Fatal(attempt, got)
		}
	}
}
