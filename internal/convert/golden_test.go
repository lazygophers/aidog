package convert_test

// testdata/golden.json is the expected output for testdata/input.json, recorded from 0.1.22: converter
// test literals plus hand-written cases.

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/lazygophers/aidog/internal/convert"
)

var (
	protocols = []string{convert.Anthropic, convert.OpenAI, convert.Responses, convert.Completions, convert.Gemini}
	unstable  = regexp.MustCompile(`(gemini-fc-|srvtoolu_g)\d+`)
	toolInput = regexp.MustCompile(`\{[^\n]*\}`)
)

func decode(t *testing.T, s []byte) any {
	d := json.NewDecoder(strings.NewReader(string(s)))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		t.Fatalf("bad json %.200s: %v", s, err)
	}
	return v
}

// canon drops what may differ: field order, number spelling, JSON inside strings, run-time ids and times.
func canon(v any) any {
	switch x := v.(type) {
	case map[string]any:
		m := map[string]any{}
		for k, e := range x {
			// The order of the closing frames of several tool calls is not fixed in the recorded output.
			if k == "created_at" || k == "sequence_number" && x["type"] == "response.function_call_arguments.done" {
				e = nil
			}
			m[k] = canon(e)
		}
		return m
	case []any:
		l := []any{}
		for _, e := range x {
			l = append(l, canon(e))
		}
		return l
	case json.Number:
		f, _ := x.Float64()
		return f
	case string:
		if strings.HasPrefix(x, "{") || strings.HasPrefix(x, "[{") {
			d := json.NewDecoder(strings.NewReader(x))
			d.UseNumber()
			var inner any
			if json.Valid([]byte(x)) && d.Decode(&inner) == nil {
				return map[string]any{"json": canon(inner)}
			}
		}
		// Inputs inlined into a completions prompt keep the client's key order.
		if strings.Contains(x, "[tool_use ") {
			x = toolInput.ReplaceAllStringFunc(x, func(s string) string {
				d := json.NewDecoder(strings.NewReader(s))
				d.UseNumber()
				var v any
				if d.Decode(&v) != nil {
					return s
				}
				return convert.Text(v)
			})
		}
		return unstable.ReplaceAllString(x, "${1}N")
	}
	return v
}

// round turns Go values into the form canon expects.
func round(t *testing.T, v any) any { return canon(decode(t, []byte(convert.Text(v)))) }

func sseLines(t *testing.T, s string) []any {
	out := []any{}
	for _, l := range strings.Split(s, "\n") {
		if d, ok := strings.CutPrefix(l, "data: "); ok && d != "[DONE]" {
			out = append(out, canon(decode(t, []byte(d))))
		} else {
			out = append(out, l)
		}
	}
	return out
}

type golden struct {
	Values  []map[string]json.RawMessage
	Streams []map[string]string
}

func load(t *testing.T) (values []any, streams []map[string]any, want golden) {
	in, err := os.ReadFile("testdata/input.json")
	if err != nil {
		t.Fatal(err)
	}
	root := decode(t, in).(map[string]any)
	for _, s := range root["streams"].([]any) {
		streams = append(streams, s.(map[string]any))
	}
	raw, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	return root["values"].([]any), streams, want
}

func firstDiff(a, b any, at string) string {
	am, ok1 := a.(map[string]any)
	bm, ok2 := b.(map[string]any)
	if ok1 && ok2 {
		for k := range am {
			if !reflect.DeepEqual(am[k], bm[k]) {
				return firstDiff(am[k], bm[k], at+"."+k)
			}
		}
		for k := range bm {
			if _, ok := am[k]; !ok {
				return at + "." + k + " missing, want " + convert.Text(bm[k])
			}
		}
	}
	al, ok1 := a.([]any)
	bl, ok2 := b.([]any)
	if ok1 && ok2 && len(al) == len(bl) {
		for i := range al {
			if !reflect.DeepEqual(al[i], bl[i]) {
				return firstDiff(al[i], bl[i], fmt.Sprintf("%s[%d]", at, i))
			}
		}
	}
	return fmt.Sprintf("%s: got %.300s want %.300s", at, convert.Text(a), convert.Text(b))
}

