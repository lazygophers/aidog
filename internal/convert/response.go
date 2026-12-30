package convert

import (
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
)

// answer is the protocol-neutral non-stream response (NonStreamResponse).
type answer struct {
	id, model, stop    string
	text, reasoning    string // "" when absent
	tools              []toolUse
	in, out, cacheRead int64
	server             []any
	order              Order
}

type toolUse struct {
	id, name string
	input    any
}

func orModel(body any, fallback string) string {
	if s := strAt(body, "model"); s != "" {
		return s
	}
	return fallback
}

func arguments(v any, order Order) any {
	if s, ok := v.(string); ok {
		if x, ok := order.Parsed(s); ok {
			return x
		}
	}
	return M{}
}

func num(v any, k string) int64 {
	n, _ := i64(object(v)[k])
	return n
}

func parseAnthropic(body any, fallback string) *answer {
	o := object(body)
	id, ok := o["id"].(string)
	model, hasModel := o["model"]
	content, isList := o["content"].([]any)
	if !ok || !hasModel || !isList {
		return nil
	}
	r := &answer{id: id, model: fallback, stop: "end_turn"}
	if s, ok := model.(string); ok {
		r.model = s
	}
	var reasoning []string
	for _, b := range content {
		bo := object(b)
		t, ok := bo["type"].(string)
		if !ok {
			return nil
		}
		switch t {
		case "text":
			r.text += str(bo["text"])
		case "thinking":
			if s, ok := bo["thinking"].(string); ok {
				reasoning = append(reasoning, s)
			}
		case "tool_use":
			tid, ok1 := bo["id"].(string)
			name, ok2 := bo["name"].(string)
			if !ok1 || !ok2 {
				return nil
			}
			input, ok := bo["input"]
			if !ok {
				input = M{}
			}
			r.tools = append(r.tools, toolUse{tid, name, input})
		}
	}
	r.reasoning = strings.Join(reasoning, "\n\n")
	if s, ok := o["stop_reason"].(string); ok {
		r.stop = s
	}
	usage := object(o["usage"])
	in, ok1 := i64(usage["input_tokens"])
	out, ok2 := i64(usage["output_tokens"])
	if !ok1 || !ok2 {
		return nil
	}
	r.in, r.out, r.cacheRead = in, out, num(usage, "cache_read_input_tokens")
	return r
}

func firstChoice(body any) any {
	if c := list(object(body)["choices"]); len(c) > 0 {
		return c[0]
	}
	return nil
}

func chatUsage(r *answer, body any, plainCached bool) {
	usage := object(object(body)["usage"])
	r.in, r.out = num(usage, "prompt_tokens"), num(usage, "completion_tokens")
	cached, ok := object(usage["prompt_tokens_details"])["cached_tokens"]
	if !ok && plainCached {
		cached = usage["cached_tokens"]
	}
	r.cacheRead, _ = i64(cached)
}

func parseOpenAI(body any, fallback string, order Order) *answer {
	choice := object(firstChoice(body))
	message, ok := choice["message"]
	if !ok {
		return nil
	}
	mo := object(message)
	r := &answer{id: strAt(body, "id"), model: orModel(body, fallback), text: str(mo["content"]), reasoning: str(mo["reasoning_content"]), stop: "end_turn"}
	for _, tc := range list(mo["tool_calls"]) {
		fn := object(tc)["function"]
		r.tools = append(r.tools, toolUse{strAt(tc, "id"), strAt(fn, "name"), arguments(object(fn)["arguments"], order)})
	}
	switch str(choice["finish_reason"]) {
	case "tool_calls":
		r.stop = "tool_use"
	case "length":
		r.stop = "max_tokens"
	}
	chatUsage(r, body, true)
	return r
}

func parseCompletions(body any, fallback string) *answer {
	c := firstChoice(body)
	if c == nil {
		return nil
	}
	choice := object(c)
	r := &answer{id: strAt(body, "id"), model: orModel(body, fallback), stop: "end_turn"}
	if message, ok := choice["message"]; ok {
		r.text, r.reasoning = strAt(message, "content"), strAt(message, "reasoning_content")
	} else {
		r.text = str(choice["text"])
	}
	if str(choice["finish_reason"]) == "length" {
		r.stop = "max_tokens"
	}
	chatUsage(r, body, false)
	return r
}

