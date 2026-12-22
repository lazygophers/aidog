package convert_test

import (
	"testing"

	"github.com/lazygophers/aidog/internal/convert"
)

// Frozen Rust answers 400 for these; converting them is an intended difference.
func TestAnthropicToolChoiceModes(t *testing.T) {
	for mode, openai := range map[string]string{"auto": "auto", "any": "required", "none": "none"} {
		r, err := convert.Parse(convert.Anthropic, map[string]any{"model": "m",
			"messages":    []any{map[string]any{"role": "user", "content": "x"}},
			"tools":       []any{map[string]any{"name": "t", "input_schema": map[string]any{}}},
			"tool_choice": map[string]any{"type": mode}})
		if err != nil {
			t.Errorf("%s: parse error %v", mode, err)
			continue
		}
		body, _ := convert.Build(r, convert.Anthropic)
		if got, want := convert.Text(body["tool_choice"]), `{"type":"`+mode+`"}`; got != want {
			t.Errorf("%s: anthropic tool_choice %s, want %s", mode, got, want)
		}
		body, _ = convert.Build(r, convert.OpenAI)
		if got := body["tool_choice"]; got != openai {
			t.Errorf("%s: openai tool_choice %v, want %s", mode, got, openai)
		}
	}
	if _, err := convert.Parse(convert.Anthropic, map[string]any{"model": "m", "messages": []any{},
		"tool_choice": map[string]any{"type": "tool"}}); err == nil {
		t.Error("tool without a name accepted")
	}
}
