package adapter

// Removing thinking from answers of requests that asked for none (thinking_strip.rs).

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/lazygophers/aidog/internal/convert"
)

func drop(l []any, f func(M) bool) []any {
	return slices.DeleteFunc(slices.Clone(l), func(v any) bool { return f(object(v)) })
}

func isThinking(b M) bool { return b["type"] == "thinking" || b["type"] == "redacted_thinking" }

// StripThinking removes the thinking of a non-stream answer in the client's protocol.
func StripThinking(body M, client string) (changed bool) {
	switch client {
	case convert.OpenAI:
		for _, c := range list(body["choices"]) {
			msg := object(object(c)["message"])
			for _, k := range []string{"reasoning_content", "reasoning"} {
				if _, ok := msg[k]; ok {
					delete(msg, k)
					changed = true
				}
			}
		}
	case convert.Responses:
		if out, ok := body["output"].([]any); ok {
			kept := drop(out, func(i M) bool { return i["type"] == "reasoning" })
			changed = len(kept) != len(out)
			body["output"] = kept
		}
	case convert.Completions:
	case convert.Gemini:
		changed = stripGemini(body)
	default:
		if content, ok := body["content"].([]any); ok {
			kept := drop(content, isThinking)
			if len(kept) != len(content) {
				if len(kept) == 0 {
					kept = []any{M{"type": "text", "text": ""}}
				}
				body["content"] = kept
				return true
			}
		}
	}
	return changed
}

func stripGemini(body M) (changed bool) {
	for _, c := range list(body["candidates"]) {
		content := object(object(c)["content"])
		if parts, ok := content["parts"].([]any); ok {
			kept := drop(parts, func(p M) bool { return p["thought"] == true })
			changed = changed || len(kept) != len(parts)
			content["parts"] = kept
		}
	}
	return changed
}

func candidateDeliverable(c any) bool {
	return slices.ContainsFunc(list(object(object(c)["content"])["parts"]), func(v any) bool {
		p := object(v)
		if p["thought"] == true {
			return false
		}
		_, call := p["functionCall"]
		_, data := p["inlineData"]
		return strings.TrimSpace(str(p["text"])) != "" || call || data
	})
}

// Contentless reports whether nothing deliverable is left in a stripped answer.
func Contentless(body M, client string) bool {
	switch client {
	case convert.OpenAI:
		choices, ok := body["choices"].([]any)
		return ok && !slices.ContainsFunc(choices, func(c any) bool {
			msg := object(object(c)["message"])
			content, has := msg["content"]
			unknown := has && content != nil && !isString(content)
			fn, hasFn := msg["function_call"]
			return strings.TrimSpace(str(content)) != "" || len(list(msg["tool_calls"])) > 0 || hasFn && fn != nil || unknown
		})
	case convert.Responses:
		out, ok := body["output"].([]any)
		return ok && !slices.ContainsFunc(out, func(i any) bool { return object(i)["type"] != "reasoning" })
	case convert.Completions:
		return false
	case convert.Gemini:
		cands, ok := body["candidates"].([]any)
		return ok && !slices.ContainsFunc(cands, candidateDeliverable)
	}
	content, ok := body["content"].([]any)
	return ok && !slices.ContainsFunc(content, func(v any) bool {
		b := object(v)
		switch {
		case isThinking(b):
			return false
		case b["type"] == "text":
			return strings.TrimSpace(str(b["text"])) != ""
		}
		return true
	})
}

func isString(v any) bool { _, ok := v.(string); return ok }

// ThinkingOnly is the error message of an answer that was only thinking.
func ThinkingOnly(stopReason string) string {
	if stopReason == "" {
		stopReason = "none"
	}
	return "upstream returned thinking-only response (disable_thinking=true), nothing deliverable after filter; upstream stop_reason: " + stopReason
}

func decode(s string) (M, convert.Order, bool) {
	order := convert.Order{}
	v, ok := order.Parsed(s)
	m := object(v)
	return m, order, ok && m != nil
}

// dataLine splits an SSE frame into the lines before its data line and the data.
func dataLine(frame string) (prefix, data string, ok bool) {
	for _, l := range strings.Split(frame, "\n") {
		l = strings.TrimSuffix(l, "\r")
		if d, found := strings.CutPrefix(l, "data: "); found {
			return prefix, d, true
		}
		if l != "" {
			prefix += l + "\n"
		}
	}
	return "", "", false
}

// Stripper removes thinking from an SSE stream in the client's protocol.
type Stripper struct {
	protocol           string
	buf                string
	dropped            map[int64]bool
	remap              map[int64]int64
	next               int64
	saw                bool
	stop, finishReason string
	// Errored is set once the stream was turned into an error.
	Errored bool
}

// NewStripper returns a stripper for the client's protocol.
func NewStripper(protocol string) *Stripper {
	return &Stripper{protocol: protocol, dropped: map[int64]bool{}, remap: map[int64]int64{}}
}

