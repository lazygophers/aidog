package main

// -middleware: rules (built-in recognisers, user rules, reversible masks, error rules, budgets),
// platform adapters, limits and DSML. Rules are written into side A's database before the HOME
// is copied for side B.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

// Built-in recognisers: at least one hit and one miss each.
var recognisers = []struct{ name, hit, miss string }{
	{"email", "mail 张三 bob.li@example.com 或 amy@corp.cn", "bob@localhost @example"},
	{"ipmac", "host 192.168.1.10 mac 3C:22:FB:0A:1B:2C ip 中10.0.0.1", "version 999.999.999.999 中10.0.0.1中"},
	{"card", "card 4111 1111 1111 1111 done", "order 1234567812345678"},
	{"iban", "pay GB82WEST12345698765432 now", "pay GB82WEST12345698765433 now"},
	{"cnid", "id 110105200002020021 here", "id 110105200002020020 here"},
	{"ssn", "ssn 078-05-1120", "ssn 000-12-3456"},
	{"phone", "call 13812345678 或 +8613912345678", "call 12345"},
	{"privkey", "-----BEGIN RSA PRIVATE KEY-----\nabcDEF中\n-----END RSA PRIVATE KEY-----", "BEGIN RSA PRIVATE KEY only"},
	{"secret", "key sk-abcdefghijklmnopqrstuvwx 和 ghp_abcdefghijklmnopqrstuvwx", "密钥sk-abcdefghijklmnopqrstuvwx sk-short"},
	{"dburi", "mysql://root:p4ssw0rd@localhost:3306/db", "postgres://localhost:5432/db"},
	{"kv", "password=SuperSecret1 api_key: 'ak_live_abcdef12'", "password=abc timeout=30000"}, // gitleaks:allow
	{"bearer", "Authorization: Bearer abcdefghij1234567890XY", "Bearer short"},
	{"cloud", "aws_secret_key = abcdEFGH1234abcdEFGH1234abcdEFGH1234abcd", "AKIA123 aws key none"}, // gitleaks:allow
}

var errorRules = []struct{ name, message string }{
	{"content", "blocked by content_filter"}, {"context", "prompt is too long"}, {"pdf", "too many pages"},
	{"thinking", "thinking is not supported"}, {"param", "unknown parameter"}, {"malformed", "malformed"},
	{"cache", "prompt cache limit"}, {"miss", "teapot exploded"}, {"custom", "custom-fail 中文"},
}

var userInputs = []string{
	"订单１２３４ 订单٥٦ end", "李雷@@韩梅梅 bob@@amy", "a　b a b a\tb", "é éa aé ééé e\u0301 中é",
	"前缀🙂秘密后缀 🙂秘密", "bcdfghjk aeiou xyzzyx", "inject-me please", "bodyset-me please", "header-me please",
	"block-me 中文", "observe-me and inject-me", "warn-me", "mixed 订单7 block-me",
}

var adapterTypes = []string{"deepseek", "longcat", "glm", "glm_coding", "minimax", "qianfan", "kimi", "kimi_coding", "bailian", "doubao",
	"siliconflow", "stepfun", "tencent_tokenhub", "tencent_coding", "xiaomi_mimo", "xiaomi_mimo_coding", "sensenova_en", "sensenova", "compshare", "cline", "openrouter", "atlascloud", "litellm"}

