package proxy

// The mock platform answers locally from its configuration and the request's overrides. Port of
// Rust gateway/proxy/mock.rs and aidog_adapter/src/protocols/mock.

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lazygophers/aidog/internal/billing"
	"github.com/lazygophers/aidog/internal/convert"
	"github.com/lazygophers/aidog/internal/router"
)

type mockConfig struct {
	StatusCode     uint16   `json:"status_code"`
	DelayMs        uint64   `json:"delay_ms"`
	TTFTMs         *uint64  `json:"ttft_ms"`
	InterChunkMs   *uint64  `json:"inter_chunk_ms"`
	StreamOverride *bool    `json:"stream_override"`
	ResponseText   string   `json:"response_text"`
	FinishReason   string   `json:"finish_reason"`
	InputTokens    int32    `json:"input_tokens"`
	OutputTokens   int32    `json:"output_tokens"`
	CacheTokens    int32    `json:"cache_tokens"`
	ErrorMode      string   `json:"error_mode"`
	ErrorRate      *float64 `json:"error_rate"`
	ChunkCount     uint     `json:"chunk_count"`
}

func defaultMock() mockConfig {
	return mockConfig{StatusCode: 200, ResponseText: "Hello from mock", FinishReason: "end_turn",
		InputTokens: 100, OutputTokens: 50, ErrorMode: "none", ChunkCount: 5}
}

// resolveMock layers the platform's extra.mock, the request's role/content messages and body.mock.
func resolveMock(extra string, body map[string]any) mockConfig {
	cfg := defaultMock()
	var x struct {
		Mock json.RawMessage `json:"mock"`
	}
	if json.Unmarshal([]byte(extra), &x) == nil && len(x.Mock) > 0 {
		if json.Unmarshal(x.Mock, &cfg) != nil {
			cfg = defaultMock()
		}
	}
	for _, m := range list(body["messages"]) {
		role, rok := object(m)["role"].(string)
		content, cok := object(m)["content"].(string)
		if !rok || !cok {
			continue
		}
		t := strings.TrimSpace(content)
		setI := func(dst *int32) {
			if v, err := strconv.ParseInt(t, 10, 32); err == nil {
				*dst = int32(v)
			}
		}
		switch role {
		case "input_tokens":
			setI(&cfg.InputTokens)
		case "output_tokens":
			setI(&cfg.OutputTokens)
		case "cache_tokens":
			setI(&cfg.CacheTokens)
		case "status_code":
			if v, err := strconv.ParseUint(t, 10, 16); err == nil {
				cfg.StatusCode = uint16(v)
			}
		case "delay_ms":
			if v, err := strconv.ParseUint(t, 10, 64); err == nil {
				cfg.DelayMs = v
			}
		case "response_text":
			cfg.ResponseText = content
		case "error_mode":
			cfg.ErrorMode = t
		}
	}
	o := object(body["mock"])
	unsigned := func(k string) (uint64, bool) {
		n, ok := o[k].(json.Number)
		if !ok {
			return 0, false
		}
		v, err := strconv.ParseUint(n.String(), 10, 64)
		return v, err == nil
	}
	if v, ok := unsigned("status_code"); ok {
		cfg.StatusCode = uint16(v)
	}
	if v, ok := unsigned("delay_ms"); ok {
		cfg.DelayMs = v
	}
	if v, ok := unsigned("ttft_ms"); ok {
		cfg.TTFTMs = &v
	}
	if v, ok := unsigned("inter_chunk_ms"); ok {
		cfg.InterChunkMs = &v
	}
	if v, ok := o["stream_override"].(bool); ok {
		cfg.StreamOverride = &v
	}
	if v, ok := o["response_text"].(string); ok {
		cfg.ResponseText = v
	}
	if v, ok := o["finish_reason"].(string); ok {
		cfg.FinishReason = v
	}
	for k, dst := range map[string]*int32{"input_tokens": &cfg.InputTokens, "output_tokens": &cfg.OutputTokens, "cache_tokens": &cfg.CacheTokens} {
		if n, ok := num(o[k]); ok {
			*dst = int32(n)
		}
	}
	if v, ok := o["error_mode"].(string); ok {
		cfg.ErrorMode = v
	}
	if n, ok := o["error_rate"].(json.Number); ok {
		if f, err := n.Float64(); err == nil {
			cfg.ErrorRate = &f
		}
	}
	if v, ok := unsigned("chunk_count"); ok {
		cfg.ChunkCount = uint(v)
	}
	return cfg
}

