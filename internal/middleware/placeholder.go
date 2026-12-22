package middleware

// Placeholders of reversible masks and their restoring (Rust aidog_middleware/placeholder.rs).

import (
	"fmt"
	"hash/fnv"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/lazygophers/aidog/internal/convert"
)

var placeholderRe = regexp.MustCompile(`\{\{PII_[A-Z0-9_]+_(?:[0-9a-f]{8}|[0-9a-f]{32})\}\}`)

const (
	placeholderHead = "{{PII_"
	minPlaceholder  = 29
)

// Map is placeholder to original. guard, when set, may refuse to restore one.
type Map struct {
	m     map[string]string
	guard func(string) bool
}

func newMap() *Map { return &Map{m: map[string]string{}} }

// Len is the number of placeholders.
func (m *Map) Len() int { return len(m.m) }

// register returns the placeholder of original, salting away hash collisions.
func (m *Map) register(kind, original string) string {
	hash := func(s string) string {
		h := fnv.New32a()
		h.Write([]byte(s))
		return fmt.Sprintf("{{PII_%s_%08x}}", kind, h.Sum32())
	}
	p := hash(original)
	for salt := 1; ; salt++ {
		if have, ok := m.m[p]; !ok || have == original {
			break
		}
		p = hash(fmt.Sprintf("%d:%s", salt, original))
	}
	m.m[p] = original
	return p
}

func (m *Map) original(token string) (string, bool) {
	o, ok := m.m[token]
	return o, ok && (m.guard == nil || m.guard(token))
}

func (m *Map) restore(text string) string {
	return placeholderRe.ReplaceAllStringFunc(text, func(t string) string {
		if o, ok := m.original(t); ok {
			return o
		}
		return t
	})
}

// RestoreJSON puts originals back into JSON text, escaping them.
func (m *Map) RestoreJSON(text string) string {
	if !strings.Contains(text, placeholderHead) {
		return text
	}
	return placeholderRe.ReplaceAllStringFunc(text, func(t string) string {
		if o, ok := m.original(t); ok {
			q := convert.Text(o)
			return q[1 : len(q)-1]
		}
		return t
	})
}

func (m *Map) maskText(text string) string {
	keys := slices.Sorted(maps.Keys(m.m))
	slices.SortStableFunc(keys, func(a, b string) int { return len(m.m[b]) - len(m.m[a]) })
	for _, p := range keys {
		if o := m.m[p]; o != "" {
			text = strings.ReplaceAll(text, o, p)
		}
	}
	return text
}

// MaskLog hides the originals in a logged request body.
func (m *Map) MaskLog(body string) string {
	if m.Len() == 0 || body == "" {
		return body
	}
	v, order, ok := decode(body)
	if !ok {
		return m.maskText(body)
	}
	var walk func(v any, top bool, parent string) any
	walk = func(v any, top bool, parent string) any {
		switch x := v.(type) {
		case string:
			return m.maskText(x)
		case []any:
			for i := range x {
				x[i] = walk(x[i], false, parent)
			}
		case map[string]any:
			for k := range x {
				if !sessionField(top, parent, k) {
					x[k] = walk(x[k], false, k)
				}
			}
		}
		return v
	}
	return order.Text(walk(v, true, ""))
}

func decode(s string) (any, convert.Order, bool) {
	order := convert.Order{}
	v, ok := order.Parsed(s)
	return v, order, ok
}

func (m *Map) maxLen() int {
	n := minPlaceholder
	for p := range m.m {
		n = max(n, len(p))
	}
	return n
}

// headPrefix is the length of the longest suffix of s that starts a placeholder head.
func headPrefix(s string) int {
	for k := min(len(placeholderHead)-1, len(s)); k > 0; k-- {
		if strings.HasSuffix(s, placeholderHead[:k]) {
			return k
		}
	}
	return 0
}

// delta restores one text field that arrives in pieces.
type delta struct {
	pending string
	m       *Map
}

func (d *delta) push(text string) string {
	d.pending += text
	emit := len(d.pending) - headPrefix(d.pending)
	if i := strings.LastIndex(d.pending, placeholderHead); i >= 0 && len(d.pending)-i < d.m.maxLen() {
		registered := false
		for p := range d.m.m {
			registered = registered || strings.HasPrefix(d.pending[i:], p)
		}
		if !registered {
			emit = min(emit, i)
		}
	}
	safe := d.pending[:emit]
	d.pending = d.pending[emit:]
	return d.m.restore(safe)
}

type frame struct{ original, restored string }

