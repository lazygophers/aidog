package extconf

// TOML as the Rust kernel reads and writes it: toml::Value (sorted keys) and to_string_pretty.

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/lazygophers/aidog/internal/billing"
)

// datetimeKey is how toml::Value's datetime looks as a serde_json value.
const datetimeKey = "$__toml_private_datetime"

// parseTOML decodes a document into the JSON form the Rust kernel hands the frontend.
func parseTOML(s string) (*Object, error) {
	var m map[string]any
	if _, err := toml.Decode(s, &m); err != nil {
		return nil, err
	}
	return fromTOML(m).(*Object), nil
}

func fromTOML(v any) any {
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		o := NewObject()
		for _, k := range keys {
			o.Set(k, fromTOML(x[k]))
		}
		return o
	case []map[string]any:
		a := make([]any, len(x))
		for i := range x {
			a[i] = fromTOML(x[i])
		}
		return a
	case []any:
		a := make([]any, len(x))
		for i := range x {
			a[i] = fromTOML(x[i])
		}
		return a
	case int64:
		return json.Number(strconv.FormatInt(x, 10))
	case float64:
		if math.IsInf(x, 0) || math.IsNaN(x) {
			return nil // serde_json has no such number
		}
		return formatFloat(x)
	case time.Time:
		layout := time.RFC3339Nano
		switch x.Location().String() {
		case "datetime-local":
			layout = "2006-01-02T15:04:05.999999999"
		case "date-local":
			layout = time.DateOnly
		case "time-local":
			layout = "15:04:05.999999999"
		}
		return NewObject(datetimeKey, x.Format(layout))
	}
	return v
}

// stripNulls drops null members and elements (TOML has no null).
func stripNulls(v any) any {
	switch x := v.(type) {
	case *Object:
		o := NewObject()
		for _, k := range x.keys {
			if x.m[k] != nil {
				o.Set(k, stripNulls(x.m[k]))
			}
		}
		return o
	case []any:
		a := []any{}
		for _, e := range x {
			if e != nil {
				a = append(a, stripNulls(e))
			}
		}
		return a
	}
	return v
}

func bareKeyByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_'
}

type metrics struct {
	singles, doubles                 int
	codes, escape, newline, unquoted bool
}

func measure(s string) (m metrics) {
	m.unquoted = s != ""
	single, double := 0, 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		m.unquoted = m.unquoted && bareKeyByte(c)
		single, double = single+1, double+1
		if c != '\'' {
			single = 0
		}
		if c != '"' {
			double = 0
		}
		m.singles, m.doubles = max(m.singles, single), max(m.doubles, double)
		switch {
		case c == '\\':
			m.escape = true
		case c == '\t':
		case c == '\n':
			m.newline = true
		case c <= 0x1f || c == 0x7f:
			m.codes = true
		}
	}
	return m
}

