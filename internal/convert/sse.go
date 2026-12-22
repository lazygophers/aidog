package convert

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Usage is what a stream reports; nil fields were not reported.
type Usage struct {
	Prompt     *uint32 `json:"prompt_tokens"`
	Completion *uint32 `json:"completion_tokens"`
	Total      *uint32 `json:"total_tokens"`
	CacheRead  *uint32 `json:"cache_read_tokens"`
	CacheWrite *uint32 `json:"cache_write_tokens"`
}

func (u *Usage) merge(n *Usage) {
	for _, p := range [][2]**uint32{{&u.Prompt, &n.Prompt}, {&u.Completion, &n.Completion}, {&u.Total, &n.Total},
		{&u.CacheRead, &n.CacheRead}, {&u.CacheWrite, &n.CacheWrite}} {
		if *p[1] != nil {
			*p[0] = *p[1]
		}
	}
}

func n32(p *uint32) uint32 {
	if p == nil {
		return 0
	}
	return *p
}

func (u *Usage) total() uint32 {
	if u.Total != nil {
		return *u.Total
	}
	if u.Prompt != nil && u.Completion != nil {
		return uint32(min(uint64(*u.Prompt)+uint64(*u.Completion), math.MaxUint32))
	}
	return 0
}

// Event is one protocol-neutral stream event: start, delta, reasoning_delta, tool_delta,
// server_tool_result, stop, usage or ping.
type Event struct {
	Type         string
	ID, Model    string  // start
	Text         string  // delta, reasoning_delta
	Index        uint32  // tool_delta
	CallID, Name *string // tool_delta
	Input        *string // tool_delta
	Blocks       []any   // server_tool_result
	Finish       *string // stop
	Usage        *Usage
}

func (e Event) MarshalJSON() ([]byte, error) {
	v := M{"type": e.Type}
	switch e.Type {
	case "start":
		v["id"], v["model"] = e.ID, e.Model
	case "delta", "reasoning_delta":
		v["text"] = e.Text
	case "tool_delta":
		v["index"], v["id"], v["name"], v["input"] = e.Index, e.CallID, e.Name, e.Input
	case "server_tool_result":
		v["blocks"] = e.Blocks
	case "stop":
		v["finish_reason"] = e.Finish
	case "usage":
		v["usage"] = e.Usage
	}
	return json.Marshal(v)
}

// StopEvent is a stop with the given finish reason.
func StopEvent(reason string) Event { return Event{Type: "stop", Finish: &reason} }

func counter(v any) *uint32 { return u32Of(v) }

func wireUsage(data M, wire string) *Usage {
	var usage any
	var ok bool
	switch wire {
	case Anthropic:
		if usage, ok = data["usage"]; !ok {
			usage, ok = object(data["message"])["usage"]
		}
		if !ok {
			return nil
		}
		u := object(usage)
		return &Usage{Prompt: counter(u["input_tokens"]), Completion: counter(u["output_tokens"]),
			CacheRead: counter(u["cache_read_input_tokens"]), CacheWrite: counter(u["cache_creation_input_tokens"])}
	case Gemini:
		if usage, ok = data["usageMetadata"]; !ok {
			return nil
		}
		u := object(usage)
		c, _ := u64(u["candidatesTokenCount"])
		t, _ := u64(u["thoughtsTokenCount"])
		completion := uint32(c + t)
		return &Usage{Prompt: counter(u["promptTokenCount"]), Completion: &completion, Total: counter(u["totalTokenCount"]),
			CacheRead: counter(u["cachedContentTokenCount"])}
	case Responses:
		if usage, ok = object(data["response"])["usage"]; !ok {
			return nil
		}
		u := object(usage)
		return &Usage{Prompt: counter(u["input_tokens"]), Completion: counter(u["output_tokens"]), Total: counter(u["total_tokens"]),
			CacheRead: counter(object(u["input_tokens_details"])["cached_tokens"])}
	}
	if usage, ok = data["usage"]; !ok {
		return nil
	}
	u := object(usage)
	cached, ok := object(u["prompt_tokens_details"])["cached_tokens"]
	if !ok {
		cached = u["cached_tokens"]
	}
	return &Usage{Prompt: counter(u["prompt_tokens"]), Completion: counter(u["completion_tokens"]), Total: counter(u["total_tokens"]),
		CacheRead: counter(cached)}
}

