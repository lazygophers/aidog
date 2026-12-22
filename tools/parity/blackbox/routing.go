package main

// -forward -routing: the routing and scheduling scenarios, one group each.

import (
	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

type member struct {
	key, extra string
	level      int
	models     map[string]any
	url        string // "" = the fake upstream
}

var scenarios = []struct {
	name, mode string
	retries    int
	mappings   []any
	members    []member
	requests   int
	later      bool // one more request after the one second windows
}{
	{name: "order", mode: "failover", retries: 3, requests: 1, members: []member{{key: "low", level: 1}, {key: "high", level: 9}}},
	{name: "chain", mode: "failover", retries: 3, requests: 1, members: []member{
		{key: "a", level: 9, models: map[string]any{"default": []any{"nomodel-x", "good-x"}}}, {key: "b"}}},
	{name: "mapping", mode: "failover", retries: 3, requests: 1,
		mappings: []any{map[string]any{"source_model": "m", "target_model": "claude-opus-x", "target_platform_id": 0}},
		members:  []member{{key: "a", models: map[string]any{"default": "d", "opus": "o"}}, {key: "b"}}},
	{name: "direct", mode: "failover", retries: 3, requests: 1, members: []member{{key: "a", level: 9}, {key: "b", extra: `{"direct_models":["m"]}`}}},
	{name: "switch", mode: "failover", retries: 3, requests: 2, members: []member{{key: "a-500", level: 9}, {key: "b"}}},
	{name: "breaker", mode: "health_aware", retries: 3, requests: 2, later: true, members: []member{{key: "a-401", level: 9}, {key: "b"}}},
	{name: "auth", mode: "failover", retries: 3, requests: 1, members: []member{{key: "a-401", level: 9}, {key: "b-401"}}},
	{name: "single", mode: "failover", retries: 2, requests: 1, members: []member{{key: "a-500"}}},
	{name: "upstream429", mode: "failover", retries: 3, requests: 2, members: []member{{key: "a-429", level: 9}, {key: "b"}}},
	{name: "ratelimit", mode: "failover", retries: 3, requests: 2, members: []member{{key: "a", extra: `{"rate_limits":{"rpm":1}}`}}},
	{name: "quota", mode: "failover", retries: 3, requests: 2, members: []member{{key: "a", extra: `{"quota_windows":[{"window":600,"budget_count":1}]}`}}},
	{name: "peak", mode: "failover", retries: 3, requests: 1, members: []member{{key: "a", extra: `{"disable_during_peak":true,"peak":[{"start_hour":0,"end_hour":24,"multiplier":2}]}`}}},
	{name: "balance", mode: "load_balance", retries: 3, requests: 1, members: []member{{key: "a", level: 9}, {key: "b", level: 1, extra: `{"allowed_clients":["codex"]}`}}},
}

func routingRequests() []harness.Request {
	var out []harness.Request
	for _, s := range scenarios {
		n := s.requests
		if s.later {
			n++
		}
		for i := range n {
			name := s.name
			if i == s.requests {
				name = "later:" + name
			}
			out = append(out, harness.Request{Name: name, Method: "POST", Path: "/v1/chat/completions",
				Headers: map[string]string{"authorization": "Bearer r-" + s.name, "user-agent": "bbox/1.0", "accept-encoding": "gzip"},
				Body:    map[string]any{"model": "m", "messages": []any{map[string]any{"role": "user", "content": "hello"}}}})
		}
	}
	// Transport failure and the anthropic-beta retry.
	out = append(out, harness.Request{Name: "beta", Method: "POST", Path: "/v1/messages",
		Headers: map[string]string{"authorization": "Bearer r-beta", "user-agent": "bbox/1.0", "accept-encoding": "gzip",
			"anthropic-beta": "x-1", "anthropic-version": "2023-06-01"},
		Body: map[string]any{"model": "m", "max_tokens": 8, "messages": []any{map[string]any{"role": "user", "content": "hello"}}}})
	return out
}

func routingSeed(base, up string, logUser, logUpstream bool) error {
	call := func(cmd string, args any) (map[string]any, error) {
		v, err := harness.MustRPC(base, cmd, args)
		m, _ := v.(map[string]any)
		return m, err
	}
	if _, err := call("proxy_log_settings_set", map[string]any{"settings": map[string]any{"enabled": true, "log_user_request": logUser, "log_upstream_request": logUpstream}}); err != nil {
		return err
	}
	group := func(name, proto, mode string, retries int, mappings []any, members []member) error {
		var bound []any
		for i, m := range members {
			url := up
			if proto == "openai" {
				url += "/v1"
			}
			input := map[string]any{"name": name + "-" + m.key, "platform_type": proto, "base_url": url, "api_key": "sk-bb-" + name + "-" + m.key,
				"endpoints":  []any{map[string]any{"protocol": proto, "base_url": url, "client_type": "default"}},
				"auto_group": false, "quota_source": "manual", "extra": m.extra}
			if m.models != nil {
				input["models"] = m.models
			}
			pl, err := call("platform_create", map[string]any{"input": input})
			if err != nil {
				return err
			}
			level := m.level
			if level == 0 {
				level = 5
			}
			bound = append(bound, map[string]any{"platform_id": pl["id"], "priority": i + 1, "weight": 1, "level_priority": level})
		}
		if mappings == nil {
			mappings = []any{}
		}
		g, err := call("group_create", map[string]any{"input": map[string]any{"name": "r-" + name, "group_key": "r-" + name,
			"routing_mode": mode, "source_protocol": proto, "model_mappings": mappings, "max_retries": retries}})
		if err != nil {
			return err
		}
		_, err = harness.MustRPC(base, "group_set_platforms", map[string]any{"input": map[string]any{"group_id": g["id"], "platforms": bound}})
		return err
	}
	for _, s := range scenarios {
		if err := group(s.name, "openai", s.mode, s.retries, s.mappings, s.members); err != nil {
			return err
		}
	}
	return group("beta", "anthropic", "failover", 2, nil, []member{{key: "a"}})
}
