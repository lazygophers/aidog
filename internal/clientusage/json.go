package clientusage

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lazygophers/aidog/internal/jsonerr"
)

// parseJSON accepts what serde_json accepts for a Value; numbers stay as written.
func parseJSON(b []byte) (any, bool) {
	if !utf8.Valid(b) || jsonerr.Serde(b) != "" {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	return v, dec.Decode(&v) == nil
}

// get walks object keys; anything missing or not an object gives nil.
func get(v any, keys ...string) any {
	for _, k := range keys {
		o, _ := v.(map[string]any)
		v = o[k]
	}
	return v
}

func str(v any, keys ...string) string { s, _ := get(v, keys...).(string); return s }

// num is serde's as_i64: only integer literals count.
func num(v any, keys ...string) (int64, bool) {
	n, ok := get(v, keys...).(json.Number)
	if !ok {
		return 0, false
	}
	i, err := strconv.ParseInt(n.String(), 10, 64)
	return i, err == nil
}

func i64(v any, keys ...string) int64 { i, _ := num(v, keys...); return i }

func isTrue(v any, key string) bool { b, _ := get(v, key).(bool); return b }

func has(v any, key string) bool { o, _ := v.(map[string]any); _, ok := o[key]; return ok }

func compact(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

// rfc3339 gives milliseconds, 0 when unreadable; like chrono it takes a space or lowercase t/z.
func rfc3339(s string) int64 {
	if len(s) > 10 && (s[10] == ' ' || s[10] == 't') {
		s = s[:10] + "T" + s[11:]
	}
	if strings.HasSuffix(s, "z") {
		s = s[:len(s)-1] + "Z"
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}
