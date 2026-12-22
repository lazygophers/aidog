package convert

import "strings"

// Build renders r for the upstream wire protocol and returns the body and the API path
// (converter/request.rs).
func Build(r *Request, wire string) (M, string) {
	switch wire {
	case Anthropic:
		return toAnthropic(r), "/v1/messages"
	case Gemini:
		return toGemini(r), PassthroughPath(Gemini, r.Model, r.Stream != nil && *r.Stream)
	case Responses:
		return toResponses(r), "/responses"
	case Completions:
		return toCompletions(r), "/completions"
	}
	return toOpenAI(r), "/chat/completions"
}

// PassthroughPath is the API path of a same-protocol forward.
func PassthroughPath(wire, model string, stream bool) string {
	switch wire {
	case Anthropic:
		return "/v1/messages"
	case Gemini:
		verb := "generateContent"
		if stream {
			verb = "streamGenerateContent"
		}
		return "/v1beta/models/" + model + ":" + verb
	case Responses:
		return "/responses"
	case Completions:
		return "/completions"
	}
	return "/chat/completions"
}

// put sets the optional fields a request carries.
func (r *Request) put(body M, maxKey string) {
	if r.MaxTokens != nil && maxKey != "" {
		body[maxKey] = *r.MaxTokens
	}
	if r.Temperature != nil {
		body["temperature"] = *r.Temperature
	}
	if r.TopP != nil {
		body["top_p"] = *r.TopP
	}
	if r.Stream != nil {
		body["stream"] = *r.Stream
	}
}

func systemText(system any) (string, bool) {
	switch s := system.(type) {
	case string:
		return s, true
	case []any:
		var t []string
		for _, b := range s {
			if x, ok := object(b)["text"].(string); ok {
				t = append(t, x)
			}
		}
		return strings.Join(t, "\n"), true
	}
	return "", false
}

func toAnthropic(r *Request) M {
	msgs := []any{}
	for _, m := range r.Messages {
		if m.Role == "system" {
			continue
		}
		role := "user"
		if m.Role == "assistant" {
			role = "assistant"
		}
		var content any
		if m.Text != nil {
			content = *m.Text
		} else {
			blocks := []any{}
			for _, b := range m.Blocks {
				switch {
				case b.Kind == "text" || b.Kind == "tool_use" || b.Kind == "tool_result":
					blocks = append(blocks, b.value())
				case b.rawType() == "image":
					blocks = append(blocks, b.Raw)
				case b.rawType() == "thinking":
					if _, ok := object(b.Raw)["signature"]; ok {
						blocks = append(blocks, b.Raw)
					}
				}
			}
			content = blocks
		}
		msgs = append(msgs, M{"role": role, "content": content})
	}
	body := M{"model": r.Model, "messages": msgs, "max_tokens": uint32(4096)}
	r.put(body, "max_tokens")
	if r.System != nil {
		body["system"] = r.System
	}
	if r.Tools != nil {
		tools := []any{}
		for _, t := range r.Tools {
			o := M{"name": t.Name}
			for k, v := range t.Extra {
				o[k] = v
			}
			if t.Type != nil {
				o["type"] = *t.Type
			}
			if t.Description != nil {
				o["description"] = *t.Description
			}
			if s, ok := t.Schema.(map[string]any); !(t.serverTool() && ok && len(s) == 0) {
				o["input_schema"] = t.Schema
			}
			if t.Cache != nil {
				o["cache_control"] = t.Cache
			}
			tools = append(tools, o)
		}
		body["tools"] = tools
	}
	if r.disabled() {
		body["thinking"] = M{"type": "disabled"}
	} else if b := r.budget(); b != nil {
		body["thinking"] = M{"type": "enabled", "budget_tokens": *b}
	}
	if c := r.ToolChoice; c != nil {
		if c.Kind == "named" {
			body["tool_choice"] = M{"type": "tool", "name": c.Name}
		} else {
			body["tool_choice"] = M{"type": c.Kind}
		}
	}
	return body
}

func imagePart(v any) (any, bool) {
	src, ok := object(v)["source"].(map[string]any)
	if !ok {
		return nil, false
	}
	var url string
	switch str(src["type"]) {
	case "base64":
		mt, ok := src["media_type"].(string)
		if !ok {
			mt = "application/octet-stream"
		}
		url = "data:" + mt + ";base64," + str(src["data"])
	case "url":
		if url, ok = src["url"].(string); !ok {
			return nil, false
		}
	default:
		return nil, false
	}
	return M{"type": "image_url", "image_url": M{"url": url}}, true
}