var mockErrorCounter atomic.Uint64

// mockErrorHit scrambles a counter so that rate of the calls hit.
func mockErrorHit(rate float64) bool {
	const scale = 10_000
	threshold := uint64(min(max(rate, 0), 1) * scale)
	return (mockErrorCounter.Add(1)-1)*0x9E3779B97F4A7C15%scale < threshold
}

func openAIFinish(reason string) string {
	if reason == "end_turn" {
		return "stop"
	}
	return reason
}

func mockResponse(cfg mockConfig, source, model string) string {
	id := jsonString("mock-" + strings.ReplaceAll(uuid4(), "-", ""))
	text, m, finish := jsonString(cfg.ResponseText), jsonString(model), jsonString(openAIFinish(cfg.FinishReason))
	in, out, cache := strconv.Itoa(int(cfg.InputTokens)), strconv.Itoa(int(cfg.OutputTokens)), strconv.Itoa(int(cfg.CacheTokens))
	total := strconv.Itoa(int(cfg.InputTokens + cfg.OutputTokens))
	switch source {
	case convert.OpenAI:
		return `{"id":` + id + `,"object":"chat.completion","model":` + m + `,"choices":[{"index":0,"message":{"role":"assistant","content":` + text +
			`},"finish_reason":` + finish + `}],"usage":{"prompt_tokens":` + in + `,"completion_tokens":` + out + `,"total_tokens":` + total +
			`,"prompt_tokens_details":{"cached_tokens":` + cache + `}}}`
	case convert.Completions:
		return `{"id":` + id + `,"object":"text_completion","model":` + m + `,"choices":[{"text":` + text + `,"index":0,"logprobs":null,"finish_reason":` +
			finish + `}],"usage":{"prompt_tokens":` + in + `,"completion_tokens":` + out + `,"total_tokens":` + total + `}}`
	case convert.Responses:
		return `{"id":` + id + `,"object":"response","model":` + m + `,"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":` +
			text + `}]}],"usage":{"input_tokens":` + in + `,"output_tokens":` + out + `,"total_tokens":` + total + `}}`
	case convert.Gemini:
		reason := "STOP"
		if cfg.FinishReason == "max_tokens" {
			reason = "MAX_TOKENS"
		}
		return `{"candidates":[{"content":{"parts":[{"text":` + text + `}],"role":"model"},"finishReason":"` + reason +
			`","index":0}],"modelVersion":` + m + `,"usageMetadata":{"promptTokenCount":` + in + `,"candidatesTokenCount":` + out +
			`,"cachedContentTokenCount":` + cache + `,"totalTokenCount":` + total + `}}`
	}
	return `{"id":` + id + `,"type":"message","role":"assistant","model":` + m + `,"content":[{"type":"text","text":` + text + `}],"stop_reason":` +
		jsonString(cfg.FinishReason) + `,"stop_sequence":null,"usage":{"input_tokens":` + in + `,"output_tokens":` + out + `,"cache_read_input_tokens":` + cache + `}}`
}

func mockError(source string, status int, message string) string {
	code, msg := strconv.Itoa(status), jsonString(message)
	switch source {
	case convert.Gemini:
		return `{"error":{"code":` + code + `,"message":` + msg + `,"status":"MOCK_ERROR"}}`
	case convert.OpenAI, convert.Responses, convert.Completions:
		return `{"error":{"message":` + msg + `,"type":"mock_error","code":` + code + `}}`
	}
	return `{"type":"error","error":{"type":"mock_error","message":` + msg + `}}`
}

// splitText cuts text into at most n pieces of equal character count.
func splitText(text string, n uint) (out []string) {
	r := []rune(text)
	if len(r) == 0 {
		return []string{""}
	}
	parts := max(min(int(min(n, uint(len(r)))), len(r)), 1)
	size := (len(r) + parts - 1) / parts
	for i := 0; i < len(r); i += size {
		out = append(out, string(r[i:min(i+size, len(r))]))
	}
	return out
}

