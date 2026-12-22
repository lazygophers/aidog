package main

// -billing: price resolution, est_cost, price ordering, money windows and estimate deductions.
// Prices are written straight into side A's database before the HOME is copied for side B.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

type bill struct {
	name, typ, price, extra string
	// budgets and plan preset the platform's manual budgets and coding plan estimate.
	budgets, plan string
	codingPlan    bool
}

var bills = []struct {
	name, mode string
	members    []bill
	requests   int
	stream     bool
}{
	{name: "peakabs", members: []bill{{price: `{"price":{"input":0.0000011,"output":0.0000042,"cache_read":0.00000011,"peak":{"input":0.0000033,"output":0.0000126}}}`, extra: allDay}}, requests: 1, stream: true},
	{name: "multiplier", members: []bill{{price: `{"price":{"input":0.0000011,"output":0.0000042,"cache_read":0.00000011,"cache_write":0.000003}}`, extra: allDay}}, requests: 1, stream: true},
	{name: "context-hit", members: []bill{{price: `{"price":{"input":1e-6,"output":2e-6,"context_tiers":[{"min_tokens":5,"input":1.9444444444444444e-06,"output":7.222222222222222e-06}]}}`}}, requests: 1, stream: true},
	{name: "context-miss", members: []bill{{price: `{"price":{"input":1e-6,"output":2e-6,"context_tiers":[{"min_tokens":100000,"input":9e-6}]}}`}}, requests: 1},
	{name: "time-tier", members: []bill{{price: `{"price":{"input":6.944444444444444e-07,"output":3.055555555555555e-06,"cache_read":1.6666666666666665e-07,"time_tiers":[{"start_at":1,"input":1.3888888888888888e-06,"output":6.111111111111111e-06,"cache_read":3.333333333333333e-07,"context_tiers":[{"min_tokens":8,"input":1.9444444444444444e-06}]}]}}`}}, requests: 1},
	{name: "legacy", members: []bill{{price: `{"input_cost_per_token":0.0000013,"output_cost_per_token":0.0000027}`}}, requests: 1},
	{name: "request-unit", members: []bill{{price: `{"price":{"currency":"CNY","unit":"request","unit_price":0.0123}}`, extra: allDay}}, requests: 1, stream: true},
	{name: "char-unit", members: []bill{{price: `{"price":{"unit":"char","unit_price":0.015}}`}}, requests: 1},
	{name: "second-unit", members: []bill{{price: `{"price":{"unit":"second","unit_price":0.0025}}`}}, requests: 1},
	{name: "free", members: []bill{{price: `{"price":{"free":true}}`}}, requests: 1},
	{name: "missing", members: []bill{{extra: allDay}}, requests: 1, stream: true},
	{name: "cny", members: []bill{{price: `{"price":{"currency":"CNY","input":0.0000071,"output":0.0000133,"cache_read":0.00000066}}`}}, requests: 1},
	{name: "borrowed", members: []bill{{}}, requests: 1},
	{name: "order", mode: "health_aware", members: []bill{
		{typ: "cubence", price: `{"price":{"input":0.00002,"output":0.00002}}`},
		{typ: "ccsub", price: `{"price":{"input":0.00001,"output":0.00001}}`}}, requests: 2},
	{name: "order-peak", mode: "health_aware", members: []bill{
		{typ: "cubence", price: `{"price":{"input":0.00002,"output":0.00002}}`},
		{typ: "ccsub", price: `{"price":{"input":0.000015,"output":0.000015}}`, extra: allDay}}, requests: 1},
	{name: "usd-window", members: []bill{{price: `{"price":{"input":0.001,"output":0.002}}`, extra: `{"quota_windows":[{"window":600,"budget_usd":0.01}]}`}}, requests: 2},
	{name: "usd-window-stream", members: []bill{{price: `{"price":{"input":0.001,"output":0.002}}`, extra: `{"quota_windows":[{"window":600,"budget_usd":0.01}]}`}}, requests: 2, stream: true},
	{name: "token-window", members: []bill{{extra: `{"quota_windows":[{"window":600,"budget_tokens":10}]}`}}, requests: 2},
	{name: "budgets", members: []bill{{price: `{"price":{"input":0.001,"output":0.002}}`,
		budgets: `[{"id":"a","kind":"total","unit":"usd","amount":5,"window_unit":"hour","consumed":0,"window_hours":null,"window_start_at":null,"enabled":true},{"id":"b","kind":"total","unit":"token","amount":500,"window_unit":"hour","consumed":1,"window_hours":null,"window_start_at":null,"enabled":true},{"id":"c","kind":"daily","unit":"count","amount":500,"window_unit":"hour","consumed":0,"window_hours":null,"window_start_at":null,"enabled":true}]`}}, requests: 2},
	{name: "plan", members: []bill{{codingPlan: true, plan: `{"tiers":[{"name":"five_hour","est_utilization":10,"has_base":true,"limit":200,"unit":"prompt_count"},{"name":"weekly_limit","est_utilization":1,"coef_per_token":0.0007,"util_at_last_real":1}],"level":null}`}}, requests: 2, stream: true},
}