// ParseSSE reads the events of one upstream data frame.
func ParseSSE(data any, wire string) []Event { return parseSSE(data, wire, nil) }

func parseSSE(data any, wire string, order Order) (events []Event) {
	o := object(data)
	if u := wireUsage(o, wire); u != nil {
		events = append(events, Event{Type: "usage", Usage: u})
	}
	if blocks, _, _ := ServerToolEvents(data, wire); len(blocks) > 0 {
		events = append(events, Event{Type: "server_tool_result", Blocks: blocks})
	}
	if wire == Gemini {
		// A final frame carries its last text together with finishReason: read both.
		if c := list(o["candidates"]); len(c) > 0 {
			first := object(c[0])
			if r := str(first["finishReason"]); r == "STOP" || r == "MAX_TOKENS" {
				without := M{}
				for k, v := range first {
					if k != "finishReason" {
						without[k] = v
					}
				}
				if e, ok := parseGeminiEvent(M{"candidates": []any{without}}, order); ok {
					events = append(events, e)
				}
			}
		}
	}
	parsers := map[string]func(M) (Event, bool){Anthropic: parseAnthropicEvent, Gemini: func(o M) (Event, bool) { return parseGeminiEvent(o, order) },
		Responses: parseResponsesEvent, Completions: parseCompletionsEvent}
	parse, ok := parsers[wire]
	if !ok {
		parse = parseOpenAIEvent
	}
	if e, ok := parse(o); ok {
		events = append(events, e)
	}
	return events
}

func text(kind, s string) (Event, bool) { return Event{Type: kind, Text: s}, true }

func parseAnthropicEvent(data M) (Event, bool) {
	no := Event{}
	switch str(data["type"]) {
	case "message_start":
		msg := object(data["message"])
		id, ok1 := msg["id"].(string)
		model, ok2 := msg["model"].(string)
		return Event{Type: "start", ID: id, Model: model}, ok1 && ok2
	case "content_block_delta":
		delta := object(data["delta"])
		switch str(delta["type"]) {
		case "text_delta":
			s, ok := delta["text"].(string)
			return Event{Type: "delta", Text: s}, ok
		case "thinking_delta":
			s := str(delta["thinking"])
			return Event{Type: "reasoning_delta", Text: s}, s != ""
		case "input_json_delta":
			i, ok := u64(data["index"])
			return Event{Type: "tool_delta", Index: uint32(i), Input: strPtr(delta["partial_json"])}, ok
		}
	case "content_block_start":
		cb := object(data["content_block"])
		if str(cb["type"]) == "tool_use" {
			i, ok := u64(data["index"])
			return Event{Type: "tool_delta", Index: uint32(i), CallID: strPtr(cb["id"]), Name: strPtr(cb["name"])}, ok
		}
	case "message_delta":
		delta, ok := data["delta"]
		return Event{Type: "stop", Finish: strPtr(object(delta)["stop_reason"])}, ok
	case "ping":
		return Event{Type: "ping"}, true
	case "message_stop":
		return StopEvent("stop"), true
	}
	return no, false
}

