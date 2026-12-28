package proxy

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

const anthropicAnswer = `{"id":"m1","model":"up","content":[{"type":"text","text":"yo"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":2}}`

func TestOpenAIClientOnAnthropicUpstream(t *testing.T) {
	d, srv, up := fixture(t, "anthropic", logAll, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		io.WriteString(w, anthropicAnswer)
	})
	status, _, got := post(t, srv, "/v1/chat/completions", "g", `{"model":"m","messages":[{"role":"system","content":"s"},{"role":"user","content":"hi"}],"stop":"x"}`)
	if status != 200 {
		t.Fatalf("status %d: %s", status, got)
	}
	eq(t, "path", up.path, "/v1/messages")
	eq(t, "upstream body", up.body, `{"max_tokens":4096,"messages":[{"content":"hi","role":"user"}],"model":"m","stop_sequences":["x"],"system":"s"}`)
	eq(t, "body", got, `{"choices":[{"finish_reason":"stop","index":0,"message":{"content":"yo","role":"assistant"}}],"id":"m1","model":"m","usage":{"completion_tokens":2,"prompt_tokens":3,"prompt_tokens_details":{"cached_tokens":0},"total_tokens":5}}`)
	eq(t, "row", strings.Join(one(t, d, "source_protocol, target_protocol, input_tokens, output_tokens"), ","), "openai,anthropic,3,2")
}

func TestAnthropicStreamOnOpenAIUpstream(t *testing.T) {
	_, srv, up := fixture(t, "openai", logAll, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"yo\"}}]}\n\n"+
			"data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	})
	status, _, got := post(t, srv, "/v1/messages", "g", `{"model":"m","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if status != 200 {
		t.Fatalf("status %d: %s", status, got)
	}
	eq(t, "path", up.path, "/v1/chat/completions")
	for _, frame := range []string{"event: content_block_start", `"text_delta"`, "event: content_block_stop", `"stop_reason":"end_turn"`, "event: message_stop"} {
		if !strings.Contains(got, frame) {
			t.Errorf("no %s in %q", frame, got)
		}
	}
}

func TestRequestRejectionMatchesFrozen(t *testing.T) {
	d, srv, up := fixture(t, "openai", logAll, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"choices":[{"message":{}}]}`) })
	status, _, body := post(t, srv, "/v1/chat/completions", "g", `{"model":"m"}`)
	if status != 400 || body != "failed to parse request" {
		t.Errorf("status %d body %q", status, body)
	}
	eq(t, "upstream calls", up.path, "")
	eq(t, "response_body", one(t, d, "response_body")[0], "failed to parse request for protocol (openai): openai from_openai returned None")
}

func TestCountTokensFallsBackToTheLocalEstimate(t *testing.T) {
	d, srv, up := fixture(t, "anthropic", logAll, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) })
	status, _, body := post(t, srv, "/v1/messages/count_tokens", "g", `{"model":"gpt-4","messages":[{"role":"user","content":"hello world"}]}`)
	if status != 200 || body != `{"input_tokens":3}` {
		t.Errorf("status %d body %q", status, body)
	}
	eq(t, "path", up.path, "/v1/messages/count_tokens")
	eq(t, "row", strings.Join(one(t, d, "status_code, upstream_status_code, input_tokens"), ","), "200,404,3")
}
