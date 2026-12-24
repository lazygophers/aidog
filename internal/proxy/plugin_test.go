package proxy

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lazygophers/aidog/internal/plugin"
	"github.com/lazygophers/aidog/internal/pluginproto/wasmfix"
)

const pluginUpstream = `{"id":"m","type":"message","role":"assistant","model":"up-model","content":[{"type":"text","text":"raw"}],"usage":{"input_tokens":3,"output_tokens":2}}`

// pluginFixture is a group "g" whose only platform is the plugin platform of entry.
func pluginFixture(t *testing.T, entry wasmfix.Entry, endpoint string) (ask func(path, body string) (int, http.Header, string), row func(column string) string, sent *seen) {
	t.Helper()
	var s *seen
	d, srv, s := fixture(t, "anthropic", logAll, func(w http.ResponseWriter, r *http.Request) {
		var b strings.Builder
		s.mu.Lock()
		sentBody := s.body
		s.mu.Unlock()
				if strings.Contains(sentBody, `"stream":true`) {
			w.Header().Set("content-type", "text/event-stream")
			for _, n := range []string{"1", "2", "3"} {
				b.WriteString("event: " + n + "\ndata: {\"model\":\"up-model\",\"usage\":{\"input_tokens\":5,\"output_tokens\":6}}\n\n")
			}
			if strings.Contains(sentBody, "make-cut") {
				b.WriteString("event: 1\ndata: {")
			}
		} else {
			w.Header().Set("content-type", "application/json")
			b.WriteString(pluginUpstream)
		}
		io.WriteString(w, b.String())
	})
	var base string
	if err := d.Platform.Read.QueryRow("SELECT base_url FROM platform WHERE id = 1").Scan(&base); err != nil {
		t.Fatal(err)
	}
	entry.BaseURL = base
	manifest, module := wasmfix.Package([]wasmfix.Entry{entry})
	dir := t.TempDir()
	for file, data := range map[string][]byte{"module.wasm": module, "package.json": manifest} {
		if err := os.WriteFile(filepath.Join(dir, file), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sum := sha256.Sum256(manifest)
	m := plugin.New(d)
	if _, err := m.InstallDir(dir, nil, hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Uninstall("acme") })
	if _, err := d.Platform.Write.Exec("UPDATE platform SET platform_type = ?, endpoints = ?, models = ? WHERE id = 1", entry.Code,
		`[{"protocol":"`+endpoint+`","base_url":"`+base+`","client_type":"default"}]`, `{"default":["`+wasmfix.Model+`"]}`); err != nil {
		t.Fatal(err)
	}
	ask = func(path, body string) (int, http.Header, string) { return post(t, srv, path, "g", body) }
	row = func(column string) string { return one(t, d, column)[0] }
	return ask, row, s
}

const (
	pluginChatBody    = `{"model":"m","max_tokens":8,"temperature":0.5,"messages":[{"role":"user","content":"hi"}]}`
	pluginExtraBody   = `{"model":"m","max_tokens":8,"messages":[{"role":"user","content":"hi"}],"zeta":1,"alpha":2}`
	pluginRawProtocol = "acme_native"
)

func demo(protocol string) wasmfix.Entry {
	return wasmfix.Entry{Code: "acme/demo", Protocols: []string{protocol}}
}

func TestPluginNonStreamIsConvertedAndBilledByItsCode(t *testing.T) {
	ask, row, sent := pluginFixture(t, demo("anthropic"), "anthropic")
	status, _, body := ask("/v1/chat/completions", pluginChatBody)
	eq(t, "status", itoa(status), "200")
	has(t, "answer", body, "from plugin", `"model":"m"`)
	eq(t, "upstream path", sent.path, "/v1/messages")
	has(t, "upstream body", sent.body, `"model":"plug-model"`, `"temperature":0.5`)
	eq(t, "target protocol", row("target_protocol"), "anthropic")
	// 3 input at 1e-6 and 2 output at 2e-6, the package's price.
	eq(t, "est_cost", row("est_cost"), "7e-06")
}

func TestPluginPerRequestPriceNeedsNoUsage(t *testing.T) {
	e := demo("anthropic")
	e.PerRequest = true
	ask, row, _ := pluginFixture(t, e, "anthropic")
	status, _, _ := ask("/v1/chat/completions", pluginChatBody)
	eq(t, "status", itoa(status), "200")
	eq(t, "est_cost", row("est_cost"), "0.01")
}

func TestPluginSameProtocolPassesThrough(t *testing.T) {
	ask, _, sent := pluginFixture(t, demo("anthropic"), "anthropic")
	status, _, body := ask("/v1/messages", pluginChatBody)
	eq(t, "status", itoa(status), "200")
	has(t, "answer", body, "raw")
	eq(t, "upstream path", sent.path, "/v1/messages")
}

func TestPluginExtraFieldPolicies(t *testing.T) {
	e := demo("anthropic")
	e.Policy = "reject"
	ask, row, sent := pluginFixture(t, e, "anthropic")
	status, _, body := ask("/v1/chat/completions", pluginExtraBody)
	eq(t, "status", itoa(status), "400")
	has(t, "answer", body, "[zeta, alpha]", "extra_fields=reject")
	eq(t, "upstream called", sent.body, "")
	eq(t, "attempts", row("attempts"), "[]")

	e.Policy = "omit"
	ask, _, sent = pluginFixture(t, e, "anthropic")
	status, _, _ = ask("/v1/chat/completions", pluginExtraBody)
	eq(t, "status", itoa(status), "200")
	if strings.Contains(sent.body, "zeta") || !strings.Contains(sent.body, "messages") {
		t.Errorf("omit sent %s", sent.body)
	}
}

func TestPluginConversionFailures(t *testing.T) {
	e := demo("anthropic")
	e.Broken = "convert_request"
	ask, row, sent := pluginFixture(t, e, "anthropic")
	status, _, body := ask("/v1/chat/completions", pluginChatBody)
	eq(t, "status", itoa(status), "502")
	has(t, "answer", body, "plugin adapter: 插件 convert_request 失败: Trap(")
	eq(t, "upstream called", sent.body, "")
	has(t, "attempts", row("attempts"), `"status_code":502`)

	e.Broken = "convert_response"
	ask, row, _ = pluginFixture(t, e, "anthropic")
	status, _, body = ask("/v1/chat/completions", pluginChatBody)
	eq(t, "status", itoa(status), "502")
	has(t, "answer", body, "plugin convert_response failed: Trap(", "server_error")
	eq(t, "billed", row("est_cost"), "7e-06")
}

func TestPluginRawProtocol(t *testing.T) {
	ask, row, sent := pluginFixture(t, demo(pluginRawProtocol), pluginRawProtocol)
	status, _, body := ask("/v1/messages", pluginChatBody)
	eq(t, "status", itoa(status), "200")
	has(t, "answer", body, "from plugin")
	eq(t, "upstream path", sent.path, "/")
	eq(t, "target protocol", row("target_protocol"), "unknown")
}

func TestPluginEndpointOutsideThePresetIsRefused(t *testing.T) {
	ask, row, sent := pluginFixture(t, demo("anthropic"), "openai")
	status, _, _ := ask("/v1/chat/completions", pluginChatBody)
	eq(t, "status", itoa(status), "500")
	eq(t, "blocked", row("blocked_reason"), "unknown_protocol")
	eq(t, "upstream called", sent.body, "")
}