func parseGeminiEvent(data M, order Order) (Event, bool) {
	c := list(data["candidates"])
	if len(c) == 0 {
		return Event{}, false
	}
	candidate := object(c[0])
	if r := str(candidate["finishReason"]); r == "STOP" || r == "MAX_TOKENS" {
		return StopEvent(strings.ToLower(r)), true
	}
	parts := list(object(candidate["content"])["parts"])
	if len(parts) == 0 {
		return Event{}, false
	}
	part := object(parts[0])
	if s, ok := part["text"].(string); ok {
		if boolean(part["thought"]) {
			return text("reasoning_delta", s)
		}
		return text("delta", s)
	}
	if fc, ok := part["functionCall"]; ok {
		e := Event{Type: "tool_delta", Name: strPtr(object(fc)["name"])}
		e.CallID = e.Name
		if args, ok := object(fc)["args"]; ok {
			s := order.Text(args)
			e.Input = &s
		}
		return e, true
	}
	return Event{}, false
}

func parseResponsesEvent(data M) (Event, bool) {
	index := func() (uint32, bool) {
		i, ok := u64(data["output_index"])
		return uint32(i), ok
	}
	switch str(data["type"]) {
	case "response.output_text.delta":
		s := str(data["delta"])
		return Event{Type: "delta", Text: s}, s != ""
	case "response.reasoning_text.delta", "response.reasoning_summary_text.delta":
		s := str(data["delta"])
		return Event{Type: "reasoning_delta", Text: s}, s != ""
	case "response.output_item.added":
		item := object(data["item"])
		i, ok := index()
		return Event{Type: "tool_delta", Index: i, CallID: strPtr(item["id"]), Name: strPtr(item["name"])}, ok && str(item["type"]) == "function_call"
	case "response.function_call_arguments.delta":
		i, ok := index()
		return Event{Type: "tool_delta", Index: i, Input: strPtr(data["delta"])}, ok
	case "response.completed", "response.failed":
		return StopEvent("stop"), true
	case "response.incomplete":
		return StopEvent("length"), true
	}
	return Event{}, false
}

func parseCompletionsEvent(data M) (Event, bool) {
	choice := object(firstChoice(data))
	if s := str(choice["text"]); s != "" {
		return text("delta", s)
	}
	if r := str(choice["finish_reason"]); r == "stop" || r == "length" {
		return StopEvent(r), true
	}
	return Event{}, false
}

func parseOpenAIEvent(data M) (Event, bool) {
	choice := object(firstChoice(data))
	index, ok := u64(choice["index"])
	delta, hasDelta := choice["delta"]
	if !ok || !hasDelta {
		return Event{}, false
	}
	do := object(delta)
	if calls := list(do["tool_calls"]); len(calls) > 0 {
		tc := object(calls[0])
		fn := object(tc["function"])
		return Event{Type: "tool_delta", Index: uint32(index), CallID: strPtr(tc["id"]), Name: strPtr(fn["name"]), Input: strPtr(fn["arguments"])}, true
	}
	if s, ok := do["content"].(string); ok {
		return Event{Type: "delta", Text: s}, s != ""
	}
	if s := str(do["reasoning_content"]); s != "" {
		return text("reasoning_delta", s)
	}
	switch r := str(choice["finish_reason"]); r {
	case "stop", "tool_calls", "length":
		return StopEvent(r), true
	}
	return Event{}, false
}

// ---- client frames ----

func data(v M) string { return "data: " + Text(v) + "\n\n" }

// named is an SSE frame with an event line, the type also being the event name.
func named(event string, v M) string {
	v["type"] = event
	return "event: " + event + "\n" + data(v)
}

func reason(p *string, d string) string {
	if p == nil {
		return d
	}
	return *p
}

func anthropicStop(r string) string {
	switch r {
	case "tool_calls", "tool_use":
		return "tool_use"
	case "length", "max_tokens":
		return "max_tokens"
	case "stop_sequence":
		return "stop_sequence"
	}
	return "end_turn"
}

func messageStart(id, model string) string {
	return named("message_start", M{"message": M{"id": id, "type": "message", "role": "assistant", "model": model,
		"content": []any{}, "stop_reason": nil, "stop_sequence": nil, "usage": M{"input_tokens": 0, "output_tokens": 0}}})
}

