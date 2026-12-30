package proxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/db"
)

type seen struct {
	mu     sync.Mutex
	path   string
	header http.Header
	body   string
}

// fixture: a three-file database with one group "g" bound to one platform of the given protocol.
func fixture(t *testing.T, protocol, logging string, upstream http.HandlerFunc) (*db.DB, *Server, *seen) {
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
	s := &seen{}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.path, s.header, s.body = r.URL.Path, r.Header.Clone(), string(b)
		s.mu.Unlock()
		r.Body = io.NopCloser(strings.NewReader(string(b)))
		upstream(w, r)
	}))
	t.Cleanup(up.Close)
	key, err := d.EncryptField("sk-real-key")
	if err != nil {
		t.Fatal(err)
	}
	base := up.URL
	if protocol == "openai" {
		base += "/v1"
	}
	exec := func(q string, args ...any) {
		if _, err := d.Platform.Write.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO platform (id, name, platform_type, base_url, api_key, endpoints) VALUES (1, 'p', ?, ?, ?, ?)`,
		protocol, base, key, `[{"protocol":"`+protocol+`","base_url":"`+base+`","client_type":"default"}]`)
	exec(`INSERT INTO "group" (id, name, group_key, routing_mode, source_protocol, model_mappings, created_at, updated_at) VALUES (1, 'g', 'g', 'failover', ?, '[]', 0, 0)`, protocol)
	exec(`INSERT INTO group_platform (group_id, platform_id, priority) VALUES (1, 1, 1)`)
	if _, err := d.Main.Write.Exec(`INSERT OR REPLACE INTO setting (scope, key, value) VALUES ('proxy', 'logging', ?)`, logging); err != nil {
		t.Fatal(err)
	}
	srv := New(d)
	t.Cleanup(srv.Close)
	return d, srv, s
}

const logAll = `{"log_user_request":true,"log_upstream_request":true}`

func post(t *testing.T, srv *Server, path, token, body string) (int, http.Header, string) {
	t.Helper()
	front := httptest.NewServer(srv)
	defer front.Close()
	req, _ := http.NewRequest("POST", front.URL+path, strings.NewReader(body))
	req.Header.Set("authorization", "Bearer "+token)
	req.Header.Set("user-agent", "curl/8.0")
	req.Header.Set("x-custom", "kept")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(b)
}

// one reads a column list of the only proxy_log row, waiting for its terminal write.
func one(t *testing.T, d *db.DB, cols string) []string {
	t.Helper()
	n := len(strings.Split(cols, ","))
	out := make([]string, n)
	ptr := make([]any, n)
	for i := range out {
		ptr[i] = &out[i]
	}
	var err error
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if err = d.Log.Read.QueryRow("SELECT " + cols + " FROM proxy_log WHERE done = 1").Scan(ptr...); err == nil {
			return out
		}
	}
	t.Errorf("no terminal proxy_log row: %v", err)
	return out
}

func eq(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %q, want %q", what, got, want)
	}
}

func TestForwardOpenAINonStream(t *testing.T) {
	answer := `{"model":"m","choices":[{"message":{"content":"hi"}}],"usage":{"prompt_tokens":11,"completion_tokens":7,"prompt_tokens_details":{"cached_tokens":3}}}`
	d, srv, up := fixture(t, "openai", logAll, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		io.WriteString(w, answer)
	})
	body := `{"model":"m","messages":[{"role":"user","content":"hi"}]}`
	status, _, got := post(t, srv, "/v1/chat/completions", "g", body)
	if status != 200 || got != answer {
		t.Fatalf("status %d body %s", status, got)
	}
	eq(t, "upstream path", up.path, "/v1/chat/completions")
	eq(t, "authorization", up.header.Get("authorization"), "Bearer sk-real-key")
	eq(t, "api-key", up.header.Get("api-key"), "sk-real-key")
	eq(t, "user-agent", up.header.Get("user-agent"), "")
	eq(t, "x-custom", up.header.Get("x-custom"), "kept")
	r := one(t, d, "status_code, input_tokens, output_tokens, cache_tokens, source_protocol, target_protocol, client, request_headers, upstream_request_headers, request_body")
	eq(t, "row", strings.Join(r[:7], ","), "200,8,7,3,openai,openai,curl")
	if strings.Contains(r[7]+r[8], "sk-real-key") || !strings.Contains(r[7], `"authorization":"Bearer [REDACTED]"`) || !strings.Contains(r[8], `"api-key":"[REDACTED]"`) {
		t.Errorf("redaction: %s %s", r[7], r[8])
	}
	eq(t, "request_body", r[9], body)
}

func TestForwardAnthropicStream(t *testing.T) {
	events := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"m\",\"usage\":{\"input_tokens\":11,\"output_tokens\":1}}}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":7}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	d, srv, up := fixture(t, "anthropic", logAll, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		io.WriteString(w, events)
	})
	status, h, got := post(t, srv, "/v1/messages", "g", `{"model":"m","stream":true,"messages":[]}`)
	if status != 200 || got != events {
		t.Fatalf("status %d body %q", status, got)
	}
	eq(t, "cache-control", h.Get("cache-control"), "no-cache")
	eq(t, "upstream path", up.path, "/v1/messages")
	eq(t, "x-api-key", up.header.Get("x-api-key"), "sk-real-key")
	eq(t, "authorization", up.header.Get("authorization"), "")
	r := one(t, d, "status_code, is_stream, input_tokens, output_tokens, user_response_headers, response_body, user_response_body")
	eq(t, "row", strings.Join(r[:5], ","), "200,1,11,7,")
	eq(t, "response_body", r[5], events)
	eq(t, "user_response_body", r[6], events)
}

func TestLoggingOffKeepsMetadata(t *testing.T) {
	d, srv, _ := fixture(t, "openai", `{}`, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"model":"m","choices":[{"message":{}}]}`)
	})
	post(t, srv, "/v1/chat/completions", "g", `{"model":"m","messages":[]}`)
	r := one(t, d, "status_code, group_key, model, request_headers||request_body||request_url||user_response_body||upstream_request_body||response_body||upstream_request_url")
	eq(t, "row", strings.Join(r, ","), "200,g,m,")
}

