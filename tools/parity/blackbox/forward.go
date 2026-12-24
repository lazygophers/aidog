package main

// -forward mode: same-protocol forwarding without the management API on side B.
// Kernel A seeds its data through /api/rpc, its HOME is copied for B, then A and B run one after
// the other on the same port against an in-process capture upstream. Upstream requests, client
// responses and proxy_log rows (read straight from log.db) are compared.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

type upReq struct {
	Line    string
	Headers []string
	Body    string
}

type capture struct {
	mu   sync.Mutex
	reqs []upReq
	// reply replaces the default answers when set.
	reply func(http.ResponseWriter, *http.Request, []byte)
	// prepare edits side A's HOME between seeding and the copy for side B.
	prepare func(home string) error
	// queries are run against platform.db ("log:" prefix: log.db) after each side and compared.
	queries []string
	// extra adds lines to each side's state after it ran.
	extra func() []string
	// before runs ahead of each request while the side's kernel is up; base is "" on side B,
	// which has no management API.
	before func(name, base, home string) error
	// restartAfter reports whether side B's kernel restarts after before wrote for name.
	restartAfter func(name string) bool
}

func (c *capture) take() []upReq {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.reqs
	c.reqs = nil
	return out
}

func (c *capture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	u := upReq{Line: r.Method + " " + r.URL.RequestURI(), Body: string(body)}
	u.Headers = append(u.Headers, "host: "+r.Host, "content-length: "+strconv.FormatInt(r.ContentLength, 10))
	for k, vs := range r.Header {
		for _, v := range vs {
			u.Headers = append(u.Headers, strings.ToLower(k)+": "+v)
		}
	}
	sort.Strings(u.Headers)
	c.mu.Lock()
	c.reqs = append(c.reqs, u)
	c.mu.Unlock()

	if c.reply != nil {
		w.Header().Set("date", "Mon, 01 Jan 2024 00:00:00 GMT")
		c.reply(w, r, body)
		return
	}
	var in struct{ Stream bool }
	_ = json.Unmarshal(body, &in)
	anthropic := strings.HasSuffix(r.URL.Path, "/messages")
	w.Header().Set("date", "Mon, 01 Jan 2024 00:00:00 GMT")
	w.Header().Set("x-fake-upstream", "1")
	// Routing scenarios: the api key names the behaviour, a "nomodel" model is unknown.
	key := r.Header.Get("authorization")
	for status, msg := range map[string]string{"500": "boom", "401": "bad key", "429": "slow down"} {
		if strings.HasSuffix(key, "-"+status) {
			w.Header().Set("content-type", "application/json")
			code, _ := strconv.Atoi(status)
			w.WriteHeader(code)
			fmt.Fprintf(w, `{"error":{"message":"%s"}}`, msg)
			return
		}
	}
	if bytes.Contains(body, []byte("nomodel")) {
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(404)
		io.WriteString(w, `{"error":{"code":"model_not_found","message":"model not found"}}`)
		return
	}
	if r.Header.Get("anthropic-beta") != "" {
		w.WriteHeader(400)
		io.WriteString(w, `{"error":{"message":"unknown beta"}}`)
		return
	}
	if bytes.Contains(body, []byte("please-400")) {
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(400)
		io.WriteString(w, `{"error":{"type":"invalid_request_error","message":"bad request from fake upstream"}}`)
		return
	}
	if !in.Stream {
		w.Header().Set("content-type", "application/json")
		if anthropic {
			io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"mock-claude","content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","usage":{"input_tokens":11,"output_tokens":7,"cache_read_input_tokens":3,"cache_creation_input_tokens":2}}`)
		} else {
			io.WriteString(w, `{"id":"chatcmpl-1","object":"chat.completion","model":"mock-gpt","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18,"prompt_tokens_details":{"cached_tokens":3}}}`)
		}
		return
	}
	w.Header().Set("content-type", "text/event-stream")
	events := []string{
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"mock-gpt","choices":[{"index":0,"delta":{"role":"assistant","content":"hel"},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"mock-gpt","choices":[{"index":0,"delta":{"content":"lo"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}}`,
		"data: [DONE]",
	}
	if anthropic {
		events = []string{
			"event: message_start\ndata: " + `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"mock-claude","content":[],"usage":{"input_tokens":11,"output_tokens":1,"cache_read_input_tokens":3}}}`,
			"event: content_block_start\ndata: " + `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			"event: content_block_delta\ndata: " + `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello"}}`,
			"event: content_block_stop\ndata: " + `{"type":"content_block_stop","index":0}`,
			"event: message_delta\ndata: " + `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7}}`,
			"event: message_stop\ndata: " + `{"type":"message_stop"}`,
		}
	}
	for _, e := range events {
		io.WriteString(w, e+"\n\n")
		w.(http.Flusher).Flush()
		time.Sleep(20 * time.Millisecond)
	}
}