func blockDelta(index uint32, delta M) string {
	return named("content_block_delta", M{"index": index, "delta": delta})
}

func blockStart(index uint32, block any) string {
	return named("content_block_start", M{"index": index, "content_block": block})
}

func blockStop(index uint32) string { return named("content_block_stop", M{"index": index}) }

const messageStopFrame = "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
const pingFrame = "event: ping\ndata: {\"type\":\"ping\"}\n\n"

func anthropicFrame(e Event) string {
	switch e.Type {
	case "start":
		return messageStart(e.ID, e.Model)
	case "delta", "reasoning_delta":
		return blockDelta(0, M{"type": "text_delta", "text": e.Text})
	case "tool_delta":
		out := ""
		if e.CallID != nil && e.Name != nil {
			out = blockStart(e.Index, M{"type": "tool_use", "id": *e.CallID, "name": *e.Name, "input": M{}})
		}
		if e.Input != nil {
			out += blockDelta(e.Index, M{"type": "input_json_delta", "partial_json": *e.Input})
		}
		return out
	case "stop":
		return named("message_delta", M{"delta": M{"stop_reason": anthropicStop(reason(e.Finish, "")), "stop_sequence": nil},
			"usage": M{"output_tokens": 0}}) + messageStopFrame
	case "server_tool_result":
		out := ""
		for i, b := range e.Blocks {
			out += blockStart(uint32(i), b) + blockStop(uint32(i))
		}
		return out
	case "ping":
		return pingFrame
	}
	return ""
}

func chatChunk(delta M, finish any) M {
	return M{"id": "", "object": "chat.completion.chunk", "choices": []any{M{"index": 0, "delta": delta, "finish_reason": finish}}}
}

func chatFinish(r *string) string {
	v := reason(r, "end_turn")
	if v == "end_turn" {
		v = "stop"
	}
	return data(chatChunk(M{}, v))
}

const done = "data: [DONE]\n\n"

func openaiFrame(e Event, model string) string {
	switch e.Type {
	case "start":
		c := chatChunk(M{"role": "assistant", "content": ""}, nil)
		c["id"], c["model"] = e.ID, model
		return data(c)
	case "delta":
		return data(chatChunk(M{"content": e.Text}, nil))
	case "reasoning_delta":
		return data(chatChunk(M{"reasoning_content": e.Text}, nil))
	case "tool_delta":
		out := ""
		if e.CallID != nil && e.Name != nil {
			out = data(chatChunk(M{"tool_calls": []any{M{"index": e.Index, "id": *e.CallID, "type": "function",
				"function": M{"name": *e.Name, "arguments": ""}}}}, nil))
		}
		if e.Input != nil {
			out += data(chatChunk(M{"tool_calls": []any{M{"index": e.Index, "function": M{"arguments": *e.Input}}}}, nil))
		}
		return out
	case "stop":
		return chatFinish(e.Finish) + "\n" + done
	}
	return ""
}

func textChunk(model string, text string, finish any) M {
	return M{"id": "", "object": "text_completion", "model": model,
		"choices": []any{M{"index": 0, "text": text, "logprobs": nil, "finish_reason": finish}}}
}

func completionsFinish(r *string, model string) string {
	v := reason(r, "end_turn")
	if v == "max_tokens" || v == "length" {
		v = "length"
	} else {
		v = "stop"
	}
	return data(textChunk(model, "", v))
}

func completionsFrame(e Event, model string) string {
	switch e.Type {
	case "start":
		c := textChunk(e.Model, "", nil)
		c["id"] = e.ID
		return data(c)
	case "delta":
		return data(textChunk(model, e.Text, nil))
	case "stop":
		return completionsFinish(e.Finish, model) + "\n" + done
	}
	return ""
}

