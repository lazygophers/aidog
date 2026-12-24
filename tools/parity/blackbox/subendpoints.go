package main

// -subendpoints: the gateway sub-endpoints of ticket 46: images (both dialects), audio, decision,
// standalone search, Responses sub-endpoints, the mock platform, the MCP tool generate_image and
// WebSocket passthrough. The kernels and the fake upstream are those of -forward.

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/coder/websocket"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

func subendpointsReply(w http.ResponseWriter, r *http.Request, body []byte) {
	answer := func(status int, contentType, text string) {
		w.Header().Set("content-type", contentType)
		w.WriteHeader(status)
		io.WriteString(w, text)
	}
	json := "application/json"
	path := r.URL.Path
	switch {
	case strings.EqualFold(r.Header.Get("upgrade"), "websocket"):
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		_ = c.Write(r.Context(), websocket.MessageText, []byte("hello from upstream"))
		_ = c.Close(websocket.StatusNormalClosure, "")
	case strings.HasSuffix(r.Header.Get("authorization"), "-500"):
		answer(500, json, `{"error":{"message":"boom"}}`)
	case strings.Contains(string(body), "moderate-me"):
		answer(400, json, `{"error":{"type":"image_generation_user_error","code":"moderation_blocked","message":"safety"}}`)
	case strings.HasSuffix(path, "/interactions"):
		answer(200, json, `{"steps":[{"content":[{"type":"image","data":"QUJD"}]}],"usage":{"total_input_tokens":3,"total_output_tokens":4}}`)
	case strings.Contains(path, "/images/") && strings.Contains(string(body), "stream-me"):
		answer(200, "text/event-stream", "data: {\"type\":\"image_generation.partial_image\"}\n\ndata: {\"type\":\"image_generation.completed\",\"usage\":{\"input_tokens\":5,\"output_tokens\":9}}\n\n")
	case strings.Contains(path, "/images/"):
		answer(200, json, `{"created":1,"data":[{"url":"http://img.invalid/a.png"},{"b64_json":"QUJD"}],"usage":{"input_tokens":5,"output_tokens":9}}`)
	case strings.HasSuffix(path, "/audio/speech"):
		answer(200, "audio/mpeg", "ID3\x00\x01binary")
	case strings.Contains(path, "/audio/"):
		answer(200, json, `{"text":"hi","duration":12.6,"model":"whisper-up"}`)
	case strings.HasSuffix(path, "/systemone"):
		answer(200, json, `{"id":"gen-1","provider":"p","model":"jev-1","answers":[{"ok":true}],"usage":{"input_tokens":4,"output_tokens":6,"cost":0.25}}`)
	case strings.HasSuffix(path, "/search"):
		answer(200, json, `{"results":[{"title":"t"}]}`)
	case strings.Contains(path, "/responses/"):
		answer(200, json, `{"id":"resp_1","object":"response"}`)
	default:
		answer(404, json, `{"error":{"message":"unexpected path"}}`)
	}
}

