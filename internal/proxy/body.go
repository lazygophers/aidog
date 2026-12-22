package proxy

// Same-protocol body rewrites and response reading.
// Port of Rust outbound_shape.rs, usage.rs, stream.rs and retry.rs (the parts forwarding needs).

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
)

func object(v any) map[string]any { m, _ := v.(map[string]any); return m }
func list(v any) []any            { l, _ := v.([]any); return l }
func str(v any) string            { s, _ := v.(string); return s }

// parseObject decodes s as one JSON value, keeping number literals.
func parseValue(s []byte) (any, bool) {
	if !json.Valid(s) {
		return nil, false
	}
	d := json.NewDecoder(strings.NewReader(string(s)))
	d.UseNumber()
	var v any
	return v, d.Decode(&v) == nil
}

func host(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return strings.ToLower(p.Hostname())
}

// rewriteBody applies the outbound rewrites Rust applies when client and upstream speak the same protocol.
func rewriteBody(body map[string]any, protocol, model, baseURL string, stream bool) {
	body["model"] = model
	msgs := list(body["messages"])
	if protocol == "anthropic" {
		msgs = dropBlocks(body, msgs, func(b map[string]any) bool {
			t := str(b["type"])
			return (t == "thinking" || t == "redacted_thinking") && str(b["signature"]) == ""
		})
		if host(baseURL) != "api.anthropic.com" {
			for _, m := range msgs {
				if str(object(m)["role"]) == "system" {
					object(m)["role"] = "user"
				}
			}
			dropUnmatchedThinking(body, msgs)
		}
	}
	if protocol == "openai" {
		if v, ok := body["max_completion_tokens"]; ok {
			delete(body, "max_completion_tokens")
			if v != nil {
				body["max_tokens"] = v
			}
		}
		stripAutoDetail(body)
	}
	for _, m := range list(body["messages"]) {
		if c, ok := object(m)["content"].([]any); ok {
			object(m)["content"] = keep(c, func(b map[string]any) bool { return str(b["type"]) != "redacted_thinking" })
		}
	}
	if !stream {
		hoistSystem(body)
	}
	if protocol == "openai" && host(baseURL) == "api.openai.com" {
		if v, ok := body["max_tokens"]; ok {
			delete(body, "max_tokens")
			body["max_completion_tokens"] = v
		}
	}
}

func keep(blocks []any, f func(map[string]any) bool) []any {
	out := []any{}
	for _, b := range blocks {
		if f(object(b)) {
			out = append(out, b)
		}
	}
	return out
}

// dropBlocks removes matching content blocks, then any message left with an empty content array.
func dropBlocks(body map[string]any, msgs []any, drop func(map[string]any) bool) []any {
	removed := false
	for _, m := range msgs {
		if c, ok := object(m)["content"].([]any); ok {
			k := keep(c, func(b map[string]any) bool { return !drop(b) })
			removed = removed || len(k) != len(c)
			object(m)["content"] = k
		}
	}
	if !removed {
		return msgs
	}
	out := []any{}
	for _, m := range msgs {
		if c, ok := object(m)["content"].([]any); !ok || len(c) > 0 {
			out = append(out, m)
		}
	}
	body["messages"] = out
	return out
}

// dropUnmatchedThinking turns thinking off when history has assistant turns without a thinking block.
func dropUnmatchedThinking(body map[string]any, msgs []any) {
	t, ok := body["thinking"]
	if !ok || str(object(t)["type"]) == "disabled" {
		return
	}
	delete(body, "context_management")
	for _, m := range msgs {
		if str(object(m)["role"]) != "assistant" {
			continue
		}
		switch c := object(m)["content"].(type) {
		case string:
			if c != "" {
				delete(body, "thinking")
				return
			}
		case []any:
			if len(c) > 0 && len(keep(c, func(b map[string]any) bool { return str(b["type"]) == "thinking" })) == 0 {
				delete(body, "thinking")
				return
			}
		}
	}
}

func stripAutoDetail(v any) {
	switch x := v.(type) {
	case []any:
		for _, c := range x {
			stripAutoDetail(c)
		}
	case map[string]any:
		if img := object(x["image_url"]); str(img["detail"]) == "auto" {
			delete(img, "detail")
		}
		for _, c := range x {
			stripAutoDetail(c)
		}
	}
}

