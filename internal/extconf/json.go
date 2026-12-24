// Package extconf writes the configuration files of other tools: Claude Code, Codex, pi, Gemini,
// OpenCode, JetBrains and the hook / statusline scripts. Every file is byte for byte what the Rust
// kernel writes (aidog_core sync_settings / hooks / statusline / gateway::{codex,pi}, aidog_mcp).
package extconf

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lazygophers/aidog/internal/billing"
	"github.com/lazygophers/aidog/internal/jsonerr"
)

// Object is a JSON object that keeps key order, as serde_json with preserve_order. Values are
// *Object, []any, string, bool, nil and json.Number.
type Object struct {
	keys []string
	m    map[string]any
}

// NewObject builds an object from key, value pairs.
func NewObject(kv ...any) *Object {
	o := &Object{m: map[string]any{}}
	for i := 0; i < len(kv); i += 2 {
		o.Set(kv[i].(string), kv[i+1])
	}
	return o
}

func (o *Object) Get(k string) any {
	if o == nil {
		return nil
	}
	return o.m[k]
}

func (o *Object) Has(k string) bool { _, ok := o.m[k]; return ok }
func (o *Object) Len() int          { return len(o.keys) }
func (o *Object) Keys() []string    { return slices.Clone(o.keys) }

// Set keeps the position of an existing key.
func (o *Object) Set(k string, v any) {
	if _, ok := o.m[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.m[k] = v
}

// Del moves the last key into the hole: serde_json's Map::remove is a swap_remove.
func (o *Object) Del(k string) (any, bool) {
	v, ok := o.m[k]
	if !ok {
		return nil, false
	}
	delete(o.m, k)
	i, last := slices.Index(o.keys, k), len(o.keys)-1
	o.keys[i] = o.keys[last]
	o.keys = o.keys[:last]
	return v, true
}

func clone(v any) any {
	switch x := v.(type) {
	case *Object:
		o := NewObject()
		for _, k := range x.keys {
			o.Set(k, clone(x.m[k]))
		}
		return o
	case []any:
		a := make([]any, len(x))
		for i := range x {
			a[i] = clone(x[i])
		}
		return a
	}
	return v
}

// equal is serde_json Value equality: key order does not matter.
func equal(a, b any) bool {
	switch x := a.(type) {
	case *Object:
		y, ok := b.(*Object)
		if !ok || x.Len() != y.Len() {
			return false
		}
		for k, v := range x.m {
			w, ok := y.m[k]
			if !ok || !equal(v, w) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		return ok && slices.EqualFunc(x, y, equal)
	}
	return a == b
}

func obj(v any) *Object       { o, _ := v.(*Object); return o }
func arr(v any) []any         { a, _ := v.([]any); return a }
func str(v any) string        { s, _ := v.(string); return s }
func get(v any, k string) any { return obj(v).Get(k) }

// Parse reads one JSON document; the error reads as serde_json's.
func Parse(b []byte) (any, error) {
	if !json.Valid(b) || !utf8.Valid(b) {
		return nil, errors.New(jsonerr.Serde(b))
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	return value(d)
}

func value(d *json.Decoder) (any, error) {
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch x := t.(type) {
	case json.Delim:
		if x == '{' {
			o := NewObject()
			for d.More() {
				k, err := d.Token()
				if err != nil {
					return nil, err
				}
				v, err := value(d)
				if err != nil {
					return nil, err
				}
				o.Set(k.(string), v)
			}
			_, err = d.Token()
			return o, err
		}
		a := []any{}
		for d.More() {
			v, err := value(d)
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
		_, err = d.Token()
		return a, err
	case json.Number:
		return number(x), nil
	}
	return t, nil
}

// number is the literal serde_json writes back: integers that fit u64 / i64 stay, the rest is f64.
func number(n json.Number) json.Number {
	s := n.String()
	if !strings.ContainsAny(s, ".eE") && s != "-0" {
		if _, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
		if _, err := strconv.ParseUint(s, 10, 64); err == nil {
			return n
		}
	}
	return formatFloat(billing.SerdeFloat(s))
}

// formatFloat is serde_json's f64: plain from 1e-5 up to 1e16, else d.ddde±N.
func formatFloat(f float64) json.Number {
	if a := math.Abs(f); a != 0 && (a < 1e-5 || a >= 1e16) {
		s := strconv.FormatFloat(f, 'e', -1, 64)
		m, e, _ := strings.Cut(s, "e")
		sign := e[:1]
		return json.Number(m + "e" + sign + strings.TrimLeft(e[1:], "0"))
	}
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return json.Number(s)
}

func writeString(b *bytes.Buffer, s string) {
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c >= 0x20:
			b.WriteByte(c)
		case c == '\b':
			b.WriteString(`\b`)
		case c == '\f':
			b.WriteString(`\f`)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\t':
			b.WriteString(`\t`)
		default:
			const hex = "0123456789abcdef"
			b.WriteString(`\u00`)
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	b.WriteByte('"')
}

// write renders v; indent < 0 is the compact form.
func write(b *bytes.Buffer, v any, indent int) {
	nl := func(n int) {
		if indent >= 0 {
			b.WriteByte('\n')
			b.WriteString(strings.Repeat("  ", n))
		}
	}
	inner := indent
	if inner >= 0 {
		inner++
	}
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case string:
		writeString(b, x)
	case json.Number:
		b.WriteString(x.String())
	case []any:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			nl(inner)
			write(b, e, inner)
		}
		if len(x) > 0 {
			nl(indent)
		}
		b.WriteByte(']')
	case []string:
		a := make([]any, len(x))
		for i := range x {
			a[i] = x[i]
		}
		write(b, a, indent)
	case *Object:
		b.WriteByte('{')
		for i, k := range x.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			nl(inner)
			writeString(b, k)
			b.WriteByte(':')
			if indent >= 0 {
				b.WriteByte(' ')
			}
			write(b, x.m[k], inner)
		}
		if len(x.keys) > 0 {
			nl(indent)
		}
		b.WriteByte('}')
	}
}

// Compact is serde_json::to_string.
func Compact(v any) string {
	var b bytes.Buffer
	write(&b, v, -1)
	return b.String()
}

// Pretty is serde_json::to_string_pretty.
func Pretty(v any) string {
	var b bytes.Buffer
	write(&b, v, 0)
	return b.String()
}
