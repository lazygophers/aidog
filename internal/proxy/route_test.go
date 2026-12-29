package proxy

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/db"
)

type plat struct {
	name, models, extra string
	level               int
}

// cluster: group "g" bound to the given openai platforms, all on one fake upstream that
// tells them apart by api key (= platform name). calls records "name:model".
type cluster struct {
	d     *db.DB
	srv   *Server
	mu    sync.Mutex
	calls []string
	// answer returns status and body for a call; 0 means a normal 200.
	answer func(name, model string) (int, string)
}

func newCluster(t *testing.T, mode string, maxRetries int, platforms ...plat) *cluster {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	c := &cluster{d: d}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var in struct{ Model string }
		_ = json.Unmarshal(b, &in)
		name := strings.TrimPrefix(r.Header.Get("authorization"), "Bearer ")
		c.mu.Lock()
		c.calls = append(c.calls, name+":"+in.Model)
		answer := c.answer
		c.mu.Unlock()
		status, body := 0, ""
		if answer != nil {
			status, body = answer(name, in.Model)
		}
		if status == 0 {
			status, body = 200, `{"choices":[{"message":{"content":"hi"}}],"usage":{"prompt_tokens":5,"completion_tokens":5}}`
		}
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(up.Close)
	exec := func(q string, args ...any) {
		if _, err := d.Platform.Write.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO "group" (id, name, group_key, routing_mode, source_protocol, model_mappings, max_retries, created_at, updated_at) VALUES (1, 'g', 'g', ?, 'openai', '[]', ?, 0, 0)`,
		`"`+mode+`"`, maxRetries)
	for i, p := range platforms {
		key, err := d.EncryptField(p.name)
		if err != nil {
			t.Fatal(err)
		}
		if p.models == "" {
			p.models = "{}"
		}
		if p.level == 0 {
			p.level = 5
		}
		base := up.URL + "/v1"
		exec(`INSERT INTO platform (id, name, platform_type, base_url, api_key, endpoints, models, extra) VALUES (?, ?, 'openai', ?, ?, ?, ?, ?)`,
			i+1, p.name, base, key, `[{"protocol":"openai","base_url":"`+base+`","client_type":"default"}]`, p.models, p.extra)
		exec(`INSERT INTO group_platform (group_id, platform_id, priority, level_priority) VALUES (1, ?, ?, ?)`, i+1, i+1, p.level)
	}
	c.srv = New(d)
	t.Cleanup(c.srv.Close)
	return c
}

// send posts one chat request and returns the answer and its terminal log row.
func (c *cluster) send(t *testing.T) (int, http.Header, map[string]string) {
	t.Helper()
	c.mu.Lock()
	c.calls = nil
	c.mu.Unlock()
	if _, err := c.d.Log.Write.Exec("DELETE FROM proxy_log"); err != nil {
		t.Fatal(err)
	}
	status, h, _ := post(t, c.srv, "/v1/chat/completions", "g", `{"model":"m","messages":[{"role":"user","content":"hi"}]}`)
	cols := "attempts, routing, blocked_by, blocked_reason, retry_count, status_code, actual_model"
	v := one(t, c.d, cols)
	row := map[string]string{}
	for i, n := range strings.Split(cols, ", ") {
		row[n] = v[i]
	}
	return status, h, row
}

func (c *cluster) got() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.calls, " ")
}

func itoa(n int) string { return strconv.Itoa(n) }

func has(t *testing.T, what, got string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(got, p) {
			t.Errorf("%s = %s, missing %s", what, got, p)
		}
	}
}

func only(name string, status int, body string) func(string, string) (int, string) {
	return func(n, _ string) (int, string) {
		if n == name {
			return status, body
		}
		return 0, ""
	}
}

func TestRouteOrdersByLevelAndRecordsRouting(t *testing.T) {
	c := newCluster(t, "failover", 3, plat{name: "low", level: 1}, plat{name: "high", level: 9})
	_, _, row := c.send(t)
	eq(t, "calls", c.got(), "high:m")
	has(t, "routing", row["routing"], `"mode":"failover"`, `"platform":"high"`, `"reason":"selected"`, `"max_retries":3`)
}

func TestRouteResolvesModelSlot(t *testing.T) {
	c := newCluster(t, "failover", 3, plat{name: "a", models: `{"default":["x1","x2"]}`}, plat{name: "b"})
	_, _, row := c.send(t)
	eq(t, "calls", c.got(), "a:x1")
	// The upstream named no model, so the requested one is logged.
	eq(t, "actual_model", row["actual_model"], "m")
	has(t, "routing", row["routing"], `"model_chain":["x1","x2"]`, `"model_via":["slot-default"]`)
}

func TestModelFailureSwitchesModelWithoutBlame(t *testing.T) {
	c := newCluster(t, "failover", 3, plat{name: "a", models: `{"default":["x1","x2"]}`}, plat{name: "b"})
	c.answer = func(n, m string) (int, string) {
		if m == "x1" {
			return 404, `{"error":{"code":"model_not_found","message":"model not found"}}`
		}
		return 0, ""
	}
	status, _, row := c.send(t)
	eq(t, "status", itoa(status), "200")
	eq(t, "calls", c.got(), "a:x1 a:x2")
	has(t, "attempts", row["attempts"], `"error_class":"model"`, `"exclusion":"pair"`)
	if strings.Contains(row["attempts"], "effects") {
		t.Errorf("model failure touched platform health: %s", row["attempts"])
	}
}

func TestServiceFailureSwitchesPlatformAndTripsBreaker(t *testing.T) {
	c := newCluster(t, "health_aware", 3, plat{name: "a", level: 9}, plat{name: "b"})
	c.answer = only("a", 401, `{"error":{"message":"bad key"}}`)
	status, _, row := c.send(t)
	eq(t, "status", itoa(status), "200")
	eq(t, "calls", c.got(), "a:m b:m")
	eq(t, "retry_count", row["retry_count"], "1")
	has(t, "attempts", row["attempts"], `"error_class":"service"`, `"exclusion":"platform"`, `"effects":["breaker_count","penalty_client"]`)
	_, _, row = c.send(t)
	eq(t, "calls while broken", c.got(), "b:m")
	has(t, "routing", row["routing"], `"reason":"breaker"`)
	time.Sleep(1100 * time.Millisecond) // first backoff is one second
	c.answer = nil
	_, _, row = c.send(t)
	// Recovered from the breaker, a is admitted again but stays demoted by its penalty.
	eq(t, "calls after recovery", c.got(), "b:m")
	has(t, "routing", row["routing"], `"tags":["demoted"]`)
	if strings.Contains(row["routing"], `"reason":"breaker"`) {
		t.Errorf("still broken: %s", row["routing"])
	}
}

func TestExhaustedAttempts(t *testing.T) {
	c := newCluster(t, "failover", 3, plat{name: "a", level: 9}, plat{name: "b"})
	c.answer = func(string, string) (int, string) { return 500, `{"error":{"message":"boom"}}` }
	status, _, row := c.send(t)
	eq(t, "status", itoa(status), "500")
	eq(t, "calls", c.got(), "a:m b:m a:m")
	has(t, "routing", row["routing"], `"round_starts":[2]`)
	has(t, "attempts", row["attempts"], `"effects":["penalty_server","cooldown_rate_limit"]`)
}

func TestRateLimitReturns429(t *testing.T) {
	c := newCluster(t, "failover", 3, plat{name: "a", extra: `{"rate_limits":{"rpm":1}}`})
	c.send(t)
	status, h, row := c.send(t)
	eq(t, "status", itoa(status), "429")
	eq(t, "calls", c.got(), "")
	eq(t, "blocked", row["blocked_by"]+"/"+row["blocked_reason"], "router/rate_limit")
	if h.Get("retry-after") == "" {
		t.Error("no retry-after")
	}
}

func TestQuotaWindowReturns429(t *testing.T) {
	c := newCluster(t, "failover", 3, plat{name: "a", extra: `{"quota_windows":[{"window":60,"budget_count":1}]}`})
	// A stopped clock: the window opens and is refused at the same millisecond.
	now := time.Now().Unix() * 1000
	c.srv.routes.Now = func() int64 { return now }
	c.send(t)
	status, h, row := c.send(t)
	eq(t, "status", itoa(status), "429")
	eq(t, "blocked_reason", row["blocked_reason"], "quota_window_exhausted")
	eq(t, "retry-after", h.Get("retry-after"), "60")
}

func TestPeakDisabledReturns503(t *testing.T) {
	c := newCluster(t, "failover", 3, plat{name: "a", extra: `{"disable_during_peak":true,"peak":[{"start_hour":0,"end_hour":24,"multiplier":2}]}`})
	status, _, row := c.send(t)
	eq(t, "status", itoa(status), "503")
	eq(t, "calls", c.got(), "")
	eq(t, "blocked", row["blocked_by"]+"/"+row["blocked_reason"], "router/peak")
	eq(t, "response", row["status_code"], "503")
}

func TestAutoModeReviewUsesHaikuSlot(t *testing.T) {
	c := newCluster(t, "failover", 3, plat{name: "a", models: `{"default":"big","haiku":"small"}`})
	front := httptest.NewServer(c.srv)
	defer front.Close()
	req, _ := http.NewRequest("POST", front.URL+"/v1/chat/completions", strings.NewReader(`{"model":"m","system":"You are a security monitor for autonomous AI coding agents.","messages":[]}`))
	req.Header.Set("authorization", "Bearer g")
	req.Header.Set("x-claude-code-request-class", "auxiliary")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	eq(t, "calls", c.got(), "a:small")
}
