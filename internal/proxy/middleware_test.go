package proxy

import (
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/db"
)

const okAnswer = `{"model":"m","choices":[{"message":{"content":"hi"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`

func reply(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		io.WriteString(w, body)
	}
}

func rule(t *testing.T, d *db.DB, name, conditions, actions string) {
	t.Helper()
	if _, err := d.Main.Write.Exec(`INSERT INTO middleware_rule (name, description, conditions, actions, applies_to, priority, enabled, is_builtin, failed, created_at, updated_at)
		VALUES (?, '', ?, ?, '{}', 1, 1, 0, 0, 0, 0)`, name, conditions, actions); err != nil {
		t.Fatal(err)
	}
}

func leafOf(target, pattern string) string {
	return `{"kind":"leaf","target":"` + target + `","match_type":"regex","pattern":"` + pattern + `"}`
}

func chat(content string) string {
	return `{"model":"m","messages":[{"role":"user","content":"` + content + `"}]}`
}

func TestRuleBlocksRequest(t *testing.T) {
	d, srv, up := fixture(t, "openai", logAll, reply(okAnswer))
	rule(t, d, "no-secret", leafOf("request_body", `\\bsecret\\b`), `[{"kind":"block"}]`)
	status, _, body := post(t, srv, "/v1/chat/completions", "g", chat("a secret"))
	row := one(t, d, "status_code, blocked_by, blocked_reason")
	if status != 403 || !strings.Contains(body, "middleware_blocked") || up.body != "" || !strings.HasSuffix(row[1], " no-secret") {
		t.Errorf("status %d body %s upstream %q row %v", status, body, up.body, row)
	}
}

func TestRuleRewritesUnicodeDigits(t *testing.T) {
	d, srv, up := fixture(t, "openai", logAll, reply(okAnswer))
	rule(t, d, "digits", leafOf("request_body", `code \\d+`), `[{"kind":"mask","params":{"replacement":"[n]"}}]`)
	post(t, srv, "/v1/chat/completions", "g", chat("code １２３ end"))
	if !strings.Contains(up.body, "[n] end") {
		t.Errorf("upstream %s", up.body)
	}
	eq(t, "trace", one(t, d, "field_trace")[0], "rewrite:middleware")
}

var placeholderRe = regexp.MustCompile(`\{\{PII_[A-Z_]+_[0-9a-f]{32}\}\}`)

func mappings(t *testing.T, d *db.DB) (n int, original string) {
	t.Helper()
	if err := d.Redaction.QueryRow("SELECT COUNT(*), COALESCE(MAX(original), '') FROM redaction_mapping").Scan(&n, &original); err != nil {
		t.Fatal(err)
	}
	return n, original
}

// tap copies each outbound body so the fake upstream can quote it back.
type tap struct {
	next http.RoundTripper
	body *string
}

func (t tap) RoundTrip(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	*t.body = string(b)
	r.Body = io.NopCloser(strings.NewReader(string(b)))
	return t.next.RoundTrip(r)
}