func geminiParts(parts []any, model string) M {
	v := M{"candidates": []any{M{"content": M{"parts": parts, "role": "model"}}}}
	if model != "" {
		v["modelVersion"] = model
	}
	return v
}

func geminiStop(r string, usage *Usage) M {
	finish := "STOP"
	if r == "max_tokens" {
		finish = "MAX_TOKENS"
	}
	frame := M{"candidates": []any{M{"finishReason": finish, "content": M{"parts": []any{}, "role": "model"}}}}
	if usage != nil {
		meta := M{"promptTokenCount": n32(usage.Prompt), "candidatesTokenCount": n32(usage.Completion), "totalTokenCount": usage.total()}
		if cr := n32(usage.CacheRead); cr > 0 {
			meta["cachedContentTokenCount"] = cr
		}
		frame["usageMetadata"] = meta
	}
	return frame
}

func geminiFrame(e Event, model string) string {
	switch e.Type {
	case "delta":
		return data(geminiParts([]any{M{"text": e.Text}}, model))
	case "reasoning_delta":
		return data(geminiParts([]any{M{"thought": true, "text": e.Text}}, model))
	case "stop":
		return data(geminiStop(reason(e.Finish, ""), nil))
	case "tool_delta":
		var args any = M{}
		if e.Input != nil {
			if v, ok := parsedJSON(*e.Input); ok {
				args = v
			}
		}
		return data(geminiParts([]any{M{"functionCall": M{"name": e.Name, "args": args}}}, ""))
	}
	return ""
}

// StopFrame is the closing frame written after an upstream stream broke off.
func StopFrame(client, model string) string {
	stop := StopEvent("end_turn")
	switch client {
	case OpenAI:
		return openaiFrame(stop, model)
	case Responses:
		return (&responses{}).push(stop, model)
	case Completions:
		return completionsFrame(stop, model)
	case Gemini:
		return geminiFrame(stop, model)
	}
	return anthropicFrame(stop)
}

// ErrorFrame is a stream error in the client's protocol (thinking_strip.rs::wire_error_frame).
func ErrorFrame(client, anthropicType, message string) string {
	switch client {
	case OpenAI, Responses, Completions:
		return data(M{"error": M{"message": message, "type": "server_error", "code": 502}}) + done
	case Gemini:
		return data(M{"error": M{"code": 502, "message": message, "status": "UNAVAILABLE"}})
	}
	return "event: error\n" + data(M{"type": "error", "error": M{"type": anthropicType, "message": message}})
}

// ---- stateful client streams ----

// Stream renders events as the client's SSE frames. Usage is held back until the closing frame.
type Stream struct {
	client, model     string
	includeUsage      bool
	usage             Usage
	stopped, flushed  bool
	finish            *string
	next              uint32 // anthropic content blocks
	textIdx, thinkIdx *uint32
	toolWire          map[uint32]uint32
	responses         responses
}

// NewStream renders for client; model is the name the client asked for.
func NewStream(client, model string, includeUsage bool) *Stream {
	return &Stream{client: client, model: model, includeUsage: includeUsage, toolWire: map[uint32]uint32{}}
}

func (s *Stream) alloc() uint32 {
	s.next++
	return s.next - 1
}

// Push renders one event.
func (s *Stream) Push(e Event) string {
	switch s.client {
	case Responses:
		return s.responses.push(e, s.model)
	case OpenAI, Completions:
		switch e.Type {
		case "usage":
			if s.includeUsage {
				s.usage.merge(e.Usage)
			}
			return ""
		case "stop":
			if !s.stopped {
				s.stopped, s.finish = true, e.Finish
			}
			return ""
		}
		if s.client == OpenAI {
			return openaiFrame(e, s.model)
		}
		return completionsFrame(e, s.model)
	}
	switch e.Type {
	case "usage":
		s.usage.merge(e.Usage)
		return ""
	case "stop":
		if s.stopped {
			return ""
		}
		s.stopped, s.finish = true, e.Finish
		if s.client == Gemini {
			return ""
		}
		var open []uint32
		for _, i := range []*uint32{s.textIdx, s.thinkIdx} {
			if i != nil {
				open = append(open, *i)
			}
		}
		for _, w := range s.toolWire {
			open = append(open, w)
		}
		slices.Sort(open)
		out := ""
		for _, i := range open {
			out += blockStop(i)
		}
		return out
	}
	if s.client == Gemini {
		return geminiFrame(e, s.model)
	}
	return s.anthropic(e)
}

