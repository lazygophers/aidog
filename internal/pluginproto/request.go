package pluginproto

import "github.com/lazygophers/aidog/internal/convert"

// Request is the JSON a module's convert_request receives: Rust's serde form of ChatRequest.
func Request(r *convert.Request) map[string]any {
	out := map[string]any{}
	for k, v := range r.Extra {
		out[k] = v
	}
	messages := make([]any, len(r.Messages))
	for i, m := range r.Messages {
		var content any
		if m.Text != nil {
			content = *m.Text
		} else {
			blocks := make([]any, len(m.Blocks))
			for j, b := range m.Blocks {
				blocks[j] = b.Value()
			}
			content = blocks
		}
		messages[i] = map[string]any{"role": m.Role, "content": content}
	}
	out["model"], out["messages"] = r.Model, messages
	set := func(k string, present bool, v func() any) {
		if present {
			out[k] = v()
		}
	}
	set("system", r.System != nil, func() any { return r.System })
	set("max_tokens", r.MaxTokens != nil, func() any { return *r.MaxTokens })
	set("temperature", r.Temperature != nil, func() any { return *r.Temperature })
	set("top_p", r.TopP != nil, func() any { return *r.TopP })
	set("stream", r.Stream != nil, func() any { return *r.Stream })
	set("tools", r.Tools != nil, func() any {
		tools := make([]any, len(r.Tools))
		for i, t := range r.Tools {
			v := map[string]any{}
			for k, x := range t.Extra {
				v[k] = x
			}
			v["name"], v["description"], v["input_schema"] = t.Name, t.Description, t.Schema
			if t.Type != nil {
				v["type"] = *t.Type
			}
			if t.Cache != nil {
				v["cache_control"] = t.Cache
			}
			tools[i] = v
		}
		return tools
	})
	// The unit variants of Rust's untagged ToolChoice are all null.
	set("tool_choice", r.ToolChoice != nil, func() any {
		if r.ToolChoice.Kind == "named" {
			return map[string]any{"name": r.ToolChoice.Name}
		}
		return nil
	})
	set("thinking_budget", r.ThinkingBudget != nil, func() any { return *r.ThinkingBudget })
	set("thinking_mode", r.ThinkKind != nil || r.ThinkEffort != nil, func() any {
		mode := map[string]any{}
		if r.ThinkKind != nil {
			mode["kind"] = *r.ThinkKind
		}
		if r.ThinkEffort != nil {
			mode["effort"] = *r.ThinkEffort
		}
		return mode
	})
	return out
}
