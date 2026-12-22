package adapter

// DeepSeek sometimes writes its tool calls as DSML markup inside the text; they are turned back
// into tool_use blocks (dsml.rs).

import (
	"fmt"
	"strings"

	"github.com/lazygophers/aidog/internal/convert"
)

const (
	dsmlOpen    = "<｜DSML｜tool_calls>"
	dsmlClose   = "</｜DSML｜tool_calls>"
	invokeOpen  = "<｜DSML｜invoke "
	invokeClose = "</｜DSML｜invoke>"
	paramOpen   = "<｜DSML｜parameter "
	paramClose  = "</｜DSML｜parameter>"
)

type toolCall struct {
	name  string
	input any
}

func parseCalls(group string, order convert.Order) (out []toolCall) {
	rest := group
	for {
		_, after, ok := strings.Cut(rest, invokeOpen)
		if !ok {
			return out
		}
		after, ok = strings.CutPrefix(after, `name="`)
		if !ok {
			return out
		}
		name, after, ok := strings.Cut(after, `"`)
		if !ok {
			return out
		}
		_, body, ok := strings.Cut(after, ">")
		if !ok {
			return out
		}
		body, rest, ok = strings.Cut(body, invokeClose)
		if !ok {
			return out
		}
		out = append(out, toolCall{name, parseParams(body, order)})
	}
}

func parseParams(body string, order convert.Order) any {
	var keys []string
	values := M{}
	for {
		_, after, ok := strings.Cut(body, paramOpen)
		if !ok {
			break
		}
		header, after, ok := strings.Cut(after, ">")
		if !ok {
			break
		}
		raw, rest, ok := strings.Cut(after, paramClose)
		if !ok {
			break
		}
		body = rest
		raw = strings.TrimSpace(raw)
		name := ""
		for _, kv := range strings.Fields(header) {
			if v, ok := strings.CutPrefix(kv, `name="`); ok && strings.HasSuffix(v, `"`) {
				name = v[:len(v)-1]
				break
			}
		}
		var value any = raw
		if !strings.Contains(header, `string="true"`) {
			if v, ok := order.Parsed(raw); ok {
				value = v
			}
		}
		if _, seen := values[name]; !seen {
			keys = append(keys, name)
		}
		values[name] = value
	}
	if len(keys) == 1 && keys[0] == "arguments" && object(values["arguments"]) != nil {
		return values["arguments"]
	}
	return values
}

type segment struct {
	text  string
	group bool
}

type splitter struct {
	buf     string
	inGroup bool
}

func (s *splitter) idle() bool { return !s.inGroup && s.buf == "" }

func (s *splitter) push(text string) (out []segment) {
	s.buf += text
	for {
		if s.inGroup {
			i := strings.Index(s.buf, dsmlClose)
			if i < 0 {
				return out
			}
			end := i + len(dsmlClose)
			out = append(out, segment{s.buf[:end], true})
			s.buf, s.inGroup = s.buf[end:], false
			continue
		}
		i := strings.IndexByte(s.buf, '<')
		if i < 0 {
			if s.buf != "" {
				out = append(out, segment{s.buf, false})
				s.buf = ""
			}
			return out
		}
		if i > 0 {
			out = append(out, segment{s.buf[:i], false})
			s.buf = s.buf[i:]
		}
		if rest, ok := strings.CutPrefix(s.buf, dsmlOpen); ok {
			s.buf, s.inGroup = rest, true
			continue
		}
		if len(s.buf) < len(dsmlOpen) && strings.HasPrefix(dsmlOpen, s.buf) {
			return out // a cut opening tag stays buffered
		}
		out = append(out, segment{"<", false})
		s.buf = s.buf[1:]
	}
}

func (s *splitter) finish() []segment {
	rest := s.buf
	s.buf = ""
	if rest == "" {
		return nil
	}
	if s.inGroup {
		rest = dsmlOpen + rest
	}
	return []segment{{rest, false}}
}