func (s *Stream) anthropic(e Event) string {
	out := ""
	switch e.Type {
	case "start":
		return messageStart(e.ID, e.Model)
	case "delta":
		if s.textIdx == nil {
			i := s.alloc()
			s.textIdx = &i
			out = blockStart(i, M{"type": "text", "text": ""})
		}
		return out + blockDelta(*s.textIdx, M{"type": "text_delta", "text": e.Text})
	case "reasoning_delta":
		if s.thinkIdx == nil {
			i := s.alloc()
			s.thinkIdx = &i
			out = blockStart(i, M{"type": "thinking", "thinking": ""})
		}
		return out + blockDelta(*s.thinkIdx, M{"type": "thinking_delta", "thinking": e.Text})
	case "tool_delta":
		if _, ok := s.toolWire[e.Index]; !ok && e.CallID != nil && e.Name != nil {
			w := s.alloc()
			s.toolWire[e.Index] = w
			out = blockStart(w, M{"type": "tool_use", "id": *e.CallID, "name": *e.Name, "input": M{}})
		}
		if e.Input != nil {
			w, ok := s.toolWire[e.Index]
			if !ok {
				w = e.Index
			}
			out += blockDelta(w, M{"type": "input_json_delta", "partial_json": *e.Input})
		}
		return out
	case "server_tool_result":
		for _, b := range e.Blocks {
			i := s.alloc()
			out += blockStart(i, b) + blockStop(i)
		}
		return out
	case "ping":
		return pingFrame
	}
	return ""
}

// Flush writes the closing frames once the upstream stream has ended.
func (s *Stream) Flush() string {
	switch s.client {
	case Responses:
		return ""
	case OpenAI, Completions:
		if s.flushed {
			return ""
		}
		s.flushed = true
		if !s.stopped {
			return done
		}
		var out string
		var usage M
		if s.client == OpenAI {
			out = chatFinish(s.finish)
		} else {
			out = completionsFinish(s.finish, s.model)
		}
		if s.includeUsage {
			u := M{"prompt_tokens": n32(s.usage.Prompt), "completion_tokens": n32(s.usage.Completion), "total_tokens": s.usage.total()}
			if s.client == OpenAI {
				if s.usage.CacheRead != nil {
					u["prompt_tokens_details"] = M{"cached_tokens": *s.usage.CacheRead}
				}
				usage = M{"id": "", "object": "chat.completion.chunk", "choices": []any{}, "usage": u}
			} else {
				usage = M{"id": "", "object": "text_completion", "model": s.model, "choices": []any{}, "usage": u}
			}
			out += data(usage)
		}
		return out + done
	}
	if !s.stopped || s.flushed {
		return ""
	}
	finish := reason(s.finish, "")
	s.finish = nil
	if s.client == Gemini {
		return data(geminiStop(finish, &s.usage))
	}
	return named("message_delta", M{"delta": M{"stop_reason": anthropicStop(finish), "stop_sequence": nil},
		"usage": M{"input_tokens": n32(s.usage.Prompt), "output_tokens": n32(s.usage.Completion),
			"cache_read_input_tokens": n32(s.usage.CacheRead), "cache_creation_input_tokens": n32(s.usage.CacheWrite)}}) + messageStopFrame
}

// MarkDone suppresses the closing frames after an error frame has been written.
func (s *Stream) MarkDone() { s.stopped, s.flushed, s.finish = true, true, nil }

