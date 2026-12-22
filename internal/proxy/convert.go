package proxy

// Endpoint choice and the outbound request, converted or passed through.
// Port of Rust forward.rs::{select_endpoint_target,prepare_outbound}, outbound_assemble.rs,
// outbound_shape.rs, endpoint.rs and tool_search.rs.

import (
	"slices"
	"strings"

	"github.com/lazygophers/aidog/internal/convert"
	"github.com/lazygophers/aidog/internal/router"
)

// sourceProtocol is the client's protocol, told by the request path.
func sourceProtocol(path string) string {
	if strings.Contains(path, "/v1beta/") {
		return convert.Gemini
	}
	api, versioned := path, false
	if i := strings.Index(path, "/v1/"); i >= 0 {
		api, versioned = path[i+3:], true
	}
	hit := func(ep string) bool {
		if versioned {
			return strings.HasPrefix(api, ep)
		}
		return strings.HasSuffix(api, ep) || strings.Contains(api, ep+"/")
	}
	switch {
	case hit("/messages"):
		return convert.Anthropic
	case hit("/responses"):
		return convert.Responses
	case hit("/chat/completions"), hit("/completions"), hit("/embeddings"), hit("/rerank"), hit("/images"), hit("/audio"),
		versioned && strings.HasPrefix(api, "/models"):
		return convert.OpenAI
	}
	return convert.Anthropic
}

func modelFromGeminiPath(path string) string {
	_, rest, ok := strings.Cut(path, "/models/")
	if !ok {
		return ""
	}
	seg, _, _ := strings.Cut(rest, "/")
	model, _, _ := strings.Cut(seg, ":")
	return model
}

// selectEndpoint prefers the client's protocol, then openai, then any endpoint; platforms with coding
// endpoints only use endpoints their coding key works on.
func selectEndpoint(eps []router.Endpoint, source string, allowed func(string) bool) *router.Endpoint {
	find := func(f func(router.Endpoint) bool) *router.Endpoint {
		for i := range eps {
			if allowed(eps[i].Protocol) && f(eps[i]) {
				return &eps[i]
			}
		}
		return nil
	}
	first := func(fs ...func(router.Endpoint) bool) *router.Endpoint {
		for _, f := range fs {
			if e := find(f); e != nil {
				return e
			}
		}
		return nil
	}
	if slices.ContainsFunc(eps, func(e router.Endpoint) bool { return e.CodingPlan }) {
		usable := func(e router.Endpoint) bool {
			h := host(e.BaseURL)
			return e.CodingPlan || h != "" && slices.ContainsFunc(eps, func(c router.Endpoint) bool { return c.CodingPlan && host(c.BaseURL) == h })
		}
		return first(func(e router.Endpoint) bool { return e.Protocol == source && usable(e) },
			func(e router.Endpoint) bool { return e.CodingPlan && e.Protocol == convert.OpenAI })
	}
	return first(func(e router.Endpoint) bool { return e.Protocol == source },
		func(e router.Endpoint) bool { return e.Protocol == convert.OpenAI },
		func(e router.Endpoint) bool { return e.Protocol != source })
}

type target struct {
	protocol, baseURL, clientType string
	passthrough, codingPlan       bool
}

func isWire(p string) bool {
	switch p {
	case convert.Anthropic, convert.OpenAI, convert.Responses, convert.Completions, convert.Gemini:
		return true
	}
	return false
}

// target picks the endpoint of the platform for this request.
func (c *call) target(p *router.Platform, supported []string) target {
	any_ := func(string) bool { return true }
	ep := selectEndpoint(p.Endpoints, c.source, any_)
	if ep != nil && supported != nil && !slices.Contains(supported, ep.Protocol) {
		if other := selectEndpoint(p.Endpoints, c.source, func(proto string) bool { return slices.Contains(supported, proto) }); other != nil {
			ep = other
		}
	}
	want := c.source
	if ep == nil {
		// The path's protocol is unsupported: route by what the client's user agent speaks.
		ua := strings.ToLower(header(c.r.Header, "user-agent"))
		proto := ""
		if strings.Contains(ua, "claude-cli") {
			proto = convert.Anthropic
		} else if strings.Contains(ua, "codex") {
			proto = convert.Responses
		}
		for i := range p.Endpoints {
			if proto != "" && p.Endpoints[i].Protocol == proto {
				ep, want = &p.Endpoints[i], proto
				break
			}
		}
	}
	t := target{protocol: p.Type, baseURL: p.BaseURL, clientType: "default"}
	if ep != nil {
		t = target{ep.Protocol, ep.BaseURL, ep.ClientType, ep.Protocol == want, ep.CodingPlan}
		if t.clientType == "" {
			t.clientType = "default"
		}
	}
	return t
}

