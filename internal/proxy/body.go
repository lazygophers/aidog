package proxy

// Body rewrites shared by all protocols and response reading.
// Port of Rust outbound_shape.rs, usage.rs, stream.rs and retry.rs (the parts forwarding needs).

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
	"unsafe"
)

func object(v any) map[string]any { m, _ := v.(map[string]any); return m }
func list(v any) []any            { l, _ := v.([]any); return l }
func str(v any) string            { s, _ := v.(string); return s }

// parseObject decodes s as one JSON value, keeping number literals.
func parseValue(s []byte) (any, bool) {
	// As encoding/json Decoder.UseNumber into any: duplicate names (last wins), invalid UTF-8
	// replaced, and nothing but whitespace after the value. Reading tokens directly skips the
	// reflection the generic decoder goes through.
	d := jsontext.NewDecoder(bytes.NewReader(s), jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	v, err := decodeAny(d)
	if err != nil {
		return nil, false
	}
	if _, err := d.ReadToken(); err != io.EOF {
		return nil, false
	}
	return v, true
}

func decodeAny(d *jsontext.Decoder) (any, error) {
	t, err := d.ReadToken()
	if err != nil {
		return nil, err
	}
	switch t.Kind() {
	case '{':
		m := map[string]any{}
		for d.PeekKind() != '}' {
			k, err := d.ReadToken()
			if err != nil {
				return nil, err
			}
			key := k.String() // the token is voided by the next read
			v, err := decodeAny(d)
			if err != nil {
				return nil, err
			}
			m[key] = v
		}
		_, err := d.ReadToken()
		return m, err
	case '[':
		l := []any{}
		for d.PeekKind() != ']' {
			v, err := decodeAny(d)
			if err != nil {
				return nil, err
			}
			l = append(l, v)
		}
		_, err := d.ReadToken()
		return l, err
	case '"':
		return t.String(), nil
	case '0':
		return json.Number(t.String()), nil
	case 't':
		return true, nil
	case 'f':
		return false, nil
	}
	return nil, nil
}

// plainJSON returns what parseValue(jsonString(v)) returns without writing the text, for the
// shapes convert.Build produces (maps, slices, strings, bools, numbers); any other shape goes
// through the text.
func plainJSON(v any) any {
	if out, ok := plainValue(v); ok {
		return out
	}
	fresh, _ := parseValue([]byte(jsonString(v)))
	return fresh
}

func plainValue(v any) (any, bool) {
	switch x := v.(type) {
	case nil:
		return nil, true
	case bool:
		return x, true
	case string:
		return encodedString(x), true
	case json.Number:
		if x == "" {
			return json.Number("0"), true
		}
		if s := string(x); (s[0] == '-' || s[0] >= '0' && s[0] <= '9') && json.Valid([]byte(s)) {
			return x, true
		}
	case float64:
		if !math.IsNaN(x) && !math.IsInf(x, 0) {
			b, err := json.Marshal(x)
			return json.Number(b), err == nil
		}
	case int:
		return json.Number(strconv.Itoa(x)), true
	case int64:
		return json.Number(strconv.FormatInt(x, 10)), true
	case int32:
		return json.Number(strconv.FormatInt(int64(x), 10)), true
	case uint32:
		return json.Number(strconv.FormatUint(uint64(x), 10)), true
	case uint64:
		return json.Number(strconv.FormatUint(x, 10)), true
	case map[string]any:
		if x == nil {
			return nil, true
		}
		m := make(map[string]any, len(x))
		for k, e := range x {
			// A key the encoder would rewrite could collide with another one.
			if !utf8.ValidString(k) {
				return nil, false
			}
			pe, ok := plainValue(e)
			if !ok {
				return nil, false
			}
			m[k] = pe
		}
		return m, true
	case []any:
		if x == nil {
			return nil, true
		}
		l := make([]any, len(x))
		for i, e := range x {
			pe, ok := plainValue(e)
			if !ok {
				return nil, false
			}
			l[i] = pe
		}
		return l, true
	}
	return nil, false
}

// encodedString is s after encoding/json wrote and read it: each invalid byte becomes U+FFFD.
func encodedString(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		b.WriteRune(r)
		i += n
	}
	return b.String()
}