func choiceName(c *Choice) string {
	if c.Kind == "any" {
		return "required"
	}
	return c.Kind
}

func optional(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func toOpenAI(r *Request) M {
	msgs := []any{}
	add := func(role string, content any) { msgs = append(msgs, M{"role": role, "content": content}) }
	if s, ok := systemText(r.System); ok {
		add("system", s)
	}
	for _, m := range r.Messages {
		if m.Text != nil {
			add(m.Role, *m.Text)
			continue
		}
		var texts []string
		var calls []any
		hasResult := false
		for _, b := range m.Blocks {
			switch b.Kind {
			case "text":
				texts = append(texts, b.Text)
			case "tool_use":
				calls = append(calls, M{"id": b.ID, "type": "function", "function": M{"name": b.Name, "arguments": r.order.Text(b.Input)}})
			case "tool_result":
				hasResult = true
			}
		}
		text := strings.Join(texts, "\n")
		if calls != nil {
			msg := M{"role": "assistant", "tool_calls": calls}
			if texts != nil {
				msg["content"] = text
			}
			msgs = append(msgs, msg)
			continue
		}
		var lifted []any
		if hasResult {
			for _, b := range m.Blocks {
				if b.Kind != "tool_result" {
					continue
				}
				for _, cb := range b.Blocks {
					if strAt(cb, "type") == "image" {
						if p, ok := imagePart(cb); ok {
							lifted = append(lifted, p)
						}
					}
				}
				msgs = append(msgs, M{"role": "tool", "content": toolError(b.Content, b.IsError), "tool_call_id": b.UseID})
			}
		} else {
			for _, b := range m.Blocks {
				if b.rawType() == "image" {
					if p, ok := imagePart(b.Raw); ok {
						lifted = append(lifted, p)
					}
				} else if b.Kind == "media" && b.Data != nil {
					if format, ok := strings.CutPrefix(b.MediaType, "audio/"); ok && format != "" {
						lifted = append(lifted, M{"type": "input_audio", "input_audio": M{"data": *b.Data, "format": format}})
					}
				}
			}
		}
		role := m.Role
		if hasResult {
			role = "user"
		}
		if lifted != nil {
			content := []any{}
			if text != "" {
				content = append(content, M{"type": "text", "text": text})
			}
			add(role, append(content, lifted...))
		} else if texts != nil {
			add(role, text)
		}
	}
	body := M{"model": r.Model, "messages": msgs}
	r.put(body, "max_tokens")
	kept := clientTools(r.Tools)
	if len(kept) > 0 {
		tools := []any{}
		for _, t := range kept {
			fn := M{"name": t.Name, "parameters": t.Schema}
			if t.Description != nil {
				fn["description"] = *t.Description
			}
			tools = append(tools, M{"type": "function", "function": fn})
		}
		body["tools"] = tools
	}
	if c := r.ToolChoice; c != nil && namedToolAvailable(c, r.Tools, kept) {
		if c.Kind == "named" {
			body["tool_choice"] = M{"type": "function", "function": M{"name": c.Name}}
		} else {
			body["tool_choice"] = choiceName(c)
		}
	}
	if e := r.effort(); e != nil {
		body["reasoning_effort"] = *e
	}
	return body
}

func inputImage(v any) (any, bool) {
	src, ok := object(v)["source"].(map[string]any)
	if !ok {
		return nil, false
	}
	switch str(src["type"]) {
	case "base64":
		mt, ok := src["media_type"].(string)
		if !ok {
			mt = "application/octet-stream"
		}
		return M{"type": "input_image", "image_url": "data:" + mt + ";base64," + str(src["data"])}, true
	case "url":
		return M{"type": "input_image", "image_url": str(src["url"])}, true
	case "file_id":
		return M{"type": "input_image", "file_id": str(src["file_id"])}, true
	}
	return nil, false
}

func toResponses(r *Request) M {
	input := []any{}
	for _, m := range r.Messages {
		role := m.Role
		if role == "system" {
			role = "developer"
		}
		part := "input_text"
		if m.Role == "assistant" {
			part = "output_text"
		}
		var parts, lifted []any
		flush := func() {
			if parts != nil {
				input = append(input, M{"type": "message", "role": role, "content": parts})
				parts = nil
			}
		}
		for _, b := range m.blocks() {
			switch {
			case b.Kind == "text":
				parts = append(parts, M{"type": part, "text": b.Text})
			case b.rawType() == "image":
				if p, ok := inputImage(b.Raw); ok {
					parts = append(parts, p)
				}
			case b.Kind == "tool_use":
				flush()
				input = append(input, M{"type": "function_call", "call_id": b.ID, "name": b.Name, "arguments": r.order.Text(b.Input)})
			case b.Kind == "tool_result":
				for _, cb := range b.Blocks {
					if strAt(cb, "type") == "image" {
						if p, ok := inputImage(cb); ok {
							lifted = append(lifted, p)
						}
					}
				}
				flush()
				input = append(input, M{"type": "function_call_output", "call_id": b.UseID, "output": toolError(b.Content, b.IsError)})
			}
		}
		flush()
		if lifted != nil {
			input = append(input, M{"type": "message", "role": "user", "content": lifted})
		}
	}
	body := M{"model": r.Model, "input": input}
	r.put(body, "max_output_tokens")
	if s, ok := systemText(r.System); ok {
		body["instructions"] = s
	}
	kept := clientTools(r.Tools)
	var tools []any
	for _, t := range kept {
		tools = append(tools, M{"type": "function", "name": t.Name, "description": optional(t.Description), "parameters": t.Schema})
	}
	seen := map[string]bool{}
	for _, t := range r.Tools {
		key := t.nativeServerTool(Responses)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		o := M{"type": key}
		filters := M{}
		for _, k := range []string{"allowed_domains", "blocked_domains"} {
			if v, ok := t.Extra[k]; ok {
				filters[k] = v
			}
		}
		if len(filters) > 0 {
			o["filters"] = filters
		}
		if v, ok := t.Extra["user_location"]; ok {
			o["user_location"] = v
		}
		tools = append(tools, o)
	}
	if tools != nil {
		body["tools"] = tools
	}
	if c := r.ToolChoice; c != nil && namedToolAvailable(c, r.Tools, kept) {
		if c.Kind == "named" {
			body["tool_choice"] = M{"type": "function", "name": c.Name}
		} else {
			body["tool_choice"] = choiceName(c)
		}
	}
	if r.disabled() {
		body["reasoning"] = M{"effort": "none"}
	} else if e := r.effort(); e != nil {
		body["reasoning"] = M{"effort": *e}
	}
	return body
}

func stopList(v any) []any {
	switch s := v.(type) {
	case string:
		return []any{s}
	case []any:
		var out []any
		for _, x := range s {
			if isStr(x) {
				out = append(out, x)
			}
		}
		return out
	}
	return nil
}

func firstOf(m M, keys ...string) (any, bool) {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return v, true
		}
	}
	return nil, false
}

