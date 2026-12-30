package convert

import (
	"strings"
	"testing"
)

// JSON carried inside a string keeps the key order it arrived with, as serde_json's preserve_order does.
func TestEmbeddedJSONKeepsOrder(t *testing.T) {
	for _, c := range []struct{ source, wire, body, want string }{
		{Anthropic, OpenAI, `{"model":"m","messages":[{"role":"assistant","content":[{"type":"tool_use","id":"t","name":"f","input":{"z":1,"a":{"y":2,"b":[{"d":3,"c":"\u4e2d\/"}]},"z":4}}]}]}`,
			`{"z":4,"a":{"y":2,"b":[{"d":3,"c":"中/"}]}}`},
		{OpenAI, Responses, `{"model":"m","messages":[{"role":"assistant","tool_calls":[{"id":"t","type":"function","function":{"name":"f","arguments":"{\"z\": 1, \"a\": 2}"}}]}]}`,
			`{"z":1,"a":2}`},
		{Gemini, OpenAI, `{"contents":[{"role":"user","parts":[{"functionResponse":{"name":"f","response":{"z":1,"a":2}}}]}]}`,
			`{"z":1,"a":2}`},
	} {
		value, ok := parsedJSON(c.body)
		if !ok {
			t.Fatal("bad body")
		}
		r, err := ParseRaw(c.source, value, []byte(c.body))
		if err != nil {
			t.Fatal(err)
		}
		out, _ := Build(r, c.wire)
		if got, want := Text(out), Text(c.want); !strings.Contains(got, want[1:len(want)-1]) {
			t.Errorf("%s -> %s: %s\nwant embedded %s", c.source, c.wire, got, c.want)
		}
	}
	body := []byte(`{"id":"x","model":"m","content":[{"type":"tool_use","id":"t","name":"f","input":{"z":1,"a":2}}],"usage":{"input_tokens":1,"output_tokens":1}}`)
	value, _ := parsedJSON(string(body))
	out, _ := ResponseRaw(value, body, Anthropic, OpenAI, "m")
	if got := Text(out); !strings.Contains(got, `\"z\":1,\"a\":2`) {
		t.Errorf("response: %s", got)
	}
}