const allDay = `{"peak":[{"start_hour":0,"end_hour":24,"multiplier":1.7}]}`

func billingRequests() []harness.Request {
	var out []harness.Request
	add := func(name, group string, stream bool) {
		out = append(out, harness.Request{Name: name, Method: "POST", Path: "/v1/chat/completions",
			Headers: map[string]string{"authorization": "Bearer b-" + group, "user-agent": "bbox/1.0", "accept-encoding": "gzip"},
			Body:    map[string]any{"model": "bm-" + group, "stream": stream, "messages": []any{map[string]any{"role": "user", "content": "hello"}}}})
	}
	for _, s := range bills {
		for range s.requests {
			add(s.name, s.name, false)
		}
		if s.stream {
			add(s.name+"-stream", s.name, true)
		}
	}
	// A server tool priced by the preset's tools_pricing.
	out = append(out, harness.Request{Name: "tool-fee", Method: "POST", Path: "/v1/messages",
		Headers: map[string]string{"authorization": "Bearer b-tool", "user-agent": "bbox/1.0", "accept-encoding": "gzip", "anthropic-version": "2023-06-01"},
		Body:    map[string]any{"model": "bm-tool", "max_tokens": 8, "messages": []any{map[string]any{"role": "user", "content": "tooluse"}}}})
	return out
}