func subendpointsRequests() []harness.Request {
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
	post := func(name, path, group string, body map[string]any) harness.Request {
		return harness.Request{Name: name, Method: "POST", Path: path, Headers: h(group), Body: body}
	}
	part := func(name, extra, value string) string {
		return "--B\r\nContent-Disposition: form-data; name=\"" + name + "\"" + extra + "\r\n\r\n" + value + "\r\n"
	}
	form := func(name, path, group string, parts ...string) harness.Request {
		return harness.Request{Name: name, Method: "POST", Path: path, Headers: h(group, "content-type", "multipart/form-data; boundary=B"),
			Raw: strings.Join(parts, "") + "--B--\r\n"}
	}
	img := func(prompt string, kv ...any) map[string]any {
		m := map[string]any{"model": "dall-e", "prompt": prompt}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	chat := func(mock map[string]any, stream bool) map[string]any {
		m := map[string]any{"model": "m", "max_tokens": 16, "stream": stream, "messages": []any{map[string]any{"role": "user", "content": "q"}}}
		if mock != nil {
			m["mock"] = mock
		}
		return m
	}
	mcp := func(args map[string]any) map[string]any {
		return map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "generate_image", "arguments": args}}
	}
	ws := func(name, path, group string) harness.Request {
		return harness.Request{Name: name, Method: "GET", Path: path, Headers: h(group, "connection", "Upgrade", "upgrade", "websocket",
			"sec-websocket-version", "13", "sec-websocket-key", "dGhlIHNhbXBsZSBub25jZQ==")} // gitleaks:allow
	}
	edit := part("model", "", "m0") + part("prompt", "", "cat")
	png := part("image", "; filename=\"a.png\"", "PNGDATA")
	return []harness.Request{
		post("image", "/v1/images/generations", "s-oai", img("cat")),
		post("image-proxy-mount", "/proxy/v1/images/generations/", "s-oai", img("cat", "n", 2)),
		post("image-stream", "/v1/images/generations", "s-oai", img("stream-me", "stream", true)),
		post("image-stream-gif", "/v1/images/generations", "s-oai", img("cat", "stream", true, "output_format", "gif")),
		post("image-stream-not-sse", "/v1/images/generations", "s-oai", img("cat", "stream", true)),
		post("image-moderated", "/v1/images/generations", "s-oai", img("moderate-me")),
		post("image-500", "/v1/images/generations", "s-err", img("cat")),
		post("image-no-platform", "/v1/images/generations", "s-mock", img("cat")),
		{Name: "image-bad-json", Method: "POST", Path: "/v1/images/generations", Headers: h("s-oai"), Raw: "{nope"},
		form("edit", "/v1/images/edits", "s-oai", edit, png),
		form("edit-gif", "/v1/images/edits", "s-oai", edit, part("image", "; filename=\"a.gif\"", "x")),
		form("edit-mask", "/v1/images/edits", "s-oai", edit, png, part("mask", "; filename=\"m.jpg\"", "x")),
		{Name: "edit-no-boundary", Method: "POST", Path: "/v1/images/edits", Headers: h("s-oai", "content-type", "multipart/form-data"), Raw: "x"},
		post("variations", "/v1/images/variations", "s-oai", map[string]any{}),
		post("gemini", "/v1/images/generations", "s-gem", img("cat", "size", "1024x1024", "output_format", "png")),
		post("gemini-unsupported", "/v1/images/generations", "s-gem", img("cat", "quality", "hd", "n", 2, "size", "512x512")),
		post("gemini-stream", "/v1/images/generations", "s-gem", img("cat", "stream", true)),
		form("gemini-edit", "/v1/images/edits", "s-gem", edit, png),
		form("gemini-edit-mask", "/v1/images/edits", "s-gem", edit, png, part("mask", "; filename=\"m.png\"", "x")),
		post("speech", "/v1/audio/speech", "s-oai", map[string]any{"model": "tts-1", "input": "héllo", "voice": "alloy"}),
		form("transcription", "/v1/audio/transcriptions", "s-oai", part("model", "", "whisper-1"), part("file", "; filename=\"a.wav\"", "RIFF")),
		form("translation", "/v1/audio/translations", "s-oai", part("model", "", "whisper-1"), part("file", "; filename=\"a.wav\"", "RIFF")),
		post("speech-500", "/v1/audio/speech", "s-err", map[string]any{"model": "tts-1", "input": "x"}),
		post("decision", "/v1/systemone", "s-oai", map[string]any{"model": "auto", "questions": []any{"a"}}),
		post("decision-500", "/v1/systemone", "s-err", map[string]any{"model": "auto"}),
		post("decision-no-platform", "/v1/systemone", "s-mock", map[string]any{"model": "auto"}),
		{Name: "decision-bad-json", Method: "POST", Path: "/v1/systemone", Headers: h("s-oai"), Raw: "[1,"},
		post("search", "/v1/search", "s-tools", map[string]any{"query": "x"}),
		post("search-proxy-mount", "/proxy/v1/search", "s-tools", map[string]any{"query": "x"}),
		post("search-no-platform", "/v1/search", "s-oai", map[string]any{"query": "x"}),
		{Name: "responses-get", Method: "GET", Path: "/v1/responses/resp_1?include=x", Headers: h("s-oai")},
		{Name: "responses-delete", Method: "DELETE", Path: "/proxy/v1/responses/resp_1", Headers: h("s-oai")},
		post("responses-cancel", "/v1/responses/resp_1/cancel", "s-oai", map[string]any{}),
		post("responses-compact", "/v1/responses/compact", "s-oai", map[string]any{"model": "m"}),
		post("mock-openai", "/v1/chat/completions", "s-mock", chat(nil, false)),
		post("mock-anthropic", "/v1/messages", "s-mock", chat(map[string]any{"response_text": "你好世界", "finish_reason": "max_tokens"}, false)),
		post("mock-responses", "/v1/responses", "s-mock", map[string]any{"model": "m", "input": "q"}),
		post("mock-stream-openai", "/v1/chat/completions", "s-mock", chat(map[string]any{"chunk_count": 3}, true)),
		post("mock-stream-anthropic", "/v1/messages", "s-mock", chat(nil, true)),
		post("mock-429", "/v1/messages", "s-mock", chat(map[string]any{"error_mode": "rate_limit_429"}, false)),
		post("mock-http-error", "/v1/chat/completions", "s-mock", chat(map[string]any{"error_mode": "http_error", "status_code": 418}, false)),
		post("mcp-image", "/mcp", "s-oai", mcp(map[string]any{"prompt": "cat", "size": " 1024x1024 "})),
		post("mcp-image-no-platform", "/mcp", "s-mock", mcp(map[string]any{"prompt": "cat"})),
		ws("ws", "/v1/realtime?model=x", "s-pass"),
		ws("ws-no-passthrough", "/v1/realtime", "s-oai"),
		ws("ws-no-group", "/v1/realtime", "nope"),
	}
}