// ConvertDSML rewrites an anthropic answer body that carries DSML tool calls in its text.
func ConvertDSML(body M, order convert.Order) (changed bool) {
	content, ok := body["content"].([]any)
	if !ok {
		return false
	}
	var tools []toolCall
	for _, v := range content {
		b := object(v)
		text, ok := b["text"].(string)
		if b["type"] != "text" || !ok || !strings.Contains(text, "DSML") {
			continue
		}
		var sp splitter
		var clean strings.Builder
		for _, seg := range append(sp.push(text), sp.finish()...) {
			if seg.group {
				tools = append(tools, parseCalls(seg.text, order)...)
			} else {
				clean.WriteString(seg.text)
			}
		}
		changed = true
		b["text"] = strings.TrimSpace(clean.String())
	}
	if !changed {
		return false
	}
	content = drop(content, func(b M) bool { return b["type"] == "text" && b["text"] == "" })
	for i, t := range tools {
		content = append(content, M{"type": "tool_use", "id": fmt.Sprintf("dsml-tool-%04x", i), "name": t.name, "input": t.input})
	}
	body["content"], body["stop_reason"] = content, "tool_use"
	return true
}

// DSMLRewriter does the same on an anthropic SSE stream.
type DSMLRewriter struct {
	buf, clean string
	split      splitter
	next       int64
	pending    []toolCall
	sawTool    bool
	order      convert.Order
}

// NewDSMLRewriter returns an idle rewriter.
func NewDSMLRewriter() *DSMLRewriter { return &DSMLRewriter{order: convert.Order{}} }

// Push takes text and returns the frames to send.
func (r *DSMLRewriter) Push(text string) string {
	r.buf += text
	var out strings.Builder
	for {
		i := strings.Index(r.buf, "\n\n")
		if i < 0 {
			return out.String()
		}
		f := r.buf[:i+2]
		r.buf = r.buf[i+2:]
		out.WriteString(r.frame(f))
	}
}

// Finish handles what is left without a blank line.
func (r *DSMLRewriter) Finish() string {
	rest := r.buf
	r.buf = ""
	if rest == "" {
		return ""
	}
	return r.frame(rest)
}

func (r *DSMLRewriter) frame(frame string) string {
	if r.split.idle() && len(r.pending) == 0 && !r.sawTool && !strings.Contains(frame, "<") && !strings.Contains(frame, "content_block_start") {
		return frame
	}
	prefix, data, ok := dataLine(frame)
	if !ok {
		return ""
	}
	v, order, ok := decode(data)
	if !ok {
		return frame
	}
	out := func() string { return prefix + "data: " + order.Text(v) + "\n\n" }
	switch kind := str(v["type"]); kind {
	case "content_block_start":
		if n, ok := v["index"].(interface{ Int64() (int64, error) }); ok {
			if i, err := n.Int64(); err == nil && i >= 0 {
				r.next = max(r.next, i+1)
			}
		}
	case "content_block_delta":
		delta := object(v["delta"])
		text, ok := delta["text"].(string)
		if delta["type"] != "text_delta" || !ok || r.split.idle() && !strings.Contains(text, "<") && !strings.Contains(text, "DSML") {
			return frame
		}
		for _, seg := range r.split.push(text) {
			if seg.group {
				r.pending = append(r.pending, parseCalls(seg.text, r.order)...)
			} else {
				r.clean += seg.text
			}
		}
		clean := r.clean
		r.clean = ""
		if clean == "" {
			return ""
		}
		delta["text"] = clean
		return out()
	case "content_block_stop":
		return out() + r.flush()
	case "message_delta", "message_stop":
		flushed := r.flush()
		if d := object(v["delta"]); kind == "message_delta" && r.sawTool && d != nil {
			d["stop_reason"] = "tool_use"
		}
		return flushed + out()
	}
	return frame
}

func (r *DSMLRewriter) flush() string {
	var out strings.Builder
	event := func(name string, v M) { out.WriteString("event: " + name + "\ndata: " + convert.Text(v) + "\n\n") }
	for i, t := range r.pending {
		event("content_block_start", M{"type": "content_block_start", "index": r.next,
			"content_block": M{"type": "tool_use", "id": fmt.Sprintf("dsml-tool-stream-%04x", i), "name": t.name, "input": M{}}})
		event("content_block_delta", M{"type": "content_block_delta", "index": r.next,
			"delta": M{"type": "input_json_delta", "partial_json": r.order.Text(t.input)}})
		event("content_block_stop", M{"type": "content_block_stop", "index": r.next})
		r.sawTool = true
		r.next++
	}
	r.pending = nil
	return out.String()
}
