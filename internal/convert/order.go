package convert

// Object key order, as Rust keeps it (serde_json preserve_order). It only matters where an object
// is written back as a string: tool arguments, tool results, prompts.

import (
	"bytes"
	"encoding/json/jsontext"
	"reflect"
	"slices"
	"strings"
)

// Order remembers the key order of decoded objects. The nil Order writes keys sorted.
type Order map[uintptr]objectKeys

type objectKeys struct {
	m    M // held so the address is not reused while the order is alive
	keys []string
}

func address(m M) uintptr { return reflect.ValueOf(m).Pointer() }

// NewOrder reads the key order of raw, which value was decoded from.
func NewOrder(value any, raw []byte) Order {
	o := Order{}
	o.read(value, raw)
	return o
}

func (o Order) read(value any, raw []byte) {
	if o != nil {
		// As encoding/json decoded value: duplicate names allowed, invalid UTF-8 replaced.
		o.walk(jsontext.NewDecoder(bytes.NewReader(raw), jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true)), value)
	}
}

// walk consumes one value from d alongside its decoded form v (nil when a later duplicate won).
// Scalars are skipped without being decoded.
func (o Order) walk(d *jsontext.Decoder, v any) {
	switch d.PeekKind() {
	case '{':
		if _, err := d.ReadToken(); err != nil {
			return
		}
		m := object(v)
		var keys []string
		for {
			switch d.PeekKind() {
			case 0:
				return
			case '}':
				d.ReadToken()
				if len(keys) > 1 && m != nil {
					o[address(m)] = objectKeys{m, keys}
				}
				return
			}
			k, err := d.ReadToken()
			if err != nil {
				return
			}
			key := k.String()
			if !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
			o.walk(d, m[key])
		}
	case '[':
		if _, err := d.ReadToken(); err != nil {
			return
		}
		l := list(v)
		for i := 0; ; i++ {
			switch d.PeekKind() {
			case 0:
				return
			case ']':
				d.ReadToken()
				return
			}
			var item any
			if i < len(l) {
				item = l[i]
			}
			o.walk(d, item)
		}
	case 0:
	default:
		d.SkipValue()
	}
}

// Parsed decodes JSON carried in a string and remembers its key order.
func (o Order) Parsed(s string) (any, bool) {
	v, ok := parsedJSON(s)
	if ok {
		o.read(v, []byte(s))
	}
	return v, ok
}

// Text is Text with the remembered key order.
func (o Order) Text(v any) string {
	if len(o) == 0 {
		return Text(v)
	}
	var b strings.Builder
	o.write(&b, v)
	return b.String()
}

func (o Order) write(b *strings.Builder, v any) {
	switch x := v.(type) {
	case M:
		var keys []string
		if have, ok := o[address(x)]; ok {
			for _, k := range have.keys {
				if _, ok := x[k]; ok {
					keys = append(keys, k)
				}
			}
		}
		var added []string
		for k := range x {
			if !slices.Contains(keys, k) {
				added = append(added, k)
			}
		}
		slices.Sort(added)
		b.WriteByte('{')
		for i, k := range append(keys, added...) {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(Text(k))
			b.WriteByte(':')
			o.write(b, x[k])
		}
		b.WriteByte('}')
	case []any:
		b.WriteByte('[')
		for i, item := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			o.write(b, item)
		}
		b.WriteByte(']')
	default:
		b.WriteString(Text(v))
	}
}

// ParseRaw is Parse for a body decoded from raw, keeping its key order.
func ParseRaw(protocol string, value any, raw []byte) (*Request, error) {
	return parse(protocol, value, NewOrder(value, raw))
}

// ResponseRaw is Response for a body decoded from raw, keeping its key order.
func ResponseRaw(value any, raw []byte, wire, client, model string) (M, bool) {
	return response(value, wire, client, model, NewOrder(value, raw))
}

// ParseSSERaw is ParseSSE for a data line decoded from raw, keeping its key order.
func ParseSSERaw(value any, raw []byte, wire string) []Event {
	var o Order
	// Only Gemini sends tool arguments as an object.
	if wire == Gemini {
		o = NewOrder(value, raw)
	}
	return parseSSE(value, wire, o)
}