func parseResponses(body any, fallback string, order Order) *answer {
	o := object(body)
	output, ok := o["output"].([]any)
	if !ok {
		return nil
	}
	r := &answer{id: strAt(body, "id"), model: orModel(body, fallback), stop: "end_turn"}
	var reasoning []string
	call := func(v any) {
		vo := object(v)
		cid, ok := vo["call_id"]
		if !ok {
			cid = vo["id"]
		}
		t := toolUse{str(cid), str(vo["name"]), arguments(vo["arguments"], order)}
		if t.id != "" || t.name != "" {
			r.tools = append(r.tools, t)
		}
	}
	for _, item := range output {
		io := object(item)
		if summary, ok := io["summary"].([]any); ok {
			for _, s := range summary {
				if t, ok := object(s)["text"].(string); ok {
					reasoning = append(reasoning, t)
				}
			}
		} else if content, ok := io["content"].([]any); ok {
			for _, c := range content {
				t, ok := object(c)["text"].(string)
				if !ok {
					continue
				}
				switch strAt(c, "type") {
				case "reasoning":
					reasoning = append(reasoning, t)
				case "text", "output_text":
					r.text += t
				}
			}
		}
		if fc, ok := io["function_call"]; ok {
			call(fc)
		} else if str(io["type"]) == "function_call" {
			call(item)
		}
		r.text += str(io["text"])
	}
	r.reasoning = strings.Join(reasoning, "\n\n")
	usage := object(o["usage"])
	r.in, r.out, r.cacheRead = num(usage, "input_tokens"), num(usage, "output_tokens"), num(usage["input_tokens_details"], "cached_tokens")
	r.server, _, _ = ServerToolEvents(body, Responses)
	return r
}

// GeminiUsage reads a usageMetadata object; input excludes the cached tokens.
func GeminiUsage(usage any) (input, output, cached int64, ok bool) {
	o := object(usage)
	for _, k := range []string{"promptTokenCount", "candidatesTokenCount", "thoughtsTokenCount", "cachedContentTokenCount"} {
		if _, has := o[k]; has {
			ok = true
		}
	}
	at := func(k string) int64 { return max(num(o, k), 0) }
	cached = at("cachedContentTokenCount")
	input = max(at("promptTokenCount")-cached, 0)
	output = max(at("candidatesTokenCount")+at("thoughtsTokenCount"), 0)
	return
}

func parseGemini(body any, fallback string) *answer {
	c := list(object(body)["candidates"])
	if len(c) == 0 {
		return nil
	}
	candidate := object(c[0])
	parts, ok := object(candidate["content"])["parts"].([]any)
	if !ok {
		return nil
	}
	r := &answer{id: strAt(body, "id"), model: orModel(body, fallback), stop: "end_turn"}
	var reasoning []string
	for _, p := range parts {
		po := object(p)
		if t, ok := po["text"].(string); ok {
			if boolean(po["thought"]) {
				reasoning = append(reasoning, t)
			} else {
				r.text += t
			}
		}
		if fc, ok := po["functionCall"]; ok {
			args, ok := object(fc)["args"]
			if !ok {
				args = M{}
			}
			r.tools = append(r.tools, toolUse{fmt.Sprintf("tool_%d", len(r.tools)), strAt(fc, "name"), args})
		}
	}
	r.reasoning = strings.Join(reasoning, "\n\n")
	if str(candidate["finishReason"]) == "MAX_TOKENS" {
		r.stop = "max_tokens"
	}
	if in, out, cached, ok := GeminiUsage(object(body)["usageMetadata"]); ok {
		r.in, r.out, r.cacheRead = in, out, cached
	}
	r.server, _, _ = ServerToolEvents(body, Gemini)
	return r
}

var serverToolSeq atomic.Uint64

var unknownServerItems = map[string]bool{"code_interpreter_call": true, "file_search_call": true, "image_generation_call": true,
	"mcp_call": true, "mcp_list_tools": true, "computer_call": true}

