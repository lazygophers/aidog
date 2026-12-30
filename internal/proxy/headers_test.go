package proxy

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/lazygophers/aidog/internal/proxylog"
)

func TestDetectClient(t *testing.T) {
	for ua, want := range map[string]string{
		"claude-cli/2.0 (external, claude-vscode)": "claude_code_vscode",
		"claude-cli/2.0 (external, cli)":           "claude_code",
		"curl/8.0":                                 "curl", "OpenViking/1.2": "ua:OpenViking", "a!b@c": "ua:abc", "(compatible)": "other", "": "other",
	} {
		if got := detectClient(ua); got != want {
			t.Errorf("%q: got %q, want %q", ua, got, want)
		}
	}
}

func TestGoSession(t *testing.T) {
	const name = "x-opencode-session"
	for target, want := range map[string]string{
		"https://opencode.ai/inference/go/openai/v1/chat/completions": "ses_1",
		"https://opencode.ai/zen/go/v1/chat/completions":              "ses_1",
		"https://opencode.ai/inference/openai/v1/chat/completions":    "",
		"https://example.com/go/v1/chat/completions":                  "",
	} {
		h, logged := http.Header{}, map[string]string{}
		goSession(h, logged, target, "ses_1")
		eq(t, target, h.Get(name), want)
		eq(t, target+" logged", logged[name], want)
	}
	h := http.Header{}
	h.Set(name, "mine")
	goSession(h, map[string]string{}, "https://opencode.ai/inference/go/openai/v1/chat/completions", "ses_1")
	eq(t, "client id kept", h.Get(name), "mine")
}

func TestConversationID(t *testing.T) {
	id := func(l proxylog.Log, h http.Header, raw string) string { return conversationID(&l, h, []byte(raw)) }
	first := id(proxylog.Log{GroupKey: "g"}, nil, `{"messages":[{"role":"system","content":"s"},{"role":"user","content":"a"}]}`)
	later := id(proxylog.Log{GroupKey: "g"}, nil, `{"messages":[{"role":"system","content":"s2"},{"role":"user","content":"a"},{"role":"assistant","content":"b"},{"role":"user","content":"c"}]}`)
	if first == "" || first != later {
		t.Errorf("turns of one conversation: %q, %q", first, later)
	}
	seen := map[string]string{first: "first"}
	for what, got := range map[string]string{
		"other opening": id(proxylog.Log{GroupKey: "g"}, nil, `{"messages":[{"role":"user","content":"z"}]}`),
		"other group":   id(proxylog.Log{GroupKey: "h"}, nil, `{"messages":[{"role":"user","content":"a"}]}`),
		"input text":    id(proxylog.Log{GroupKey: "g"}, nil, `{"input":"hello"}`),
		"claude":        id(proxylog.Log{GroupKey: "g", SessionID: "s1"}, nil, `{}`),
		"codex":         id(proxylog.Log{GroupKey: "g"}, http.Header{"Session_id": {"s2"}}, `{}`),
		"body session":  id(proxylog.Log{GroupKey: "g", SessionKey: "s3\r\nx: y"}, nil, `{}`),
	} {
		if was, dup := seen[got]; dup || got == "" || strings.ContainsAny(got, "\r\n") {
			t.Errorf("%s: %q (same as %q)", what, got, was)
		}
		seen[got] = what
	}
}

type captureTransport struct{ header http.Header }

func (c *captureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.header = r.Header.Clone()
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader("{}")), Request: r}, nil
}

func TestGoCallsCarrySession(t *testing.T) {
	d, srv, _ := fixture(t, "openai", logAll, func(http.ResponseWriter, *http.Request) {})
	const base = "https://opencode.ai/inference/go/openai/v1"
	if _, err := d.Platform.Write.Exec("UPDATE platform SET base_url = ?, endpoints = ?", base,
		`[{"protocol":"openai","base_url":"`+base+`","client_type":"default"}]`); err != nil {
		t.Fatal(err)
	}
	up := &captureTransport{}
	srv.clients[loadProxyClient(d).clientKey(false)] = &http.Client{Transport: up}
	post(t, srv, "/v1/chat/completions", "g", `{"model":"m","messages":[{"role":"user","content":"hi"}]}`)
	if up.header.Get("x-opencode-session") == "" {
		t.Error("forwarded call has no session")
	}
	call := testCall{url: base + "/chat/completions", protocol: "openai", clientType: "default"}
	call.simulated()
	if call.headers.Get("x-opencode-session") == "" || !strings.Contains(call.log.UpstreamRequestHeaders, "x-opencode-session") {
		t.Error("model test has no session")
	}
}