// ---- responses client ----

type textItem struct {
	id         string
	idx        uint64
	acc        strings.Builder
	partOpened bool
}

type toolItem struct {
	textItem
	call, name string
}

type responses struct {
	seq, next         uint64
	id, model         string
	created, finished bool
	createdAt         int64
	text, reasoning   *textItem
	tools             map[uint32]*toolItem
	usage             *Usage
}

func (s *responses) frame(event string, v M) string {
	v["type"], v["sequence_number"] = event, s.seq
	s.seq++
	return "event: " + event + "\n" + data(v)
}

func (s *responses) snapshot(status string, output []any, usage any) M {
	return M{"id": s.id, "object": "response", "status": status, "created_at": s.createdAt, "model": s.model, "output": output, "usage": usage}
}

func (s *responses) ensureCreated(model string) string {
	if s.created {
		return ""
	}
	if s.model == "" {
		s.model = model
	}
	s.created, s.createdAt = true, time.Now().Unix()
	out := s.frame("response.created", M{"response": s.snapshot("in_progress", []any{}, nil)})
	return out + s.frame("response.in_progress", M{"response": s.snapshot("in_progress", []any{}, nil)})
}

func (s *responses) added(idx uint64, item M) string {
	return s.frame("response.output_item.added", M{"output_index": idx, "item": item})
}

func (s *responses) newItem(prefix string) (string, uint64) {
	idx := s.next
	s.next++
	return prefix + strconv.FormatUint(idx, 10), idx
}

func (s *responses) newTool(index uint32, call, name string) string {
	id, idx := s.newItem("fc_")
	if s.tools == nil {
		s.tools = map[uint32]*toolItem{}
	}
	s.tools[index] = &toolItem{textItem{id: id, idx: idx}, call, name}
	return s.added(idx, M{"id": id, "type": "function_call", "status": "in_progress", "call_id": call, "name": name, "arguments": ""})
}

func (s *responses) push(e Event, model string) string {
	switch e.Type {
	case "start":
		if s.created {
			return ""
		}
		s.id, s.model = e.ID, e.Model
		return s.ensureCreated(model)
	case "usage":
		if s.usage == nil {
			u := *e.Usage
			s.usage = &u
		} else {
			s.usage.merge(e.Usage)
		}
	case "delta":
		out := s.ensureCreated(model)
		if s.text == nil {
			id, idx := s.newItem("msg_")
			out += s.added(idx, M{"id": id, "type": "message", "status": "in_progress", "role": "assistant", "content": []any{}})
			out += s.frame("response.content_part.added", M{"item_id": id, "output_index": idx, "content_index": 0,
				"part": M{"type": "output_text", "text": "", "annotations": []any{}}})
			s.text = &textItem{id: id, idx: idx}
		}
		s.text.acc.WriteString(e.Text)
		return out + s.frame("response.output_text.delta", M{"item_id": s.text.id, "output_index": s.text.idx, "content_index": 0,
			"delta": e.Text, "logprobs": []any{}})
	case "reasoning_delta":
		out := s.ensureCreated(model)
		if s.reasoning == nil {
			id, idx := s.newItem("rs_")
			out += s.added(idx, M{"id": id, "type": "reasoning", "content": []any{}, "summary": []any{}})
			s.reasoning = &textItem{id: id, idx: idx}
		}
		r := s.reasoning
		r.acc.WriteString(e.Text)
		if !r.partOpened {
			out += s.frame("response.reasoning_summary_part.added", M{"item_id": r.id, "output_index": r.idx, "summary_index": 0,
				"part": M{"type": "summary_text", "text": ""}})
			r.partOpened = true
		}
		return out + s.frame("response.reasoning_summary_text.delta", M{"item_id": r.id, "output_index": r.idx, "summary_index": 0, "delta": e.Text})
	case "tool_delta":
		out := s.ensureCreated(model)
		if e.CallID != nil && e.Name != nil && s.tools[e.Index] == nil {
			out += s.newTool(e.Index, *e.CallID, *e.Name)
		}
		if e.Input != nil {
			if s.tools[e.Index] == nil {
				out += s.newTool(e.Index, "call_"+strconv.FormatUint(uint64(e.Index), 10), "")
			}
			t := s.tools[e.Index]
			t.acc.WriteString(*e.Input)
			out += s.frame("response.function_call_arguments.delta", M{"item_id": t.id, "output_index": t.idx, "delta": *e.Input})
		}
		return out
	case "stop":
		if s.finished {
			return ""
		}
		s.finished = true
		return s.close(e, model)
	}
	return ""
}

