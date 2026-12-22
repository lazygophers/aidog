package convert

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
)

// fromAnthropic is Rust's serde decoding of ChatRequest (the default arm of parse_incoming_request).
func fromAnthropic(body any, order Order) (*Request, error) {
	o := object(body)
	if o == nil {
		return nil, fmt.Errorf("%w: expected an object", errType)
	}
	f := &fields{m: o}
	r := &Request{Model: f.reqStr("model"), MaxTokens: f.u32("max_tokens"), Temperature: f.f32("temperature"),
		TopP: f.f32("top_p"), Stream: f.boolPtr("stream")}
	msgs, ok := o["messages"].([]any)
	if !ok {
		f.fail("messages")
	}
	for _, x := range msgs {
		mo := object(x)
		m := Message{Role: str(mo["role"])}
		switch m.Role {
		case "user", "assistant", "system", "tool":
		default:
			f.fail("role")
		}
		switch c := mo["content"].(type) {
		case string:
			m.Text = &c
		case []any:
			m.Blocks = []Block{}
			for _, b := range c {
				m.Blocks = append(m.Blocks, blockFrom(b, order))
			}
		default:
			f.fail("content")
		}
		r.Messages = append(r.Messages, m)
	}
	switch s := o["system"].(type) {
	case nil, string, []any:
		r.System = s
	default:
		f.fail("system")
	}
	if tools := f.array("tools"); o["tools"] != nil {
		r.Tools = []Tool{}
		for _, x := range tools {
			tf := &fields{m: object(x)}
			t := Tool{Name: tf.reqStr("name"), Description: tf.str("description"), Type: tf.str("type"),
				Cache: tf.m["cache_control"], Extra: rest(tf.m, "name", "description", "input_schema", "type", "cache_control")}
			if s, ok := tf.m["input_schema"]; ok {
				t.Schema = s
			} else {
				t.Schema = M{}
			}
			if tf.err != nil {
				f.fail("tools")
			}
			r.Tools = append(r.Tools, t)
		}
	}
	// An object with a name picks that tool. Unlike frozen Rust (400), the nameless auto, any and
	// none modes are converted too.
	if c := o["tool_choice"]; c != nil {
		name, named := object(c)["name"].(string)
		switch mode := str(object(c)["type"]); {
		case named:
			r.ToolChoice = &Choice{"named", name}
		case mode == "auto", mode == "any", mode == "none":
			r.ToolChoice = &Choice{Kind: mode}
		case f.err == nil:
			f.err = errors.New("data did not match any variant of untagged enum ToolChoice")
		}
	}
	f.u32("thinking_budget")
	if m := o["thinking_mode"]; m != nil {
		mf := &fields{m: object(m)}
		mf.str("kind")
		mf.str("effort")
		if mf.m == nil || mf.err != nil {
			f.fail("thinking_mode")
		}
	}
	if f.err != nil {
		return nil, f.err
	}
	r.Extra = rest(o, "model", "messages", "system", "max_tokens", "temperature", "top_p", "stream",
		"tools", "tool_choice", "thinking_budget", "thinking_mode")
	thinking := object(r.Extra["thinking"])
	r.ThinkingBudget = u32Of(thinking["budget_tokens"])
	r.ThinkKind = strPtr(thinking["type"])
	r.ThinkEffort = strPtr(object(r.Extra["output_config"])["effort"])
	return r, nil
}

func parsedJSON(s string) (any, bool) {
	if !json.Valid([]byte(s)) {
		return nil, false
	}
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	var v any
	return v, d.Decode(&v) == nil
}

func dataImage(url string, fallbackURL bool) (M, bool) {
	if r, ok := strings.CutPrefix(url, "data:"); ok {
		if mt, data, ok := strings.Cut(r, ";base64,"); ok {
			return M{"type": "base64", "media_type": mt, "data": data}, true
		}
		if !fallbackURL {
			return nil, false
		}
	}
	return M{"type": "url", "url": url}, true
}

func image(source any) Block { return Block{Raw: M{"type": "image", "source": source}} }