// ServerToolEvents turns an upstream's server-side tool activity into Anthropic result blocks and
// names what it recognised and what it could not carry.
func ServerToolEvents(body any, wire string) (blocks []any, recognized, unrecognized []string) {
	o := object(body)
	switch wire {
	case Responses:
		var items []any
		if item, ok := o["item"]; ok {
			if str(o["type"]) != "response.output_item.done" {
				return
			}
			items = []any{item}
		} else if items, ok = o["output"].([]any); !ok {
			return
		}
		citations := []any{}
		for _, item := range items {
			for _, c := range list(object(item)["content"]) {
				for _, a := range list(object(c)["annotations"]) {
					if strAt(a, "type") == "url_citation" {
						citations = append(citations, M{"type": "web_search_result", "title": strAt(a, "title"), "url": strAt(a, "url")})
					}
				}
			}
		}
		for _, item := range items {
			switch t := strAt(item, "type"); {
			case t == "web_search_call":
				id, ok := object(item)["id"].(string)
				if !ok {
					id = "srvtoolu_resp_0"
				}
				blocks = append(blocks,
					M{"type": "server_tool_use", "id": id, "name": "web_search", "input": M{"query": strAt(object(item)["action"], "query")}},
					M{"type": "web_search_tool_result", "tool_use_id": id, "content": citations})
				recognized = append(recognized, "web_search_call")
			case unknownServerItems[t]:
				unrecognized = append(unrecognized, t)
			}
		}
	case Gemini:
		for _, candidate := range list(o["candidates"]) {
			co := object(candidate)
			nextID := func() string { return fmt.Sprintf("srvtoolu_g%d", serverToolSeq.Add(1)) }
			if g, ok := co["groundingMetadata"]; ok {
				var queries []string
				for _, q := range list(object(g)["webSearchQueries"]) {
					if s, ok := q.(string); ok {
						queries = append(queries, s)
					}
				}
				chunks := []any{}
				for _, c := range list(object(g)["groundingChunks"]) {
					web := object(object(c)["web"])
					if uri, ok := web["uri"].(string); ok {
						chunks = append(chunks, M{"type": "web_search_result", "title": str(web["title"]), "url": uri})
					}
				}
				if len(chunks) > 0 || len(queries) > 0 {
					id, query := nextID(), ""
					if len(queries) > 0 {
						query = queries[0]
					}
					blocks = append(blocks,
						M{"type": "server_tool_use", "id": id, "name": "web_search", "input": M{"query": query}},
						M{"type": "web_search_tool_result", "tool_use_id": id, "content": chunks})
					recognized = append(recognized, "groundingMetadata")
				}
			}
			if u, ok := co["urlContextMetadata"]; ok {
				if metas := list(object(u)["urlMetadata"]); len(metas) > 0 {
					id, uri, title := nextID(), strAt(metas[0], "uri"), strAt(metas[0], "title")
					blocks = append(blocks,
						M{"type": "server_tool_use", "id": id, "name": "web_fetch", "input": M{"url": uri}},
						M{"type": "web_fetch_tool_result", "tool_use_id": id,
							"content": M{"type": "web_fetch_result", "url": uri, "title": title, "page_size": 0, "content": ""}})
					recognized = append(recognized, "urlContextMetadata")
					if len(metas) > 1 {
						unrecognized = append(unrecognized, "urlContextMetadata")
					}
				}
			}
			for _, part := range list(object(co["content"])["parts"]) {
				for _, key := range []string{"executableCode", "codeExecutionResult"} {
					if _, ok := object(part)[key]; ok {
						unrecognized = append(unrecognized, key)
					}
				}
			}
		}
	}
	slices.Sort(recognized)
	return blocks, slices.Compact(recognized), unrecognized
}

// Response converts a non-stream upstream answer for the client; ok is false when it passes through.
func Response(body any, wire, client, model string) (M, bool) {
	return response(body, wire, client, model, nil)
}

func response(body any, wire, client, model string, order Order) (M, bool) {
	if wire == client {
		return nil, false
	}
	parsers := map[string]func(any, string) *answer{Anthropic: parseAnthropic, Completions: parseCompletions, Gemini: parseGemini,
		OpenAI:    func(b any, m string) *answer { return parseOpenAI(b, m, order) },
		Responses: func(b any, m string) *answer { return parseResponses(b, m, order) }}
	parse, ok := parsers[wire]
	if !ok {
		return nil, false
	}
	r := parse(body, model)
	if r == nil {
		return nil, false
	}
	r.order = order
	if hasReasoningTag(r.text) {
		inline, clean := splitReasoning(r.text)
		r.text = clean
		if inline != "" {
			if r.reasoning != "" {
				inline = r.reasoning + "\n\n" + inline
			}
			r.reasoning = inline
		}
	}
	switch client {
	case Anthropic:
		return renderAnthropic(r), true
	case OpenAI:
		return renderOpenAI(r), true
	case Responses:
		return renderResponses(r), true
	case Completions:
		return renderCompletions(r), true
	case Gemini:
		return renderGemini(r), true
	}
	return nil, false
}

