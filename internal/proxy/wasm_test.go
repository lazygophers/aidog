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

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/plugin"
)

// hookModule answers every call with verdict: the module of internal/plugin's verdictModule with
// its sizes written as two LEB128 bytes, so verdicts may exceed 63 bytes.
func hookModule(verdict string) []byte {
	n := len(verdict)
	leb := func(v int) []byte { return []byte{byte(v&0x7f | 0x80), byte(v >> 7)} }
	module := []byte{0, 97, 115, 109, 1, 0, 0, 0, 1, 12, 2, 96, 1, 127, 1, 127, 96, 2, 127, 127, 1, 126, 3, 3, 2, 0, 1, 5, 3, 1, 0, 1,
		7, 24, 3, 6, 109, 101, 109, 111, 114, 121, 2, 0, 5, 97, 108, 108, 111, 99, 0, 0, 3, 114, 117, 110, 0, 1,
		10, 13, 2, 5, 0, 65, 128, 32, 11, 5, 0, 66}
	module = append(append(module, leb(n)...), 11, 11)
	module = append(append(module, leb(n+7)...), 1, 0, 65, 0, 11)
	return append(append(module, leb(n)...), verdict...)
}

// installHook sideloads a package binding verdict to phase; it is uninstalled with the test.
func installHook(t *testing.T, d *db.DB, phase, verdict string) *plugin.Manager {
	t.Helper()
	module := hookModule(verdict)
	sum := sha256.Sum256(module)
	name := `{"zh-Hans":"h","en-US":"h","ar-SA":"h","fr-FR":"h","de-DE":"h","ru-RU":"h","ja-JP":"h","es-ES":"h"}`
	manifest := `{"id":"hooktest","version":"1.0.0","name":` + name + `,"author":` + name + `,"description":` + name +
		`,"engines":{"aidog":">=0.1.0"},"permissions":[],"entries":[{"id":"filter","kind":"middleware","version":"1.0.0","type":"hooks",` +
		`"config":{"hooks":[{"phase":"` + phase + `","binding":"run"}]},` +
		`"wasm":{"path":"filter.wasm","interface_version":"1","sha256":"` + hex.EncodeToString(sum[:]) + `"}}]}`
	dir := t.TempDir()
	for file, data := range map[string][]byte{"filter.wasm": module, "package.json": []byte(manifest)} {
		if err := os.WriteFile(filepath.Join(dir, file), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	digest := sha256.Sum256([]byte(manifest))
	m := plugin.New(d)
	if _, err := m.InstallDir(dir, nil, hex.EncodeToString(digest[:])); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Uninstall("hooktest") })
	return m
}

const chatAnswer = `{"id":"c","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`
const messageAnswer = `{"id":"m","type":"message","role":"assistant","content":[{"type":"text","text":"hello"}],"usage":{"input_tokens":3,"output_tokens":2}}`

// The four phases, over same-protocol forwarding (chat in, openai upstream) and protocol
// conversion (messages in, openai upstream).
func TestWasmHooksOnTheRequestPath(t *testing.T) {
	const rewriteIn = `{"action":"rewrite","pointer":"/messages/0/content","replacement":"m"}`
	for _, tc := range []struct{ name, phase, verdict, answer, sent string }{
		{"block at group", plugin.InboundGroup, `{"action":"block"}`, "403", ""},
		{"block at platform", plugin.InboundPlatform, `{"action":"block"}`, "403", ""},
		{"rewrite at group", plugin.InboundGroup, rewriteIn, "200", `"content":"m"`},
		{"rewrite at platform", plugin.InboundPlatform, rewriteIn, "200", `"content":"m"`},
		{"invalid verdict is ignored", plugin.InboundGroup, `nope`, "200", `"content":"hi"`},
		{"block is ignored outbound", plugin.Outbound, `{"action":"block"}`, "200", `"content":"hi"`},
	} {
		for _, path := range []string{"/v1/chat/completions", "/v1/messages"} {
			t.Run(tc.name+path, func(t *testing.T) {
				d, srv, seen := fixture(t, "openai", logAll, func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("content-type", "application/json")
					io.WriteString(w, chatAnswer)
				})
				installHook(t, d, tc.phase, tc.verdict)
				status, _, body := post(t, srv, path, "g", `{"model":"m","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`)
				eq(t, "status", itoa(status), tc.answer)
				if tc.sent == "" {
					eq(t, "upstream called", seen.body, "")
					has(t, "answer", body, "plugin middleware")
					return
				}
				has(t, "upstream body", seen.body, tc.sent)
			})
		}
	}
}

