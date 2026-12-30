package proxy

import "testing"

const (
	pluginStreamBody = `{"model":"m","stream":true,"messages":[{"role":"user","content":"hi"}]}`
	pluginCutBody    = `{"model":"m","stream":true,"messages":[{"role":"user","content":"make-cut"}]}`
)

func TestPluginStream(t *testing.T) {
	ask, row, _ := pluginFixture(t, demo("anthropic"), "anthropic")
	status, _, body := ask("/v1/chat/completions", pluginStreamBody)
	eq(t, "status", itoa(status), "200")
	has(t, "answer", body, `"content":"hel"`, `"content":"lo"`, "tool_calls", "[DONE]")
	eq(t, "logged status", row("status_code"), "200")
	eq(t, "tokens", row("input_tokens")+"/"+row("output_tokens"), "5/6")
}

func TestPluginStreamBrokenIsCutAndLogged502(t *testing.T) {
	e := demo("anthropic")
	e.Broken = "parse_sse"
	ask, row, _ := pluginFixture(t, e, "anthropic")
	status, _, _ := ask("/v1/chat/completions", pluginStreamBody)
	eq(t, "status", itoa(status), "200")
	eq(t, "logged status", row("status_code"), "502")
}

func TestPluginStreamHalfEventIsLogged502(t *testing.T) {
	ask, row, _ := pluginFixture(t, demo("anthropic"), "anthropic")
	ask("/v1/chat/completions", pluginCutBody)
	eq(t, "logged status", row("status_code"), "502")
}
