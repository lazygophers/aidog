package logquery

import (
	"strings"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
)

// parityNow is the fixed clock of the parity tests.
const parityNow = int64(1_800_000_000_000)

func paritySeed(t *testing.T) *db.DB {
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
	old := nowMs
	nowMs = func() int64 { return parityNow }
	t.Cleanup(func() { nowMs = old })
	ex := func(h db.Handle, q string, args ...any) {
		t.Helper()
		if _, err := h.Write.Exec(q, args...); err != nil {
			t.Fatal(err, q)
		}
	}
	const hour = int64(3_600_000)
	p := d.Platform.Handle
	for i, v := range []struct {
		name, kind, extra, eps, status string
		del, sort, until               int64
	}{
		{"p1", `"openai"`, `{"quota_windows":[{"window":3600,"budget_count":10}],"disable_during_peak":true,"last_test":{"success":true}}`, `[{"protocol":"openai","coding_plan":true}]`, "enabled", 0, 2, 0},
		{"p2", `anthropic`, "", "[]", "auto_disabled", 0, 1, 0},
		{"p3", "openai", `{"last_test":{"success":false,"status_code":500,"duration_ms":3,"created_at":4,"error":"e","response_body":"b"}}`, "bad", "disabled", 0, 1, parityNow - 5},
		{"gone", "openai", "{}", `[{"protocol":"openai","coding_plan":true}]`, "enabled", 1000, 0, 0},
		{"p5", "openai", "{}", "[]", "enabled", 0, 1, parityNow - 5},
	} {
		ex(p, "INSERT INTO platform (id, name, platform_type, extra, endpoints, status, deleted_at, sort_order, expires_at, auto_disabled_until, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,7,?,1)",
			i+1, v.name, v.kind, v.extra, v.eps, v.status, v.del, v.sort, v.until, 10-i)
	}
	ex(p, `INSERT INTO "group" (id, name, group_key, auto_from_platform, deleted_at) VALUES (1,'g','gk','1',0), (2,'g2','gk2','1',1000000), (3,'g3','gk3','',0)`)
	ex(p, `INSERT INTO group_platform (group_id, platform_id, deleted_at) VALUES (1,1,0), (1,2,5), (3,1,?)`, parityNow)
	ex(p, `INSERT INTO platform_health_state (platform_id, breaker_state, breaker_until_ms, quota_cooldown_until_ms, quota_verdict_until_ms, auth_cooldown_until_ms, balance_cooldown_until_ms, last_connect_fail_ms, updated_at, breaker_fails) VALUES (1,'open',?,?,?,0,0,3,4,2), (5,'closed',0,0,0,?,?,0,0,0)`,
		parityNow+9000, parityNow+5000, parityNow-5000, parityNow+2000, parityNow+1000)

	big := strings.Repeat("hello \u4e16\u754c ", 700)
	l := d.Log.Handle
	statuses := []int{200, 299, 300, 429, 500, 0, 199, 200}
	clients := []string{"claude_code", "codex", "", "claude_code"}
	for i := range 48 {
		id := "r" + string(rune('A'+i))
		var body, resp any = "", "plain response " + id
		if i%3 == 0 {
			body, resp = db.CompressCol("request_body", big+id), db.CompressCol("response_body", big+id)
		} else if i%3 == 1 {
			body = "short " + id
		}
		attempts := []string{"[]", "bad", `[{"platform_id":1,"status_code":429,"error":"slow","ttfb_ms":40}]`, `[{"ttfb_ms":15},{"ttfb_ms":90,"error":""}]`, `[{"status_code":200}]`}[i%5]
		platform := []int{1, 0, 3, 1, 0, 4}[i%6]
		group := []string{"gk", "gk", "gk3", "", "gk2"}[i%5]
		created := parityNow - int64(i/2)*hour - int64(i%2)*60_000
		if i > 40 {
			created = parityNow - int64(i)*24*hour
		}
		deleted := int64(0)
		if i%11 == 10 {
			deleted = parityNow - int64(i%2)*10*24*hour - 1
		}
		fee := ""
		if i%4 == 1 {
			fee = "estimated"
		}
		ex(l, `INSERT INTO proxy_log (id, group_key, model, actual_model, source_protocol, target_protocol, platform_id, request_headers, request_body, upstream_request_body,
			response_body, user_response_body, request_url, status_code, duration_ms, input_tokens, output_tokens, cache_tokens, cache_write_tokens, cache_write_1h_tokens, est_cost, is_stream, attempts, retry_count,
			blocked_by, blocked_reason, created_at, updated_at, deleted_at, done, field_trace, body_omitted, routing, client, user_agent, session_key, session_id, request_class, agent_type, prompt_id, fee_state)
			VALUES (?,?,?,?,?,'openai',?,'{}',?,?,?,'u',?,?,?,?,?,?,1,2,?,?,?,?,?,?,?,?,?,?,'ft',?,?,?,'ua',?,?,?,'at',?,?)`,
			id, group, []string{"m", "n", ""}[i%3], []string{"am", "", "bm", ""}[i%4], []string{"anthropic", "openai", "test"}[i%3], platform, body, body, resp,
			[]string{"/v1/messages", "/proxy/v1/messages/count_tokens", "/x_y%z"}[i%7%3], statuses[i%8], (i%5)*25, i, i*2, i%3, float64(i%4)*0.25, i%2, attempts, i%3,
			[]string{"", "router"}[i%2], []string{"", "observe", "peak"}[i%3], created, created+1, deleted, i%2, i%5%2,
			[]string{"", `{"mode":"usage","entries":[]}`, "junk"}[i%3], clients[i%4], []string{"s1", "s2", "", "s3"}[i%4], []string{"sid1", "", "sid2"}[i%3], []string{"", "main"}[i%2], "pr"+[]string{"1", "2"}[i%2], fee)
	}
	for i := range 12 {
		var body any = []string{`{"error":{"message":"boom"}}`, "", strings.Repeat("x", 3000), `{"message":1}`}[i%4]
		if i == 9 {
			body = db.CompressCol("response_body", big)
		}
		ex(l, `INSERT INTO request_log (id, kind, group_key, platform_id, target_protocol, status_code, upstream_status_code, duration_ms, user_agent, request_url, request_headers, request_body, response_body, created_at)
			VALUES (?,?,?,?,'openai',?,7,?,'ua','/u','h','rb',?,?)`, "q"+string(rune('A'+i)), []string{"test", "quota", "hello"}[i%3], "gk", []int{1, 2, 5}[i%3+0], []int{200, 500, 302}[i%3], i, body, parityNow-int64(i/2)*24*hour)
	}
	for i := range 10 {
		ex(l, `INSERT INTO tool_log (created_at, tool, trigger, group_name, platform, query, result_count, engines, duration_ms, success, error, result) VALUES (?,?,?,?,'p','q',?,'[]',1,?,'e','res')`,
			parityNow-int64(i/2)*9*hour-int64(i/8)*40*24*hour, []string{"web_search", "web_fetch"}[i%2], []string{"mcp", "gateway"}[i%3%2], []string{"g", ""}[i%4%2], i, i%3%2)
	}
	ex(l, "INSERT INTO api_call_log (created_at, command) VALUES (?, 'old'), (?, 'new')", parityNow-8*24*hour, parityNow)
	ex(l, "INSERT INTO notification (notif_type, created_at) VALUES ('old', ?), ('new', ?)", parityNow-8*24*hour, parityNow)

	m := d.Main.Handle
	for i := range 60 {
		at := parityNow - int64(i/2)*5*hour
		if i > 50 {
			at = parityNow - int64(i)*24*hour
		}
		ex(m, `INSERT INTO stats_agg_hourly (time_hour, model, group_key, platform_id, client, req_model, request_class, request_count, success_count, error_count, sum_input_tokens, sum_output_tokens, sum_cache_tokens, sum_est_cost, sum_duration_ms, created_at, updated_at, deleted_at)
			VALUES (?,?,?,?,?,?,?,?,?,1,?,?,?,?,?,?,1,?)`, db.HourKey(at), []string{"am", "bm", "", "m"}[i%4], []string{"gk", "gk3", "", "gk2"}[i%5%4], []int{1, 0, 3}[i%3], []string{"claude_code", "codex", ""}[i%7%3],
			"rq"+string(rune('a'+i%26))+string(rune('a'+i/26)), []string{"", "main"}[i%2], 1+i%6, i%3, i*3, i, i%5, float64(i%4)*0.5, i*11, at, int64(i%13/12))
	}
	// Legacy rows of buckets proxy_log covers, and one it does not: Rebuild drops them.
	ex(m, `INSERT INTO stats_agg_hourly (time_hour, model, group_key, platform_id, request_count, created_at) VALUES (?, 'am', 'gk', 1, 99, ?), ('2000-01-01 00:00:00', 'z', 'z', 9, 1, ?)`, db.HourKey(parityNow), parityNow, parityNow)
	for i := range 8 {
		ex(m, "INSERT INTO quota_snapshot (platform_id, est_balance_remaining, created_at) VALUES (?,?,?)", i%3, float64(i), parityNow-int64(i)*13*24*hour)
		ex(m, "INSERT INTO quota_tier_snapshot (platform_id, tier_name, unit, queried_at) VALUES (?,?,'u',?)", i, "t", parityNow-int64(i)*13*24*hour)
	}
	ex(m, "INSERT INTO session_name_cache (client, session_id, value, updated_at) VALUES ('codex','sid2','{\"name\":\"cached name\"}',?), ('claude_code','zzz','{}',1)", parityNow/1000)
	ex(m, "INSERT INTO setting (scope, key, value, deleted_at) VALUES ('x','a','1',5), ('x','b','1',?)", parityNow)

	u := d.ClientUsage.Handle
	ex(u, "INSERT INTO client_call (client_code, session_id, source_file_id, call_time_ms, model, file_pos) VALUES ('codex','keep','f',?,'m',0), ('codex','old','f',1,'m',1)", parityNow)
	ex(u, "INSERT INTO client_session (client_code, session_id, title, workdir, first_call_ms, last_call_ms) VALUES ('codex','keep','','',1,1), ('codex','old','','',1,1)")
	ex(u, "INSERT INTO client_session_hidden (client_code, session_id, hidden_at) VALUES ('codex','keep',1), ('codex','old',1), ('codex','recent',?)", parityNow)
	return d
}