func (s *responses) close(e Event, model string) string {
	out := s.ensureCreated(model)
	incomplete := e.Finish != nil && (*e.Finish == "length" || *e.Finish == "max_tokens")
	type closure struct {
		idx    uint64
		frames string
		item   M
	}
	var closures []closure
	if t := s.text; t != nil {
		text := t.acc.String()
		frames := s.frame("response.output_text.done", M{"item_id": t.id, "output_index": t.idx, "content_index": 0, "text": text, "logprobs": []any{}})
		frames += s.frame("response.content_part.done", M{"item_id": t.id, "output_index": t.idx, "content_index": 0,
			"part": M{"type": "output_text", "text": text, "annotations": []any{}}})
		closures = append(closures, closure{t.idx, frames, M{"id": t.id, "type": "message", "status": "completed", "role": "assistant",
			"content": []any{M{"type": "output_text", "text": text, "annotations": []any{}}}}})
	}
	if r := s.reasoning; r != nil {
		text := r.acc.String()
		frames := s.frame("response.reasoning_summary_text.done", M{"item_id": r.id, "output_index": r.idx, "summary_index": 0, "text": text})
		frames += s.frame("response.reasoning_summary_part.done", M{"item_id": r.id, "output_index": r.idx, "summary_index": 0,
			"part": M{"type": "summary_text", "text": text}})
		closures = append(closures, closure{r.idx, frames, M{"id": r.id, "type": "reasoning", "summary": []any{M{"type": "summary_text", "text": text}}}})
	}
	// ponytail: Rust iterates a HashMap here, so the order of several tool closures is random there.
	var tools []*toolItem
	for _, t := range s.tools {
		tools = append(tools, t)
	}
	slices.SortFunc(tools, func(a, b *toolItem) int { return int(a.idx) - int(b.idx) })
	for _, t := range tools {
		args := t.acc.String()
		frames := s.frame("response.function_call_arguments.done", M{"item_id": t.id, "output_index": t.idx, "arguments": args})
		closures = append(closures, closure{t.idx, frames, M{"id": t.id, "type": "function_call", "status": "completed",
			"call_id": t.call, "name": t.name, "arguments": args}})
	}
	slices.SortStableFunc(closures, func(a, b closure) int { return int(a.idx) - int(b.idx) })
	output := []any{}
	for _, c := range closures {
		out += c.frames + s.frame("response.output_item.done", M{"output_index": c.idx, "item": c.item})
		output = append(output, c.item)
	}
	status, event := "completed", "response.completed"
	if incomplete {
		status, event = "incomplete", "response.incomplete"
	}
	var usage any
	if u := s.usage; u != nil {
		j := M{"input_tokens": n32(u.Prompt), "output_tokens": n32(u.Completion), "total_tokens": u.total()}
		if cr := n32(u.CacheRead); cr > 0 {
			j["input_tokens_details"] = M{"cached_tokens": cr}
		}
		usage = j
	}
	response := s.snapshot(status, output, usage)
	if incomplete {
		response["incomplete_details"] = M{"reason": "max_output_tokens"}
	}
	return out + s.frame(event, M{"response": response})
}
