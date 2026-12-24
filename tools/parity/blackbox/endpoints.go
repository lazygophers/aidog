package main

// -endpoints: the gateway endpoints besides chat (ticket 23): health and probe, model discovery,
// embeddings / rerank, passthrough platforms, server web tools, HTTP MCP, group-info / notify,
// the outbound SOCKS5 proxy and the rules on non-chat paths. Requests named "nolog:" write no
// proxy_log row. Everything points at local fakes: upstream, SOCKS5 proxy, and for web tools
// that run (webtools.go) a SearXNG instance, pages and an HTTP proxy.

import (
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

// socks is a fake SOCKS5 proxy that splices to the requested loopback address and records it.
type socks struct {
	mu      sync.Mutex
	targets []string
	addr    string
}

func startSocks() (*socks, error) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &socks{addr: lis.Addr().String()}
	go func() {
		for {
			c, err := lis.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	return s, nil
}

func (s *socks) serve(c net.Conn) {
	defer c.Close()
	buf := make([]byte, 262)
	if _, err := io.ReadFull(c, buf[:2]); err != nil || buf[0] != 5 {
		return
	}
	io.ReadFull(c, buf[:buf[1]])
	c.Write([]byte{5, 0})
	if _, err := io.ReadFull(c, buf[:4]); err != nil {
		return
	}
	var host string
	switch buf[3] {
	case 1:
		io.ReadFull(c, buf[:4])
		host = net.IP(buf[:4]).String()
	case 3:
		io.ReadFull(c, buf[:1])
		n := int(buf[0])
		io.ReadFull(c, buf[:n])
		host = "name:" + string(buf[:n])
	case 4:
		io.ReadFull(c, buf[:16])
		host = net.IP(buf[:16]).String()
	}
	io.ReadFull(c, buf[:2])
	port := strconv.Itoa(int(binary.BigEndian.Uint16(buf[:2])))
	s.mu.Lock()
	s.targets = append(s.targets, host)
	s.mu.Unlock()
	dial := strings.TrimPrefix(host, "name:")
	if dial != "127.0.0.1" && dial != "localhost" {
		c.Write([]byte{5, 2, 0, 1, 0, 0, 0, 0, 0, 0}) // only loopback is ever relayed
		return
	}
	up, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer up.Close()
	c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	go io.Copy(up, c)
	io.Copy(c, up)
}

func (s *socks) take() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{fmt.Sprintf("socks5 connections=%d targets=%v", len(s.targets), s.targets)}
	fmt.Println("state:", out[0])
	s.targets = nil
	return out
}

func endpointsReply(w http.ResponseWriter, r *http.Request, body []byte) {
	key := r.Header.Get("authorization")
	switch {
	case strings.HasSuffix(key, "-500"):
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(500)
		io.WriteString(w, `{"error":{"message":"boom"}}`)
	case strings.HasSuffix(r.URL.Path, "/embeddings"):
		w.Header().Set("content-type", "application/json")
		io.WriteString(w, `{"object":"list","model":"emb-upstream","data":[{"object":"embedding","index":0,"embedding":[0.5,-1]}],"usage":{"prompt_tokens":6,"total_tokens":6}}`)
	case strings.HasSuffix(r.URL.Path, "/rerank"):
		w.Header().Set("content-type", "application/json")
		io.WriteString(w, `{"id":"r1","results":[{"index":0,"relevance_score":0.9}],"meta":{"billed_units":{"search_units":2}}}`)
	case strings.HasSuffix(r.URL.Path, "/models"):
		w.Header().Set("content-type", "application/json")
		io.WriteString(w, `{"object":"list","data":[{"id":"up-model"}]}`)
	case strings.HasSuffix(r.URL.Path, "/stream"):
		w.Header().Set("content-type", "text/event-stream")
		io.WriteString(w, "data: {\"model\":\"m-up\",\"usage\":{\"prompt_tokens\":4,\"completion_tokens\":5}}\n\ndata: [DONE]\n\n")
	case strings.Contains(r.URL.Path, "/anything"):
		w.Header().Set("x-up", "1")
		w.WriteHeader(201)
		io.WriteString(w, `{"usage":{"input_tokens":3,"output_tokens":2}}`)
	default:
		w.Header().Set("content-type", "application/json")
		io.WriteString(w, `{"id":"chatcmpl-1","object":"chat.completion","model":"mock-gpt","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}}`)
	}
}

func endpointsRequests() []harness.Request {
	h := func(token string, kv ...string) map[string]string {
		m := map[string]string{"user-agent": "bbox/1.0", "accept-encoding": "gzip"}
		if token != "" {
			m["authorization"] = "Bearer " + token
		}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	msg := func(content string) map[string]any {
		return map[string]any{"model": "m-chat", "messages": []any{map[string]any{"role": "user", "content": content}}}
	}
	web := func(tool map[string]any, text string, stream bool) map[string]any {
		return map[string]any{"model": "claude-x", "max_tokens": 16, "stream": stream, "tools": []any{tool},
			"messages": []any{map[string]any{"role": "user", "content": text}}}
	}
	search := map[string]any{"type": "web_search_20250305", "name": "web_search", "max_uses": 2}
	fetch := map[string]any{"type": "web_fetch_20250910", "name": "web_fetch", "blocked_domains": []any{"evil.test"}}
	rpc := func(id any, method string, params map[string]any) map[string]any {
		m := map[string]any{"jsonrpc": "2.0", "method": method}
		if id != nil {
			m["id"] = id
		}
		if params != nil {
			m["params"] = params
		}
		return m
	}
	emb := map[string]any{"model": "text-embedding-3-small", "input": []any{"hello", "世界"}, "encoding_format": "float"}
	rr := map[string]any{"model": "rerank-x", "query": "q", "documents": []any{"a", "b"}, "top_n": 1}
	return []harness.Request{
		// health and probe
		{Name: "nolog:root", Method: "GET", Path: "/", Headers: h("")},
		{Name: "nolog:root-browser", Method: "GET", Path: "/", Headers: h("", "accept", "text/html,application/xhtml+xml")},
		{Name: "nolog:proxy-root", Method: "GET", Path: "/proxy", Headers: h("")},
		{Name: "nolog:root-post", Method: "POST", Path: "/", Headers: h("")},
		{Name: "nolog:hello-head", Method: "HEAD", Path: "/proxy/api/hello", Headers: h("")},
		{Name: "nolog:hello-get", Method: "GET", Path: "/api/hello?api_key=e-emb", Headers: h("")},
		// model discovery
		{Name: "models-group", Method: "GET", Path: "/v1/models", Headers: h("e-emb")},
		{Name: "models-anthropic-default", Method: "GET", Path: "/proxy/models", Headers: h("")},
		{Name: "models-unknown-token", Method: "GET", Path: "/v1/models", Headers: h("nope")},
		{Name: "models-passthrough", Method: "GET", Path: "/v1/models?limit=1000", Headers: h("e-pass")},
		// embeddings / rerank
		{Name: "embeddings", Method: "POST", Path: "/v1/embeddings", Headers: h("e-emb"), Body: emb},
		{Name: "rerank", Method: "POST", Path: "/v1/rerank", Headers: h("e-emb"), Body: rr},
		{Name: "rerank-v2", Method: "POST", Path: "/proxy/v2/rerank", Headers: h("e-emb"), Body: rr},
		{Name: "rerank-no-slot", Method: "POST", Path: "/v1/rerank", Headers: h("e-norr"), Body: rr},
		{Name: "embeddings-no-slot", Method: "POST", Path: "/v1/embeddings", Headers: h("e-norr"), Body: emb},
		{Name: "embeddings-upstream-500", Method: "POST", Path: "/v1/embeddings", Headers: h("e-err"), Body: emb},
		{Name: "embeddings-bad-json", Method: "POST", Path: "/v1/embeddings", Headers: h("e-emb"), Raw: "{nope"},
		{Name: "embeddings-bad-json-eof", Method: "POST", Path: "/v1/embeddings", Headers: h("e-emb"), Raw: "[1,"},
		{Name: "embeddings-bad-json-colon", Method: "POST", Path: "/v1/embeddings", Headers: h("e-emb"), Raw: "{\"a\" 1}"},
		{Name: "embeddings-bad-json-list", Method: "POST", Path: "/v1/embeddings", Headers: h("e-emb"), Raw: "[1 2]"},
		{Name: "embeddings-bad-json-trailing", Method: "POST", Path: "/v1/embeddings", Headers: h("e-emb"), Raw: "{} x"},
		{Name: "embeddings-not-object", Method: "POST", Path: "/v1/embeddings", Headers: h("e-emb"), Raw: "[\"x\"]"},
		{Name: "embeddings-rule-not-applied", Method: "POST", Path: "/v1/embeddings", Headers: h("e-emb"), Body: map[string]any{"model": "e", "input": "block-me now"}},
		{Name: "chat-rule-applied", Method: "POST", Path: "/v1/chat/completions", Headers: h("e-emb"), Body: msg("block-me now")},
		// passthrough platform
		{Name: "passthrough-raw", Method: "POST", Path: "/proxy/v1/anything/x?key=e-pass&keep=1", Headers: h("", "x-api-key", "e-pass"), Raw: "not json"},
		{Name: "passthrough-embeddings", Method: "POST", Path: "/v1/embeddings", Headers: h("e-pass"), Body: emb},
		{Name: "passthrough-stream", Method: "POST", Path: "/v1/stream", Headers: h("e-pass"), Body: msg("hi")},
		// server web tools
		{Name: "nolog:web-search-no-query", Method: "POST", Path: "/v1/messages", Headers: h("e-web", "anthropic-version", "2023-06-01"), Body: web(search, "   ", false)},
		{Name: "nolog:web-search-no-query-stream", Method: "POST", Path: "/v1/messages", Headers: h("e-web", "anthropic-version", "2023-06-01"), Body: web(search, "", true)},
		{Name: "nolog:web-fetch-blocked", Method: "POST", Path: "/v1/messages", Headers: h("e-web", "anthropic-version", "2023-06-01"), Body: web(fetch, "read https://docs.evil.test/a).", false)},
		{Name: "nolog:web-fetch-no-url", Method: "POST", Path: "/v1/messages", Headers: h("e-web", "anthropic-version", "2023-06-01"), Body: web(fetch, "nothing here", false)},
		{Name: "nolog:web-fetch-disabled", Method: "POST", Path: "/v1/messages", Headers: h("e-web", "anthropic-version", "2023-06-01"), Body: web(fetch, "see http://127.0.0.1:9/page", false)},
		{Name: "web-mixed-tools-forwarded", Method: "POST", Path: "/v1/messages", Headers: h("e-web", "anthropic-version", "2023-06-01"),
			Body: map[string]any{"model": "claude-x", "max_tokens": 16, "tools": []any{search, map[string]any{"name": "f", "input_schema": map[string]any{"type": "object"}}},
				"messages": []any{map[string]any{"role": "user", "content": "hi"}}}},
		// HTTP MCP
		{Name: "nolog:mcp-initialize", Method: "POST", Path: "/mcp", Headers: h("e-emb"), Body: rpc(1, "initialize", map[string]any{"protocolVersion": "2025-03-26"})},
		{Name: "nolog:mcp-initialize-new", Method: "POST", Path: "/mcp", Headers: h("e-emb"), Body: rpc(2, "initialize", map[string]any{"protocolVersion": "2099-01-01"})},
		{Name: "nolog:mcp-list", Method: "POST", Path: "/mcp", Headers: h("e-emb"), Body: rpc("x", "tools/list", nil)},
		{Name: "nolog:mcp-ping", Method: "POST", Path: "/mcp", Headers: h("e-emb"), Body: rpc(3, "ping", nil)},
		{Name: "nolog:mcp-unknown-method", Method: "POST", Path: "/mcp", Headers: h("e-emb"), Body: rpc(4, "resources/list", nil)},
		{Name: "nolog:mcp-unknown-tool", Method: "POST", Path: "/mcp", Headers: h("e-emb"), Body: rpc(5, "tools/call", map[string]any{"name": "nope"})},
		{Name: "nolog:mcp-fetch-disabled", Method: "POST", Path: "/mcp", Headers: h("e-emb"), Body: rpc(6, "tools/call", map[string]any{"name": "web_fetch", "arguments": map[string]any{"url": "http://127.0.0.1:9/x"}})},
		{Name: "nolog:mcp-notification", Method: "POST", Path: "/mcp", Headers: h("e-emb"), Body: rpc(nil, "notifications/initialized", nil)},
		{Name: "nolog:mcp-parse-error", Method: "POST", Path: "/mcp", Headers: h("e-emb"), Raw: "nope"},
		{Name: "nolog:mcp-no-token", Method: "POST", Path: "/mcp", Headers: h(""), Body: rpc(7, "ping", nil)},
		{Name: "nolog:mcp-unknown-token", Method: "POST", Path: "/mcp", Headers: h("nope"), Body: rpc(8, "ping", nil)},
		{Name: "nolog:mcp-get", Method: "GET", Path: "/mcp", Headers: h("e-emb")},
		{Name: "nolog:mcp-delete", Method: "DELETE", Path: "/mcp", Headers: h("e-emb")},
		// group-info / notify (a valid notify is not sent: it would dispatch a desktop notification)
		{Name: "nolog:group-info-no-token", Method: "POST", Path: "/api/group-info", Headers: h("")},
		{Name: "nolog:group-info-unknown", Method: "POST", Path: "/api/group-info", Headers: h("nope")},
		{Name: "nolog:group-info-multi", Method: "POST", Path: "/api/group-info", Headers: h("e-multi")},
		{Name: "nolog:group-info-get", Method: "GET", Path: "/api/group-info", Headers: h("e-multi")},
		{Name: "nolog:notify-no-token", Method: "POST", Path: "/api/notify", Headers: h(""), Body: map[string]any{"type": "task_complete"}},
		{Name: "nolog:notify-unknown", Method: "POST", Path: "/api/notify", Headers: h("nope"), Body: map[string]any{"type": "task_complete"}},
		{Name: "nolog:notify-bad-body", Method: "POST", Path: "/api/notify", Headers: h("e-emb"), Raw: "{"},
		// outbound proxy: platform switch on / off, and a no_proxy host
		{Name: "proxy-on", Method: "POST", Path: "/v1/chat/completions", Headers: h("e-proxy"), Body: msg("via socks")},
		{Name: "proxy-off", Method: "POST", Path: "/v1/chat/completions", Headers: h("e-direct"), Body: msg("direct")},
		{Name: "proxy-no-proxy-host", Method: "POST", Path: "/v1/chat/completions", Headers: h("e-local"), Body: msg("no_proxy")},
		{Name: "proxy-embeddings", Method: "POST", Path: "/v1/embeddings", Headers: h("e-proxy"), Body: emb},
		// group-info of one platform, last so the groups above have statistics
		{Name: "nolog:group-info-traffic", Method: "POST", Path: "/api/group-info", Headers: h("e-emb")},
		{Name: "nolog:group-info-after-error", Method: "POST", Path: "/api/group-info", Headers: h("e-err")},
		{Name: "nolog:group-info-multi-active", Method: "POST", Path: "/api/group-info", Headers: h("e-multi")},
		{Name: "nolog:group-info-estimates", Method: "POST", Path: "/api/group-info", Headers: h("e-info")},
	}
}

func endpointsSeed(base, up string, logUser, logUpstream bool) error {
	call := func(cmd string, args any) (map[string]any, error) {
		v, err := harness.MustRPC(base, cmd, args)
		m, _ := v.(map[string]any)
		return m, err
	}
	if _, err := call("proxy_log_settings_set", map[string]any{"settings": map[string]any{"enabled": true, "log_user_request": logUser, "log_upstream_request": logUpstream}}); err != nil {
		return err
	}
	localUp := strings.Replace(up, "127.0.0.1", "localhost", 1)
	type plat struct {
		name, proto, url, key, extra string
		models                       map[string]any
	}
	group := func(name string, retries int, ps ...plat) error {
		var bound []any
		for i, p := range ps {
			eps := []any{map[string]any{"protocol": p.proto, "base_url": p.url, "client_type": "default"}}
			if p.proto == "passthrough" {
				eps = []any{}
			}
			input := map[string]any{"name": p.name, "platform_type": p.proto, "base_url": p.url, "api_key": p.key, "endpoints": eps,
				"auto_group": false, "quota_source": "manual", "extra": p.extra}
			if p.models != nil {
				input["models"] = p.models
			}
			pl, err := call("platform_create", map[string]any{"input": input})
			if err != nil {
				return fmt.Errorf("%s: %w", p.name, err)
			}
			bound = append(bound, map[string]any{"platform_id": pl["id"], "priority": i + 1, "weight": 1})
		}
		g, err := call("group_create", map[string]any{"input": map[string]any{"name": name, "group_key": name, "routing_mode": "failover",
			"source_protocol": "openai", "model_mappings": []any{map[string]any{"source_model": "alias-x", "target_model": "m-chat", "target_platform_id": 0}},
			"max_retries": retries}})
		if err != nil {
			return err
		}
		_, err = harness.MustRPC(base, "group_set_platforms", map[string]any{"input": map[string]any{"group_id": g["id"], "platforms": bound}})
		return err
	}
	oai := up + "/v1"
	slots := map[string]any{"default": []any{"m-chat", "m-chat-2"}, "embedding": "emb-x", "rerank": []any{"rr-x"}, "haiku": "m-small"}
	steps := []error{
		group("e-emb", 2, plat{name: "e-emb-p", proto: "openai", url: oai, key: "sk-bb-emb", models: slots,
			extra: `{"direct_models":["direct-1"],"time_windows":[{"windows":[{"start_hour":0,"end_hour":1}],"models":{"opus":"tw-1"}}]}`}),
		group("e-norr", 1, plat{name: "e-norr-p", proto: "openai", url: oai, key: "sk-bb-norr", models: map[string]any{"default": "m-chat"}}),
		group("e-err", 1, plat{name: "e-err-p", proto: "openai", url: oai, key: "sk-bb-err-500", models: slots}),
		group("e-pass", 1, plat{name: "e-pass-p", proto: "passthrough", url: oai, key: "sk-bb-pass"}),
		group("e-web", 1, plat{name: "e-web-p", proto: "anthropic", url: up, key: "sk-bb-web", models: map[string]any{"default": "claude-x"}}),
		group("e-multi", 1, plat{name: "e-multi-a", proto: "openai", url: oai, key: "sk-bb-ma"}, plat{name: "e-multi-b", proto: "openai", url: oai, key: "sk-bb-mb"}),
		group("e-proxy", 1, plat{name: "e-proxy-p", proto: "openai", url: oai, key: "sk-bb-proxy", models: slots, extra: `{"proxy_enabled":true}`}),
		group("e-direct", 1, plat{name: "e-direct-p", proto: "openai", url: oai, key: "sk-bb-direct", extra: `{"proxy_enabled":false}`}),
		group("e-info", 1, plat{name: "e-info-p", proto: "openai", url: oai, key: "sk-bb-info"}),
		group("e-local", 1, plat{name: "e-local-p", proto: "openai", url: localUp + "/v1", key: "sk-bb-local", extra: `{"proxy_enabled":true}`}),
	}
	for _, err := range steps {
		if err != nil {
			return err
		}
	}
	return nil
}

// endpointsData writes the settings the scenarios need into side A's database.
func endpointsData(proxyAddr string) func(home string) error {
	return func(home string) error {
		os.Setenv("HOME", home)
		os.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
		d, err := db.OpenAll(home + "/.aidog")
		if err != nil {
			return err
		}
		defer d.Close()
		host, port, _ := net.SplitHostPort(proxyAddr)
		for _, s := range [][3]string{
			{"proxy", "proxy_client", `{"proxy_type":"socks5","host":"` + host + `","port":` + port + `,"no_proxy":"localhost,example.invalid"}`},
			{"mcp_tools", "settings", `{"fetch":{"enabled":false}}`},
		} {
			if err := setSetting(d.Main.Write, s[0], s[1], s[2]); err != nil {
				return err
			}
		}
		if err := groupInfoData(d, time.Now()); err != nil {
			return err
		}
		_, err = d.Main.Write.Exec(`INSERT INTO middleware_rule (name, description, conditions, actions, applies_to, priority, enabled, is_builtin, failed, created_at, updated_at)
			VALUES ('bb-block', '', '{"kind":"leaf","target":"request_body","field":"","match_type":"contains","pattern":"block-me"}', '[{"kind":"block"}]', '{}', 1, 1, 0, 0, 0, 0)`)
		return err
	}
}

// groupInfoData gives e-info-p a balance in CNY, coding plan tiers, manual budgets and spend that
// starts seven days before now, so that the daily rate does not depend on when a side runs.
func groupInfoData(d *db.DB, now time.Time) error {
	var id int64
	if err := d.Platform.Write.QueryRow("SELECT id FROM platform WHERE name = 'e-info-p'").Scan(&id); err != nil {
		return err
	}
	ms := now.UnixMilli()
	plan := fmt.Sprintf(`{"tiers":[{"name":"five_hour","est_utilization":90,"window_start":%d},{"name":"weekly_limit","est_utilization":10,"window_start":%d,"window_end":%d},{"name":"mcp_monthly","est_utilization":45}],"level":null}`,
		ms-3_600_000, ms-6*86_400_000, ms+86_400_000)
	budgets := fmt.Sprintf(`[{"id":"t","kind":"total","unit":"usd","amount":50,"consumed":10},{"id":"r","kind":"rolling","unit":"usd","amount":10,"consumed":9,"window_hours":5,"window_unit":"hour","window_start_at":%d},{"id":"d","kind":"daily","unit":"usd","amount":8,"consumed":5,"window_hours":1.5,"window_unit":"day"},{"id":"off","kind":"fixed","unit":"usd","amount":1,"enabled":false}]`, ms-3_600_000)
	if _, err := d.Platform.Write.Exec("UPDATE platform SET est_balance_remaining = 700, est_coding_plan = ?, manual_budgets = ? WHERE id = ?", plan, budgets, id); err != nil {
		return err
	}
	if err := setSetting(d.Main.Write, "balance_currency", strconv.FormatInt(id, 10), `"CNY"`); err != nil {
		return err
	}
	// The rate is spend / (now - first hour with spend), over hours from db.HourKey(now-7d) on. The
	// negligible anchors on the three hours from seven days ago keep that span clamped to 7d when
	// up to two hour boundaries pass before a side asks; 14 sits well inside the window.
	week := now.Add(-7 * 24 * time.Hour).UnixMilli()
	for _, r := range []struct {
		hour     string
		cost     float64
		requests int
	}{{db.HourKey(week), 1e-300, 0}, {db.HourKey(week + 3_600_000), 1e-300, 0}, {db.HourKey(week + 7_200_000), 1e-300, 0},
		{db.HourKey(now.Add(-3 * 24 * time.Hour).UnixMilli()), 14, 4}, {db.HourKey(ms), 7, 4}} {
		if _, err := d.Main.Write.Exec(`INSERT INTO stats_agg_hourly (time_hour, model, group_key, platform_id, client, req_model, request_class,
			request_count, success_count, error_count, sum_input_tokens, sum_output_tokens, sum_cache_tokens, sum_est_cost, sum_duration_ms, created_at, updated_at, deleted_at)
			VALUES (?, 'm', 'e-info', ?, '', 'm', '', ?, ?, ?, ?, ?, ?, ?, 10, ?, ?, 0)`, r.hour, id,
			r.requests, r.requests*3/4, r.requests/4, r.requests*25, r.requests*25/2, r.requests*25/4, r.cost, ms, ms); err != nil {
			return err
		}
	}
	return nil
}

func setSetting(h *sql.DB, scope, key, value string) error {
	_, err := h.Exec(`INSERT INTO setting (scope, key, value, created_at, updated_at) VALUES (?, ?, ?, 0, 0)
		ON CONFLICT(scope, key) DO UPDATE SET value = excluded.value, deleted_at = 0`, scope, key, value)
	return err
}

// writeSettings changes settings under a running kernel. Side A (base set) is Rust, which caches
// settings and so has to write them itself (settings_set); the Go side reads the database.
func writeSettings(base, home string, settings [][3]string) error {
	if base != "" {
		for _, s := range settings {
			if _, err := harness.MustRPC(base, "settings_set", map[string]any{"input": map[string]any{"scope": s[0], "key": s[1], "value": json.RawMessage(s[2])}}); err != nil {
				return err
			}
		}
		return nil
	}
	if len(settings) == 0 {
		return nil
	}
	os.Setenv("HOME", home)
	os.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	if err != nil {
		return err
	}
	defer d.Close()
	for _, s := range settings {
		if err := setSetting(d.Main.Write, s[0], s[1], s[2]); err != nil {
			return err
		}
	}
	return nil
}

var endpointsQueries = []string{
	"log:SELECT tool, trigger, group_name, platform, query, result_count, engines, success, error, result FROM tool_log ORDER BY id",
	"log:SELECT kind, group_key, platform_id, target_protocol, status_code, upstream_status_code, user_agent, request_url, request_headers, request_body, user_response_headers, user_response_body, upstream_request_url, response_body FROM request_log ORDER BY created_at, rowid",
}
