package proxy

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

func dbExec(t *testing.T, d *db.DB, main bool, q string, args ...any) {
	t.Helper()
	h := d.Platform.Write
	if main {
		h = d.Main.Write
	}
	if _, err := h.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
	if main {
		router.InvalidateSettings(d) // these writes bypass the gateway's own write paths
	}
}

// do sends one request through the gateway's front router.
func do(t *testing.T, srv *Server, method, path string, h map[string]string, body string) (int, http.Header, string) {
	t.Helper()
	front := httptest.NewServer(srv)
	defer front.Close()
	req, _ := http.NewRequest(method, front.URL+path, strings.NewReader(body))
	for k, v := range h {
		req.Header.Set(k, v)
	}
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(b)
}

func TestHealthEndpoints(t *testing.T) {
	d, srv, _ := fixture(t, "openai", logAll, reply(`{}`))
	for _, c := range []struct {
		method, path, accept string
		status               int
		body, location       string
	}{
		{"GET", "/", "", 200, healthBody, ""},
		{"GET", "/", "text/html,*/*", 302, "", "/ui"},
		{"GET", "/proxy", "text/html", 200, healthBody, ""},
		{"POST", "/", "", 405, "", ""},
	} {
		status, h, body := do(t, srv, c.method, c.path, map[string]string{"accept": c.accept}, "")
		if status != c.status || body != c.body || h.Get("location") != c.location {
			t.Errorf("%s %s: %d %q %q", c.method, c.path, status, body, h.Get("location"))
		}
	}
	status, _, body := do(t, srv, "HEAD", "/proxy/api/hello", nil, "")
	if status != 200 || body != "" {
		t.Errorf("hello: %d %q", status, body)
	}
	srv.Close()
	var kind, url string
	var code int
	if err := d.Log.Read.QueryRow("SELECT kind, status_code, request_url FROM request_log").Scan(&kind, &code, &url); err != nil {
		t.Fatal(err)
	}
	if kind != "probe" || code != 200 || !strings.HasSuffix(url, "/proxy/api/hello") {
		t.Errorf("request_log: %s %d %s", kind, code, url)
	}
}

func TestModelsListGroupAndDefault(t *testing.T) {
	d, srv, _ := fixture(t, "openai", logAll, reply(`{}`))
	dbExec(t, d, false, `UPDATE platform SET models = '{"default":["m-1","m-2"],"opus":"m-3"}', extra = '{"direct_models":["d-1"]}' WHERE id = 1`)
	dbExec(t, d, false, `UPDATE "group" SET model_mappings = '[{"source_model":" src ","target_model":"m-1","target_platform_id":0}]' WHERE id = 1`)
	dbExec(t, d, true, `INSERT INTO model_entry (platform_code, model_id, canonical_model, max_input_tokens) VALUES ('openai', 'gpt-x', 'gpt-x', 1000), ('anthropic', 'claude-x', 'claude-x', NULL)`)
	dbExec(t, d, true, `INSERT INTO model_entry (platform_code, model_id, canonical_model, context_window) VALUES ('glm', 'm-2', 'm-2', 2048)`)
	_, _, got := do(t, srv, "GET", "/v1/models", map[string]string{"authorization": "Bearer g"}, "")
	want := `{"object":"list","data":[{"id":"src","object":"model","created":0,"owned_by":"aidog"},{"id":"m-1","object":"model","created":0,"owned_by":"aidog"},{"id":"m-2","object":"model","created":0,"owned_by":"aidog","max_input_tokens":2048},{"id":"m-3","object":"model","created":0,"owned_by":"aidog"},{"id":"d-1","object":"model","created":0,"owned_by":"aidog"}]}`
	eq(t, "group list", got, want)
	_, _, got = do(t, srv, "GET", "/proxy/models", nil, "")
	want = `{"data":[{"type":"model","id":"claude-x","display_name":"claude-x","created_at":"2026-01-01T00:00:00Z"},{"type":"model","id":"gpt-x","display_name":"gpt-x","created_at":"2026-01-01T00:00:00Z","max_input_tokens":1000}],"has_more":false,"first_id":"claude-x","last_id":"gpt-x"}`
	eq(t, "default list", got, want)
}

func TestEmbeddingsUseTheSlotChain(t *testing.T) {
	d, srv, up := fixture(t, "openai", logAll, reply(`{"object":"list","model":"emb-up","data":[],"usage":{"prompt_tokens":7,"total_tokens":7}}`))
	dbExec(t, d, false, `UPDATE platform SET models = '{"embedding":["emb-x"]}' WHERE id = 1`)
	status, _, got := post(t, srv, "/v1/embeddings", "g", `{"input":"hi","model":"text-embedding-3-small"}`)
	if status != 200 || up.path != "/v1/embeddings" || up.body != `{"input":"hi","model":"emb-x"}` {
		t.Fatalf("%d %s %s", status, up.path, up.body)
	}
	eq(t, "client model", got, `{"object":"list","model":"text-embedding-3-small","data":[],"usage":{"prompt_tokens":7,"total_tokens":7}}`)
	srv.Close()
	row := one(t, d, "source_protocol, actual_model, input_tokens, status_code")
	eq(t, "row", strings.Join(row, " "), "embeddings emb-x 7 200")
}

