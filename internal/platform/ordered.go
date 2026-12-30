package platform

// A JSON object that keeps its key order, as serde_json with preserve_order does: platform.extra is
// a string the frontend reads back, so editing one key must not reorder the others.

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
)

type object struct {
	keys []string
	m    map[string]json.RawMessage
}

// parseObject fails unless raw is exactly one JSON object.
func parseObject(raw string) (*object, error) {
	if !json.Valid([]byte(raw)) {
		return nil, errors.New("invalid JSON")
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	o := &object{m: map[string]json.RawMessage{}}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		var b bytes.Buffer
		if err := json.Compact(&b, v); err != nil {
			return nil, err
		}
		o.set(t.(string), b.Bytes())
	}
	return o, nil
}

func (o *object) set(k string, v json.RawMessage) {
	if _, ok := o.m[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.m[k] = v
}

func (o *object) remove(k string) bool {
	if _, ok := o.m[k]; !ok {
		return false
	}
	delete(o.m, k)
	o.keys = slices.DeleteFunc(o.keys, func(x string) bool { return x == k })
	return true
}

func (o *object) String() string {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(marshal(k))
		b.WriteByte(':')
		b.Write(o.m[k])
	}
	b.WriteByte('}')
	return b.String()
}

// marshal writes compact JSON without HTML escaping, as serde_json does.
func marshal(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return []byte("null")
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// jsonValue parses a whole document keeping number literals.
func jsonValue(raw string) (v any, ok bool) {
	if !json.Valid([]byte(raw)) {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.UseNumber()
	return v, dec.Decode(&v) == nil
}
