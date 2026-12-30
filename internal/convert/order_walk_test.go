package convert

import (
	"encoding/json"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// orderV1 is the encoding/json token walk the jsontext walk replaced.
func orderV1(value any, raw []byte) Order {
	o := Order{}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.UseNumber()
	var walk func(v any)
	walk = func(v any) {
		t, err := d.Token()
		if err != nil {
			return
		}
		switch t {
		case json.Delim('{'):
			m := object(v)
			var keys []string
			for d.More() {
				k, err := d.Token()
				if err != nil {
					return
				}
				key := str(k)
				if !slices.Contains(keys, key) {
					keys = append(keys, key)
				}
				walk(m[key])
			}
			d.Token()
			if len(keys) > 1 && m != nil {
				o[address(m)] = objectKeys{m, keys}
			}
		case json.Delim('['):
			l := list(v)
			for i := 0; d.More(); i++ {
				var item any
				if i < len(l) {
					item = l[i]
				}
				walk(item)
			}
			d.Token()
		}
	}
	walk(value)
	return o
}

func randomJSON(r *rand.Rand, depth int) string {
	keys := []string{`"a"`, `"b"`, `"\u0061"`, `"c d"`, "\"\xff\"", `"é"`, `"tool_use"`, `"b"`}
	switch k := r.IntN(6); {
	case depth > 3 || k == 0:
		return []string{`1`, `-2.5e3`, `"x"`, `true`, `null`, "\"\xfe\xff\"", `"\u4e2d"`}[r.IntN(7)]
	case k < 3:
		var parts []string
		for range r.IntN(5) {
			parts = append(parts, keys[r.IntN(len(keys))]+":"+randomJSON(r, depth+1))
		}
		return "{" + strings.Join(parts, ",") + "}"
	default:
		var parts []string
		for range r.IntN(4) {
			parts = append(parts, randomJSON(r, depth+1))
		}
		return " [ " + strings.Join(parts, " , ") + " ] "
	}
}

func TestOrderWalkMatchesTokenWalk(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	recorded := 0
	for range 5000 {
		raw := []byte(randomJSON(r, 0))
		d := json.NewDecoder(strings.NewReader(string(raw)))
		d.UseNumber()
		var v any
		if d.Decode(&v) != nil {
			t.Fatalf("bad sample %q", raw)
		}
		got, want := NewOrder(v, raw), orderV1(v, raw)
		if len(got) != len(want) {
			t.Fatalf("%q: %d objects, want %d", raw, len(got), len(want))
		}
		for a, w := range want {
			if !reflect.DeepEqual(got[a].keys, w.keys) {
				t.Fatalf("%q: keys %q, want %q", raw, got[a].keys, w.keys)
			}
		}
		recorded += len(want)
	}
	if recorded < 1000 {
		t.Fatalf("only %d objects recorded", recorded)
	}
}