// Push takes text and returns the complete frames that survive.
func (s *Stripper) Push(text string) string {
	s.buf += text
	var out strings.Builder
	for {
		i := strings.Index(s.buf, "\n\n")
		if i < 0 {
			return out.String()
		}
		frame := s.buf[:i+2]
		s.buf = s.buf[i+2:]
		out.WriteString(s.frame(frame))
	}
}

// Finish handles what is left without a blank line.
func (s *Stripper) Finish() string {
	rest := s.buf
	s.buf = ""
	if rest == "" {
		return ""
	}
	return s.frame(rest)
}

func (s *Stripper) fail() string {
	s.Errored = true
	return convert.ErrorFrame(s.protocol, "api_error", ThinkingOnly(s.finishReason))
}

func (s *Stripper) frame(frame string) string {
	if s.Errored {
		return ""
	}
	prefix, data, ok := dataLine(frame)
	if !ok {
		return frame
	}
	chat := s.protocol == convert.OpenAI || s.protocol == convert.Completions
	if (chat || s.protocol == convert.Responses) && strings.TrimSpace(data) == "[DONE]" {
		if s.saw {
			return frame
		}
		return s.fail()
	}
	json_, order, ok := decode(data)
	if !ok {
		return frame
	}
	out := func() string { return prefix + "data: " + order.Text(json_) + "\n\n" }
	// Rust drops the frame's other lines for the OpenAI family.
	bare := func() string { return "data: " + order.Text(json_) + "\n\n" }
	switch s.protocol {
	case convert.OpenAI, convert.Completions:
		if choices, ok := json_["choices"].([]any); ok {
			content := false
			for _, c := range choices {
				if delta := object(object(c)["delta"]); delta != nil {
					delete(delta, "reasoning_content")
					delete(delta, "reasoning")
					content = content || len(delta) > 0
				} else {
					content = true
				}
				content = content || object(c)["finish_reason"] != nil
			}
			if !content {
				return ""
			}
			for _, c := range choices {
				if delta := object(object(c)["delta"]); delta != nil {
					_, fn := delta["function_call"]
					s.saw = s.saw || str(delta["content"]) != "" || len(list(delta["tool_calls"])) > 0 || fn
				}
				if fr := object(c)["finish_reason"]; fr != nil {
					s.finishReason = "unknown"
					if v, ok := fr.(string); ok {
						s.finishReason = v
					}
					if !s.saw {
						return s.fail()
					}
				}
			}
		}
		return bare()
	case convert.Responses:
		kind := str(json_["type"])
		item := str(object(json_["item"])["type"])
		if strings.Contains(kind, "reasoning") || kind == "response.output_item.added" && item == "reasoning" {
			return ""
		}
		switch kind {
		case "response.output_text.delta", "response.function_call_arguments.delta":
			s.saw = s.saw || str(json_["delta"]) != ""
		case "response.output_item.added":
			s.saw = s.saw || item != "reasoning"
		case "response.completed":
			if v, ok := object(json_["response"])["status"].(string); ok {
				s.finishReason = v
			}
			if !s.saw {
				return s.fail()
			}
		}
		return bare()
	case convert.Gemini:
		stripGemini(json_)
		cands := list(json_["candidates"])
		empty := len(cands) > 0 && !slices.ContainsFunc(cands, func(c any) bool {
			parts, ok := object(object(c)["content"])["parts"].([]any)
			return !ok || len(parts) > 0
		})
		finished := slices.ContainsFunc(cands, func(c any) bool { return object(c)["finishReason"] != nil })
		if !empty {
			for _, c := range cands {
				if fr, ok := object(c)["finishReason"].(string); ok {
					s.finishReason = fr
				}
				s.saw = s.saw || candidateDeliverable(c)
			}
		}
		if finished && !s.saw {
			return s.fail()
		}
		if empty {
			return ""
		}
		return out()
	}
	return s.anthropic(json_, out)
}

func (s *Stripper) anthropic(data M, out func() string) string {
	kind := str(data["type"])
	n, hasIndex := data["index"].(json.Number)
	index, err := n.Int64()
	hasIndex = hasIndex && err == nil && index >= 0
	switch kind {
	case "content_block_start":
		if !hasIndex {
			break
		}
		block := object(data["content_block"])
		if isThinking(block) {
			s.dropped[index] = true
			return ""
		}
		if t, ok := block["type"].(string); ok && t != "text" {
			s.saw = true
		}
		s.remap[index] = s.next
		data["index"] = s.next
		s.next++
	case "message_delta":
		if r, ok := object(data["delta"])["stop_reason"].(string); ok {
			s.stop = r
		}
	case "message_stop":
		if !s.saw {
			s.Errored = true
			return convert.ErrorFrame(convert.Anthropic, "api_error", ThinkingOnly(s.stop))
		}
	case "content_block_delta", "content_block_stop":
		if !hasIndex {
			break
		}
		if s.dropped[index] {
			return ""
		}
		delta := object(data["delta"])
		if t := str(delta["type"]); kind == "content_block_delta" && (t == "text_delta" || t == "input_json_delta") && str(delta["text"]) != "" {
			s.saw = true
		}
		if i, ok := s.remap[index]; ok {
			data["index"] = i
		}
	}
	return out()
}
