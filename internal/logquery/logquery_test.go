package logquery_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/logquery"
	"github.com/lazygophers/aidog/internal/mgmt"
	"github.com/lazygophers/aidog/internal/proxylog"
)

type env struct {
	t   *testing.T
	d   *db.DB
	url string
}

// The frontend types of the flat answers come out of tsgen byte for byte.
func TestGeneratedTypesMatchFiles(t *testing.T) {
	out := t.TempDir()
	if msg, err := exec.Command("go", "run", "../../tools/tsgen", "-out", out, ".").CombinedOutput(); err != nil {
		t.Fatal(err, string(msg))
	}
	files, err := os.ReadDir(out)
	if err != nil || len(files) != 22 {
		t.Fatalf("generated %d files: %v", len(files), err)
	}
	for _, f := range files {
		got, _ := os.ReadFile(out + "/" + f.Name())
		want, err := os.ReadFile("../../src/services/api/types/generated/" + f.Name())
		if err != nil || string(got) != string(want) {
			t.Errorf("%s differs (%v)\n got %q\nwant %q", f.Name(), err, got, want)
		}
	}
}

// setup opens five separate database files behind the management API.
func setup(t *testing.T) env {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("CODEX_HOME", home+"/.codex")
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(mgmt.New(d))
	t.Cleanup(front.Close)
	return env{t, d, front.URL + "/api/rpc/"}
}

