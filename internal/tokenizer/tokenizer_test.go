package tokenizer_test

// testdata/golden.json holds the counts of Rust's tiktoken-rs and tokenizers crates.

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/lazygophers/aidog/internal/tokenizer"
)

func TestCountMatchesRust(t *testing.T) {
	raw, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []map[string]any
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for i, c := range cases {
		text := c["text"].(string)
		for _, model := range []string{"gpt-4o", "gpt-4", "glm-4.6", "qwen-max"} {
			if got, want := tokenizer.Count(text, model), int(c[model].(float64)); got != want {
				t.Errorf("case %d %s: got %d want %d (%.40q)", i, model, got, want, text)
			}
		}
	}
}

func TestEstimateReadsSystemMessagesToolsInDocumentOrder(t *testing.T) {
	body := []byte(`{"tools":[{"name":"zeta","description":"d"}],"messages":[{"role":"user","content":"hello"}],"system":"sys","model":"x","max_tokens":1}`)
	if got, want := tokenizer.Estimate(body, "gpt-4"), int64(tokenizer.Count("sysuserhellozetad", "gpt-4")); got != want || want < 3 {
		t.Errorf("got %d want %d", got, want)
	}
	for _, empty := range []string{`{}`, `null`, `[]`, `{"model":"x"}`, `nope`} {
		if got := tokenizer.Estimate([]byte(empty), "gpt-4"); got != 1 {
			t.Errorf("%s: got %d want 1", empty, got)
		}
	}
}