// apiKey is the platform's key; OpenCode Zen's free tier accepts a placeholder.
func apiKey(p *router.Platform) string {
	zen := func(u string) bool { return strings.Contains(strings.ToLower(u), "opencode.ai/zen") }
	if strings.TrimSpace(p.APIKey) == "" && (p.Type == "opencode_zen" || zen(p.BaseURL) ||
		slices.ContainsFunc(p.Endpoints, func(e router.Endpoint) bool { return zen(e.BaseURL) })) {
		return "$opencode"
	}
	return p.APIKey
}

func officialAnthropic(u string) bool { return host(u) == "api.anthropic.com" }

// outbound builds the upstream body and URL for one attempt and records what was dropped on the way.
func (c *call) outbound(t target, model string, raw []byte, stream bool) ([]byte, string) {
	value, _ := parseValue(raw)
	src := object(value)
	var body map[string]any
	var path string
	var dropped []string
	if t.passthrough {
		fresh, _ := parseValue(raw)
		body = object(fresh)
		if !officialAnthropic(t.baseURL) {
			emulateToolSearch(body)
		}
		if t.protocol == convert.Gemini {
			delete(body, "model")
		} else {
			body["model"] = model
		}
		if t.protocol == convert.Anthropic {
			msgs := dropBlocks(body, list(body["messages"]), func(b map[string]any) bool {
				k := str(b["type"])
				return (k == "thinking" || k == "redacted_thinking") && str(b["signature"]) == ""
			})
			if !officialAnthropic(t.baseURL) {
				for _, m := range msgs {
					if str(object(m)["role"]) == "system" {
						object(m)["role"] = "user"
					}
				}
			}
		}
		path = convert.PassthroughPath(t.protocol, model, c.stream_)
	} else {
		if !officialAnthropic(t.baseURL) {
			emulateToolSearchRequest(c.req)
		}
		c.req.Model = model
		body, path = convert.Build(c.req, t.protocol)
	}
	delete(body, "disable_thinking")
	switch t.protocol {
	case convert.OpenAI:
		if v, ok := body["max_completion_tokens"]; ok {
			delete(body, "max_completion_tokens")
			if v != nil {
				body["max_tokens"] = v
			}
		}
		stripAutoDetail(body)
	case convert.Responses, convert.Completions:
		stripAutoDetail(body)
	}
	dropped = fieldPassthrough(body, src, t)
	if !t.passthrough {
		dropped = append(dropped, c.droppedByTarget(t.protocol)...)
	}
	c.log.FieldTrace = ""
	if len(dropped) > 0 {
		c.log.FieldTrace = "drop:" + strings.Join(dropped, ",drop:")
	}
	if t.protocol == convert.OpenAI && host(t.baseURL) == "api.openai.com" {
		if v, ok := body["max_tokens"]; ok {
			delete(body, "max_tokens")
			body["max_completion_tokens"] = v
		}
	}
	url := joinUpstream(t.baseURL, path)
	if t.protocol == convert.Gemini && stream {
		url += "?alt=sse"
	}
	if t.protocol == convert.Anthropic && !officialAnthropic(url) {
		dropUnmatchedThinking(body, list(body["messages"]))
		for _, m := range list(body["messages"]) {
			if blocks, ok := object(m)["content"].([]any); ok {
				object(m)["content"] = keep(blocks, func(b map[string]any) bool { return str(b["type"]) != "redacted_thinking" })
			}
		}
		if !stream {
			hoistSystem(body)
		}
	}
	c.hasTools = len(list(body["tools"])) > 0
	return []byte(jsonString(body)), url
}

// droppedByTarget names the media and server tools the target protocol cannot carry.
func (c *call) droppedByTarget(wire string) (out []string) {
	for _, m := range c.req.Messages {
		for _, b := range m.Blocks {
			kind, _, ok := strings.Cut(b.MediaType, "/")
			if b.Kind != "media" || !ok || kind != "audio" && kind != "video" {
				continue
			}
			if wire == convert.OpenAI && (kind != "audio" || b.Data == nil) || wire == convert.Anthropic || wire == convert.Responses {
				out = append(out, kind)
			}
		}
	}
	if wire != convert.Anthropic {
		out = append(out, c.req.DroppedServerTools(wire)...)
	}
	return out
}

var tracedFields = []string{"stop", "stop_sequences", "top_k", "seed", "stream_options", "presence_penalty",
	"frequency_penalty", "n", "user", "response_format"}