func fromOpenAI(body any, order Order) *Request {
	o := object(body)
	if o == nil {
		return nil
	}
	f := &fields{m: o}
	r := &Request{Model: f.reqStr("model"), Temperature: f.f32("temperature"), TopP: f.f32("top_p"), Stream: f.boolPtr("stream")}
	maxTokens, maxCompletion := f.u32("max_tokens"), f.u32("max_completion_tokens")
	if r.MaxTokens = maxCompletion; r.MaxTokens == nil {
		r.MaxTokens = maxTokens
	}
	effort := f.str("reasoning_effort")
	msgs, ok := o["messages"].([]any)
	if !ok {
		return nil
	}
	callNames := map[string]string{}
	for _, x := range msgs {
		mf := &fields{m: object(x)}
		role, callID := mf.reqStr("role"), mf.str("tool_call_id")
		calls := mf.array("tool_calls")
		type call struct{ id, name, args string }
		var parsed []call
		for _, c := range calls {
			cf := &fields{m: object(c)}
			ff := &fields{m: object(cf.m["function"])}
			one := call{cf.reqStr("id"), ff.reqStr("name"), ff.reqStr("arguments")}
			cf.reqStr("type")
			if cf.err != nil || ff.err != nil {
				return nil
			}
			parsed = append(parsed, one)
		}
		if mf.m == nil || mf.err != nil {
			return nil
		}
		content := mf.m["content"]
		m := Message{Role: role}
		switch role {
		case "system":
			if content != nil {
				r.System = str(content)
			}
			continue
		case "user", "assistant", "tool":
		default:
			m.Role = "user"
		}
		if mf.m["tool_calls"] != nil {
			m.Blocks = []Block{}
			if s := str(content); s != "" {
				m.Blocks = append(m.Blocks, Block{Kind: "text", Text: s})
			}
			for _, c := range parsed {
				input, ok := order.Parsed(c.args)
				if !ok {
					input = M{}
				}
				callNames[c.id] = c.name
				m.Blocks = append(m.Blocks, Block{Kind: "tool_use", ID: c.id, Name: c.name, Input: input})
			}
			r.Messages = append(r.Messages, m)
			continue
		}
		if callID != nil {
			b := Block{Kind: "tool_result", UseID: *callID, Content: str(content)}
			if n, ok := callNames[*callID]; ok {
				b.ToolName = &n
			}
			r.Messages = append(r.Messages, Message{Role: "tool", Blocks: []Block{b}})
			continue
		}
		switch c := content.(type) {
		case string:
			m.Text = &c
		case []any:
			var texts, images, audio []Block
			for _, p := range c {
				if s, ok := p.(string); ok {
					texts = append(texts, Block{Kind: "text", Text: s})
				} else if s, ok := object(p)["text"].(string); ok {
					texts = append(texts, Block{Kind: "text", Text: s})
				}
				switch strAt(p, "type") {
				case "image_url":
					if url, ok := object(object(p)["image_url"])["url"].(string); ok {
						if src, ok := dataImage(url, false); ok {
							images = append(images, image(src))
						}
					}
				case "input_audio":
					ia := object(object(p)["input_audio"])
					if data, ok := ia["data"].(string); ok {
						format, ok := ia["format"].(string)
						if !ok {
							format = "wav"
						}
						audio = append(audio, Block{Kind: "media", MediaType: "audio/" + format, Data: &data})
					}
				}
			}
			all := append(append(append([]Block{}, texts...), images...), audio...)
			if len(all) == 1 && all[0].Kind == "text" {
				m.Text = &all[0].Text
			} else {
				m.Blocks = all
			}
		case nil:
			m.Text = new(string)
		default:
			s := order.Text(c)
			m.Text = &s
		}
		r.Messages = append(r.Messages, m)
	}
	if o["tools"] != nil {
		tools := f.array("tools")
		r.Tools = []Tool{}
		for _, x := range tools {
			tf := &fields{m: object(x)}
			ff := &fields{m: object(tf.m["function"])}
			tf.reqStr("type")
			schema, ok := ff.m["parameters"]
			t := Tool{Name: ff.reqStr("name"), Description: ff.str("description"), Schema: schema}
			if tf.err != nil || ff.err != nil || !ok {
				return nil
			}
			r.Tools = append(r.Tools, t)
		}
	}
	if f.err != nil {
		return nil
	}
	if effort != nil {
		r.ThinkingBudget = effortBudget(*effort)
	}
	switch tc := o["tool_choice"].(type) {
	case string:
		switch tc {
		case "auto":
			r.ToolChoice = &Choice{Kind: "auto"}
		case "required":
			r.ToolChoice = &Choice{Kind: "any"}
		case "none":
			r.ToolChoice = &Choice{Kind: "none"}
		}
	case map[string]any:
		if name, ok := object(tc["function"])["name"].(string); ok {
			r.ToolChoice = &Choice{"named", name}
		}
	}
	r.Extra = rest(o, "model", "messages", "max_tokens", "max_completion_tokens", "temperature", "top_p", "stream",
		"tools", "tool_choice", "reasoning_effort")
	r.modeFromEffort(effort)
	return r
}