func TestWasmOutboundAndClassifyHooks(t *testing.T) {
	for _, tc := range []struct{ path, pointer string }{{"/v1/chat/completions", "/choices/0/message/content"}, {"/v1/messages", "/content/0/text"}} {
		d, srv, _ := fixture(t, "openai", logAll, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("content-type", "application/json")
			io.WriteString(w, chatAnswer)
		})
		installHook(t, d, plugin.Outbound, `{"action":"rewrite","pointer":"`+tc.pointer+`","replacement":"m"}`)
		status, _, body := post(t, srv, tc.path, "g", `{"model":"m","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`)
		eq(t, "status", itoa(status), "200")
		if strings.Contains(body, "hello") {
			t.Errorf("%s not rewritten: %s", tc.path, body)
		}
	}
	d, srv, _ := fixture(t, "openai", logAll, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(418)
		io.WriteString(w, `{"error":{"message":"teapot"}}`)
	})
	installHook(t, d, plugin.PhaseClassify, `{"action":"classify","retryable":false}`)
	status, _, body := post(t, srv, "/v1/chat/completions", "g", `{"model":"m","messages":[{"role":"user","content":"hi"}]}`)
	eq(t, "status", itoa(status), "418")
	has(t, "answer", body, "teapot")
	has(t, "attempt", one(t, d, "attempts")[0], "plugin middleware")
}

// A passthrough platform runs the platform and outbound hooks on the raw bytes; a disabled or
// uninstalled package stops running; a body over the 1 MiB input ceiling skips the hook.
func TestWasmHooksPassthroughSwitchAndLimit(t *testing.T) {
	d, srv, seen := fixture(t, "anthropic", logAll, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "application/json")
		w.Header().Set("etag", `"v1"`)
		io.WriteString(w, messageAnswer)
	})
	if _, err := d.Platform.Write.Exec("UPDATE platform SET platform_type = 'passthrough'"); err != nil {
		t.Fatal(err)
	}
	ask := func(text string) (int, http.Header, string) {
		return post(t, srv, "/v1/messages", "g", `{"model":"m","max_tokens":8,"messages":[{"role":"user","content":"`+text+`"}]}`)
	}
	m := installHook(t, d, plugin.InboundPlatform, `{"action":"block"}`)
	status, _, _ := ask("hi")
	eq(t, "blocked", itoa(status), "403")
	eq(t, "upstream called", seen.body, "")
	status, _, _ = ask(strings.Repeat("a", 1<<20))
	eq(t, "over the input ceiling", itoa(status), "200")
	if err := m.SetEnabled("hooktest", false); err != nil {
		t.Fatal(err)
	}
	status, _, _ = ask("hi")
	eq(t, "disabled", itoa(status), "200")
	if err := m.SetEnabled("hooktest", true); err != nil {
		t.Fatal(err)
	}
	status, _, _ = ask("hi")
	eq(t, "enabled again", itoa(status), "403")
	if err := m.Uninstall("hooktest"); err != nil {
		t.Fatal(err)
	}
	status, _, _ = ask("hi")
	eq(t, "uninstalled", itoa(status), "200")

	installHook(t, d, plugin.Outbound, `{"action":"rewrite","pointer":"/content/0/text","replacement":"m"}`)
	status, h, body := ask("hi")
	eq(t, "status", itoa(status), "200")
	has(t, "rewritten answer", body, `"text":"m"`)
	eq(t, "etag", h.Get("etag"), "")
}
