package middleware

// Rules on a same-protocol body, which is forwarded as it is: the text slots of each wire
// protocol are rewritten in place (Rust proxy/middleware_body.rs).

import (
	"log/slog"
	"slices"
	"strings"

	"github.com/lazygophers/aidog/internal/convert"
)

func object(v any) map[string]any { m, _ := v.(map[string]any); return m }

// slot rewrites the string at m[k] with f, when there is one.
func slot(m map[string]any, k string, f func(string) string) {
	if s, ok := m[k].(string); ok {
		m[k] = f(s)
	}
}

// content rewrites a string content, or the text of each of its blocks.
func content(m map[string]any, k string, f func(string) string) {
	if blocks, ok := m[k].([]any); ok {
		for _, b := range blocks {
			slot(object(b), "text", f)
		}
		return
	}
	slot(m, k, f)
}

func eachString(l []any, f func(string) string) {
	for i, v := range l {
		if s, ok := v.(string); ok {
			l[i] = f(s)
		}
	}
}

// visitTexts walks the system or the message texts of a body of the wire protocol.
func visitTexts(body map[string]any, wire string, system bool, f func(string) string) {
	items := func(k string) []any { l, _ := body[k].([]any); return l }
	switch wire {
	case convert.Anthropic:
		if system {
			content(body, "system", f)
			return
		}
		for _, m := range items("messages") {
			content(object(m), "content", f)
		}
	case convert.OpenAI:
		for _, m := range items("messages") {
			role, _ := object(m)["role"].(string)
			if (role == "system" || role == "developer") == system {
				content(object(m), "content", f)
			}
		}
	case convert.Completions:
		if !system {
			if l, ok := body["prompt"].([]any); ok {
				eachString(l, f)
			} else {
				slot(body, "prompt", f)
			}
		}
	case convert.Responses:
		if system {
			content(body, "instructions", f)
			return
		}
		l, ok := body["input"].([]any)
		if !ok {
			slot(body, "input", f)
			return
		}
		for i, it := range l {
			if _, has := object(it)["content"]; has {
				content(object(it), "content", f)
			} else if s, ok := it.(string); ok {
				l[i] = f(s)
			}
		}
	case convert.Gemini:
		parts := func(node any) {
			l, _ := object(node)["parts"].([]any)
			for _, p := range l {
				slot(object(p), "text", f)
			}
		}
		if system {
			parts(body["systemInstruction"])
			parts(body["system_instruction"])
			return
		}
		for _, c := range items("contents") {
			parts(c)
		}
	}
}

// texts are the strings of a body, by slot.
type texts struct{ system, messages, all []string }

func collect(body map[string]any, wire string) (t texts) {
	visitTexts(body, wire, true, func(s string) string { t.system = append(t.system, s); return s })
	visitTexts(body, wire, false, func(s string) string { t.messages = append(t.messages, s); return s })
	return t
}

// write puts the rewritten strings back in the order they were collected.
func writeBack(body map[string]any, wire string, t texts) {
	for _, side := range []struct {
		system bool
		slots  []string
	}{{true, t.system}, {false, t.messages}} {
		i := 0
		visitTexts(body, wire, side.system, func(s string) string {
			if i < len(side.slots) {
				s = side.slots[i]
			}
			i++
			return s
		})
	}
}

