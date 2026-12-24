package main

// Plugin protocol conversion comparison, run by hand:
//
//	BLACKBOX_A=<rust kernel> BLACKBOX_B=<go kernel> go test -run TestPlugins -v ./tools/parity/blackbox

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/pluginproto/wasmfix"
	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

var pluginEntries = []wasmfix.Entry{
	{Code: "acme/demo", Protocols: []string{"anthropic"}},
	{Code: "acme/oai", Protocols: []string{"openai"}},
	{Code: "acme/reject", Protocols: []string{"anthropic"}, Policy: "reject"},
	{Code: "acme/omit", Protocols: []string{"anthropic"}, Policy: "omit"},
	{Code: "acme/badreq", Protocols: []string{"anthropic"}, Broken: "convert_request"},
	{Code: "acme/badresp", Protocols: []string{"anthropic"}, Broken: "convert_response"},
	{Code: "acme/badsse", Protocols: []string{"anthropic"}, Broken: "parse_sse"},
	{Code: "acme/raw", Protocols: []string{"acme_native"}},
	{Code: "acme/call", Protocols: []string{"anthropic"}, PerRequest: true},
}

func pluginSeed(base, up string, logUser, logUpstream bool) error {
	entries := append([]wasmfix.Entry(nil), pluginEntries...)
	for i := range entries {
		entries[i].BaseURL = up
	}
	manifest, module := wasmfix.Package(entries)
	dir, err := os.MkdirTemp("", "aidog-plugin-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	for file, data := range map[string][]byte{"module.wasm": module, "package.json": manifest} {
		if err := os.WriteFile(filepath.Join(dir, file), data, 0o644); err != nil {
			return err
		}
	}
	call := func(cmd string, args any) (map[string]any, error) {
		v, err := harness.MustRPC(base, cmd, args)
		m, _ := v.(map[string]any)
		return m, err
	}
	if _, err := call("proxy_log_settings_set", map[string]any{"settings": map[string]any{"enabled": true, "log_user_request": logUser, "log_upstream_request": logUpstream}}); err != nil {
		return err
	}
	sum := sha256.Sum256(manifest)
	if _, err := call("plugin_install", map[string]any{"input": map[string]any{"path": dir, "confirm_sha256": hex.EncodeToString(sum[:])}}); err != nil {
		return err
	}
	for _, e := range entries {
		group := strings.TrimPrefix(e.Code, "acme/")
		pl, err := call("platform_create", map[string]any{"input": map[string]any{
			"name": group, "platform_type": e.Code, "base_url": up, "api_key": "sk-fixture-fake-0001",
			"models":     map[string]any{"default": wasmfix.Model},
			"endpoints":  []any{map[string]any{"protocol": e.Protocols[0], "base_url": up}},
			"auto_group": false, "quota_source": "manual"}})
		if err != nil {
			return err
		}
		g, err := call("group_create", map[string]any{"input": map[string]any{
			"name": group, "group_key": group, "routing_mode": "failover", "source_protocol": "anthropic", "model_mappings": []any{}}})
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

func pluginReply(w http.ResponseWriter, r *http.Request, body []byte) {
	if !strings.Contains(string(body), `"stream":true`) {
		w.Header().Set("content-type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/chat/completions") {
			io.WriteString(w, `{"id":"c1","object":"chat.completion","model":"up-model","choices":[{"index":0,"message":{"role":"assistant","content":"raw"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`)
		} else {
			io.WriteString(w, `{"id":"m1","type":"message","role":"assistant","model":"up-model","content":[{"type":"text","text":"raw"}],"usage":{"input_tokens":3,"output_tokens":2}}`)
		}
		return
	}
	w.Header().Set("content-type", "text/event-stream")
	for _, n := range []string{"1", "2", "3"} {
		io.WriteString(w, "event: "+n+"\ndata: {\"model\":\"up-model\",\"usage\":{\"input_tokens\":5,\"output_tokens\":6}}\n\n")
		w.(http.Flusher).Flush()
		time.Sleep(20 * time.Millisecond)
	}
	if strings.Contains(string(body), "make-cut") {
		io.WriteString(w, "event: 1\ndata: {")
	}
}

func pluginRequests() []harness.Request {
	var out []harness.Request
	add := func(name, group, path, text string, extra map[string]any) {
		body := map[string]any{"model": "asked-model", "max_tokens": 64, "temperature": 0.5, "messages": []any{map[string]any{"role": "user", "content": text}}}
		if strings.HasSuffix(path, "/responses") {
			body = map[string]any{"model": "asked-model", "input": text}
		}
		for k, v := range extra {
			body[k] = v
		}
		out = append(out, harness.Request{Name: name, Method: "POST", Path: path, Body: body,
			Headers: map[string]string{"authorization": "Bearer " + group, "user-agent": "bbox/1.0", "accept-encoding": "gzip"}})
	}
	const chat, messages = "/v1/chat/completions", "/v1/messages"
	stream := map[string]any{"stream": true}
	add("cross", "demo", chat, "hi", nil)
	add("cross-tools", "demo", chat, "hi", map[string]any{"stop": "x", "seed": 3, "tool_choice": "auto",
		"tools": []any{map[string]any{"type": "function", "function": map[string]any{"name": "f", "parameters": map[string]any{"type": "object"}}}}})
	add("cross-stream", "demo", chat, "hi", stream)
	add("cross-stream-responses", "demo", "/v1/responses", "hi", stream)
	add("cross-responses", "demo", "/v1/responses", "hi", nil)
	add("same-protocol", "demo", messages, "hi", nil)
	add("same-protocol-stream", "demo", messages, "hi", stream)
	add("claude-to-openai", "oai", messages, "hi", nil)
	add("claude-to-openai-stream", "oai", messages, "hi", stream)
	add("reject", "reject", chat, "hi", map[string]any{"zeta": 1, "alpha": 2})
	add("reject-nothing-extra", "reject", chat, "hi", nil)
	add("omit", "omit", chat, "hi", map[string]any{"zeta": 1})
	add("bad-request", "badreq", chat, "hi", nil)
	add("bad-response", "badresp", chat, "hi", nil)
	add("raw", "raw", messages, "hi", nil)
	add("raw-chat", "raw", chat, "hi", nil)
	add("raw-stream", "raw", chat, "hi", stream)
	add("per-request", "call", chat, "hi", nil)
	add("upstream-400", "demo", chat, "please-400", nil)
	return out
}

func TestPlugins(t *testing.T) {
	a, b := os.Getenv("BLACKBOX_A"), os.Getenv("BLACKBOX_B")
	if a == "" || b == "" {
		t.Skip("BLACKBOX_A and BLACKBOX_B are not set")
	}
	reply := func(w http.ResponseWriter, r *http.Request, body []byte) {
		if strings.Contains(string(body), "please-400") {
			w.Header().Set("content-type", "application/json")
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"type":"invalid_request_error","message":"bad request from fake upstream"}}`)
			return
		}
		pluginReply(w, r, body)
	}
	n, err := runForward(a, b, 19840, 18840, os.Getenv("BLACKBOX_DUMP"), true, true, pluginRequests(), pluginSeed, &capture{reply: reply})
	if err != nil {
		t.Fatal(err)
	}
	if n > 0 {
		t.Fatalf("%d difference(s)", n)
	}
}

// A stream the plugin cannot convert is cut off, which the request runner reports as an error:
// these two compare the partial answer and the row themselves.
func TestPluginsCutStreams(t *testing.T) {
	a, b := os.Getenv("BLACKBOX_A"), os.Getenv("BLACKBOX_B")
	if a == "" || b == "" {
		t.Skip("BLACKBOX_A and BLACKBOX_B are not set")
	}
	const port, mockPort = 19841, 18841
	up := &http.Server{Addr: "127.0.0.1:18841", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		pluginReply(w, r, body)
	})}
	go up.ListenAndServe()
	defer up.Close()
	homeA := t.TempDir()
	homeB := t.TempDir() + "/b"
	k, err := harness.StartKernel(a, homeA, port)
	if err != nil {
		t.Fatal(err)
	}
	err = pluginSeed(k.Base(), "http://"+up.Addr, true, true)
	k.Stop()
	if err != nil {
		t.Fatal(err)
	}
	if err := copyHome(homeA, homeB); err != nil {
		t.Fatal(err)
	}
	var answers [2][]string
	var rows [2][]map[string]string
	for i, s := range []struct{ bin, home string }{{a, homeA}, {b, homeB}} {
		k, err := harness.StartKernel(s.bin, s.home, port)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct{ group, text string }{{"demo", "make-cut"}, {"badsse", "hi"}} {
			req, _ := http.NewRequest("POST", k.Base()+"/v1/chat/completions",
				strings.NewReader(`{"model":"asked-model","stream":true,"messages":[{"role":"user","content":"`+c.text+`"}]}`))
			req.Header.Set("authorization", "Bearer "+c.group)
			// The kernel restarts between sides: no connection is reused.
			resp, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
			if err != nil {
				// When the first chunk already fails, Rust may drop the connection before the headers.
				t.Logf("side %d %s: %v", i, c.group, err)
				answers[i] = append(answers[i], "200 cut=true ")
				time.Sleep(700 * time.Millisecond)
				continue
			}
			got, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			answers[i] = append(answers[i], fmt.Sprintf("%d cut=%v %s", resp.StatusCode, err != nil, canon(string(got))))
			time.Sleep(700 * time.Millisecond)
		}
		if err := k.Stop(); err != nil {
			t.Fatal(err)
		}
		if rows[i], err = readRows(s.home); err != nil {
			t.Fatal(err)
		}
	}
	for j := range answers[0] {
		if x, y := createdAt.ReplaceAllString(answers[0][j], ""), createdAt.ReplaceAllString(answers[1][j], ""); x != y {
			t.Errorf("answer %d:\nA: %s\nB: %s", j, x, y)
		}
	}
	if len(rows[0]) != len(answers[0]) || len(rows[1]) != len(answers[1]) {
		t.Fatalf("rows A=%d B=%d", len(rows[0]), len(rows[1]))
	}
	for j := range rows[0] {
		for c, v := range rows[0][j] {
			clock := regexp.MustCompile(`"date":"[^"]*"`)
			if _, skip := forwardIgnored[c]; !skip && clock.ReplaceAllString(canon(v), "") != clock.ReplaceAllString(canon(rows[1][j][c]), "") {
				t.Errorf("row %d %s:\nA: %s\nB: %s", j, c, clip(v), clip(rows[1][j][c]))
			}
		}
	}
	t.Logf("compared %d cut streams", len(rows[0]))
}