// Columns that differ run to run or belong to a later ticket; each one is printed with the result.
var forwardIgnored = map[string]string{
	"id": "random", "created_at": "clock", "updated_at": "clock", "duration_ms": "clock",
}

func forwardRequests() []harness.Request {
	var out []harness.Request
	for _, p := range []struct{ name, path, group, model string }{
		{"openai", "/v1/chat/completions", "fwd-oai", "mock-gpt"},
		{"anthropic", "/v1/messages", "fwd-ant", "mock-claude"},
		{"claude_code", "/v1/messages", "fwd-cc", "mock-claude"},
		{"codex_tui", "/v1/chat/completions", "fwd-cx", "mock-gpt"},
	} {
		for _, stream := range []bool{false, true} {
			h := map[string]string{"authorization": "Bearer " + p.group, "user-agent": "bbox/1.0", "x-custom": "kept"}
			// One request leaves Accept-Encoding out, to compare the gateway's own default.
			if !stream {
				h["accept-encoding"] = "gzip"
			}
			if p.path == "/v1/messages" {
				h["anthropic-version"] = "2023-06-01"
			}
			out = append(out, harness.Request{Name: fmt.Sprintf("%s-stream=%v", p.name, stream), Method: "POST", Path: p.path, Headers: h,
				Body: map[string]any{"model": p.model, "max_tokens": 64, "stream": stream,
					"messages": []any{map[string]any{"role": "user", "content": "say hello"}}}})
		}
		bad := out[len(out)-1]
		bad.Name = p.name + "-upstream-400"
		bad.Body = map[string]any{"model": p.model, "max_tokens": 64, "messages": []any{map[string]any{"role": "user", "content": "please-400"}}}
		out = append(out, bad)
	}
	return out
}

func forwardSeed(base, up string, logUser, logUpstream bool) error {
	call := func(cmd string, args any) (map[string]any, error) {
		v, err := harness.MustRPC(base, cmd, args)
		m, _ := v.(map[string]any)
		return m, err
	}
	if _, err := call("proxy_log_settings_set", map[string]any{"settings": map[string]any{"enabled": true, "log_user_request": logUser, "log_upstream_request": logUpstream}}); err != nil {
		return err
	}
	for _, p := range []struct{ group, proto, url, key, model, client string }{
		{"fwd-oai", "openai", up + "/v1", "sk-fixture-fake-0001", "mock-gpt", "default"},
		{"fwd-ant", "anthropic", up, "sk-ant-fixture-fake-0002", "mock-claude", "default"},
		{"fwd-cc", "anthropic", up, "sk-ant-fixture-fake-0003", "mock-claude", "claude_code"},
		{"fwd-cx", "openai", up + "/v1", "sk-fixture-fake-0004", "mock-gpt", "codex_tui"},
	} {
		pl, err := call("platform_create", map[string]any{"input": map[string]any{
			"name": p.group, "platform_type": p.proto, "base_url": p.url, "api_key": p.key,
			"models":     map[string]any{"default": p.model},
			"endpoints":  []any{map[string]any{"protocol": p.proto, "base_url": p.url, "client_type": p.client}},
			"auto_group": false, "quota_source": "manual"}})
		if err != nil {
			return err
		}
		g, err := call("group_create", map[string]any{"input": map[string]any{
			"name": p.group, "group_key": p.group, "routing_mode": "failover", "source_protocol": p.proto, "model_mappings": []any{}}})
		if err != nil {
			return err
		}
		if _, err := harness.MustRPC(base, "group_set_platforms", map[string]any{"input": map[string]any{
			"group_id": g["id"], "platforms": []any{map[string]any{"platform_id": pl["id"], "priority": 1, "weight": 1}}}}); err != nil {
			return err
		}
	}
	return nil
}

type sideResult struct {
	up    []upReq
	resps []*harness.Response
	rows  []map[string]string
	state []string
}