type failures struct {
	t *testing.T
	n int
}

func (f *failures) check(name string, got, want any) {
	f.n++
	if !reflect.DeepEqual(got, want) {
		f.t.Errorf("%s at %s", name, firstDiff(got, want, ""))
	}
}

// compare reports every case key that either side has and the other does not match.
func compare(t *testing.T, i int, prefix string, got map[string]any, want map[string]json.RawMessage, f *failures) {
	keys := map[string]bool{}
	for k := range got {
		keys[k] = true
	}
	for k := range want {
		if strings.HasPrefix(k, prefix) {
			keys[k] = true
		}
	}
	for k := range keys {
		var w, g any
		if raw, ok := want[k]; ok {
			w = canon(decode(t, raw))
		}
		if v, ok := got[k]; ok {
			g = round(t, v)
		}
		f.check(fmt.Sprintf("value %d %s", i, k), g, w)
	}
}

func namelessToolChoice(v any) bool {
	o, _ := v.(map[string]any)
	c, _ := o["tool_choice"].(map[string]any)
	return c != nil && c["name"] == nil && (c["type"] == "auto" || c["type"] == "any" || c["type"] == "none")
}

func TestRequestsMatchGolden(t *testing.T) {
	values, _, want := load(t)
	f := &failures{t: t}
	for i, v := range values {
		got := map[string]any{}
		for _, src := range protocols {
			r, err := convert.Parse(src, v)
			if err != nil || r == nil {
				continue
			}
			// Intended difference (toolchoice_test.go): 0.1.22 rejects the nameless anthropic modes.
			if src == convert.Anthropic && namelessToolChoice(v) && want.Values[i]["req:"+src] == nil {
				continue
			}
			targets := map[string]any{}
			for _, wire := range protocols {
				body, path := convert.Build(r, wire)
				targets[wire] = map[string]any{"body": body, "path": path}
			}
			got["req:"+src] = targets
		}
		compare(t, i, "req:", got, want.Values[i], f)
	}
	t.Log("request cases:", f.n)
}

func TestResponsesMatchGolden(t *testing.T) {
	values, _, want := load(t)
	f := &failures{t: t}
	for i, v := range values {
		got := map[string]any{}
		for _, wire := range protocols {
			for _, client := range protocols {
				if r, ok := convert.Response(v, wire, client, "m"); ok {
					got["resp:"+wire+":"+client] = r
				}
			}
		}
		compare(t, i, "resp:", got, want.Values[i], f)
	}
	t.Log("response cases:", f.n)
}

func TestSSEEventsMatchGolden(t *testing.T) {
	values, _, want := load(t)
	f := &failures{t: t}
	for i, v := range values {
		got := map[string]any{}
		for _, wire := range protocols {
			if events := convert.ParseSSE(v, wire); len(events) > 0 {
				got["sse:"+wire] = events
			}
		}
		compare(t, i, "sse:", got, want.Values[i], f)
	}
	t.Log("event cases:", f.n)
}

func TestStreamsMatchGolden(t *testing.T) {
	_, streams, want := load(t)
	for i, s := range streams {
		for key, expected := range want.Streams[i] {
			client, usage, _ := strings.Cut(key, ":")
			st := convert.NewStream(client, "m", usage == "true")
			var split convert.Splitter
			var out strings.Builder
			for _, frame := range s["frames"].([]any) {
				var events []convert.Event
				if frame == "[DONE]" {
					events = []convert.Event{convert.StopEvent("end_turn")}
				} else {
					events = convert.ParseSSE(frame, s["wire"].(string))
				}
				for _, ev := range events {
					if ev.Type == "start" {
						ev.Model = "m"
					}
					for _, e := range split.Split(ev) {
						out.WriteString(st.Push(e))
					}
				}
			}
			out.WriteString(st.Flush())
			if got, w := sseLines(t, out.String()), sseLines(t, expected); !reflect.DeepEqual(got, w) {
				t.Errorf("stream %d %s at %s", i, key, firstDiff(got, w, ""))
			}
		}
	}
}