// appendPlain writes v as encodeJSON does, without reflection, for maps, slices, strings, bools,
// nil and json.Number; other values are written by encodeJSON. ok is false when encodeJSON fails.
func appendPlain(b []byte, v any) ([]byte, bool) {
	switch x := v.(type) {
	case nil:
		return append(b, "null"...), true
	case bool:
		if x {
			return append(b, "true"...), true
		}
		return append(b, "false"...), true
	case string:
		return appendQuoted(b, x), true
	case map[string]any:
		if x == nil {
			return append(b, "null"...), true
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		b = append(b, '{')
		for i, k := range keys {
			if i > 0 {
				b = append(b, ',')
			}
			b = appendQuoted(b, k)
			b = append(b, ':')
			var ok bool
			if b, ok = appendPlain(b, x[k]); !ok {
				return b, false
			}
		}
		return append(b, '}'), true
	case []any:
		if x == nil {
			return append(b, "null"...), true
		}
		b = append(b, '[')
		for i, e := range x {
			if i > 0 {
				b = append(b, ',')
			}
			var ok bool
			if b, ok = appendPlain(b, e); !ok {
				return b, false
			}
		}
		return append(b, ']'), true
	}
	s := encodeJSON(v)
	return append(b, s...), s != ""
}

// appendQuoted quotes s as encoding/json does with HTML escaping off.
func appendQuoted(b []byte, s string) []byte {
	const hex = "0123456789abcdef"
	b = append(b, '"')
	start := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			if c >= 0x20 && c != '"' && c != '\\' {
				i++
				continue
			}
			b = append(b, s[start:i]...)
			switch c {
			case '"', '\\':
				b = append(b, '\\', c)
			case '\b':
				b = append(b, '\\', 'b')
			case '\f':
				b = append(b, '\\', 'f')
			case '\n':
				b = append(b, '\\', 'n')
			case '\r':
				b = append(b, '\\', 'r')
			case '\t':
				b = append(b, '\\', 't')
			default:
				b = append(b, '\\', 'u', '0', '0', hex[c>>4], hex[c&0xf])
			}
			i++
			start = i
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && n == 1:
			b = append(b, s[start:i]...)
			b = append(b, "\uFFFD"...)
		case r == '\u2028' || r == '\u2029':
			b = append(b, s[start:i]...)
			b = append(b, '\\', 'u', '2', '0', '2', hex[r&0xf])
		default:
			i += n
			continue
		}
		i += n
		start = i
	}
	b = append(b, s[start:]...)
	return append(b, '"')
}

// bodyText is b as text for a log column, invalid UTF-8 replaced. Valid text shares b's bytes:
// request and upstream bodies are never written after they are read or built.
func bodyText(b []byte, replacement string) string {
	if len(b) == 0 {
		return ""
	}
	if utf8.Valid(b) {
		return unsafe.String(&b[0], len(b))
	}
	return strings.ToValidUTF8(string(b), replacement)
}

// readBody is io.ReadAll of the body capped at maxRequestBody, sized by Content-Length up front
// so a large body is not copied while the buffer doubles.
func readBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, error) {
	body := http.MaxBytesReader(unwrap(w), r.Body, limit)
	if r.ContentLength <= 0 || r.ContentLength > limit {
		return io.ReadAll(body)
	}
	buf := bytes.NewBuffer(make([]byte, 0, r.ContentLength+bytes.MinRead))
	_, err := buf.ReadFrom(body)
	return buf.Bytes(), err
}

// sharedText is string(b) without the copy; b is never written after it is built.
func sharedText(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return unsafe.String(&b[0], len(b))
}

// cloneValue deep-copies a tree parseValue returned; cheaper than parsing the bytes again.
func cloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(x))
		for k, e := range x {
			m[k] = cloneValue(e)
		}
		return m
	case []any:
		l := make([]any, len(x))
		for i, e := range x {
			l[i] = cloneValue(e)
		}
		return l
	}
	return v
}

func host(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return strings.ToLower(p.Hostname())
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