func fromResponses(body any, order Order) *Request {
	o := object(body)
	model, ok := o["model"].(string)
	if !ok {
		return nil
	}
	r := &Request{Model: model}
	switch input := o["input"].(type) {
	case string:
		r.Messages = []Message{{Role: "user", Text: &input}}
	case []any:
		for _, item := range input {
			io := object(item)
			switch str(io["type"]) {
			case "function_call":
				args, ok := order.Parsed(str(io["arguments"]))
				if !ok || !isStr(io["arguments"]) {
					args = nil
				}
				r.Messages = append(r.Messages, Message{Role: "assistant",
					Blocks: []Block{{Kind: "tool_use", ID: str(io["call_id"]), Name: str(io["name"]), Input: args}}})
			case "function_call_output":
				out := ""
				if v, ok := io["output"]; ok {
					if s, ok := v.(string); ok {
						out = s
					} else {
						out = order.Text(v)
					}
				}
				r.Messages = append(r.Messages, Message{Role: "tool",
					Blocks: []Block{{Kind: "tool_result", UseID: str(io["call_id"]), Content: out}}})
			default:
				m := responsesContent(io["content"], order)
				switch role := strings.ToLower(str(io["role"])); role {
				case "assistant", "tool":
					m.Role = role
				case "system", "developer":
					m.Role = "system"
				default:
					m.Role = "user"
				}
				r.Messages = append(r.Messages, m)
			}
		}
	default:
		return nil
	}
	if s := str(o["instructions"]); s != "" {
		r.System = s
	}
	if tools, ok := o["tools"].([]any); ok {
		r.Tools = []Tool{}
		for _, t := range tools {
			to := object(t)
			if str(to["type"]) != "function" {
				continue
			}
			schema, ok := to["parameters"]
			if !ok {
				schema = M{}
			}
			r.Tools = append(r.Tools, Tool{Name: str(to["name"]), Description: strPtr(to["description"]), Schema: schema})
		}
	}
	switch tc := o["tool_choice"].(type) {
	case string:
		switch tc {
		case "auto":
			r.ToolChoice = &Choice{Kind: "auto"}
		case "none":
			r.ToolChoice = &Choice{Kind: "none"}
		case "required":
			r.ToolChoice = &Choice{Kind: "any"}
		}
	case map[string]any:
		if name, ok := tc["name"].(string); ok {
			r.ToolChoice = &Choice{"named", name}
		}
	}
	effort := strPtr(object(o["reasoning"])["effort"])
	if effort != nil {
		r.ThinkingBudget = effortBudget(*effort)
	}
	r.MaxTokens, r.Temperature, r.TopP = u32Of(o["max_output_tokens"]), f32Of(o["temperature"]), f32Of(o["top_p"])
	if s, ok := o["stream"].(bool); ok {
		r.Stream = &s
	}
	r.Extra = rest(o, "model", "input", "instructions", "max_output_tokens", "temperature", "top_p", "stream",
		"tools", "tool_choice", "reasoning")
	r.modeFromEffort(effort)
	return r
}

func responsesContent(content any, order Order) Message {
	parts, ok := content.([]any)
	if !ok {
		s := ""
		if x, ok := content.(string); ok {
			s = x
		} else if content != nil {
			s = order.Text(content)
		}
		return Message{Text: &s}
	}
	var texts strings.Builder
	var images []Block
	hasText := false
	for _, p := range parts {
		po := object(p)
		t, typed := po["type"].(string)
		switch {
		case !typed || t == "input_text" || t == "output_text" || t == "text":
			if s, ok := po["text"].(string); ok {
				texts.WriteString(s)
				hasText = true
			}
		case t == "input_image":
			url := ""
			if u, ok := po["image_url"]; ok {
				if s, ok := u.(string); ok {
					url = s
				} else {
					url = strAt(u, "url")
				}
			}
			if url != "" {
				src, _ := dataImage(url, true)
				images = append(images, image(src))
			} else if fid, ok := po["file_id"].(string); ok {
				images = append(images, image(M{"type": "file_id", "file_id": fid}))
			}
		}
	}
	s := texts.String()
	if len(images) == 0 {
		return Message{Text: &s}
	}
	var blocks []Block
	if hasText {
		blocks = append(blocks, Block{Kind: "text", Text: s})
	}
	return Message{Blocks: append(blocks, images...)}
}

func fromCompletions(body any) *Request {
	o := object(body)
	model, ok := o["model"].(string)
	prompt, has := o["prompt"]
	if !ok || !has {
		return nil
	}
	s := str(prompt)
	r := &Request{Model: model, Messages: []Message{{Role: "user", Text: &s}}, MaxTokens: u32Of(o["max_tokens"]),
		Temperature: f32Of(o["temperature"]), TopP: f32Of(o["top_p"]),
		Extra: rest(o, "model", "prompt", "max_tokens", "temperature", "top_p", "stream")}
	if b, ok := o["stream"].(bool); ok {
		r.Stream = &b
	}
	return r
}