var roleLabels = map[string]string{"user": "User", "assistant": "Assistant", "system": "System", "tool": "Tool"}

func toCompletions(r *Request) M {
	var lines []string
	for _, m := range r.Messages {
		var sb strings.Builder
		for _, b := range m.blocks() {
			switch b.Kind {
			case "text":
				sb.WriteString(b.Text)
			case "tool_use":
				sb.WriteString("\n[tool_use " + b.Name + "] " + r.order.Text(b.Input))
			case "tool_result":
				sb.WriteString("\n[tool_result] " + toolError(b.Content, b.IsError))
			case "media":
				sb.WriteString("\n[" + b.MediaType + " block]")
			}
		}
		lines = append(lines, roleLabels[m.Role]+": "+sb.String())
	}
	body := M{"model": r.Model, "prompt": strings.Join(lines, "\n\n")}
	r.put(body, "max_tokens")
	if v, ok := firstOf(r.Extra, "stop", "stop_sequences"); ok {
		if s := stopList(v); s != nil {
			body["stop"] = s
		}
	}
	return body
}

func geminiPart(b Block) M {
	switch {
	case b.Kind == "text":
		return M{"text": b.Text}
	case b.Kind == "tool_use":
		return M{"functionCall": M{"name": b.Name, "args": b.Input}}
	case b.Kind == "tool_result":
		name := b.UseID
		if b.ToolName != nil {
			name = *b.ToolName
		}
		return M{"functionResponse": M{"name": name, "response": M{"result": toolError(b.Content, b.IsError)}}}
	case b.Kind == "media":
		if b.Data != nil {
			return M{"inlineData": M{"mimeType": b.MediaType, "data": *b.Data}}
		}
		if b.URL != nil {
			return M{"fileData": M{"mimeType": b.MediaType, "fileUri": *b.URL}}
		}
		return M{}
	case b.rawType() == "thinking":
		p := M{"thought": true}
		if t, ok := object(b.Raw)["thinking"].(string); ok {
			p["text"] = t
		}
		return p
	case b.rawType() == "image":
		src := object(object(b.Raw)["source"])
		or := func(k string, d any) any {
			if v, ok := src[k]; ok {
				return v
			}
			return d
		}
		switch str(src["type"]) {
		case "base64":
			return M{"inlineData": M{"mimeType": or("media_type", "application/octet-stream"), "data": or("data", "")}}
		case "url":
			return M{"fileData": M{"fileUri": or("url", nil)}}
		}
		return M{}
	}
	if t, ok := object(b.Raw)["text"].(string); ok {
		return M{"text": t}
	}
	return M{}
}