func TestRerankWithoutSlotIs404(t *testing.T) {
	d, srv, _ := fixture(t, "openai", logAll, reply(`{}`))
	status, _, got := post(t, srv, "/v2/rerank", "g", `{"model":"r","query":"q","documents":["a"]}`)
	if status != 404 || !strings.Contains(got, "no_rerank_platform") {
		t.Fatalf("%d %s", status, got)
	}
	srv.Close()
	eq(t, "blocked", strings.Join(one(t, d, "blocked_by, blocked_reason"), " "), "router no_rerank_platform")
}

func TestRerankCountsSearchUnits(t *testing.T) {
	d, srv, _ := fixture(t, "openai", logAll, reply(`{"results":[],"meta":{"billed_units":{"search_units":3}}}`))
	dbExec(t, d, false, `UPDATE platform SET models = '{"rerank":"rr"}' WHERE id = 1`)
	if status, _, got := post(t, srv, "/v1/rerank", "g", `{"model":"r","query":"q","documents":["a"]}`); status != 200 {
		t.Fatalf("%d %s", status, got)
	}
	if n, _ := rerankUsage(map[string]any{"meta": map[string]any{"tokens": map[string]any{"input_tokens": json.Number("5")}}}); n != 5 {
		t.Errorf("siliconflow usage %d", n)
	}
	if n := rerankSpec.units(nil, map[string]any{}); n != 1 {
		t.Errorf("default units %d", n)
	}
}