func TestUnknownGroupIs404(t *testing.T) {
	d, srv, _ := fixture(t, "openai", logAll, func(http.ResponseWriter, *http.Request) { t.Error("reached upstream") })
	status, _, body := post(t, srv, "/v1/chat/completions", "nope", `{"model":"m"}`)
	if status != 404 {
		t.Errorf("status = %d", status)
	}
	eq(t, "body", body, "no matching group for token '[REDACTED]' or path '/v1/chat/completions'")
	eq(t, "status_code", one(t, d, "status_code")[0], "404")
}

func TestUpstreamErrorIsReturned(t *testing.T) {
	d, srv, _ := fixture(t, "openai", logAll, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		io.WriteString(w, `{"error":{"message":"bad"}}`)
	})
	status, _, body := post(t, srv, "/v1/chat/completions", "g", `{"model":"m","messages":[]}`)
	if status != 400 || body != `{"error":{"message":"bad"}}` {
		t.Errorf("status %d body %s", status, body)
	}
	eq(t, "row", strings.Join(one(t, d, "status_code, upstream_status_code"), ","), "400,400")
}

// The body buffer must be unreachable while a long response is still arriving (ADR 0018).
func TestRequestBodyIsReleased(t *testing.T) {
	r := &releaseBody{b: []byte("abc")}
	got, _ := io.ReadAll(r)
	r.Close()
	if string(got) != "abc" || r.b != nil {
		t.Errorf("read %q, buffer kept: %v", got, r.b != nil)
	}
}

func TestSameProtocolBodyRewrites(t *testing.T) {
	_, srv, up := fixture(t, "anthropic", logAll, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"content":[{"type":"text","text":"a"}]}`)
	})
	post(t, srv, "/v1/messages", "g", `{"model":"m","messages":[{"role":"user","content":"u"},{"role":"system","content":"s"},{"role":"assistant","content":[{"type":"thinking","thinking":"x"},{"type":"text","text":"y"}]}]}`)
	eq(t, "upstream body", up.body, `{"messages":[{"content":"u","role":"user"},{"content":"s","role":"user"},{"content":[{"text":"y","type":"text"}],"role":"assistant"}],"model":"m"}`)
}