// fieldPassthrough carries the client fields the converted body lost and returns the ones still missing
// (hooks.rs::apply_field_passthrough).
func fieldPassthrough(body, src map[string]any, t target) []string {
	if src == nil || body == nil {
		return nil
	}
	gen, ok := src["generationConfig"]
	if !ok {
		gen = src["generation_config"]
	}
	genConfig := object(gen)
	has := func(m map[string]any, k string) bool { _, ok := m[k]; return ok }
	stopKey := map[string]string{convert.Anthropic: "stop_sequences", convert.OpenAI: "stop", convert.Completions: "stop"}[t.protocol]
	if stopKey != "" && !has(body, stopKey) {
		other := map[string]string{"stop": "stop_sequences", "stop_sequences": "stop"}[stopKey]
		rawStop, ok := src[stopKey]
		if !ok {
			rawStop, ok = src[other]
		}
		if !ok {
			rawStop = genConfig["stopSequences"]
		}
		switch v := rawStop.(type) {
		case string:
			if stopKey == "stop" {
				body[stopKey] = v
			} else {
				body[stopKey] = []any{v}
			}
		case []any:
			body[stopKey] = v
		}
	}
	common := []string{"seed", "stream_options", "presence_penalty", "frequency_penalty", "n", "user"}
	third := host(t.baseURL) != "api.openai.com"
	var allow []string
	switch t.protocol {
	case convert.Anthropic:
		allow = []string{"top_k"}
	case convert.OpenAI:
		allow = append(common, "response_format")
	case convert.Completions:
		allow = common
	case convert.Responses:
		allow = []string{"user"}
	}
	if third && (t.protocol == convert.OpenAI || t.protocol == convert.Completions) {
		allow = append(allow, "top_k")
	}
	for _, k := range allow {
		if has(body, k) {
			continue
		}
		if v, ok := src[k]; ok {
			body[k] = v
			continue
		}
		switch k {
		case "top_k":
			if v, ok := genConfig["topK"]; ok {
				body[k] = v
			}
		case "response_format":
			if strings.EqualFold(str(genConfig["responseMimeType"]), "application/json") {
				if schema, ok := genConfig["responseSchema"]; ok {
					body[k] = map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": "response", "schema": schema}}
				} else {
					body[k] = map[string]any{"type": "json_object"}
				}
			}
		}
	}
	carried := stopKey != "" && has(body, stopKey)
	var missing []string
	for _, k := range tracedFields {
		if has(src, k) && !has(body, k) && !(carried && (k == "stop" || k == "stop_sequences")) {
			missing = append(missing, k)
		}
	}
	return missing
}

// Third-party upstreams do not know deferred tools: only the ones already referenced are sent.
func downgradeRefs(blocks []any, loaded map[string]bool) (changed bool) {
	for i, b := range blocks {
		if str(object(b)["type"]) != "tool_reference" {
			continue
		}
		name := str(object(b)["tool_name"])
		blocks[i] = map[string]any{"type": "text", "text": "已加载工具 " + name}
		loaded[name], changed = true, true
	}
	return changed
}

func emulateToolSearch(body map[string]any) {
	loaded := map[string]bool{}
	for _, m := range list(body["messages"]) {
		for _, b := range list(object(m)["content"]) {
			if str(object(b)["type"]) == "tool_result" {
				downgradeRefs(list(object(b)["content"]), loaded)
			}
		}
	}
	tools, ok := body["tools"].([]any)
	if !ok {
		return
	}
	deferred := false
	kept := []any{}
	for _, t := range tools {
		o := object(t)
		if o["defer_loading"] == true {
			deferred = true
			if !loaded[str(o["name"])] {
				continue
			}
		}
		delete(o, "defer_loading")
		kept = append(kept, t)
	}
	body["tools"] = kept
	if deferred && len(kept) == 0 {
		delete(body, "tools")
		delete(body, "tool_choice")
	}
}

func emulateToolSearchRequest(r *convert.Request) {
	loaded := map[string]bool{}
	for _, m := range r.Messages {
		for i := range m.Blocks {
			b := &m.Blocks[i]
			if b.Kind == "tool_result" && b.Blocks != nil && downgradeRefs(b.Blocks, loaded) {
				var sb strings.Builder
				for _, x := range b.Blocks {
					sb.WriteString(convert.BlockTextView(x))
				}
				b.Content = sb.String()
			}
		}
	}
	if r.Tools == nil {
		return
	}
	deferred := false
	kept := []convert.Tool{}
	for _, t := range r.Tools {
		if t.Extra["defer_loading"] == true {
			deferred = true
			if !loaded[t.Name] {
				continue
			}
		}
		delete(t.Extra, "defer_loading")
		kept = append(kept, t)
	}
	r.Tools = kept
	if deferred && len(kept) == 0 {
		r.Tools, r.ToolChoice = nil, nil
	}
}

// responseDrops names the upstream's server-side activity the client will not see.
func responseDrops(body any, wire, client string) (out []string) {
	if wire == client {
		return nil
	}
	blocks, recognized, unrecognized := convert.ServerToolEvents(body, wire)
	for _, n := range unrecognized {
		out = append(out, "drop:resp:"+n)
	}
	if len(blocks) > 0 && client != convert.Anthropic {
		for _, n := range recognized {
			out = append(out, "drop:resp:"+n)
		}
	}
	return out
}

func appendTrace(trace string, tokens []string) string {
	if len(tokens) == 0 {
		return trace
	}
	if trace != "" {
		trace += ","
	}
	return trace + strings.Join(tokens, ",")
}