// hoistSystem moves system messages out of a multi-turn history into the top-level system field.
func hoistSystem(body map[string]any) {
	msgs := list(body["messages"])
	assistant := false
	for _, m := range msgs {
		assistant = assistant || str(object(m)["role"]) == "assistant"
	}
	if !assistant {
		return
	}
	kept, moved, any_ := []any{}, []any{}, false
	for _, m := range msgs {
		if str(object(m)["role"]) != "system" {
			kept = append(kept, m)
			continue
		}
		any_ = true
		switch c := object(m)["content"].(type) {
		case string:
			moved = append(moved, map[string]any{"type": "text", "text": c})
		case []any:
			for _, b := range c {
				if object(b) != nil {
					moved = append(moved, b)
				}
			}
		}
	}
	if !any_ {
		return
	}
	body["messages"] = kept
	if len(moved) == 0 {
		return
	}
	switch s := body["system"].(type) {
	case []any:
		body["system"] = append(s, moved...)
	case string:
		body["system"] = append([]any{map[string]any{"type": "text", "text": s}}, moved...)
	default:
		body["system"] = moved
	}
}

type usage struct{ in, out, cache, cacheWrite, cacheWrite1h int64 }

func num(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	return i, err == nil
}

// readUsage normalises the usage object of either protocol. inInput is the part of input that was cached.
func readUsage(u map[string]any) usage {
	get := func(k string) (int64, bool) { return num(u[k]) }
	detail := func(o, k string) (int64, bool) { return num(object(u[o])[k]) }
	var r usage
	var inInput int64
	e5, ok5 := detail("cache_creation", "ephemeral_5m_input_tokens")
	e1, ok1 := detail("cache_creation", "ephemeral_1h_input_tokens")
	read, okRead := get("cache_read_input_tokens")
	flat, okFlat := get("cache_creation_input_tokens")
	switch {
	case okRead || ok5 || ok1 || okFlat:
		r.cache = read
		if ok5 || ok1 {
			r.cacheWrite, r.cacheWrite1h = e5, e1
		} else {
			r.cacheWrite = flat
		}
	default:
		if c, ok := detail("prompt_tokens_details", "cached_tokens"); ok {
			r.cache, inInput = c, c
		} else if c, ok := detail("input_tokens_details", "cached_tokens"); ok {
			w, _ := detail("input_tokens_details", "cache_write_tokens")
			r.cache, r.cacheWrite, inInput = c, w, c+w
		} else if c, ok := get("cached_tokens"); ok {
			r.cache, inInput = c, c
		} else if c, ok := get("cache_tokens"); ok {
			r.cache = c
		} else if c, ok := get("prompt_cache_hit_tokens"); ok {
			r.cache, inInput = c, c
		}
	}
	in, ok := get("input_tokens")
	if !ok {
		in, ok = get("prompt_tokens")
	}
	if ok {
		r.in = max(in-inInput, 0)
	}
	if r.out, ok = get("output_tokens"); !ok {
		r.out, _ = get("completion_tokens")
	}
	return r
}

func responseModel(v map[string]any) string {
	for _, m := range []any{v["model"], object(v["response"])["model"], object(v["message"])["model"], v["modelVersion"]} {
		if s := strings.TrimSpace(str(m)); s != "" {
			return s
		}
	}
	return ""
}

func validBody(b []byte) bool {
	s := strings.TrimSpace(string(b))
	if s == "" {
		return false
	}
	v, ok := parseValue([]byte(s))
	if !ok {
		return true
	}
	o := object(v)
	if _, has := o["error"]; has || str(o["type"]) == "error" {
		return false
	}
	if c, ok := o["choices"].([]any); ok {
		for _, x := range c {
			for _, k := range []string{"message", "text", "delta"} {
				if _, has := object(x)[k]; has {
					return true
				}
			}
		}
		return false
	}
	if c, ok := o["content"].([]any); ok {
		return len(c) > 0
	}
	return len(o) > 0
}

type peek int

const (
	needMore peek = iota
	meaningful
	emptyOrError
)

// classifyStreamStart decides whether the head of a 2xx stream carries anything.
func classifyStreamStart(text string, ended bool) peek {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if ev, ok := strings.CutPrefix(line, "event:"); ok {
			if strings.EqualFold(strings.TrimSpace(ev), "error") {
				return emptyOrError
			}
			continue
		}
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			return emptyOrError
		}
		if v, ok := parseValue([]byte(data)); ok {
			if _, has := object(v)["error"]; has || str(object(v)["type"]) == "error" {
				return emptyOrError
			}
		}
		return meaningful
	}
	if ended {
		return emptyOrError
	}
	return needMore
}

func hasTerminator(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if d, ok := strings.CutPrefix(line, "data: "); ok {
			if strings.TrimSpace(d) == "[DONE]" || strings.Contains(d, `"finishReason"`) {
				return true
			}
			for _, t := range []string{"message_stop", "response.completed"} {
				if strings.Contains(d, `"type":"`+t+`"`) || strings.Contains(d, `"type": "`+t+`"`) {
					return true
				}
			}
		}
		if ev, ok := strings.CutPrefix(line, "event: "); ok {
			if ev = strings.TrimSpace(ev); ev == "message_stop" || ev == "response.completed" {
				return true
			}
		}
	}
	return false
}

var sseModel = regexp.MustCompile(`"model"\s*:\s*"[^"]*"`)