func (e env) call(name, args string) (int, string) {
	e.t.Helper()
	resp, err := http.Post(e.url+name, "application/json", strings.NewReader(args))
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// ok calls a command and decodes its 200 answer into out.
func (e env) ok(name, args string, out any) string {
	e.t.Helper()
	status, body := e.call(name, args)
	if status != 200 {
		e.t.Errorf("%s = %d %s", name, status, body)
		return body
	}
	if out != nil {
		if err := json.Unmarshal([]byte(body), out); err != nil {
			e.t.Errorf("%s: %v in %s", name, err, body)
		}
	}
	return body
}

func (e env) exec(h db.Handle, q string, args ...any) {
	e.t.Helper()
	if _, err := h.Write.Exec(q, args...); err != nil {
		e.t.Fatal(err)
	}
}

// seed is one platform with an auto group, and two finished requests of that group.
func (e env) seed() {
	now := time.Now().UnixMilli()
	e.exec(e.d.Platform.Handle, `INSERT INTO platform (id, name, platform_type, extra, endpoints, created_at, updated_at)
		VALUES (1, 'p1', '"openai"', '{"quota_windows":[{"window":3600,"budget_count":10}]}', '[{"protocol":"openai","coding_plan":true}]', 1, 1)`)
	e.exec(e.d.Platform.Handle, `INSERT INTO "group" (id, name, group_key, auto_from_platform, created_at, updated_at) VALUES (1, 'g', 'gk', '1', 1, 1)`)
	big := strings.Repeat("hello ", 2000)
	for i, status := range []int{200, 429} {
		e.exec(e.d.Log.Handle, `INSERT INTO proxy_log (id, group_key, model, actual_model, status_code, duration_ms, input_tokens, output_tokens, est_cost,
			created_at, updated_at, done, request_body, response_body, session_key, client, session_id, attempts, routing)
			VALUES (?, 'gk', 'm', 'am', ?, 100, 10, 5, 0.5, ?, ?, 1, ?, ?, 's1', 'claude_code', 'sid', ?, '{"mode":"usage","entries":[]}')`,
			[]string{"a", "b"}[i], status, now+int64(i), now, db.CompressCol("request_body", big), db.CompressCol("response_body", big),
			`[{"platform_id":1,"platform_name":"p1","status_code":429,"error":"slow down","duration_ms":1,"ts":1,"ttfb_ms":40}]`)
	}
}

func TestWriterAggregatesEachFinishedRequestOnce(t *testing.T) {
	e := setup(t)
	e.seed()
	w := proxylog.New(e.d)
	s := proxylog.Settings{}
	l := proxylog.Log{ID: "w1", GroupKey: "gk", Model: "req", ActualModel: "real", InputTokens: 7, OutputTokens: 3, EstCost: 0.25, CreatedAt: time.Now().UnixMilli(), DurationMs: 9}
	w.Put(l, s)
	l.StatusCode, l.Done = 200, true
	w.Put(l, s)
	// The url is stripped with the user side off, and still keeps count_tokens out.
	w.Put(proxylog.Log{ID: "w2", GroupKey: "gk", Model: "req", StatusCode: 200, Done: true, InputTokens: 100,
		RequestURL: "/proxy/v1/messages/count_tokens", CreatedAt: l.CreatedAt}, s)
	w.Close()
	var requests, input, platform int64
	var model string
	err := e.d.Main.Read.QueryRow("SELECT COALESCE(SUM(request_count),0), COALESCE(SUM(sum_input_tokens),0), COALESCE(MAX(platform_id),0), COALESCE(MAX(model),'') FROM stats_agg_hourly").
		Scan(&requests, &input, &platform, &model)
	if err != nil || requests != 1 || input != 7 || platform != 1 || model != "real" {
		t.Errorf("aggregate = requests %d input %d platform %d model %q (%v), want 1 7 1 real", requests, input, platform, model, err)
	}
}

func TestLogQueries(t *testing.T) {
	e := setup(t)
	e.seed()
	var page struct {
		Items []struct {
			ID     string `json:"id"`
			TtfbMs int    `json:"ttfb_ms"`
		} `json:"items"`
		More bool `json:"has_more"`
	}
	e.ok("proxy_log_list_filtered", `{"filter":{},"limit":1,"offset":0}`, &page)
	if len(page.Items) != 1 || page.Items[0].ID != "b" || page.Items[0].TtfbMs != 40 || !page.More {
		t.Errorf("page = %+v", page)
	}
	if body := e.ok("proxy_log_count_by_status", `{"filter":{"status":200}}`, nil); body != `{"failed":1,"success":1,"total":2}` {
		t.Errorf("counts = %s", body)
	}
	var row map[string]any
	e.ok("proxy_log_get", `{"id":"a"}`, &row)
	if s, _ := row["request_body"].(string); len(s) != 12000 {
		t.Errorf("request_body not decompressed: %d bytes", len(s))
	}
	var last map[string]map[string]any
	e.ok("group_last_requests", `{"groupKeys":["gk","none"]}`, &last)
	if len(last) != 1 || last["gk"]["error"] != "slow down" {
		t.Errorf("last = %v", last)
	}
	var sessions []map[string]any
	e.ok("session_stats", `{}`, &sessions)
	if len(sessions) != 1 || sessions[0]["requests"] != 2.0 || !strings.HasPrefix(sessions[0]["title"].(string), "hello ") {
		t.Errorf("sessions = %v", sessions)
	}
	status, body := e.call("proxy_log_list", `{"limit":-1,"offset":0}`)
	if status != 400 || body != "\"invalid args `limit`: invalid value: integer `-1`, expected u32\"" {
		t.Errorf("bad limit = %d %s", status, body)
	}
	status, body = e.call("proxy_log_list_filtered", `{"limit":1,"offset":0}`)
	if status != 400 || body != "\"invalid args `filter`: invalid type: null, expected struct ProxyLogFilter\"" {
		t.Errorf("missing filter = %d %s", status, body)
	}
}

func TestStatisticsFromRebuiltAggregate(t *testing.T) {
	e := setup(t)
	e.seed()
	e.ok("stats_rebuild_from_logs", `{}`, nil)
	var u map[string]any
	e.ok("platform_usage_stats", `{"platformId":1}`, &u)
	for k, want := range map[string]float64{"total_requests": 2, "success_count": 1, "total_cost": 1, "recent_total": 2, "recent_failures": 1, "latency_p50_ms": 100, "today_fail_rate": 50} {
		if u[k] != want {
			t.Errorf("usage %s = %v, want %v", k, u[k], want)
		}
	}
	var batch []struct {
		StatsOverview map[string]float64 `json:"overview"`
		Buckets       []any              `json:"buckets"`
		Dims          []map[string]any   `json:"dimension_data"`
		Models        []string           `json:"available_models"`
		P50           float64            `json:"ttft_p50_ms"`
		Errors        []map[string]int   `json:"error_by_status"`
	}
	e.ok("stats_query_batch", `{"queries":[{"group_by":"platform","filter_coding_plan":true},{"granularity":"minute","group_by":"platform","series_by":"model"}]}`, &batch)
	if len(batch) != 2 {
		t.Fatalf("batch = %d", len(batch))
	}
	for i, r := range batch {
		if r.StatsOverview["total_requests"] != 2 || r.StatsOverview["total_cost"] != 1 || len(r.Buckets) != 1 || len(r.Dims) != 1 || r.Dims[0]["name"] != "p1" ||
			len(r.Models) != 1 {
			t.Errorf("query %d = %+v", i, r)
		}
	}
	// The enrichment filters on the stored platform id: an auto group's rows (0) drop out
	// of the coding plan query and stay in the other.
	if batch[0].P50 != 0 || len(batch[0].Errors) != 0 || batch[1].P50 != 40 || len(batch[1].Errors) != 1 || batch[1].Errors[0]["code"] != 429 {
		t.Errorf("enrichment = %+v", batch)
	}
	var h struct {
		Counts [][]int `json:"counts"`
	}
	e.ok("scatter_histogram", `{"query":{}}`, &h)
	if len(h.Counts) != 1 || h.Counts[0][0] != 2 {
		t.Errorf("histogram = %v", h.Counts)
	}
	var overview []map[string]any
	e.ok("quota_overview", `{}`, &overview)
	if len(overview) != 1 || overview[0]["platform_name"] != "p1" {
		t.Errorf("quota overview = %v", overview)
	}
}

func TestRetentionClearsSidesThenDeletes(t *testing.T) {
	e := setup(t)
	old := time.Now().Add(-48 * time.Hour).UnixMilli()
	e.exec(e.d.Log.Handle, "INSERT INTO proxy_log (id, request_body, response_body, created_at, updated_at) VALUES ('old', 'u', 'r', ?, ?)", old, old)
	e.exec(e.d.Log.Handle, "INSERT INTO tool_log (created_at, tool, trigger, group_name, platform, query, result_count, engines, duration_ms, success, error, result) VALUES (?, 'web_search','mcp','g','','q',0,'',1,1,'','')", old)
	var est logquery.CleanupEstimate
	var sides [2]string
	e.ok("proxy_log_settings_set", `{"settings":{"user_request_retention_days":1,"upstream_request_retention_days":0,"retention_days":3}}`, nil)
	if err := e.d.Log.Read.QueryRow("SELECT request_body, response_body FROM proxy_log WHERE id = 'old'").Scan(&sides[0], &sides[1]); err != nil || sides != [2]string{"", "r"} {
		t.Errorf("after field retention: %q %v", sides, err)
	}
	e.ok("proxy_log_cleanup_estimate", `{}`, &est)
	if est.OverdueRows != 0 || est.DbSizeBytes == 0 {
		t.Errorf("estimate = %+v", est)
	}
	e.ok("proxy_log_settings_set", `{"settings":{"retention_days":1}}`, nil)
	e.ok("tool_log_retention_set", `{"days":1}`, nil)
	for table, want := range map[string]int{"proxy_log": 0, "tool_log": 0} {
		var n int
		if err := e.d.Log.Read.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil || n != want {
			t.Errorf("%s rows = %d %v", table, n, err)
		}
	}
	status, body := e.call("daily_budget_set", `{"value":-1}`)
	if status != 500 || body != `"daily budget must be a finite number > 0, got -1"` {
		t.Errorf("budget = %d %s", status, body)
	}
}

func TestWorkbenchSwitchGatesToolAndSessionCommands(t *testing.T) {
	e := setup(t)
	e.exec(e.d.Main.Handle, "INSERT INTO setting (scope, key, value) VALUES ('global', 'workbench_enabled', 'false')")
	for _, name := range []string{"session_stats", "tool_log_retention_get"} {
		if status, body := e.call(name, "{}"); status != 500 || body != `"The built-in workbench plugin is disabled"` {
			t.Errorf("%s = %d %s", name, status, body)
		}
	}
	e.ok("proxy_log_count", "{}", nil)
}

// The logs of 0.1.0 to 0.1.4 stay in the backup; the one-time repairs at startup must keep the statistics made from them.
func TestStartupRepairsKeepUpgradedStats(t *testing.T) {
	for _, version := range []string{"v0.1.0", "v0.1.4"} {
		t.Run(version, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
			t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
			ddl, err := os.ReadFile("../../testdata/released-schemas/" + version + ".sql")
			if err != nil {
				t.Fatal(err)
			}
			d, err := db.OpenAll(home + "/.aidog")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { d.Close() })
			group := "group_name"
			if version == "v0.1.4" {
				group = "group_key"
			}
			if _, err := d.Main.Write.Exec(string(ddl) + "; INSERT INTO proxy_log (id, " + group + ", model, platform_id, status_code, input_tokens, created_at) VALUES ('a', 'g', 'm', 1, 200, 10, 1790000000000)"); err != nil {
				t.Fatal(err)
			}
			if err := d.Migrate(); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel() // the repairs only, no schedule
			logquery.Run(ctx, d)
			s, err := logquery.GroupUsage(d, "g")
			if err != nil || s.TotalRequests != 1 || s.TotalInputTokens != 10 {
				t.Errorf("group usage = %+v, %v", s, err)
			}
		})
	}
}