func (t texts) aggregate() string {
	var b strings.Builder
	for _, l := range [][]string{t.system, t.messages} {
		for _, s := range l {
			b.WriteString(s)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// Body runs the request rules on a passthrough body and reports whether it changed.
func (e *Engine) Body(body map[string]any, wire string, s Scope, headers string) (changed bool) {
	if !e.Enabled || body == nil {
		return false
	}
	defer e.forgetText()
	t := collect(body, wire)
	before := texts{system: slices.Clone(t.system), messages: slices.Clone(t.messages)}
	type op struct{ target, value string } // target "" appends to the system prompt
	var ops []op
	for _, r := range e.phase(false, mountAny, s) {
		if !r.conditions.eval(&view{e: e, reqText: t.aggregate(), reqHeaders: headers, model: s.Model}) {
			continue
		}
	actions:
		for _, a := range r.actions {
			switch a.Kind {
			case "mask", "override":
				replace := e.rewriter(r, a)
				if replace == nil {
					continue
				}
				for name, slots := range map[string][]string{"system": t.system, "messages": t.messages} {
					if touches(a.Params.Fields, name) {
						for i := range slots {
							slots[i] = replace(slots[i])
						}
					}
				}
			case "inject":
				switch p := a.Params; p.InjectMode {
				case "system_append":
					ops = append(ops, op{"", p.Value})
				case "body_set":
					if p.Target != "" {
						ops = append(ops, op{p.Target, p.Value})
					}
				case "header_set":
				default:
					slog.Warn("middleware inject: unknown inject_mode, skip", "mode", p.InjectMode)
				}
			case "warn":
				slog.Warn("middleware inbound(body): warn rule matched", "rule", r.id, "name", r.name)
			case "block":
				break actions
			}
		}
	}
	rewritten := !slices.Equal(before.system, t.system) || !slices.Equal(before.messages, t.messages)
	if rewritten {
		writeBack(body, wire, t)
	}
	for _, o := range ops {
		if o.target == "" {
			appendSystem(body, wire, o.value)
		} else {
			body[o.target] = o.value
		}
	}
	return rewritten || len(ops) > 0
}

func appendSystem(body map[string]any, wire, value string) {
	block := map[string]any{"type": "text", "text": value}
	switch wire {
	case convert.Anthropic:
		switch s := body["system"].(type) {
		case string:
			body["system"] = s + "\n" + value
		case []any:
			body["system"] = append(s, block)
		default:
			body["system"] = value
		}
	case convert.OpenAI:
		l, ok := body["messages"].([]any)
		if _, has := body["messages"]; has && !ok {
			return
		}
		for _, m := range l {
			role, _ := object(m)["role"].(string)
			if s, ok := object(m)["content"].(string); ok && (role == "system" || role == "developer") {
				object(m)["content"] = s + "\n" + value
				return
			}
		}
		body["messages"] = append([]any{map[string]any{"role": "system", "content": value}}, l...)
	case convert.Responses:
		if s, ok := body["instructions"].(string); ok {
			value = s + "\n" + value
		}
		body["instructions"] = value
	case convert.Gemini:
		key := "systemInstruction"
		if _, ok := body["system_instruction"]; ok {
			key = "system_instruction"
		}
		part := map[string]any{"text": value}
		if l, ok := object(body[key])["parts"].([]any); ok {
			object(body[key])["parts"] = append(l, part)
		} else {
			body[key] = map[string]any{"parts": []any{part}}
		}
	}
}

// sessionField is true for the client's own session identifiers, which are never masked.
func sessionField(top bool, parent, key string) bool {
	return top && key == "session_id" || parent == "metadata" && (key == "user_id" || key == "session_id")
}

// visitAll walks every string of a body that may carry content, in a fixed order.
func visitAll(v any, top bool, parent string, f func(string) string) any {
	switch x := v.(type) {
	case string:
		if !(strings.HasPrefix(x, "data:") && strings.Contains(x, ";base64,")) {
			return f(x)
		}
	case []any:
		for i := range x {
			x[i] = visitAll(x[i], false, "", f)
		}
	case map[string]any:
		kind, _ := x["type"].(string)
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			skip := top && k == "model" || sessionField(top, parent, k)
			switch k {
			case "id", "tool_use_id", "tool_call_id", "call_id", "file_data":
				skip = true
			case "signature":
				skip = skip || kind == "thinking" || kind == "redacted_thinking"
			case "thinking":
				skip = skip || kind == "thinking"
			case "data":
				skip = skip || kind == "redacted_thinking" || kind == "base64" || parent == "input_audio" || parent == "inlineData" || parent == "inline_data"
			}
			if _, isString := x[k].(string); skip && isString {
				continue
			}
			x[k] = visitAll(x[k], false, k, f)
		}
	}
	return v
}