// billingReply is the default upstream, plus an answer that reports server tool use.
func billingReply(w http.ResponseWriter, r *http.Request, body []byte) {
	if bytes.Contains(body, []byte("tooluse")) {
		w.Header().Set("content-type", "application/json")
		io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"bm-tool","content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","usage":{"input_tokens":11,"output_tokens":7,"server_tool_use":{"web_search_requests":3,"web_fetch_requests":2}}}`)
		return
	}
	// The answer names the requested model: the log is priced by the model the upstream reports.
	var in struct {
		Model  string
		Stream bool
	}
	_ = json.Unmarshal(body, &in)
	usage := `{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18,"prompt_tokens_details":{"cached_tokens":3}}`
	if !in.Stream {
		w.Header().Set("content-type", "application/json")
		fmt.Fprintf(w, `{"id":"c1","object":"chat.completion","model":%q,"choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":%s}`, in.Model, usage)
		return
	}
	w.Header().Set("content-type", "text/event-stream")
	fmt.Fprintf(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"model\":%q,\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hi\"},\"finish_reason\":\"stop\"}],\"usage\":%s}\n\ndata: [DONE]\n\n", in.Model, usage)
}

func billingSeed(base, up string, logUser, logUpstream bool) error {
	call := func(cmd string, args any) (map[string]any, error) {
		v, err := harness.MustRPC(base, cmd, args)
		m, _ := v.(map[string]any)
		return m, err
	}
	if _, err := call("proxy_log_settings_set", map[string]any{"settings": map[string]any{"enabled": true, "log_user_request": logUser, "log_upstream_request": logUpstream}}); err != nil {
		return err
	}
	group := func(name, mode, source string, members []bill) error {
		var bound []any
		for i, m := range members {
			proto, url, typ := source, up, m.typ
			if proto == "openai" {
				url += "/v1"
			}
			if typ == "" {
				typ = proto
			}
			pl, err := call("platform_create", map[string]any{"input": map[string]any{"name": memberName(name, i), "platform_type": typ,
				"base_url": url, "api_key": "sk-bb-" + memberName(name, i), "auto_group": false, "quota_source": "manual", "extra": m.extra,
				"endpoints": []any{map[string]any{"protocol": proto, "base_url": url, "client_type": "default", "coding_plan": m.codingPlan}}}})
			if err != nil {
				return err
			}
			bound = append(bound, map[string]any{"platform_id": pl["id"], "priority": i + 1, "weight": 1, "level_priority": 5})
		}
		g, err := call("group_create", map[string]any{"input": map[string]any{"name": "b-" + name, "group_key": "b-" + name,
			"routing_mode": mode, "source_protocol": source, "model_mappings": []any{}}})
		if err != nil {
			return err
		}
		_, err = harness.MustRPC(base, "group_set_platforms", map[string]any{"input": map[string]any{"group_id": g["id"], "platforms": bound}})
		return err
	}
	for _, s := range bills {
		mode := s.mode
		if mode == "" {
			mode = "failover"
		}
		if err := group(s.name, mode, "openai", s.members); err != nil {
			return err
		}
	}
	return group("tool", "failover", "anthropic", []bill{{typ: "claudecn"}})
}

func memberName(group string, i int) string { return group + "-" + string(rune('a'+i)) }

// billingPrices writes what the management API cannot: price entries, a preset and estimates.
func billingPrices(home string) error {
	os.Setenv("HOME", home)
	os.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	if err != nil {
		return err
	}
	defer d.Close()
	entry := func(platform, model, price string, official int) error {
		_, err := d.Main.Write.Exec("INSERT OR REPLACE INTO model_entry (platform_code, model_id, canonical_model, price_data, official, source) VALUES (?, ?, ?, ?, ?, 'sideload')",
			platform, model, model, price, official)
		return err
	}
	// No real quota query during the run.
	if _, err := d.Platform.Write.Exec("UPDATE platform SET last_real_query_at = ?, est_balance_remaining = 100", time.Now().UnixMilli()); err != nil {
		return err
	}
	for _, s := range bills {
		for i, m := range s.members {
			typ := m.typ
			if typ == "" {
				typ = "openai"
			}
			if m.price != "" {
				if err := entry(typ, "bm-"+s.name, m.price, 0); err != nil {
					return err
				}
			}
			if _, err := d.Platform.Write.Exec("UPDATE platform SET manual_budgets = ?, est_coding_plan = ? WHERE name = ?",
				m.budgets, m.plan, memberName(s.name, i)); err != nil {
				return err
			}
		}
	}
	if err := entry("ccsub", "bm-borrowed", `{"price":{"input":0.0000017,"output":0.0000023}}`, 1); err != nil {
		return err
	}
	_, err = d.Main.Write.Exec(`INSERT OR REPLACE INTO platform_preset (code, preset_data, source) VALUES ('claudecn', '{"tools_pricing":{"web_search":{"per_1000":10},"web_fetch":{"per_1000":7,"currency":"CNY"}}}', 'sideload')`)
	return err
}

// estimateQueries select what a run leaves in platform.db, clock columns left out.
var estimateQueries = []string{
	"SELECT name, est_balance_remaining, est_coding_plan, estimate_count, manual_budgets FROM platform ORDER BY id",
	"SELECT platform_id, window_key, consumed FROM quota_window_usage ORDER BY platform_id, window_key",
}
