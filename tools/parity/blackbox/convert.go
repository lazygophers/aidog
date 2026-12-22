package main

// -convert mode: every client protocol against every upstream protocol, plus count_tokens and the
// requests Rust rejects. Runs like -forward, against a fake upstream that speaks the five protocols.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

var inlineJSON = regexp.MustCompile(`\{[^\n]*\}`)

// inner canonicalises JSON carried inside strings (tool arguments, completions prompts).
func inner(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			// A clock value in the responses protocol.
			if k == "created_at" {
				x[k] = 0
				continue
			}
			x[k] = inner(e)
		}
	case []any:
		for i, e := range x {
			x[i] = inner(e)
		}
	case string:
		if strings.HasPrefix(x, "data:") || strings.HasPrefix(x, "event:") {
			return canon(x)
		}
		return inlineJSON.ReplaceAllStringFunc(x, func(s string) string {
			d := json.NewDecoder(strings.NewReader(s))
			d.UseNumber()
			var j any
			if d.Decode(&j) != nil || d.More() {
				return s
			}
			b, _ := json.Marshal(inner(j))
			return string(b)
		})
	}
	return v
}

const upstreamThought = "let me think"

func fakeConvert(w http.ResponseWriter, r *http.Request, body []byte) {
	send := func(status int, s string) {
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, s)
	}
	if strings.HasSuffix(r.URL.Path, "/count_tokens") {
		if bytes.Contains(body, []byte("estimate-me")) {
			send(404, `{"error":{"message":"no count_tokens here"}}`)
		} else {
			send(200, `{"input_tokens":42}`)
		}
		return
	}
	if bytes.Contains(body, []byte("please-400")) {
		send(400, `{"type":"error","error":{"type":"invalid_request_error","message":"bad request from fake upstream"}}`)
		return
	}
	var in struct{ Stream bool }
	_ = json.Unmarshal(body, &in)
	stream := in.Stream || strings.Contains(r.URL.Path, "streamGenerateContent")
	var whole string
	var frames []string
	ev := func(event, data string) string { return "event: " + event + "\ndata: " + data }
	data := func(s string) string { return "data: " + s }
	switch p := r.URL.Path; {
	case strings.HasSuffix(p, "/messages"):
		whole = `{"id":"msg_1","type":"message","role":"assistant","model":"mock-claude","content":[{"type":"thinking","thinking":"let me think","signature":"sig"},{"type":"text","text":"hi there"},{"type":"tool_use","id":"tu_1","name":"get_weather","input":{"city":"北京"}}],"stop_reason":"tool_use","usage":{"input_tokens":11,"output_tokens":7,"cache_read_input_tokens":3,"cache_creation_input_tokens":2}}`
		frames = []string{
			ev("message_start", `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"mock-claude","content":[],"usage":{"input_tokens":11,"output_tokens":1,"cache_read_input_tokens":3}}}`),
			ev("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`),
			ev("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"let me think"}}`),
			ev("content_block_stop", `{"type":"content_block_stop","index":0}`),
			ev("content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`),
			ev("content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"hello"}}`),
			ev("content_block_stop", `{"type":"content_block_stop","index":1}`),
			ev("content_block_start", `{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"tu_1","name":"get_weather","input":{}}}`),
			ev("content_block_delta", `{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"city\":\"北京\"}"}}`),
			ev("content_block_stop", `{"type":"content_block_stop","index":2}`),
			ev("message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":7}}`),
			ev("message_stop", `{"type":"message_stop"}`),
		}
	case strings.HasSuffix(p, "/chat/completions"):
		whole = `{"id":"c1","object":"chat.completion","model":"mock-gpt","choices":[{"index":0,"message":{"role":"assistant","content":"<think>inline</think> hi","reasoning_content":"let me think","tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"北京\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18,"prompt_tokens_details":{"cached_tokens":3}}}`
		chunk := func(delta, finish string) string {
			return data(`{"id":"c1","object":"chat.completion.chunk","model":"mock-gpt","choices":[{"index":0,"delta":` + delta + `,"finish_reason":` + finish + `}]}`)
		}
		frames = []string{chunk(`{"role":"assistant","content":""}`, "null"), chunk(`{"reasoning_content":"let me think"}`, "null"),
			chunk(`{"content":"<thi"}`, "null"), chunk(`{"content":"nk>inline</think>hel"}`, "null"), chunk(`{"content":"lo"}`, "null"),
			chunk(`{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"get_weather","arguments":""}}]}`, "null"),
			chunk(`{"tool_calls":[{"index":0,"function":{"arguments":"{\"city\":\"北京\"}"}}]}`, "null"),
			chunk("{}", `"tool_calls"`),
			data(`{"id":"c1","object":"chat.completion.chunk","model":"mock-gpt","choices":[],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18,"prompt_tokens_details":{"cached_tokens":3}}}`),
			data("[DONE]")}
	case strings.HasSuffix(p, "/responses"):
		output := `[{"type":"reasoning","summary":[{"type":"summary_text","text":"let me think"}]},{"type":"web_search_call","id":"ws_1","action":{"query":"weather"}},{"type":"message","content":[{"type":"output_text","text":"hi","annotations":[{"type":"url_citation","url":"https://a.example","title":"A"}]}]},{"type":"function_call","call_id":"call_1","name":"get_weather","arguments":"{}"}]`
		usage := `{"input_tokens":11,"output_tokens":7,"total_tokens":18,"input_tokens_details":{"cached_tokens":3}}`
		whole = `{"id":"resp_1","model":"mock-resp","status":"completed","output":` + output + `,"usage":` + usage + `}`
		frame := func(kind, rest string) string { return ev(kind, `{"type":"`+kind+`",`+rest+`}`) }
		frames = []string{frame("response.created", `"response":{"id":"resp_1","model":"mock-resp"}`),
			frame("response.reasoning_summary_text.delta", `"delta":"let me think"`),
			frame("response.output_text.delta", `"delta":"hello"`),
			frame("response.output_item.added", `"output_index":2,"item":{"type":"function_call","id":"fc_1","name":"get_weather"}`),
			frame("response.function_call_arguments.delta", `"output_index":2,"delta":"{}"`),
			frame("response.completed", `"response":{"id":"resp_1","model":"mock-resp","usage":`+usage+`}`)}
	case strings.HasSuffix(p, "/completions"):
		whole = `{"id":"cmpl_1","object":"text_completion","model":"mock-text","choices":[{"index":0,"text":"plain answer","finish_reason":"length"}],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}}`
		frames = []string{data(`{"id":"cmpl_1","choices":[{"index":0,"text":"plain ","finish_reason":null}]}`),
			data(`{"id":"cmpl_1","choices":[{"index":0,"text":"answer","finish_reason":null}]}`),
			data(`{"id":"cmpl_1","choices":[{"index":0,"text":"","finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}}`), data("[DONE]")}
	default:
		whole = `{"candidates":[{"content":{"role":"model","parts":[{"text":"let me think","thought":true},{"text":"hi"},{"functionCall":{"name":"get_weather","args":{"city":"北京"}}}]},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":11,"candidatesTokenCount":7,"thoughtsTokenCount":2,"cachedContentTokenCount":3,"totalTokenCount":20},"modelVersion":"mock-gemini"}`
		frames = []string{data(`{"candidates":[{"content":{"role":"model","parts":[{"text":"let me think","thought":true}]}}],"modelVersion":"mock-gemini"}`),
			data(`{"candidates":[{"content":{"role":"model","parts":[{"text":"hel"}]}}],"usageMetadata":{"promptTokenCount":11,"candidatesTokenCount":1,"cachedContentTokenCount":3}}`),
			data(`{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"get_weather","args":{"city":"北京"}}}]}}]}`),
			data(`{"candidates":[{"content":{"role":"model","parts":[{"text":"lo"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":11,"candidatesTokenCount":7,"thoughtsTokenCount":2,"cachedContentTokenCount":3,"totalTokenCount":20}}`)}
	}
	if !stream {
		send(200, whole)
		return
	}
	w.Header().Set("content-type", "text/event-stream")
	for _, f := range frames {
		io.WriteString(w, f+"\n\n")
		w.(http.Flusher).Flush()
		time.Sleep(10 * time.Millisecond)
	}
}

var upstreamProtocols = []string{"anthropic", "openai", "openai_responses", "openai_completions", "gemini"}

const png = "iVBORw0KGgo="

// clientBody is a request with system, tools, an image, a tool round and thinking.
func clientBody(client string, stream bool, text string) string {
	s := "false"
	if stream {
		s = "true"
	}
	switch client {
	case "anthropic":
		return `{"model":"mock-m","max_tokens":64,"temperature":0.7,"stream":` + s + `,"system":[{"type":"text","text":"be brief"}],"stop_sequences":["END"],"top_k":5,"thinking":{"type":"enabled","budget_tokens":2048},"metadata":{"user_id":"u1"},"tool_choice":{"name":"get_weather","type":"tool"},"tools":[{"name":"get_weather","description":"weather","input_schema":{"type":"object","properties":{"city":{"type":"string"}}}},{"type":"web_search_20250305","name":"web_search"},{"name":"later","input_schema":{},"defer_loading":true}],"messages":[{"role":"user","content":[{"type":"text","text":"look"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + png + `"}}]},{"role":"assistant","content":[{"type":"thinking","thinking":"plan","signature":"s"},{"type":"thinking","thinking":"unsigned"},{"type":"tool_use","id":"t1","name":"get_weather","input":{"city":"SF"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"sunny"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + png + `"}}],"is_error":true}]},{"role":"system","content":"mid"},{"role":"user","content":"` + text + `"}]}`
	case "openai":
		return `{"model":"mock-m","max_completion_tokens":64,"temperature":0.7,"stream":` + s + `,"stream_options":{"include_usage":true},"stop":"END","seed":3,"reasoning_effort":"low","response_format":{"type":"json_object"},"tool_choice":"auto","tools":[{"type":"function","function":{"name":"get_weather","description":"weather","parameters":{"type":"object"}}}],"messages":[{"role":"system","content":"be brief"},{"role":"user","content":[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"data:image/png;base64,` + png + `","detail":"auto"}}]},{"role":"assistant","content":"calling","tool_calls":[{"id":"t1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"SF\"}"}}]},{"role":"tool","tool_call_id":"t1","content":"sunny"},{"role":"user","content":"` + text + `"}]}`
	case "openai_responses":
		return `{"model":"mock-m","max_output_tokens":64,"temperature":0.7,"stream":` + s + `,"instructions":"be brief","reasoning":{"effort":"high"},"user":"u1","tool_choice":{"type":"function","name":"get_weather"},"tools":[{"type":"function","name":"get_weather","parameters":{"type":"object"}},{"type":"web_search"}],"input":[{"role":"user","content":[{"type":"input_text","text":"look"},{"type":"input_image","image_url":"data:image/png;base64,` + png + `"}]},{"type":"function_call","call_id":"t1","name":"get_weather","arguments":"{\"city\":\"SF\"}"},{"type":"function_call_output","call_id":"t1","output":"sunny"},{"role":"user","content":"` + text + `"}]}`
	}
	return `{"systemInstruction":{"parts":[{"text":"be brief"}]},"generationConfig":{"maxOutputTokens":64,"temperature":0.7,"topK":5,"stopSequences":["END"],"thinkingConfig":{"thinkingBudget":2048,"includeThoughts":true}},"tools":[{"functionDeclarations":[{"name":"get_weather","description":"weather","parameters":{"type":"object"}}]}],"contents":[{"role":"user","parts":[{"text":"look"},{"inlineData":{"mimeType":"image/png","data":"` + png + `"}}]},{"role":"model","parts":[{"functionCall":{"name":"get_weather","args":{"city":"SF"}}}]},{"role":"user","parts":[{"functionResponse":{"name":"get_weather","response":{"temp":20}}}]},{"role":"user","parts":[{"text":"` + text + `"}]}]}`
}

func clientPath(client string, stream bool) string {
	switch client {
	case "anthropic":
		return "/v1/messages"
	case "openai":
		return "/v1/chat/completions"
	case "openai_responses":
		return "/v1/responses"
	}
	if stream {
		return "/v1beta/models/mock-m:streamGenerateContent?alt=sse"
	}
	return "/v1beta/models/mock-m:generateContent"
}

func convertRequests() []harness.Request {
	var out []harness.Request
	add := func(name, path, group, body string) {
		h := map[string]string{"authorization": "Bearer cv-" + group, "user-agent": "bbox/1.0", "content-type": "application/json"}
		var m map[string]any
		if err := json.Unmarshal([]byte(body), &m); err != nil {
			panic(name + ": " + err.Error())
		}
		out = append(out, harness.Request{Name: name, Method: "POST", Path: path, Headers: h, Body: m})
	}
	clients := []string{"anthropic", "openai", "openai_responses", "gemini"}
	for _, client := range clients {
		for _, up := range upstreamProtocols {
			for _, stream := range []bool{false, true} {
				mode := "once"
				if stream {
					mode = "stream"
				}
				add(client+">"+up+" "+mode, clientPath(client, stream), up, clientBody(client, stream, "say hello"))
			}
			add(client+">"+up+" upstream-400", clientPath(client, false), up, clientBody(client, false, "please-400"))
		}
	}
	add("count_tokens upstream", "/v1/messages/count_tokens", "anthropic", clientBody("anthropic", false, "count me"))
	for _, m := range []string{"gpt-4o", "gpt-4", "glm-4.6", "qwen-max", "claude-x"} {
		add("count_tokens estimate "+m, "/v1/messages/count_tokens", "anthropic",
			`{"model":"`+m+`","system":"你好，世界 estimate-me","messages":[{"role":"user","content":"func main() { println(1) } 🎉"}],"tools":[{"name":"t","input_schema":{"type":"object"}}]}`)
	}
	add("reject tool_choice auto", "/v1/messages", "anthropic", `{"model":"mock-m","messages":[],"tool_choice":{"type":"auto"}}`)
	add("reject openai without messages", "/v1/chat/completions", "openai", `{"model":"mock-m"}`)
	add("reject responses without input", "/v1/responses", "openai", `{"model":"mock-m"}`)
	add("reject gemini without contents", "/v1beta/models/mock-m:generateContent", "openai", `{}`)
	add("reject legacy completions path", "/v1/completions", "openai", `{"model":"mock-m","prompt":"x"}`)
	return out
}

func convertSeed(base, up string, logUser, logUpstream bool) error {
	call := func(cmd string, args any) (map[string]any, error) {
		v, err := harness.MustRPC(base, cmd, args)
		m, _ := v.(map[string]any)
		return m, err
	}
	if _, err := call("proxy_log_settings_set", map[string]any{"settings": map[string]any{"enabled": true, "log_user_request": logUser, "log_upstream_request": logUpstream}}); err != nil {
		return err
	}
	for _, proto := range upstreamProtocols {
		url := up + "/v1"
		switch proto {
		case "anthropic", "gemini":
			url = up
		}
		pl, err := call("platform_create", map[string]any{"input": map[string]any{
			"name": "cv-" + proto, "platform_type": proto, "base_url": url, "api_key": "sk-fixture-fake-" + proto,
			"models":     map[string]any{"default": "mock-m"},
			"endpoints":  []any{map[string]any{"protocol": proto, "base_url": url, "client_type": "default"}},
			"auto_group": false, "quota_source": "manual"}})
		if err != nil {
			return err
		}
		g, err := call("group_create", map[string]any{"input": map[string]any{
			"name": "cv-" + proto, "group_key": "cv-" + proto, "routing_mode": "failover", "source_protocol": proto, "model_mappings": []any{}}})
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