func toGemini(r *Request) M {
	contents := []any{}
	for _, m := range r.Messages {
		role := "user"
		if m.Role == "assistant" {
			role = "model"
		}
		parts := []any{}
		for _, b := range m.blocks() {
			parts = append(parts, geminiPart(b))
		}
		contents = append(contents, M{"role": role, "parts": parts})
	}
	body := M{"contents": contents}
	if s, ok := systemText(r.System); ok {
		body["systemInstruction"] = M{"role": "user", "parts": []any{M{"text": s}}}
	}
	var tools []any
	var decls []any
	for _, t := range clientTools(r.Tools) {
		d := M{"name": t.Name, "parameters": t.Schema}
		if t.Description != nil {
			d["description"] = *t.Description
		}
		decls = append(decls, d)
	}
	if decls != nil {
		tools = append(tools, M{"functionDeclarations": decls})
	}
	seen := map[string]bool{}
	for _, t := range r.Tools {
		if key := t.nativeServerTool(Gemini); key != "" && !seen[key] {
			seen[key] = true
			if key == "google_search" {
				tools = append(tools, M{"googleSearch": M{}})
			} else {
				tools = append(tools, M{"urlContext": M{}})
			}
		}
	}
	if tools != nil {
		body["tools"] = tools
	}
	gc := M{}
	if r.MaxTokens != nil {
		gc["maxOutputTokens"] = *r.MaxTokens
	}
	if r.Temperature != nil {
		gc["temperature"] = *r.Temperature
	}
	if r.TopP != nil {
		gc["topP"] = *r.TopP
	}
	if v, ok := firstOf(r.Extra, "stopSequences", "stop_sequences", "stop"); ok {
		if s := stopList(v); s != nil {
			gc["stopSequences"] = s
		}
	}
	if v, ok := firstOf(r.Extra, "topK", "top_k"); ok {
		if k := u32Of(v); k != nil {
			gc["topK"] = *k
		}
	}
	mime, hasMime := r.Extra["responseMimeType"].(string)
	schema, hasSchema := r.Extra["responseSchema"]
	if !hasMime && !hasSchema {
		rf := object(r.Extra["response_format"])
		switch str(rf["type"]) {
		case "json_object":
			mime, hasMime = "application/json", true
		case "json_schema":
			mime, hasMime = "application/json", true
			schema, hasSchema = object(rf["json_schema"])["schema"]
		}
	}
	if hasMime {
		gc["responseMimeType"] = mime
	}
	if hasSchema {
		gc["responseSchema"] = schema
	}
	include, hasInclude := r.Extra["includeThoughts"].(bool)
	think := M{}
	if hasInclude {
		think["includeThoughts"] = include
	}
	if r.disabled() {
		think["thinkingBudget"] = 0
		gc["thinkingConfig"] = think
	} else if b := r.budget(); b != nil || hasInclude {
		if b != nil {
			think["thinkingBudget"] = *b
		}
		gc["thinkingConfig"] = think
	}
	if len(gc) > 0 {
		body["generationConfig"] = gc
	}
	if v, ok := r.Extra["safetySettings"]; ok {
		body["safetySettings"] = v
	}
	return body
}
