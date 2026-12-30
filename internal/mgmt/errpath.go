package mgmt

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// errorPath is the "a.b[1]: " prefix axum (serde_path_to_error) puts before a JSON syntax error:
// the keys and indexes of the values being read when it happened; "" at the top level.
func errorPath(raw []byte) string {
	type level struct {
		array   bool
		key     string
		pending bool // an object key was read and its value was not
		count   int
	}
	var stack []level
	done := func() { // a value ended
		if n := len(stack); n > 0 {
			stack[n-1].pending = false
			stack[n-1].count++
		}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var offset int64
	for {
		t, err := dec.Token()
		if err != nil {
			break
		}
		offset = dec.InputOffset()
		switch t {
		case json.Delim('{'), json.Delim('['):
			stack = append(stack, level{array: t == json.Delim('[')})
		case json.Delim('}'), json.Delim(']'):
			stack = stack[:len(stack)-1]
			done()
		default:
			if n := len(stack); n > 0 && !stack[n-1].array && !stack[n-1].pending {
				stack[n-1].key, stack[n-1].pending = t.(string), true
				continue
			}
			done()
		}
		if len(stack) == 0 {
			return "" // trailing characters
		}
	}
	path := ""
	for i, l := range stack {
		// The innermost array has started its next element only after "[" or a comma.
		next := bytes.TrimLeft(raw[offset:], " \t\r\n")
		switch {
		case l.array && (i < len(stack)-1 || l.count == 0 || bytes.HasPrefix(next, []byte(","))):
			path += "[" + strconv.Itoa(l.count) + "]"
		case !l.array && l.pending && (i < len(stack)-1 || bytes.HasPrefix(next, []byte(":"))):
			path += "." + l.key
		}
	}
	if path = strings.TrimPrefix(path, "."); path != "" {
		path += ": "
	}
	return path
}