func subendpointsSeed(base, up string, logUser, logUpstream bool) error {
	call := func(cmd string, args any) (map[string]any, error) {
		v, err := harness.MustRPC(base, cmd, args)
		m, _ := v.(map[string]any)
		return m, err
	}
	if _, err := call("proxy_log_settings_set", map[string]any{"settings": map[string]any{"enabled": true, "log_user_request": logUser, "log_upstream_request": logUpstream}}); err != nil {
		return err
	}
	oai := up + "/v1"
	group := func(name, proto, url, key, extra string, models map[string]any) error {
		eps := []any{map[string]any{"protocol": proto, "base_url": url, "client_type": "default"}}
		if proto == "passthrough" || proto == "mock" {
			eps = []any{}
		}
		input := map[string]any{"name": name + "-p", "platform_type": proto, "base_url": url, "api_key": key, "endpoints": eps,
			"auto_group": false, "quota_source": "manual", "extra": extra}
		if models != nil {
			input["models"] = models
		}
		p, err := call("platform_create", map[string]any{"input": input})
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		g, err := call("group_create", map[string]any{"input": map[string]any{"name": name, "group_key": name, "routing_mode": "failover",
			"source_protocol": "openai", "max_retries": 1}})
		if err != nil {
			return err
		}
		_, err = harness.MustRPC(base, "group_set_platforms", map[string]any{"input": map[string]any{"group_id": g["id"],
			"platforms": []any{map[string]any{"platform_id": p["id"], "priority": 1, "weight": 1}}}})
		return err
	}
	slots := map[string]any{"default": []any{"m-chat"}, "image": []any{"img-1"}, "jev": []any{"jev-1"}}
	for _, err := range []error{
		group("s-oai", "openai", oai, "sk-bb-oai", "", slots),
		group("s-err", "openai", oai, "sk-bb-err-500", "", slots),
		group("s-gem", "openai", oai, "sk-bb-gem", `{"image_dialect":"gemini"}`, map[string]any{"default": "m-chat", "image": "g-img"}),
		group("s-tools", "litellm", oai, "sk-bb-tools", "", nil),
		group("s-mock", "mock", "", "", "", nil),
		group("s-pass", "passthrough", oai, "sk-bb-pass", "", nil),
	} {
		if err != nil {
			return err
		}
	}
	return nil
}

// subendpointsData declares a standalone search endpoint for side A: a preset row the registry
// seeding leaves alone.
func subendpointsData(mockPort int) func(home string) error {
	return func(home string) error {
		os.Setenv("HOME", home)
		os.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
		d, err := db.OpenAll(home + "/.aidog")
		if err != nil {
			return err
		}
		defer d.Close()
		preset := fmt.Sprintf(`{"tools_endpoints":{"search":"http://127.0.0.1:%d/v1/search"},"tools_pricing":{"search":{"per_1000":4}}}`, mockPort)
		_, err = d.Main.Write.Exec("INSERT OR REPLACE INTO platform_preset (code, preset_data, source) VALUES ('litellm', ?, 'sideload')", preset)
		return err
	}
}