// SSERestorer restores placeholders in SSE frames, across the deltas of each field.
type SSERestorer struct {
	m        *Map
	bytes    string
	fields   map[string]*delta
	deferred []frame
	// assembled: every frame holds whole placeholders.
	assembled bool
}

func newSSERestorer(m *Map, assembled bool) *SSERestorer {
	return &SSERestorer{m: m, fields: map[string]*delta{}, assembled: assembled}
}

// Push takes bytes and returns the frames that can be sent.
func (r *SSERestorer) Push(data string) string {
	r.bytes += data
	var out strings.Builder
	for {
		lf, crlf := strings.Index(r.bytes, "\n\n"), strings.Index(r.bytes, "\r\n\r\n")
		end := 0
		switch {
		case crlf >= 0 && (lf < 0 || crlf < lf):
			end = crlf + 4
		case lf >= 0:
			end = lf + 2
		default:
			return out.String()
		}
		f := r.bytes[:end]
		r.bytes = r.bytes[end:]
		out.WriteString(r.frame(f))
	}
}

func (r *SSERestorer) pending() bool {
	for _, d := range r.fields {
		if d.pending != "" {
			return true
		}
	}
	return false
}

// Finish returns everything held back; unfinished placeholders go out as they came.
func (r *SSERestorer) Finish() string {
	var out strings.Builder
	if r.bytes != "" {
		f := r.bytes
		r.bytes = ""
		out.WriteString(r.frame(f))
	}
	broken := r.pending()
	for _, f := range r.deferred {
		if broken {
			out.WriteString(f.original)
		} else {
			out.WriteString(f.restored)
		}
	}
	r.deferred = nil
	return out.String()
}

func (r *SSERestorer) frame(original string) string {
	restored := original
	lines := strings.Split(strings.TrimRight(original, "\r\n"), "\n")
	var data []string
	first, isData := -1, make([]bool, len(lines))
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\r")
		d, ok := strings.CutPrefix(lines[i], "data:")
		if ok || lines[i] == "data" {
			if first < 0 {
				first = i
			}
			isData[i] = true
			data = append(data, strings.TrimPrefix(d, " "))
		}
	}
	if j := strings.Join(data, "\n"); j != "" && j != "[DONE]" {
		if event, order, ok := decode(j); ok {
			r.event(object(event))
			var kept []string
			for i, l := range lines {
				if i == first {
					kept = append(kept, "data: "+order.Text(event))
				} else if !isData[i] {
					kept = append(kept, l)
				}
			}
			restored = strings.Join(kept, "\n")
			switch {
			case strings.HasSuffix(original, "\r\n\r\n"):
				restored += "\r\n\r\n"
			case strings.HasSuffix(original, "\n\n"):
				restored += "\n\n"
			case strings.HasSuffix(original, "\n"):
				restored += "\n"
			}
		}
	}
	switch {
	case r.pending():
		r.deferred = append(r.deferred, frame{original, restored})
		return ""
	case len(r.deferred) == 0:
		return restored
	}
	var out strings.Builder
	for _, f := range r.deferred {
		out.WriteString(f.restored)
	}
	r.deferred = nil
	return out.String() + restored
}

func (r *SSERestorer) field(m map[string]any, k, key string) {
	s, ok := m[k].(string)
	if !ok {
		return
	}
	if r.assembled {
		m[k] = r.m.restore(s)
		return
	}
	if r.fields[key] == nil {
		r.fields[key] = &delta{m: r.m}
	}
	m[k] = r.fields[key].push(s)
}

// index is the event's "index", or i.
func index(m map[string]any, i int) string {
	if n, ok := m["index"].(interface{ Int64() (int64, error) }); ok {
		if v, err := n.Int64(); err == nil && v >= 0 {
			return fmt.Sprint(v)
		}
	}
	return fmt.Sprint(i)
}

func (r *SSERestorer) event(event map[string]any) {
	choices, _ := event["choices"].([]any)
	for i, c := range choices {
		choice := object(c)
		d := object(choice["delta"])
		if d == nil {
			continue
		}
		id := index(choice, i)
		r.field(d, "content", "choice:"+id+":content")
		calls, _ := d["tool_calls"].([]any)
		for j, call := range calls {
			if fn := object(object(call)["function"]); fn != nil {
				r.field(fn, "arguments", "choice:"+id+":tool:"+index(object(call), j)+":arguments")
			}
		}
	}
	if _, ok := event["index"]; !ok {
		return
	}
	d := object(event["delta"])
	switch d["type"] {
	case "text_delta":
		r.field(d, "text", "block:"+index(event, 0)+":text")
	case "input_json_delta":
		r.field(d, "partial_json", "block:"+index(event, 0)+":tool_json")
	}
}
