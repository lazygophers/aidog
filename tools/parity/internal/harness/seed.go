package harness

import (
	"fmt"
	"strings"
)

// Group keys created by Seed (also the x-api-key used by blackbox requests).
const (
	GroupConv  = "fx-conv"  // anthropic in -> openai upstream (protocol conversion), with model mapping
	GroupPass  = "fx-pass"  // anthropic in -> anthropic upstream (passthrough)
	GroupMulti = "fx-multi" // failover over two platforms
)

func id(v any) (float64, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return 0, fmt.Errorf("unexpected response %v", v)
	}
	n, ok := m["id"].(float64)
	if !ok {
		return 0, fmt.Errorf("response has no id: %v", v)
	}
	return n, nil
}

// Seed fills a fresh kernel through /api/rpc with a representative data set. All keys are fake.
func Seed(base string, mockPort int) error {
	up := fmt.Sprintf("http://127.0.0.1:%d", mockPort)
	call := func(cmd string, args any) (any, error) { return MustRPC(base, cmd, args) }
	if _, err := call("proxy_log_settings_set", map[string]any{"settings": map[string]any{"enabled": true, "log_user_request": true, "log_upstream_request": true}}); err != nil {
		return err
	}
	mkPlatform := func(name, proto, baseURL, key, model string) (float64, error) {
		v, err := call("platform_create", map[string]any{"input": map[string]any{
			"name": name, "platform_type": proto, "base_url": baseURL, "api_key": key,
			"models":    map[string]any{"default": model, "sonnet": model, "opus": model, "haiku": model},
			"endpoints": []any{map[string]any{"protocol": proto, "base_url": baseURL, "client_type": "default"}},
			"auto_group": false, "quota_source": "manual"}})
		if err != nil {
			return 0, err
		}
		return id(v)
	}
	pOai, err := mkPlatform("fx-openai", "openai", up+"/v1", "sk-fixture-fake-0001", "mock-gpt")
	if err != nil {
		return err
	}
	pAnt, err := mkPlatform("fx-anthropic", "anthropic", up, "sk-ant-fixture-fake-0002", "mock-claude")
	if err != nil {
		return err
	}
	pOai2, err := mkPlatform("fx-openai-backup", "openai", up+"/v1", "sk-fixture-fake-0003", "mock-gpt-b")
	if err != nil {
		return err
	}
	mkGroup := func(key string, plats []float64, mappings []any) error {
		v, err := call("group_create", map[string]any{"input": map[string]any{
			"name": key, "group_key": key, "routing_mode": "failover", "source_protocol": "anthropic", "model_mappings": mappings}})
		if err != nil {
			return err
		}
		gid, err := id(v)
		if err != nil {
			return err
		}
		var ps []any
		for i, p := range plats {
			ps = append(ps, map[string]any{"platform_id": p, "priority": i + 1, "weight": 1})
		}
		_, err = call("group_set_platforms", map[string]any{"input": map[string]any{"group_id": gid, "platforms": ps}})
		return err
	}
	if err := mkGroup(GroupConv, []float64{pOai}, []any{map[string]any{"source_model": "claude-fx", "target_platform_id": pOai, "target_model": "mock-gpt-mapped"}}); err != nil {
		return err
	}
	if err := mkGroup(GroupPass, []float64{pAnt}, []any{}); err != nil {
		return err
	}
	if err := mkGroup(GroupMulti, []float64{pOai, pOai2}, []any{}); err != nil {
		return err
	}
	if _, err := call("middleware_create_rule", map[string]any{"input": map[string]any{
		"name": "fx-rule", "description": "fixture secret mask",
		"conditions": map[string]any{"kind": "any", "children": []any{map[string]any{"kind": "leaf", "target": "request_body", "field": "", "match_type": "regex", "pattern": "FIXTURE-SECRET-\\d+", "validator": ""}}},
		"actions":    []any{map[string]any{"kind": "mask", "params": map[string]any{"replacement": "****", "fields": []any{"all"}, "mode": "reversible", "placeholder_type": "SECRET"}}},
		"applies_to": map[string]any{"platforms": []any{}, "groups": []any{}, "models": []any{}},
		"priority":   50, "enabled": true}}); err != nil {
		return err
	}
	if _, err := call("mcp_add", map[string]any{"payload": map[string]any{
		"name": "fx-mcp", "transport": "stdio", "command": "npx", "args": []any{"-y", "fixture-mcp"},
		"env": map[string]any{"FIXTURE_TOKEN": "fake-token-123"}, "url": "", "headers": map[string]any{}}}); err != nil {
		return err
	}
	if _, err := call("mcp_add", map[string]any{"payload": map[string]any{
		"name": "fx-mcp-http", "transport": "http", "command": "", "args": []any{}, "env": map[string]any{},
		"url": "http://127.0.0.1:1/mcp", "headers": map[string]any{"Authorization": "Bearer fixture-fake"}}}); err != nil {
		return err
	}
	return nil
}

// Pad grows the first user message content of an anthropic body to about n bytes with compressible filler.
func Pad(body map[string]any, n int) {
	msgs, _ := body["messages"].([]any)
	if len(msgs) == 0 || n <= 0 {
		return
	}
	m, _ := msgs[0].(map[string]any)
	s, _ := m["content"].(string)
	filler := strings.Repeat("lorem ipsum dolor sit amet FIXTURE-SECRET-123 ", n/46+1)
	m["content"] = s + " " + filler[:n]
}