func renderAnthropic(r *answer) M {
	content := []any{}
	if r.reasoning != "" {
		content = append(content, M{"type": "thinking", "thinking": r.reasoning})
	}
	if r.text != "" {
		content = append(content, M{"type": "text", "text": r.text})
	}
	for _, t := range r.tools {
		content = append(content, M{"type": "tool_use", "id": t.id, "name": t.name, "input": t.input})
	}
	content = append(content, r.server...)
	if len(content) == 0 {
		content = append(content, M{"type": "text", "text": ""})
	}
	return M{"id": r.id, "type": "message", "role": "assistant", "model": r.model, "content": content,
		"stop_reason": r.stop, "stop_sequence": nil,
		"usage": M{"input_tokens": r.in, "output_tokens": r.out, "cache_read_input_tokens": r.cacheRead}}
}

func renderOpenAI(r *answer) M {
	message := M{"role": "assistant"}
	if r.text != "" {
		message["content"] = r.text
	}
	if r.reasoning != "" {
		message["reasoning_content"] = r.reasoning
	}
	if len(r.tools) > 0 {
		calls := []any{}
		for _, t := range r.tools {
			calls = append(calls, M{"id": t.id, "type": "function", "function": M{"name": t.name, "arguments": r.order.Text(t.input)}})
		}
		message["tool_calls"] = calls
	}
	finish := "stop"
	switch r.stop {
	case "tool_use":
		finish = "tool_calls"
	case "max_tokens":
		finish = "length"
	}
	return M{"id": r.id, "model": r.model, "choices": []any{M{"index": 0, "message": message, "finish_reason": finish}},
		"usage": M{"prompt_tokens": r.in, "completion_tokens": r.out, "total_tokens": r.in + r.out,
			"prompt_tokens_details": M{"cached_tokens": r.cacheRead}}}
}

func renderResponses(r *answer) M {
	message := func(text string) M {
		return M{"type": "message", "role": "assistant", "status": "completed",
			"content": []any{M{"type": "output_text", "text": text, "annotations": []any{}}}}
	}
	output := []any{}
	if r.text != "" {
		output = append(output, message(r.text))
	}
	if r.reasoning != "" {
		output = append(output, M{"type": "summary", "text": r.reasoning})
	}
	for _, t := range r.tools {
		output = append(output, M{"type": "function_call", "id": t.id, "call_id": t.id, "name": t.name, "arguments": r.order.Text(t.input)})
	}
	if len(output) == 0 {
		output = append(output, message(""))
	}
	return M{"id": r.id, "model": r.model, "status": "completed", "output": output,
		"usage": M{"input_tokens": r.in, "output_tokens": r.out, "total_tokens": r.in + r.out}}
}

func renderCompletions(r *answer) M {
	finish := "stop"
	if r.stop == "max_tokens" {
		finish = "length"
	}
	return M{"id": r.id, "model": r.model, "choices": []any{M{"index": 0, "text": r.reasoning + r.text, "finish_reason": finish}},
		"usage": M{"prompt_tokens": r.in, "completion_tokens": r.out, "total_tokens": r.in + r.out}}
}

func renderGemini(r *answer) M {
	parts := []any{}
	if r.text != "" {
		parts = append(parts, M{"text": r.text})
	}
	if r.reasoning != "" {
		parts = append(parts, M{"thought": true, "text": r.reasoning})
	}
	for _, t := range r.tools {
		parts = append(parts, M{"functionCall": M{"name": t.name, "args": t.input}})
	}
	if len(parts) == 0 {
		parts = append(parts, M{"text": ""})
	}
	finish := "STOP"
	if r.stop == "max_tokens" {
		finish = "MAX_TOKENS"
	}
	prompt := r.in + r.cacheRead
	usage := M{"promptTokenCount": prompt, "candidatesTokenCount": r.out, "totalTokenCount": prompt + r.out}
	if r.cacheRead > 0 {
		usage["cachedContentTokenCount"] = r.cacheRead
	}
	return M{"candidates": []any{M{"content": M{"parts": parts, "role": "model"}, "finishReason": finish, "index": 0}},
		"usageMetadata": usage, "modelVersion": r.model}
}