// basic escapes s for a "..." (ml false) or """...""" string.
func basic(b *strings.Builder, s string, ml bool) {
	quotes, limit := 0, 0
	if ml {
		limit = 2
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '"' {
			quotes++
			if quotes > limit {
				b.WriteString(`\"`)
				quotes = 0
				continue
			}
			b.WriteByte(c)
			continue
		}
		quotes = 0
		switch {
		case c == '\b':
			b.WriteString(`\b`)
		case c == '\t':
			b.WriteString(`\t`)
		case c == '\n' && ml:
			b.WriteByte(c)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\f':
			b.WriteString(`\f`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\\':
			b.WriteString(`\\`)
		case c <= 0x1f || c == 0x7f:
			fmt.Fprintf(b, `\u%04X`, c)
		default:
			b.WriteByte(c)
		}
	}
}

// tomlString picks the quoting toml_writer picks by default.
func tomlString(s string) string {
	m := measure(s)
	var b strings.Builder
	wrap := func(q string, escaped bool) string {
		b.WriteString(q)
		if len(q) == 3 && m.newline {
			b.WriteByte('\n')
		}
		if escaped {
			basic(&b, s, len(q) == 3)
		} else {
			b.WriteString(s)
		}
		b.WriteString(q)
		return b.String()
	}
	plain := !m.codes && !m.escape
	switch {
	case plain && m.doubles == 0 && !m.newline:
		return wrap(`"`, true)
	case !m.codes && m.singles == 0 && !m.newline:
		return wrap("'", false)
	case plain && m.doubles <= 2:
		return wrap(`"""`, true)
	case !m.codes && m.singles <= 2:
		return wrap("'''", false)
	case m.newline:
		return wrap(`"""`, true)
	}
	return wrap(`"`, true)
}

func tomlKey(s string) string {
	m := measure(s)
	switch {
	case m.unquoted:
		return s
	case !m.codes && !m.newline && !m.escape && m.doubles == 0:
		return `"` + s + `"`
	case !m.codes && !m.newline && m.singles == 0:
		return "'" + s + "'"
	}
	var b strings.Builder
	b.WriteByte('"')
	basic(&b, s, false)
	b.WriteByte('"')
	return b.String()
}

func datetime(v any) (string, bool) {
	o := obj(v)
	if o == nil || o.Len() != 1 {
		return "", false
	}
	s, ok := o.Get(datetimeKey).(string)
	return s, ok
}

func tomlNumber(n json.Number) (string, error) {
	s := n.String()
	if !strings.ContainsAny(s, ".eE") {
		if _, err := strconv.ParseInt(s, 10, 64); err != nil {
			return "", errors.New("u64 value was too large")
		}
		return s, nil
	}
	f := billing.SerdeFloat(s)
	out := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(out, ".") {
		out += ".0"
	}
	return out, nil
}

func sortedKeys(o *Object) []string {
	keys := o.Keys()
	slices.Sort(keys)
	return keys
}

// inline renders a value on the right of "="; arrays of two or more go one element per line.
func inline(b *strings.Builder, v any) error {
	if s, ok := datetime(v); ok {
		b.WriteString(s)
		return nil
	}
	switch x := v.(type) {
	case string:
		b.WriteString(tomlString(x))
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case json.Number:
		s, err := tomlNumber(x)
		b.WriteString(s)
		return err
	case []any:
		b.WriteByte('[')
		for i, e := range x {
			if len(x) > 1 {
				b.WriteString("\n    ")
			} else if i > 0 {
				b.WriteString(", ")
			}
			if err := inline(b, e); err != nil {
				return err
			}
			if len(x) > 1 {
				b.WriteByte(',')
			}
		}
		if len(x) > 1 {
			b.WriteByte('\n')
		}
		b.WriteByte(']')
	case *Object:
		if x.Len() == 0 {
			b.WriteString("{}")
			return nil
		}
		b.WriteString("{ ")
		for i, k := range sortedKeys(x) {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(tomlKey(k) + " = ")
			if err := inline(b, x.m[k]); err != nil {
				return err
			}
		}
		b.WriteString(" }")
	}
	return nil
}

// tables is the value of a key written as [k] or [[k]] sections; nil when it is a plain value.
func tables(v any) (out []*Object, isArray bool) {
	if _, ok := datetime(v); ok {
		return nil, false
	}
	switch x := v.(type) {
	case *Object:
		return []*Object{x}, false
	case []any:
		for _, e := range x {
			o := obj(e)
			if _, dt := datetime(e); o == nil || dt {
				return nil, false
			}
			out = append(out, o)
		}
		return out, true
	}
	return nil, false
}

func section(b *strings.Builder, path string, o *Object, element bool) error {
	var body strings.Builder
	var children []string
	for _, k := range sortedKeys(o) {
		if t, _ := tables(o.m[k]); t != nil {
			children = append(children, k)
			continue
		}
		body.WriteString(tomlKey(k) + " = ")
		if err := inline(&body, o.m[k]); err != nil {
			return err
		}
		body.WriteByte('\n')
	}
	// Empty parents are implied by their children; empty leaves and array elements are explicit.
	if body.Len() > 0 || path != "" && (element || len(children) == 0) {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		if element {
			b.WriteString("[[" + path + "]]\n")
		} else if path != "" {
			b.WriteString("[" + path + "]\n")
		}
		b.WriteString(body.String())
	}
	for _, k := range children {
		sub := tomlKey(k)
		if path != "" {
			sub = path + "." + sub
		}
		t, isArray := tables(o.m[k])
		for _, e := range t {
			if err := section(b, sub, e, isArray); err != nil {
				return err
			}
		}
	}
	return nil
}

// tomlDocument is toml::to_string_pretty of an object without nulls.
func tomlDocument(o *Object) (string, error) {
	var b strings.Builder
	err := section(&b, "", o, false)
	return b.String(), err
}

// TOMLString writes a string as the Rust toml crates do.
func TOMLString(s string) string { return tomlString(s) }

// ParseTOML and TOMLDocument are toml::from_str and toml::to_string_pretty for other packages.
func ParseTOML(s string) (*Object, error)    { return parseTOML(s) }
func TOMLDocument(o *Object) (string, error) { return tomlDocument(o) }