func middlewareRequests() []harness.Request {
	var out []harness.Request
	add := func(name, group, path string, body map[string]any) {
		h := map[string]string{"authorization": "Bearer m-" + group, "user-agent": "bbox/1.0", "accept-encoding": "gzip"}
		if path == "/v1/messages" {
			h["anthropic-version"] = "2023-06-01"
		}
		out = append(out, harness.Request{Name: name, Method: "POST", Path: path, Headers: h, Body: body})
	}
	chat := func(model, text string, stream bool) map[string]any {
		return map[string]any{"model": model, "stream": stream, "max_tokens": 64, "messages": []any{map[string]any{"role": "user", "content": text}}}
	}
	const oai, ant = "/v1/chat/completions", "/v1/messages"
	for _, r := range recognisers {
		add(r.name+"-hit", "oai", oai, chat("mock-gpt", r.hit, false))
		add(r.name+"-miss", "oai", oai, chat("mock-gpt", r.miss, false))
		add(r.name+"-hit-stream", "ant", ant, chat("mock-claude", r.hit, true))
	}
	// Reversible masks across system, tool arguments and history, and the converted path.
	history := map[string]any{"model": "mock-claude", "max_tokens": 64, "system": "owner bob@example.com", "metadata": map[string]any{"user_id": "u_session_abc bob@example.com"},
		"messages": []any{
			map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "text", "text": "ok"},
				map[string]any{"type": "tool_use", "id": "t1", "name": "f", "input": map[string]any{"z": "sk-abcdefghijklmnopqrstuvwx", "a": map[string]any{"y": 1, "b": "amy@corp.cn"}}}}},
			map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": "bob@example.com"}}}}}
	add("reversible-history", "ant", ant, history)
	add("reversible-history-converted", "a2o", ant, history)
	add("reversible-stream-converted", "a2o", ant, chat("mock-gpt", "reach bob@example.com and amy@corp.cn", true))
	add("reversible-responses", "oai", "/v1/responses", map[string]any{"model": "mock-gpt", "input": "mail bob@example.com"})
	for i, text := range userInputs {
		add(fmt.Sprintf("user-%d", i), "user", oai, chat("mock-gpt", text, false))
		add(fmt.Sprintf("user-%d-converted", i), "user", ant, chat("mock-gpt", text, false))
	}
	for i, stream := range []bool{false, true} {
		add(fmt.Sprintf("response-mask-%d", i), "user", oai, chat("mock-gpt", "#secretback", stream))
		add(fmt.Sprintf("response-mask-converted-%d", i), "user", ant, chat("mock-gpt", "#secretback", stream))
	}
	for _, e := range errorRules {
		add("error-"+e.name, "err-"+e.name, oai, chat("mock-gpt", "#err:"+e.message+"#", false))
	}
	add("middleware-budget", "mb", oai, chat("mock-gpt", "hi", false))
	add("manual-budget-402", "b402", oai, chat("mock-gpt", "hi", false))
	add("rate-headers", "oai", oai, chat("mock-gpt", "#headers", false))
	add("rate-headers-stream", "ant", ant, chat("mock-claude", "#headers", true))
	// Adapters: thinking off, forced tool choice, history, server tools.
	tools := []any{map[string]any{"type": "function", "function": map[string]any{"name": "x", "parameters": map[string]any{"type": "object"}}},
		map[string]any{"type": "function", "function": map[string]any{"name": "Bash", "parameters": map[string]any{"type": "object"}}}}
	past := []any{map[string]any{"role": "user", "content": "go"},
		map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "thinking", "thinking": "earlier reasoning", "signature": "sig"},
			map[string]any{"type": "tool_use", "id": "t1", "name": "x", "input": map[string]any{"z": 1, "a": 2}}}},
		map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": "done"}}}}
	for _, t := range adapterTypes {
		add(t+"-disable", "ad-"+t, oai, map[string]any{"model": "kimi-k2.6", "disable_thinking": true, "temperature": 0.5, "reasoning_effort": "high", "max_completion_tokens": 32,
			"metadata": map[string]any{"session_id": "s1"}, "user": "u1", "tool_choice": "required", "tools": tools, "messages": []any{map[string]any{"role": "user", "content": "hi"}}})
		add(t+"-thinking-on", "ad-"+t, oai, map[string]any{"model": "kimi-k2.6", "user": "u1", "tool_choice": "required", "tools": tools, "messages": []any{map[string]any{"role": "user", "content": "#think"}}})
		add(t+"-history", "ad-"+t, ant, map[string]any{"model": "kimi-k2.6", "max_tokens": 64, "messages": past, "metadata": map[string]any{"session_id": "s1"}, "user": "u1",
			"thinking": map[string]any{"type": "enabled", "budget_tokens": 2048}, "output_config": map[string]any{"effort": "high"},
			"tools": []any{map[string]any{"name": "x", "input_schema": map[string]any{"type": "object"}}}})
		add(t+"-reasoning-field", "ad-"+t, ant, map[string]any{"model": "kimi-k2.6", "max_tokens": 64, "user": "u1", "messages": []any{map[string]any{"role": "user", "content": "#reasoningfield"}}})
		add(t+"-reasoning-field-stream", "ad-"+t, ant, map[string]any{"model": "kimi-k2.6", "stream": true, "max_tokens": 64, "user": "u1", "messages": []any{map[string]any{"role": "user", "content": "#reasoningfield"}}})
	}
	// disable_thinking answer filtering, every client protocol, both directions.
	for _, marker := range []string{"#think", "#onlythink"} {
		for _, stream := range []bool{false, true} {
			n := fmt.Sprintf("%s-%v", marker[1:], stream)
			with := func(m map[string]any) map[string]any { m["disable_thinking"] = true; return m }
			add("oai-"+n, "oai", oai, with(chat("mock-gpt", marker, stream)))
			add("ant-"+n, "ant", ant, with(chat("mock-claude", marker, stream)))
			add("a2o-"+n, "a2o", ant, with(chat("mock-gpt", marker, stream)))
			add("o2a-"+n, "o2a", oai, with(chat("mock-claude", marker, stream)))
			add("resp-"+n, "a2o", "/v1/responses", map[string]any{"model": "mock-gpt", "disable_thinking": true, "stream": stream, "input": marker})
		}
	}
	for _, stream := range []bool{false, true} {
		add(fmt.Sprintf("dsml-%v", stream), "ant", ant, chat("mock-claude", "#dsml", stream))
		add(fmt.Sprintf("dsml-converted-%v", stream), "a2o", ant, chat("mock-gpt", "#dsml", stream))
	}
	big := func(model string) map[string]any {
		return map[string]any{"model": model, "max_tokens": 5000, "reasoning_effort": "high", "thinking": map[string]any{"type": "disabled"},
			"messages": []any{map[string]any{"role": "user", "content": "hi"}}}
	}
	for _, m := range []string{"bm-cap", "bm-forced", "bm-effort", "bm-borrowed"} {
		add(m+"-passthrough", "oai", oai, big(m))
		add(m+"-converted", "a2o", ant, big(m))
		add(m+"-anthropic", "ant", ant, big(m))
	}
	return out
}