var geminiCallSeq atomic.Uint64

func fromGemini(body any, order Order) *Request {
	o := object(body)
	contents, ok := o["contents"].([]any)
	if !ok {
		return nil
	}
	r := &Request{}
	callIDs := map[string][]string{}
	if parts := list(object(o["systemInstruction"])["parts"]); len(parts) > 0 {
		if s, ok := object(parts[0])["text"].(string); ok {
			r.System = s
		}
	}
	for _, c := range contents {
		co := object(c)
		role := "user"
		if str(co["role"]) == "model" {
			role = "assistant"
		}
		parts, ok := co["parts"].([]any)
		if !ok {
			return nil
		}
		var texts []string
		var thinking, media, tools []Block
		for _, p := range parts {
			po := object(p)
			if inline, ok := po["inlineData"]; ok {
				io := object(inline)
				mime, ok := io["mimeType"].(string)
				if !ok {
					mime = "application/octet-stream"
				}
				if strings.HasPrefix(mime, "image/") {
					data, ok := io["data"]
					if !ok {
						data = ""
					}
					media = append(media, image(M{"type": "base64", "media_type": mime, "data": data}))
				} else {
					media = append(media, Block{Kind: "media", MediaType: mime, Data: strPtr(io["data"])})
				}
				continue
			}
			if uri, ok := object(po["fileData"])["fileUri"].(string); ok {
				if m, ok := object(po["fileData"])["mimeType"].(string); ok && !strings.HasPrefix(m, "image/") {
					media = append(media, Block{Kind: "media", MediaType: m, URL: &uri})
				} else {
					media = append(media, image(M{"type": "url", "url": uri}))
				}
				continue
			}
			if t, ok := po["text"].(string); ok {
				if boolean(po["thought"]) {
					thinking = append(thinking, Block{Raw: M{"type": "thinking", "thinking": t}})
				} else {
					texts = append(texts, t)
				}
			}
		}
		for _, p := range parts {
			po := object(p)
			if fc, ok := po["functionCall"]; ok {
				name := strAt(fc, "name")
				args, ok := object(fc)["args"]
				if !ok {
					args = M{}
				}
				id := fmt.Sprintf("gemini-fc-%d", geminiCallSeq.Add(1))
				callIDs[name] = append(callIDs[name], id)
				tools = append(tools, Block{Kind: "tool_use", ID: id, Name: name, Input: args})
			}
			if fr, ok := po["functionResponse"]; ok {
				name := strAt(fr, "name")
				response, ok := object(fr)["response"]
				if !ok {
					response = M{}
				}
				id := "gemini-fc-" + name
				if q := callIDs[name]; len(q) > 0 {
					id, callIDs[name] = q[0], q[1:]
				}
				tools = append(tools, Block{Kind: "tool_result", UseID: id, Content: order.Text(response), ToolName: &name})
			}
		}
		if len(tools)+len(thinking)+len(media) > 0 {
			blocks := []Block{}
			for _, t := range texts {
				blocks = append(blocks, Block{Kind: "text", Text: t})
			}
			r.Messages = append(r.Messages, Message{Role: role, Blocks: append(append(append(blocks, thinking...), media...), tools...)})
			continue
		}
		s := strings.Join(texts, "\n")
		r.Messages = append(r.Messages, Message{Role: role, Text: &s})
	}
	gc := object(o["generationConfig"])
	think := object(gc["thinkingConfig"])
	r.ThinkingBudget = u32Of(think["thinkingBudget"])
	r.MaxTokens, r.Temperature, r.TopP = u32Of(gc["maxOutputTokens"]), f32Of(gc["temperature"]), f32Of(gc["topP"])
	carried := M{}
	for _, k := range []string{"stopSequences", "topK", "responseMimeType", "responseSchema"} {
		if v, ok := gc[k]; ok {
			carried[k] = v
		}
	}
	if v, ok := think["includeThoughts"]; ok {
		carried["includeThoughts"] = v
	}
	if v, ok := o["safetySettings"]; ok {
		carried["safetySettings"] = v
	}
	if len(carried) > 0 {
		r.Extra = carried
	}
	if ts, ok := o["tools"].([]any); ok {
		for _, t := range ts {
			for _, d := range list(object(t)["functionDeclarations"]) {
				do := object(d)
				schema, ok := do["parameters"]
				if !ok {
					schema = M{}
				}
				r.Tools = append(r.Tools, Tool{Name: str(do["name"]), Description: strPtr(do["description"]), Schema: schema})
			}
		}
	}
	if r.ThinkingBudget != nil && *r.ThinkingBudget == 0 {
		d := "disabled"
		r.ThinkKind = &d
	}
	return r
}