func TestReversibleMaskRoundTrip(t *testing.T) {
	for _, stream := range []bool{false, true} {
		var sent string
		d, srv, up := fixture(t, "openai", logAll, func(w http.ResponseWriter, r *http.Request) {
			token := placeholderRe.FindString(sent)
			if !stream {
				reply(`{"model":"m","choices":[{"message":{"content":"to `+token+`"}}]}`)(w, r)
				return
			}
			w.Header().Set("content-type", "text/event-stream")
			half := len(token) / 2
			for _, part := range []string{"to " + token[:half], token[half:]} {
				io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"content":"`+part+`"}}]}`+"\n\n")
				w.(http.Flusher).Flush()
				time.Sleep(20 * time.Millisecond)
			}
			io.WriteString(w, "data: [DONE]\n\n")
		})
		cl := srv.clientFor(nil)
		cl.Transport = tap{cl.Transport, &sent}
		body := chat("mail bob@example.com")
		if stream {
			body = strings.Replace(body, "{", `{"stream":true,`, 1)
		}
		_, _, got := post(t, srv, "/v1/chat/completions", "g", body)
		if strings.Contains(up.body, "bob@example.com") || !placeholderRe.MatchString(up.body) {
			t.Errorf("stream=%v upstream %s", stream, up.body)
		}
		if !strings.Contains(got, "bob@example.com") || placeholderRe.MatchString(got) {
			t.Errorf("stream=%v client %s", stream, got)
		}
		row := one(t, d, "request_body, user_response_body")
		if strings.Contains(row[0], "bob@example.com") || strings.Contains(row[1], "bob@example.com") {
			t.Errorf("stream=%v log %v", stream, row)
		}
		n, original := mappings(t, d)
		if n != 1 || original != "bob@example.com" {
			t.Errorf("stream=%v mappings %d %q", stream, n, original)
		}
	}
}

func TestErrorRuleClassifies(t *testing.T) {
	d, srv, _ := fixture(t, "openai", logAll, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		io.WriteString(w, `{"error":{"message":"prompt is too long"}}`)
	})
	rule(t, d, "long", leafOf("response_body", "too long"), `[{"kind":"classify","params":{"category":"prompt_limit","retryable":false,"override_status":418,"override_body":"nope"}}]`)
	status, _, body := post(t, srv, "/v1/chat/completions", "g", chat("hi"))
	if status != 418 || body != "nope" {
		t.Errorf("status %d body %s", status, body)
	}
	if got := one(t, d, "attempts")[0]; !strings.Contains(got, "error_rule") {
		t.Errorf("attempts %s", got)
	}
}

func TestOutboundRuleRewritesResponse(t *testing.T) {
	d, srv, _ := fixture(t, "openai", logAll, reply(`{"model":"m","choices":[{"message":{"content":"topsecret"}}]}`))
	rule(t, d, "out", leafOf("response_body", "topsecret"), `[{"kind":"mask"}]`)
	_, _, body := post(t, srv, "/v1/chat/completions", "g", chat("hi"))
	if !strings.Contains(body, "****") {
		t.Errorf("body %s", body)
	}
}

func TestManualBudgetExhaustedIs402(t *testing.T) {
	d, srv, up := fixture(t, "openai", logAll, reply(okAnswer))
	if _, err := d.Platform.Write.Exec(`UPDATE platform SET manual_budgets = '[{"id":"b","kind":"total","unit":"usd","amount":1,"consumed":1,"enabled":true}]'`); err != nil {
		t.Fatal(err)
	}
	status, _, body := post(t, srv, "/v1/chat/completions", "g", chat("hi"))
	if status != 402 || !strings.Contains(body, "manual_budget_exhausted") || up.body != "" {
		t.Errorf("status %d body %s upstream %q", status, body, up.body)
	}
	eq(t, "row", one(t, d, "status_code")[0], "402")
}

func TestRateLimitHeadersAreStored(t *testing.T) {
	d, srv, _ := fixture(t, "openai", logAll, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("x-ratelimit-remaining-requests", "9")
		w.Header().Set("anthropic-ratelimit-unified-5h-utilization", "0.25")
		reply(okAnswer)(w, r)
	})
	post(t, srv, "/v1/chat/completions", "g", chat("hi"))
	one(t, d, "status_code")
	var limit, plan string
	if err := d.Platform.Read.QueryRow("SELECT rate_limit, est_coding_plan FROM platform WHERE id = 1").Scan(&limit, &plan); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(limit, `"requests_remaining":9`) || !strings.Contains(plan, `"five_hour"`) {
		t.Errorf("rate %q plan %q", limit, plan)
	}
}

func TestPlatformAdapterRewritesRequest(t *testing.T) {
	d, srv, up := fixture(t, "openai", logAll, reply(okAnswer))
	if _, err := d.Platform.Write.Exec(`UPDATE platform SET platform_type = '"deepseek"'`); err != nil {
		t.Fatal(err)
	}
	post(t, srv, "/v1/chat/completions", "g", `{"model":"m","messages":[{"role":"user","content":"hi"}],"tool_choice":"required","tools":[{"type":"function","function":{"name":"x","parameters":{}}}]}`)
	if !strings.Contains(up.body, `"tool_choice":"auto"`) {
		t.Errorf("upstream %s", up.body)
	}
}

func TestDisableThinking(t *testing.T) {
	d, srv, up := fixture(t, "openai", logAll, reply(`{"model":"m","choices":[{"message":{"content":"hi","reasoning_content":"hmm"}}]}`))
	_, _, body := post(t, srv, "/v1/chat/completions", "g", `{"model":"m","disable_thinking":true,"reasoning_effort":"high","messages":[{"role":"user","content":"hi"}]}`)
	one(t, d, "status_code")
	if !strings.Contains(up.body, `"enable_thinking":false`) || strings.Contains(up.body, "reasoning_effort") || strings.Contains(body, "hmm") {
		t.Errorf("upstream %s client %s", up.body, body)
	}
}