// numbers re-encodes a JSON column so 5.0 and 5 compare equal (number spelling may differ).
func numbers(s string) string {
	var v any
	if json.Unmarshal([]byte(s), &v) != nil {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// readState formats every row of the queries, one line each.
func readState(home string, queries []string) ([]string, error) {
	os.Setenv("HOME", home)
	os.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	if err != nil {
		return nil, err
	}
	defer d.Close()
	var out []string
	for _, q := range queries {
		h := d.Platform.Read
		if rest, ok := strings.CutPrefix(q, "redaction:"); ok {
			h, q = d.Redaction, rest
		}
		if rest, ok := strings.CutPrefix(q, "log:"); ok {
			h, q = d.Log.Read, rest
		}
		rs, err := h.Query(q)
		if err != nil {
			return nil, err
		}
		cols, err := rs.Columns()
		if err != nil {
			return nil, err
		}
		for rs.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rs.Scan(ptrs...); err != nil {
				return nil, err
			}
			line := ""
			for i, v := range vals {
				line += cols[i] + "=" + numbers(fmt.Sprint(v)) + " "
			}
			out = append(out, line)
		}
		if err := rs.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func readRows(home string) ([]map[string]string, error) {
	os.Setenv("HOME", home)
	os.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	if err != nil {
		return nil, err
	}
	defer d.Close()
	rs, err := d.Log.Read.Query("SELECT * FROM proxy_log ORDER BY created_at, rowid")
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	cols, err := rs.Columns()
	if err != nil {
		return nil, err
	}
	var out []map[string]string
	for rs.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rs.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := map[string]string{}
		for i, c := range cols {
			if b, ok := vals[i].([]byte); ok {
				s, err := db.DecodeLarge(b)
				if err != nil {
					return nil, err
				}
				row[c] = s
				continue
			}
			row[c] = fmt.Sprint(vals[i])
		}
		out = append(out, row)
	}
	return out, rs.Err()
}

func copyHome(src, dst string) error {
	return os.CopyFS(dst, os.DirFS(src))
}

func runForward(binA, binB string, port, mockPort int, dumpPath string, logUser, logUpstream bool,
	reqs []harness.Request, seed func(string, string, bool, bool) error, cp *capture) (int, error) {
	homeA, err := os.MkdirTemp("", "aidog-fwd-a-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(homeA)
	homeB := homeA + "-b"
	defer os.RemoveAll(homeB)
	lis, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", mockPort))
	if err != nil {
		return 0, err
	}
	srv := &http.Server{Handler: cp}
	go srv.Serve(lis)
	defer srv.Close()

	k, err := harness.StartKernel(binA, homeA, port)
	if err != nil {
		return 0, err
	}
	err = seed(k.Base(), fmt.Sprintf("http://127.0.0.1:%d", mockPort), logUser, logUpstream)
	if e := k.Stop(); err == nil {
		err = e
	}
	if err != nil {
		return 0, fmt.Errorf("seed: %w", err)
	}
	if cp.prepare != nil {
		if err := cp.prepare(homeA); err != nil {
			return 0, fmt.Errorf("prepare: %w", err)
		}
	}
	if err := copyHome(homeA, homeB); err != nil {
		return 0, err
	}

	var sides [2]sideResult
	for i, s := range []struct{ bin, home string }{{binA, homeA}, {binB, homeB}} {
		k, err := harness.StartKernel(s.bin, s.home, port)
		if err != nil {
			return 0, fmt.Errorf("side %d: %w", i, err)
		}
		cp.take()
		for _, r := range reqs {
			if strings.HasPrefix(r.Name, "later:") {
				time.Sleep(1500 * time.Millisecond) // past the one second breaker and cooldown windows
			}
			if cp.before != nil {
				api := k.Base()
				if i != 0 {
					api = ""
				}
				if err := cp.before(r.Name, api, s.home); err != nil {
					k.Stop()
					return 0, fmt.Errorf("side %d %s before: %w", i, r.Name, err)
				}
				// The Go kernel caches settings like Rust and has no settings_set yet: what the
				// hook wrote straight into its database takes effect after a restart.
				if i != 0 && cp.restartAfter != nil && cp.restartAfter(r.Name) {
					if err := k.Stop(); err != nil {
						return 0, fmt.Errorf("side %d %s restart: %w", i, r.Name, err)
					}
					if k, err = harness.StartKernel(s.bin, s.home, port); err != nil {
						return 0, fmt.Errorf("side %d %s restart: %w", i, r.Name, err)
					}
				}
			}
			sent := time.Now()
			resp, err := harness.Send(k.Base(), r)
			if d := time.Since(sent); d > 3*time.Second {
				fmt.Fprintf(os.Stderr, "slow: side %d %s %s\n", i, r.Name, d.Round(time.Millisecond))
			}
			if err != nil {
				k.Stop()
				return 0, fmt.Errorf("side %d %s: %w", i, r.Name, err)
			}
			sides[i].resps = append(sides[i].resps, resp)
			time.Sleep(700 * time.Millisecond) // async log writer
		}
		if err := k.Stop(); err != nil {
			return 0, err
		}
		sides[i].up = cp.take()
		if sides[i].rows, err = readRows(s.home); err != nil {
			return 0, fmt.Errorf("side %d rows: %w", i, err)
		}
		if sides[i].state, err = readState(s.home, cp.queries); err != nil {
			return 0, fmt.Errorf("side %d state: %w", i, err)
		}
		if cp.extra != nil {
			sides[i].state = append(sides[i].state, cp.extra()...)
		}
		home := []byte(s.home)
		for j := range sides[i].rows {
			for c, v := range sides[i].rows[j] {
				sides[i].rows[j][c] = string(bytes.ReplaceAll([]byte(v), home, []byte("<HOME>")))
			}
		}
	}
	if dumpPath != "" {
		var sb bytes.Buffer
		for i, s := range sides {
			fmt.Fprintf(&sb, "===== side %d\n", i)
			for _, u := range s.up {
				fmt.Fprintf(&sb, "UP %s\n  %s\n  BODY %s\n", u.Line, strings.Join(u.Headers, "\n  "), u.Body)
			}
			for _, r := range s.resps {
				h, _ := json.Marshal(r.Headers)
				fmt.Fprintf(&sb, "RESP %d %s\n%s\n", r.Status, h, r.Body)
			}
			for _, row := range s.rows {
				h, _ := json.Marshal(row)
				fmt.Fprintf(&sb, "ROW %s\n", h)
			}
		}
		if err := os.WriteFile(dumpPath, sb.Bytes(), 0o600); err != nil {
			return 0, err
		}
	}
	return compareForward(reqs, sides), nil
}

func compareForward(reqs []harness.Request, s [2]sideResult) int {
	var diffs []string
	add := func(f string, a ...any) { diffs = append(diffs, fmt.Sprintf(f, a...)) }
	eq := func(what, a, b string) {
		if a != b {
			add("%s:\n      A: %s\n      B: %s", what, clip(a), clip(b))
		}
	}
	if len(s[0].up) != len(s[1].up) {
		add("upstream request count A=%d B=%d", len(s[0].up), len(s[1].up))
	}
	for i := 0; i < len(s[0].up) && i < len(s[1].up); i++ {
		a, b := s[0].up[i], s[1].up[i]
		eq(fmt.Sprintf("upstream %d line", i), a.Line, b.Line)
		eq(fmt.Sprintf("upstream %d headers", i), wsKey.ReplaceAllString(strings.Join(a.Headers, " | "), "sec-websocket-key: <KEY>"), wsKey.ReplaceAllString(strings.Join(b.Headers, " | "), "sec-websocket-key: <KEY>"))
		eq(fmt.Sprintf("upstream %d body (JSON)", i), canon(a.Body), canon(b.Body))
	}
	for i := range reqs {
		a, b := s[0].resps[i], s[1].resps[i]
		n := reqs[i].Name
		eq(n+" status", strconv.Itoa(a.Status), strconv.Itoa(b.Status))
		ha, hb := respHeaders(a.Headers), respHeaders(b.Headers)
		if transportErr.Match(a.Body) && transportErr.Match(b.Body) { // the length follows the masked text
			ha, hb = lengthRe.ReplaceAllString(ha, ""), lengthRe.ReplaceAllString(hb, "")
		}
		eq(n+" headers", ha, hb)
		eq(n+" body", canon(string(a.Body)), canon(string(b.Body)))
	}
	want := 0
	for _, r := range reqs {
		if !strings.HasPrefix(r.Name, "nolog:") {
			want++
		}
	}
	if len(s[0].rows) != want || len(s[1].rows) != want {
		add("proxy_log row count A=%d B=%d, want %d", len(s[0].rows), len(s[1].rows), want)
	}
	for i := 0; i < len(s[0].rows) && i < len(s[1].rows); i++ {
		var cols []string
		for c := range s[0].rows[i] {
			cols = append(cols, c)
		}
		sort.Strings(cols)
		for _, c := range cols {
			if _, skip := forwardIgnored[c]; skip {
				continue
			}
			x, y := canon(s[0].rows[i][c]), canon(s[1].rows[i][c])
			eq(fmt.Sprintf("row %d %s", i, c), x, y)
		}
	}
	eq("platform state", strconv.Itoa(len(s[0].state))+" rows", strconv.Itoa(len(s[1].state))+" rows")
	for i := 0; i < len(s[0].state) && i < len(s[1].state); i++ {
		eq(fmt.Sprintf("state %d", i), stable(s[0].state[i]), stable(s[1].state[i]))
	}
	fmt.Printf("compared: %d platform state rows\n", len(s[0].state))
	fmt.Printf("compared: %d requests, %d/%d upstream requests, %d/%d proxy_log rows\n", len(reqs), len(s[0].up), len(s[1].up), len(s[0].rows), len(s[1].rows))
	var ig []string
	for c, why := range forwardIgnored {
		ig = append(ig, c+" ("+why+")")
	}
	sort.Strings(ig)
	fmt.Println("ignored proxy_log columns:", strings.Join(ig, ", "))
	fmt.Println("ignored client response header: x-aidog-trace (sent by debug builds of Rust only)")
	for _, d := range diffs {
		fmt.Println("DIFF", d)
	}
	return len(diffs)
}

var (
	maskTail  = regexp.MustCompile(`[0-9a-f]+\}\}( and | \\?")`) // the rest of a placeholder split across chunks
	maskMid   = regexp.MustCompile(`":"[0-9a-f]{16,}"`)
	cacheUUID = regexp.MustCompile(`(aidog-[\w.]+(?:-[\w.]+)*?)-[0-9a-f]{32}`)
	// ids of answers the gateway makes itself (web tool takeover)
	selfIDs = regexp.MustCompile(`\b(srvtoolu|msg)_[0-9a-f]{32}\b`)
	// clock values of web tool answers and of tool_log.engines
	webClock  = regexp.MustCompile(`(latency_ms\\?":|retrieved_at\\?":\\?")[0-9TZ:-]+`)
	mockIDs   = regexp.MustCompile(`\bmock-[0-9a-f]{32}\b`)
	createdAt = regexp.MustCompile(`"created":1\d{9}\b`)
	wsKey     = regexp.MustCompile(`sec-websocket-key: [A-Za-z0-9+/=]+`)
	// transport error text of an https fetch (reqwest vs Go net wording is an allowed difference)
	lengthRe     = regexp.MustCompile(`content-length: \d+`)
	transportErr = regexp.MustCompile(`request: (error sending request for url \(https://[^)]*\)|Get \\?"https://[^"\\]*\\?": Forbidden)`)
)

// stable masks the random ids of reversible placeholders and of Kimi's per-call cache key.
func stable(s string) string {
	s = randMask.ReplaceAllString(s, "PII_MASK_<ID>")
	s = maskTail.ReplaceAllString(s, "<ID>}}$1")
	s = maskMid.ReplaceAllString(s, `":"<ID>"`)
	s = selfIDs.ReplaceAllString(s, "${1}_<ID>")
	s = webClock.ReplaceAllString(s, "${1}0")
	s = transportErr.ReplaceAllString(s, "request: <transport error>")
	s = mockIDs.ReplaceAllString(s, "mock-<ID>")
	s = createdAt.ReplaceAllString(s, `"created":0`)
	s = wsKey.ReplaceAllString(s, "sec-websocket-key: <KEY>")
	return cacheUUID.ReplaceAllString(s, "$1-<ID>")
}

// canon re-encodes JSON with sorted keys (field order / escaping are allowed differences) and
// masks ts / duration / ttfb / eval timings inside it; non-JSON text is returned unchanged.
func canon(s string) string {
	// Reversible placeholders carry a random id.
	s = stable(s)
	if strings.HasPrefix(s, "data:") || strings.HasPrefix(s, "event:") {
		lines := strings.Split(s, "\n")
		for i, l := range lines {
			if d, ok := strings.CutPrefix(l, "data: "); ok {
				lines[i] = "data: " + canon(d)
			}
		}
		return strings.Join(lines, "\n")
	}
	var v any
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	if d.Decode(&v) != nil || d.More() {
		return s
	}
	switch v.(type) {
	case map[string]any, []any:
	default:
		return s
	}
	b, _ := json.Marshal(inner(harness.MaskKeys(v, timingKeys)))
	return string(b)
}

func respHeaders(h http.Header) string {
	var out []string
	for k, vs := range h {
		k = strings.ToLower(k)
		for _, v := range vs {
			if k == "x-aidog-trace" {
				continue
			}
			// The fake upstream sends a fixed date; answers made by the proxy carry the clock.
			if k == "date" && v != "Mon, 01 Jan 2024 00:00:00 GMT" {
				v = "*"
			}
			// Seconds left until a window frees: one second of rounding depends on timing.
			if k == "retry-after" {
				if n, err := strconv.Atoi(v); err == nil {
					v = "~" + strconv.Itoa((n+2)/5*5)
				}
			}
			out = append(out, k+": "+v)
		}
	}
	sort.Strings(out)
	return strings.Join(out, " | ")
}