var placeholderText = regexp.MustCompile(`\{\{PII_[A-Z_]+_[0-9a-f]+\}\}`)

var errMarker = regexp.MustCompile(`#err:([^#]*)#`)

// middlewareReply answers by the marker found in the request.
func middlewareReply(w http.ResponseWriter, r *http.Request, body []byte) {
	text := string(body)
	var in struct {
		Model  string
		Stream bool
	}
	_ = json.Unmarshal(body, &in)
	anthropic := strings.HasSuffix(r.URL.Path, "/messages")
	if m := errMarker.FindStringSubmatch(text); m != nil {
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(400)
		fmt.Fprintf(w, `{"error":{"type":"api_error","message":%s}}`, quote(m[1]))
		return
	}
	if strings.Contains(text, "#headers") {
		h := w.Header()
		h.Set("anthropic-ratelimit-requests-remaining", "7")
		h.Set("anthropic-ratelimit-requests-limit", "50")
		h.Set("anthropic-ratelimit-tokens-reset", "2027-01-02T03:04:05Z")
		h.Set("anthropic-ratelimit-unified-5h-utilization", "0.25")
		h.Set("anthropic-ratelimit-unified-5h-reset", "1900000000")
		h.Set("anthropic-ratelimit-unified-7d-utilization", "1.5")
	}
	tokens := placeholderText.FindAllString(text, -1)
	answer := "hi"
	if len(tokens) > 0 {
		answer = "echo " + strings.Join(tokens, " and ") + " \"q\""
	}
	thinking, only := "", strings.Contains(text, "#onlythink")
	switch {
	case strings.Contains(text, "#secretback"):
		answer = "the topsecret42 value 中文 topsecret"
	case only:
		answer, thinking = "", "pondering"
	case strings.Contains(text, "#think"):
		thinking = "pondering"
	case strings.Contains(text, "#dsml"):
		answer = "before <｜DSML｜tool_calls>\n<｜DSML｜invoke name=\"f\">\n<｜DSML｜parameter name=\"z\" string=\"true\">中</｜DSML｜parameter>\n<｜DSML｜parameter name=\"a\" string=\"false\">{\"y\":1,\"b\":2}</｜DSML｜parameter>\n</｜DSML｜invoke>\n</｜DSML｜tool_calls> after <x>"
	}
	field := "reasoning_content"
	if strings.Contains(text, "#reasoningfield") {
		field, thinking = "reasoning", "pondering"
	}
	// Three pieces, cutting through any placeholder or markup.
	var parts []string
	if n := len(answer); n > 0 {
		a, b := n/3, 2*n/3
		for a < n && answer[a]&0xC0 == 0x80 {
			a++
		}
		for b < n && answer[b]&0xC0 == 0x80 {
			b++
		}
		parts = []string{answer[:a], answer[a:b], answer[b:]}
	}
	model := quote(in.Model)
	if !in.Stream {
		w.Header().Set("content-type", "application/json")
		if anthropic {
			var blocks []string
			if thinking != "" {
				blocks = append(blocks, `{"type":"thinking","thinking":`+quote(thinking)+`,"signature":"sig"}`)
			}
			if answer != "" {
				blocks = append(blocks, `{"type":"text","text":`+quote(answer)+`}`)
			}
			fmt.Fprintf(w, `{"id":"msg_1","type":"message","role":"assistant","model":%s,"content":[%s],"stop_reason":"end_turn","usage":{"input_tokens":11,"output_tokens":7}}`, model, strings.Join(blocks, ","))
			return
		}
		extra := ""
		if thinking != "" {
			extra = `,"` + field + `":` + quote(thinking)
		}
		fmt.Fprintf(w, `{"id":"c1","object":"chat.completion","model":%s,"choices":[{"index":0,"message":{"role":"assistant","content":%s%s},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}}`, model, quote(answer), extra)
		return
	}
	w.Header().Set("content-type", "text/event-stream")
	var events []string
	if anthropic {
		ev := func(kind, data string) { events = append(events, "event: "+kind+"\ndata: "+data) }
		ev("message_start", `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":`+model+`,"content":[],"usage":{"input_tokens":11,"output_tokens":1}}}`)
		i := 0
		block := func(start, kind, key string, pieces []string) {
			ev("content_block_start", fmt.Sprintf(`{"type":"content_block_start","index":%d,"content_block":%s}`, i, start))
			for _, p := range pieces {
				ev("content_block_delta", fmt.Sprintf(`{"type":"content_block_delta","index":%d,"delta":{"type":"%s","%s":%s}}`, i, kind, key, quote(p)))
			}
			ev("content_block_stop", fmt.Sprintf(`{"type":"content_block_stop","index":%d}`, i))
			i++
		}
		if thinking != "" {
			block(`{"type":"thinking","thinking":""}`, "thinking_delta", "thinking", []string{thinking})
		}
		if parts != nil {
			block(`{"type":"text","text":""}`, "text_delta", "text", parts)
		}
		ev("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7}}`)
		ev("message_stop", `{"type":"message_stop"}`)
	} else {
		chunk := func(delta, finish string) {
			events = append(events, fmt.Sprintf(`data: {"id":"c1","object":"chat.completion.chunk","model":%s,"choices":[{"index":0,"delta":%s,"finish_reason":%s}]}`, model, delta, finish))
		}
		if thinking != "" {
			chunk(`{"role":"assistant","`+field+`":`+quote(thinking)+`}`, "null")
		}
		for _, p := range parts {
			chunk(`{"content":`+quote(p)+`}`, "null")
		}
		chunk("{}", `"stop"`)
		events = append(events, "data: [DONE]")
	}
	for _, e := range events {
		io.WriteString(w, e+"\n\n")
		w.(http.Flusher).Flush()
		time.Sleep(15 * time.Millisecond)
	}
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func middlewareSeed(base, up string, logUser, logUpstream bool) error {
	call := func(cmd string, args any) (map[string]any, error) {
		v, err := harness.MustRPC(base, cmd, args)
		m, _ := v.(map[string]any)
		return m, err
	}
	if _, err := call("proxy_log_settings_set", map[string]any{"settings": map[string]any{"enabled": true, "log_user_request": logUser, "log_upstream_request": logUpstream}}); err != nil {
		return err
	}
	group := func(name, source, typ, proto string, coding bool) error {
		url := up
		if proto == "openai" {
			url += "/v1"
		}
		pl, err := call("platform_create", map[string]any{"input": map[string]any{"name": "p-" + name, "platform_type": typ,
			"base_url": url, "api_key": "sk-bb-" + name, "auto_group": false, "quota_source": "manual",
			"endpoints": []any{map[string]any{"protocol": proto, "base_url": url, "client_type": "default", "coding_plan": coding}}}})
		if err != nil {
			return err
		}
		g, err := call("group_create", map[string]any{"input": map[string]any{"name": "m-" + name, "group_key": "m-" + name,
			"routing_mode": "failover", "source_protocol": source, "model_mappings": []any{}}})
		if err != nil {
			return err
		}
		_, err = harness.MustRPC(base, "group_set_platforms", map[string]any{"input": map[string]any{"group_id": g["id"],
			"platforms": []any{map[string]any{"platform_id": pl["id"], "priority": 1, "weight": 1}}}})
		return err
	}
	groups := [][4]string{{"oai", "openai", "openai", "openai"}, {"ant", "anthropic", "anthropic", "anthropic"}, {"a2o", "anthropic", "openai", "openai"},
		{"o2a", "openai", "anthropic", "anthropic"}, {"user", "openai", "openai", "openai"}, {"mb", "openai", "openai", "openai"}, {"b402", "openai", "openai", "openai"}}
	for _, e := range errorRules {
		groups = append(groups, [4]string{"err-" + e.name, "openai", "openai", "openai"})
	}
	for _, t := range adapterTypes {
		groups = append(groups, [4]string{"ad-" + t, "openai", t, "openai"})
	}
	for _, g := range groups {
		if err := group(g[0], g[1], g[2], g[3], strings.HasSuffix(g[2], "_coding")); err != nil {
			return fmt.Errorf("group %s: %w", g[0], err)
		}
	}
	return nil
}

// Recognisers the frozen kernel only offers as market packages: written as plain rules.
var packagedRules = []struct {
	priority                  int
	name, conditions, actions string
}{
	{32, "内置·信用卡号脱敏", `{"kind":"any","children":[{"kind":"leaf","target":"request_body","field":"","match_type":"regex","pattern":"\\b(?:\\d[ \\-]?){11,18}\\d\\b","validator":"luhn"}]}`, `[{"kind":"mask","params":{"replacement":"****","mode":"reversible","fields":["all"],"placeholder_type":"BANK_CARD"}}]`},
	{33, "内置·IBAN 脱敏", `{"kind":"any","children":[{"kind":"leaf","target":"request_body","field":"","match_type":"regex","pattern":"\\b[A-Z]{2}\\d{2}[A-Z0-9]{11,30}\\b","validator":"iban"}]}`, `[{"kind":"mask","params":{"replacement":"****","mode":"reversible","fields":["all"],"placeholder_type":"IBAN"}}]`},
	{34, "内置·中国身份证号脱敏", `{"kind":"any","children":[{"kind":"leaf","target":"request_body","field":"","match_type":"regex","pattern":"\\b\\d{17}[\\dXx]\\b","validator":"cn_id"}]}`, `[{"kind":"mask","params":{"replacement":"****","mode":"reversible","fields":["all"],"placeholder_type":"ID_NUMBER"}}]`},
	{35, "内置·美国社保号脱敏", `{"kind":"any","children":[{"kind":"leaf","target":"request_body","field":"","match_type":"regex","pattern":"\\b(?:0(?:0[1-9]|[1-9][0-9])|[1-5][0-9]{2}|6[0-5][0-9]|66[0-57-9]|6[7-9][0-9]|[78][0-9]{2})[ \\-]?(?:0[1-9]|[1-9][0-9])[ \\-]?(?:000[1-9]|00[1-9][0-9]|0[1-9][0-9]{2}|[1-9][0-9]{3})\\b","validator":""}]}`, `[{"kind":"mask","params":{"replacement":"****","mode":"reversible","fields":["all"],"placeholder_type":"US_SSN"}}]`},
}

// middlewareData writes the rules, model entries, budgets and settings.
func middlewareData(home string) error {
	os.Setenv("HOME", home)
	os.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	if err != nil {
		return err
	}
	defer d.Close()
	var failed error
	run := func(h *sql.DB, q string, args ...any) {
		if _, err := h.Exec(q, args...); err != nil && failed == nil {
			failed = fmt.Errorf("%s: %w", q, err)
		}
	}
	main := d.Main.Write
	// Built-in rules, including those the frozen kernel moved into plugin packages.
	run(main, "UPDATE middleware_rule SET enabled = 1, user_modified = 1")
	run(main, "UPDATE plugin_package SET enabled = 1")
	for _, r := range packagedRules {
		run(main, `INSERT INTO middleware_rule (name, description, conditions, actions, applies_to, priority, enabled, is_builtin, failed, created_at, updated_at)
			SELECT ?1, '', ?2, ?3, '{}', ?4, 1, 0, 0, 0, 0 WHERE NOT EXISTS (SELECT 1 FROM middleware_rule WHERE priority = ?4)`, r.name, r.conditions, r.actions, r.priority)
	}
	rule := func(name, description, target, match, pattern, actions, applies string) {
		cond, _ := json.Marshal(map[string]any{"kind": "leaf", "target": target, "field": "", "match_type": match, "pattern": pattern})
		run(main, `INSERT INTO middleware_rule (name, description, conditions, actions, applies_to, priority, enabled, is_builtin, failed, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, 1, 1, 0, 0, 0, 0)`, name, description, string(cond), actions, applies)
	}
	user := `{"platforms":[],"groups":["m-user"],"models":[]}`
	mask := func(replacement string) string {
		return `[{"kind":"mask","params":{"replacement":` + quote(replacement) + `}}]`
	}
	rule("order", "", "request_body", "regex", `订单\d+`, mask("[单:$0]"), user)
	rule("at", "", "request_body", "regex", `(\w+)@@(\w+)`, mask("$2 at ${1}"), user)
	rule("space", "", "request_body", "regex", `a\sb`, mask("A_B"), user)
	rule("boundary", "", "request_body", "regex", `\bé+\b`, mask("E"), user)
	rule("emoji", "", "request_body", "contains", "🙂秘密", `[{"kind":"override","params":{"replacement":"[x]"}}]`, user)
	rule("setops", "", "request_body", "regex", `[a-z&&[^aeiou]]{6,}`, mask("[c]"), user)
	rule("inject", "", "request_body", "contains", "inject-me", `[{"kind":"inject","params":{"inject_mode":"system_append","value":"appended 中"}}]`, user)
	rule("bodyset", "", "request_body", "contains", "bodyset-me", `[{"kind":"inject","params":{"inject_mode":"body_set","target":"rule_tag","value":"v1"}}]`, user)
	rule("header", "", "request_body", "contains", "header-me", `[{"kind":"inject","params":{"inject_mode":"header_set","target":"X-Rule","value":"hv"}},{"kind":"inject","params":{"inject_mode":"header_set","target":"Authorization","value":"no"}}]`, user)
	rule("block", "拦截说明", "request_body", "contains", "block-me", `[{"kind":"block"}]`, user)
	rule("observe", "", "request_body", "contains", "observe-me", `[{"kind":"block","params":{"observe":true}}]`, user)
	rule("warn", "", "request_body", "contains", "warn-me", `[{"kind":"warn"}]`, user)
	rule("outmask", "", "response_body", "regex", `topsecret\d*`, mask("***"), user)
	rule("custom", "", "response_body", "contains", "custom-fail", `[{"kind":"classify","params":{"category":"x","retryable":false,"override_status":529,"override_body":"{\"custom\":true}"}}]`, `{}`)
	rule("monthly", "", "request_body", "regex", `.`, `[{"kind":"budget_gate","params":{"budget_usd":1.5}}]`, `{"groups":["m-mb"]}`)
	run(main, "INSERT INTO stats_agg_hourly (time_hour, model, group_key, platform_id, sum_est_cost) VALUES (?, 'mock-gpt', 'm-mb', 1, 2.25)",
		time.Now().Format("2006-01-02 15")+":00:00")
	entry := func(platform, model, price string, max any, official int) {
		run(main, "INSERT OR REPLACE INTO model_entry (platform_code, model_id, canonical_model, price_data, max_output_tokens, official, source) VALUES (?, ?, ?, ?, ?, ?, 'sideload')",
			platform, model, model, price, max, official)
	}
	for _, p := range []string{"openai", "anthropic"} {
		entry(p, "bm-cap", `{}`, 100, 0)
		entry(p, "bm-forced", `{"thinking_toggleable":false,"max_output_tokens":200}`, nil, 0)
		entry(p, "bm-effort", `{"supported_reasoning_efforts":["low"]}`, nil, 0)
	}
	entry("ccsub", "bm-borrowed", `{"thinking_toggleable":false,"supported_reasoning_efforts":["low"]}`, 300, 1)
	run(main, `INSERT OR REPLACE INTO setting (scope, key, value) VALUES ('proxy', 'builtin_tool_compat', '{"enabled":true}')`)
	// Creating a platform of a known type takes the preset's official URLs: point them back at the fake upstream.
	run(d.Platform.Write, `UPDATE platform SET endpoints = json_array(json_object('protocol', CASE WHEN name IN ('p-ant','p-o2a') THEN 'anthropic' ELSE 'openai' END,
		'base_url', base_url, 'client_type', 'default', 'coding_plan', json(CASE WHEN platform_type LIKE '%_coding%' THEN 'true' ELSE 'false' END)))`)
	run(d.Platform.Write, "UPDATE platform SET last_real_query_at = ?, est_balance_remaining = 100", time.Now().UnixMilli())
	run(d.Platform.Write, `UPDATE platform SET manual_budgets = '[{"id":"b","kind":"total","unit":"usd","amount":1,"window_unit":"hour","consumed":1.5,"window_hours":null,"window_start_at":null,"enabled":true}]' WHERE name = 'p-b402'`)
	return failed
}

var middlewareQueries = []string{
	"SELECT name, json_remove(CASE WHEN rate_limit = '' THEN '{}' ELSE rate_limit END, '$.observed_at'), est_coding_plan, manual_budgets FROM platform ORDER BY id",
	"redaction:SELECT original, length(placeholder), substr(placeholder, 1, 11), expires_at - last_used_at FROM redaction_mapping ORDER BY CASE WHEN original LIKE 'aidog-kimi-%' THEN 'aidog-kimi' ELSE original END",
	"redaction:SELECT rule_id, rule_name, expires_at - created_at, count(*) FROM redaction_fixed GROUP BY 1, 2, 3 ORDER BY 1",
	"redaction:SELECT rule_id, month, rule_name, hits FROM middleware_hit_stat ORDER BY 1, 2",
}