// local calls a local endpoint with the given peer address.
func local(srv *Server, path, peer, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.RemoteAddr = peer
	if token != "" {
		r.Header.Set("authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	return w
}

func TestLocalEndpointsNeedLoopbackAndGroupKey(t *testing.T) {
	_, srv, _ := fixture(t, "openai", logAll, reply(`{}`))
	for _, path := range []string{"/api/group-info", "/api/notify", "/mcp"} {
		if w := local(srv, path, "192.168.1.5:5000", "g", `{}`); w.Code != 403 {
			t.Errorf("%s non-loopback: %d", path, w.Code)
		}
		if w := local(srv, path, "127.0.0.1:5000", "", `{}`); w.Code != 401 {
			t.Errorf("%s no token: %d", path, w.Code)
		}
	}
	for _, path := range []string{"/api/notify", "/mcp"} {
		if w := local(srv, path, "[::1]:5000", "nope", `{}`); w.Code != 401 {
			t.Errorf("%s unknown group: %d", path, w.Code)
		}
	}
	w := local(srv, "/api/group-info", "127.0.0.1:1", "nope", "")
	eq(t, "unknown group info", w.Body.String(), `{"applicable":false,"balance":0.0,"spent":0.0,"coding_window_cost":0.0,"coding_plan":[],"requests":0,"success_rate":0.0,"cache_rate":0.0,"total_tokens":0,"currency":"","balance_days_remaining":null,"balance_level":"neutral","group_name":null,"last_platform_name":null}`)
	w = local(srv, "/api/notify", "127.0.0.1:1", "g", `{"type":"task_complete"}`)
	eq(t, "notify", w.Body.String(), `{"dispatched":true,"title":"","body":"","tts":false,"popup":false,"sound":false,"inbox":false,"inbox_id":null}`)
	if w := local(srv, "/api/notify", "127.0.0.1:1", "g", `{`); w.Code != 400 || !strings.HasPrefix(w.Body.String(), "invalid body: ") {
		t.Errorf("notify bad body: %d %s", w.Code, w.Body.String())
	}
}

func TestMCPProtocol(t *testing.T) {
	d, srv, _ := fixture(t, "openai", logAll, reply(`{}`))
	w := local(srv, "/mcp", "127.0.0.1:1", "g", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	eq(t, "initialize", w.Body.String(), `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-03-26","capabilities":{"tools":{}},"serverInfo":{"name":"aidog","version":"0.1.23"}}}`)
	if w := local(srv, "/mcp", "127.0.0.1:1", "g", `{"jsonrpc":"2.0","method":"notifications/initialized"}`); w.Code != 202 {
		t.Errorf("notification: %d", w.Code)
	}
	if w := local(srv, "/mcp", "127.0.0.1:1", "g", `nope`); !strings.Contains(w.Body.String(), `"code":-32700`) {
		t.Errorf("parse error: %s", w.Body.String())
	}
	w = local(srv, "/mcp", "127.0.0.1:1", "g", `{"jsonrpc":"2.0","id":"x","method":"tools/call","params":{"name":"nope"}}`)
	eq(t, "unknown tool", w.Body.String(), `{"jsonrpc":"2.0","id":"x","error":{"code":-32602,"message":"Unknown tool","data":"nope"}}`)
	dbExec(t, d, true, `INSERT INTO setting (scope, key, value) VALUES ('mcp_tools', 'settings', '{"fetch":{"enabled":false}}')`)
	w = local(srv, "/mcp", "127.0.0.1:1", "g", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"web_fetch","arguments":{"url":"http://127.0.0.1:1/x"}}}`)
	if !strings.Contains(w.Body.String(), `"isError":true`) {
		t.Errorf("disabled fetch: %s", w.Body.String())
	}
	var tool, trigger, query string
	var success bool
	if err := d.Log.Read.QueryRow("SELECT tool, trigger, query, success FROM tool_log").Scan(&tool, &trigger, &query, &success); err != nil {
		t.Fatal(err)
	}
	eq(t, "tool_log", tool+" "+trigger+" "+query, "web_fetch mcp http://127.0.0.1:1/x")
	dbExec(t, d, true, `INSERT INTO setting (scope, key, value) VALUES ('global', 'workbench_enabled_mcp', 'false')`)
	if w := local(srv, "/mcp", "127.0.0.1:1", "g", `{}`); w.Code != 404 {
		t.Errorf("workbench off: %d", w.Code)
	}
}

func TestWebFetchTakeoverWritesNoProxyLog(t *testing.T) {
	var calls atomic.Int32
	d, srv, _ := fixture(t, "anthropic", logAll, func(w http.ResponseWriter, r *http.Request) { calls.Add(1) })
	dbExec(t, d, true, `INSERT INTO setting (scope, key, value) VALUES ('mcp_tools', 'settings', '{"fetch":{"enabled":false}}')`)
	body := `{"model":"claude-x","max_tokens":8,"tools":[{"type":"web_fetch_20250910","name":"web_fetch","blocked_domains":["evil.test"]}],"messages":[{"role":"user","content":"read https://evil.test/a."}]}`
	_, _, got := post(t, srv, "/v1/messages", "g", body)
	if !strings.Contains(got, `"error_code":"url_not_allowed"`) || !strings.Contains(got, `"web_fetch_requests":1`) {
		t.Fatalf("blocked: %s", got)
	}
	_, _, got = post(t, srv, "/v1/messages", "g", strings.Replace(body, "evil.test/a", "ok.test/a", 1))
	if !strings.Contains(got, `"error_code":"url_not_accessible"`) {
		t.Fatalf("disabled fetch: %s", got)
	}
	srv.Close()
	var n int
	d.Log.Read.QueryRow("SELECT COUNT(*) FROM proxy_log").Scan(&n)
	var logged int
	d.Log.Read.QueryRow("SELECT COUNT(*) FROM tool_log WHERE trigger = 'gateway' AND platform = 'p'").Scan(&logged)
	if n != 0 || logged != 1 || calls.Load() != 0 {
		t.Errorf("proxy_log %d tool_log %d upstream calls %d", n, logged, calls.Load())
	}
}

func TestShouldUseProxy(t *testing.T) {
	on, off, blank := `{"proxy_enabled":true}`, `{"proxy_enabled":false}`, "  "
	set := proxyClient{Host: "127.0.0.1", Port: 7890}
	for _, c := range []struct {
		p     proxyClient
		extra *string
		want  bool
	}{
		{set, &on, true}, {set, &off, false}, {set, &blank, false}, {set, nil, false},
		{proxyClient{Host: "127.0.0.1", OthersEnabled: true}, nil, true},
		{proxyClient{Host: " ", OthersEnabled: true}, &on, false},
	} {
		if got := shouldUseProxy(c.p, c.extra); got != c.want {
			t.Errorf("%+v %v: %v", c.p, c.extra, got)
		}
	}
	l := parseNoProxy(defaultNoProxy)
	for host, want := range map[string]bool{"127.0.0.1": true, "localhost": true, "10.2.3.4": true, "[::1]": true, "api.deepseek.com": true,
		"deepseek.com": true, "foo.cn": true, "api.openai.com": false, "notdeepseek.com": false, "8.8.8.8": false} {
		if l.contains(host) != want {
			t.Errorf("no_proxy %s: %v", host, !want)
		}
	}
	if !parseNoProxy("*").contains("x.y") || parseNoProxy("*").contains("1.2.3.4") {
		t.Error("wildcard")
	}
}

// fakeSocks5 accepts a no-auth CONNECT and splices to the requested address.
func fakeSocks5(t *testing.T, hits *atomic.Int32) string {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lis.Close() })
	go func() {
		for {
			c, err := lis.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				buf := make([]byte, 262)
				io.ReadFull(c, buf[:2])
				io.ReadFull(c, buf[:buf[1]])
				c.Write([]byte{5, 0})
				io.ReadFull(c, buf[:4])
				var host string
				switch buf[3] {
				case 1:
					io.ReadFull(c, buf[:4])
					host = net.IP(buf[:4]).String()
				case 3:
					io.ReadFull(c, buf[:1])
					n := int(buf[0])
					io.ReadFull(c, buf[:n])
					host = string(buf[:n])
				}
				io.ReadFull(c, buf[:2])
				port := binary.BigEndian.Uint16(buf[:2])
				up, err := net.Dial("tcp", net.JoinHostPort(host, itoa(int(port))))
				if err != nil {
					c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
					return
				}
				defer up.Close()
				hits.Add(1)
				c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
				go io.Copy(up, c)
				io.Copy(c, up)
			}()
		}
	}()
	return lis.Addr().String()
}

func TestPlatformProxySocks5(t *testing.T) {
	var hits atomic.Int32
	d, srv, up := fixture(t, "openai", logAll, reply(`{"id":"x","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`))
	host, port, _ := net.SplitHostPort(fakeSocks5(t, &hits))
	dbExec(t, d, true, `INSERT INTO setting (scope, key, value) VALUES ('proxy', 'proxy_client', ?)`,
		`{"proxy_type":"socks5","host":"`+host+`","port":`+port+`,"no_proxy":"example.invalid"}`)
	if status, _, got := post(t, srv, "/v1/chat/completions", "g", chat("hi")); status != 200 || hits.Load() != 0 {
		t.Fatalf("proxy off: %d %s hits=%d", status, got, hits.Load())
	}
	dbExec(t, d, false, `UPDATE platform SET extra = '{"proxy_enabled":true}' WHERE id = 1`)
	router.InvalidatePlatforms(d)
	if status, _, got := post(t, srv, "/v1/chat/completions", "g", chat("hi")); status != 200 || hits.Load() != 1 || up.body == "" {
		t.Fatalf("proxy on: %d %s hits=%d", status, got, hits.Load())
	}
	dbExec(t, d, true, `UPDATE setting SET value = ? WHERE key = 'proxy_client'`, `{"proxy_type":"socks5","host":"`+host+`","port":`+port+`}`)
	if status, _, _ := post(t, srv, "/v1/chat/completions", "g", chat("hi")); status != 200 || hits.Load() != 1 {
		t.Fatalf("default no_proxy keeps 127.0.0.1 direct: hits=%d", hits.Load())
	}
}

func TestPassthroughPlatformRelays(t *testing.T) {
	d, srv, up := fixture(t, "openai", logAll, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("x-up", "1")
		w.WriteHeader(201)
		io.WriteString(w, `{"usage":{"prompt_tokens":3,"completion_tokens":2}}`)
	})
	dbExec(t, d, false, `UPDATE platform SET platform_type = 'passthrough' WHERE id = 1`)
	status, h, got := post(t, srv, "/proxy/anything/here?api_key=g&x=1", "g", `not json`)
	if status != 201 || h.Get("x-up") != "1" || got != `{"usage":{"prompt_tokens":3,"completion_tokens":2}}` {
		t.Fatalf("%d %v %s", status, h, got)
	}
	if up.path != "/v1/anything/here" || up.header.Get("authorization") != "Bearer sk-real-key" || up.body != "not json" {
		t.Fatalf("upstream %s %v %s", up.path, up.header, up.body)
	}
	srv.Close()
	row := strings.Join(one(t, d, "source_protocol, input_tokens, output_tokens, status_code, upstream_request_url"), " ")
	if !strings.HasPrefix(row, "passthrough 3 2 201 http://") || !strings.HasSuffix(row, "/v1/anything/here?x=1") {
		t.Errorf("row %s", row)
	}
}

// Messages observed from the frozen Rust kernel (serde_json) for the same bodies.
func TestSerdeErrorWording(t *testing.T) {
	for raw, want := range map[string]string{
		"{nope":     "key must be a string at line 1 column 2",
		"nope":      "expected ident at line 1 column 2",
		"{":         "EOF while parsing an object at line 1 column 1",
		"":          "EOF while parsing a value at line 1 column 0",
		"[1,":       "EOF while parsing a value at line 1 column 3",
		"{\"a\" 1}": "expected `:` at line 1 column 6",
		"[1 2]":     "expected `,` or `]` at line 1 column 4",
		"{} x":      "trailing characters at line 1 column 4",
	} {
		if got := serdeError([]byte(raw)); got != want {
			t.Errorf("%q: %q, want %q", raw, got, want)
		}
	}
}
