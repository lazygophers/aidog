package pluginproto

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/lazygophers/aidog/internal/convert"
)

// maxEvent bounds one SSE event.
const maxEvent = 1 << 20

var errEventSize = errors.New("SSE event exceeds size limit")

// Framer cuts an upstream stream into SSE events and turns each into stream events with the
// plugin's parse_sse.
type Framer struct {
	frame                           []byte
	lineStart                       int
	afterCR, failed, done, sentStop bool
}

// Incomplete reports a half event left over.
func (f *Framer) Incomplete() bool { return len(f.frame) > 0 }

func (f *Framer) feed(chunk []byte, emit func(event *string, data string)) error {
	if f.failed {
		return errEventSize
	}
	for _, b := range chunk {
		if f.afterCR {
			f.afterCR = false
			if b == '\n' {
				continue
			}
		}
		if b == '\r' || b == '\n' {
			f.afterCR = b == '\r'
			if f.lineStart == len(f.frame) {
				f.dispatch(emit)
				f.frame, f.lineStart = f.frame[:0], 0
				continue
			}
		}
		if len(f.frame) == maxEvent {
			f.frame, f.failed = f.frame[:0], true
			return errEventSize
		}
		if b == '\r' || b == '\n' {
			f.frame = append(f.frame, '\n')
			f.lineStart = len(f.frame)
		} else {
			f.frame = append(f.frame, b)
		}
	}
	return nil
}

func (f *Framer) dispatch(emit func(*string, string)) {
	var event *string
	var data []string
	for _, line := range strings.Split(strings.ToValidUTF8(string(f.frame), "\uFFFD"), "\n") {
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			event = &value
		case "data":
			data = append(data, value)
		}
	}
	if data != nil {
		emit(event, strings.Join(data, "\n"))
	}
}

// Convert returns the events of one chunk. parse is the plugin's parse_sse; [DONE] and a second
// stop are handled here, and nothing is produced after [DONE].
func (f *Framer) Convert(chunk []byte, parse func(input map[string]any) (any, error)) ([]convert.Event, error) {
	if f.done {
		return nil, f.ignore(chunk)
	}
	var events []convert.Event
	var failed error
	sentStop, done := f.sentStop, false
	err := f.feed(chunk, func(event *string, data string) {
		if done || failed != nil {
			return
		}
		if strings.TrimSpace(data) == "[DONE]" {
			if !sentStop {
				events, sentStop = append(events, convert.Event{Type: "stop"}), true
			}
			done = true
			return
		}
		out, err := parse(map[string]any{"event": event, "data": data})
		if err == nil {
			var parsed []convert.Event
			if parsed, err = Events(out); err == nil {
				for _, e := range parsed {
					if e.Type == "stop" {
						if sentStop {
							continue
						}
						sentStop = true
					}
					events = append(events, e)
				}
			}
		}
		failed = err
	})
	if err != nil {
		return nil, err
	}
	f.sentStop, f.done = sentStop, done
	if failed != nil {
		return nil, failed
	}
	return events, nil
}

// ignore keeps framing after [DONE], so a cut tail is still seen.
func (f *Framer) ignore(chunk []byte) error {
	_ = f.feed(chunk, func(*string, string) {})
	return nil
}

// Events decodes a module's parse_sse answer: an array of Rust ChatStreamEvent values.
func Events(v any) ([]convert.Event, error) {
	list, ok := v.([]any)
	if !ok {
		return nil, errors.New("invalid type: expected a sequence")
	}
	out := make([]convert.Event, len(list))
	for i, item := range list {
		m, _ := item.(map[string]any)
		var bad error
		fail := func(k string) {
			if bad == nil {
				bad = fmt.Errorf("invalid or missing field `%s`", k)
			}
		}
		req := func(k string) string {
			s, ok := m[k].(string)
			if !ok {
				fail(k)
			}
			return s
		}
		opt := func(k string) *string {
			switch s := m[k].(type) {
			case string:
				return &s
			case nil:
			default:
				fail(k)
			}
			return nil
		}
		u32 := func(o map[string]any, k string) *uint32 {
			if o[k] == nil {
				return nil
			}
			n, ok := o[k].(json.Number)
			x, err := strconv.ParseUint(string(n), 10, 32)
			if !ok || err != nil {
				fail(k)
				return nil
			}
			y := uint32(x)
			return &y
		}
		e := convert.Event{Type: req("type")}
		switch e.Type {
		case "start":
			e.ID, e.Model = req("id"), req("model")
		case "delta", "reasoning_delta":
			e.Text = req("text")
		case "tool_delta":
			if x := u32(m, "index"); x != nil {
				e.Index = *x
			} else {
				fail("index")
			}
			e.CallID, e.Name, e.Input = opt("id"), opt("name"), opt("input")
		case "server_tool_result":
			if e.Blocks, ok = m["blocks"].([]any); !ok {
				fail("blocks")
			}
		case "stop":
			e.Finish = opt("finish_reason")
		case "usage":
			u, ok := m["usage"].(map[string]any)
			if !ok {
				fail("usage")
			}
			e.Usage = &convert.Usage{Prompt: u32(u, "prompt_tokens"), Completion: u32(u, "completion_tokens"), Total: u32(u, "total_tokens"),
				CacheRead: u32(u, "cache_read_tokens"), CacheWrite: u32(u, "cache_write_tokens")}
		case "ping":
		default:
			fail("type")
		}
		if bad != nil {
			return nil, bad
		}
		out[i] = e
	}
	return out, nil
}