func mockChunks(cfg mockConfig, source, model string) (out []string) {
	events := []convert.Event{{Type: "start", ID: "mock-" + strings.ReplaceAll(uuid4(), "-", ""), Model: model}}
	for _, piece := range splitText(cfg.ResponseText, cfg.ChunkCount) {
		events = append(events, convert.Event{Type: "delta", Text: piece})
	}
	finish := cfg.FinishReason
	events = append(events, convert.Event{Type: "stop", Finish: &finish})
	stream := convert.NewStream(source, model, false)
	for _, e := range events {
		if s := stream.Push(e); s != "" {
			out = append(out, s)
		}
	}
	if s := stream.Flush(); s != "" {
		out = append(out, s)
	}
	return out
}

// pause waits ms; false when the client went away.
func (c *call) pause(ms uint64) bool {
	if ms == 0 {
		return true
	}
	select {
	case <-time.After(time.Duration(ms) * time.Millisecond):
		return true
	case <-c.r.Context().Done():
		c.finish(499)
		return false
	}
}

func (c *call) mock(route *router.Route) {
	c.free()
	c.log.ActualModel, c.log.PlatformID, c.log.TargetProtocol = route.Model, route.Platform.ID, "mock"
	cfg := resolveMock(route.Platform.Extra, c.body)
	ttft := cfg.DelayMs
	if cfg.TTFTMs != nil {
		ttft = *cfg.TTFTMs
	}
	if !c.pause(ttft) {
		return
	}
	c.log.InputTokens, c.log.OutputTokens, c.log.CacheTokens = int64(cfg.InputTokens), int64(cfg.OutputTokens), int64(cfg.CacheTokens)
	mode := cfg.ErrorMode
	if cfg.ErrorRate != nil && !mockErrorHit(*cfg.ErrorRate) {
		mode = "none"
	}
	answer := func(status int, logged, body string, extra ...string) {
		c.log.ResponseBody, c.log.UserResponseBody, c.log.UserResponseHeaders = body, body, logged
		c.finish(status)
		for i := 0; i+1 < len(extra); i += 2 {
			c.w.Header().Set(extra[i], extra[i+1])
		}
		c.reply(status, "application/json", body)
	}
	const jsonHeader = `{"content-type":"application/json"}`
	valid := func(status int, fallback int) int {
		if status < 100 || status > 999 {
			return fallback
		}
		return status
	}
	switch mode {
	case "http_error":
		answer(valid(int(cfg.StatusCode), 500), jsonHeader, mockError(c.source, int(cfg.StatusCode), "mock http_error"))
		return
	case "rate_limit_429":
		answer(429, `{"content-type":"application/json","retry-after":"5"}`, mockError(c.source, 429, "mock rate limit"), "retry-after", "5")
		return
	case "timeout":
		if c.pause(600_000) {
			answer(504, jsonHeader, mockError(c.source, 504, "mock timeout"))
		}
		return
	}
	if total := c.log.InputTokens + c.log.OutputTokens + c.log.CacheTokens; total > 0 {
		billing.Settle(c.s.d, billing.Settlement{Call: billing.Call{Model: c.log.ActualModel, PlatformType: "mock", PlatformID: c.log.PlatformID,
			CreatedAt: time.Now().UnixMilli(), Usage: usageOf(&c.log)}})
	}
	stream := c.stream_
	if cfg.StreamOverride != nil {
		stream = *cfg.StreamOverride
	}
	requested := c.log.Model
	if !stream {
		answer(valid(int(cfg.StatusCode), 200), jsonHeader, mockResponse(cfg, c.source, requested))
		return
	}
	gap := cfg.DelayMs
	if cfg.InterChunkMs != nil {
		gap = *cfg.InterChunkMs
	}
	c.log.ResponseBody, c.log.UserResponseBody = "[mock stream]", "[mock stream]"
	c.log.UserResponseHeaders = `{"content-type":"text/event-stream","cache-control":"no-cache","connection":"keep-alive"}`
	c.finish(200)
	h := c.w.Header()
	h.Set("content-type", "text/event-stream")
	h.Set("cache-control", "no-cache")
	h.Set("connection", "keep-alive")
	c.w.WriteHeader(http.StatusOK)
	flusher := http.NewResponseController(c.w)
	_ = flusher.Flush()
	for _, chunk := range mockChunks(cfg, c.source, requested) {
		if gap > 0 {
			select {
			case <-time.After(time.Duration(gap) * time.Millisecond):
			case <-c.r.Context().Done():
				return
			}
		}
		if _, err := c.w.Write([]byte(chunk)); err != nil || flusher.Flush() != nil {
			return
		}
	}
}
