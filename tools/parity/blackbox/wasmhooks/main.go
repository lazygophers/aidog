// wasmhooks installs the same WASM hook packages into two kernels (A: frozen Rust, B: Go), plays
// the same requests against one fake upstream and compares the answers and the bodies the
// upstream received.
//
//	go run ./tools/parity/blackbox/wasmhooks -a <rust kernel> -b <go kernel>
package main

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

func uleb(n int) []byte { return binary.AppendUvarint(nil, uint64(n)) }

func sleb(n int) (out []byte) {
	for {
		b := byte(n & 0x7f)
		n >>= 7
		if n == 0 && b&0x40 == 0 {
			return append(out, b)
		}
		out = append(out, b|0x80)
	}
}

func section(id byte, body ...byte) []byte {
	return append(append([]byte{id}, uleb(len(body))...), body...)
}

// module exports memory, alloc (4096) and run; run is the given instruction sequence.
func module(data string, run []byte) []byte {
	m := []byte{0, 97, 115, 109, 1, 0, 0, 0}
	m = append(m, section(1, 2, 96, 1, 127, 1, 127, 96, 2, 127, 127, 1, 126)...)
	m = append(m, section(3, 2, 0, 1)...)
	m = append(m, section(5, 1, 0, 2)...)
	m = append(m, section(7, 3, 6, 'm', 'e', 'm', 'o', 'r', 'y', 2, 0, 5, 'a', 'l', 'l', 'o', 'c', 0, 0, 3, 'r', 'u', 'n', 0, 1)...)
	code := []byte{2, 5, 0, 65, 128, 32, 11}
	code = append(code, uleb(len(run)+2)...)
	code = append(append(append(code, 0), run...), 11)
	m = append(m, section(10, code...)...)
	d := append([]byte{1, 0, 65, 0, 11}, uleb(len(data))...)
	return append(m, section(11, append(d, data...)...)...)
}

// answers returns (0, n): the first n bytes of memory.
func answers(data string, n int) []byte { return module(data, append([]byte{66}, sleb(n)...)) }

func verdict(v string) []byte { return answers(v, len(v)) }

type scenario struct {
	name, phase string
	module      []byte
}

func scenarios() []scenario {
	block := verdict(`{"action":"block"}`)
	rewrite := func(pointer string) []byte {
		return verdict(`{"action":"rewrite","pointer":"` + pointer + `","replacement":"masked \"中\" <&>"}`)
	}
	out := []scenario{
		{"block-group", "inbound_group", block},
		{"block-platform", "inbound_platform", block},
		{"block-outbound", "outbound", block},
		{"block-classify", "classify", block},
		{"block-reason", "inbound_group", verdict(`{"action":"block","reason":"x"}`)},
		{"block-null-pointer", "inbound_group", verdict(`{"action":"block","pointer":null}`)},
		{"block-rewrite-fields", "inbound_group", verdict(`{"action":"block","pointer":"/a","replacement":"b","retryable":true}`)},
		{"block-capital-key", "inbound_group", verdict(`{"Action":"block"}`)},
		{"block-sequence", "inbound_group", verdict(`["block"]`)},
		{"classify-sequence", "classify", verdict(`["classify",false]`)},
		{"block-capital-value", "inbound_group", verdict(`{"action":"Block"}`)},
		{"block-duplicate", "inbound_group", verdict(`{"action":"continue","action":"block"}`)},
		{"block-trailing", "inbound_group", verdict(`{"action":"block"} x`)},
		{"block-sequence-extra", "inbound_group", verdict(`["block",1]`)},
		{"rewrite-sequence", "inbound_group", verdict(`["rewrite","/messages/0/content","seq"]`)},
		{"rewrite-sequence-short", "inbound_group", verdict(`["rewrite","/messages/0/content"]`)},
		{"classify-false", "classify", verdict(`{"action":"classify","retryable":false}`)},
		{"classify-true", "classify", verdict(`{"action":"classify","retryable":true}`)},
		{"classify-extra", "classify", verdict(`{"action":"classify","retryable":false,"x":1}`)},
		{"classify-null", "classify", verdict(`{"action":"classify","retryable":null}`)},
		{"classify-inbound", "inbound_group", verdict(`{"action":"classify","retryable":false}`)},
		{"invalid-json", "inbound_group", verdict(`nope`)},
		{"trap", "inbound_group", module("", []byte{0})},
		{"output-over-limit", "inbound_group", answers(`{"action":"block"}`, 1<<20+1)},
		{"output-out-of-bounds", "inbound_group", answers("", 1<<19)},
	}
	for _, phase := range []string{"inbound_group", "inbound_platform"} {
		out = append(out,
			scenario{"rewrite-" + phase, phase, rewrite("/messages/0/content")},
			scenario{"rewrite-model-" + phase, phase, rewrite("/model")})
	}
	for name, pointer := range map[string]string{"plus": "/messages/+0/content", "minus": "/messages/-0/content", "zero": "/messages/00/content", "relative": "messages/0/content", "extra": "/messages/0/content\",\"x\":\"y"} {
		out = append(out, scenario{"rewrite-" + name, "inbound_group", rewrite(pointer)})
	}
	return append(out,
		scenario{"rewrite-null-retryable", "inbound_group", verdict(`{"action":"rewrite","pointer":"/messages/0/content","replacement":"m","retryable":null}`)},
		scenario{"rewrite-outbound-openai", "outbound", rewrite("/choices/0/message/content")},
		scenario{"rewrite-outbound-anthropic", "outbound", rewrite("/content/0/text")},
		scenario{"rewrite-classify", "classify", rewrite("/error/message")})
}

type upstream struct {
	mu   sync.Mutex
	seen []string
}

func (u *upstream) take() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := u.seen
	u.seen = nil
	return out
}

func (u *upstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	u.mu.Lock()
	u.seen = append(u.seen, r.URL.Path+" "+string(b))
	u.mu.Unlock()
	stream := strings.Contains(string(b), `"stream":true`)
	ant := strings.HasSuffix(r.URL.Path, "/messages")
	switch {
	case strings.Contains(string(b), "#fail"):
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(418) // no rule matches it and it leaves no platform health state behind
		io.WriteString(w, `{"error":{"message":"teapot exploded"}}`)
	case stream && !ant:
		w.Header().Set("content-type", "text/event-stream")
		io.WriteString(w, "data: {\"id\":\"c\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hello\"}}]}\n\ndata: [DONE]\n\n")
	default:
		w.Header().Set("content-type", "application/json")
		w.Header().Set("etag", `"v1"`)
		if ant {
			io.WriteString(w, `{"id":"m","type":"message","role":"assistant","model":"mock-claude","content":[{"type":"text","text":"hello"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":2}}`)
		} else {
			io.WriteString(w, `{"id":"c","object":"chat.completion","created":1,"model":"mock-gpt","choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`)
		}
	}
}

func requests() []harness.Request {
	ask := func(name, group, path, text string, stream bool) harness.Request {
		return harness.Request{Name: name, Method: "POST", Path: path, Headers: map[string]string{"x-api-key": group, "authorization": "Bearer " + group, "user-agent": "bbox/1.0"},
			Body: map[string]any{"model": "mock-claude", "max_tokens": 16, "stream": stream, "messages": []any{map[string]any{"role": "user", "content": text}}}}
	}
	big := ask("big", harness.GroupConv, "/v1/messages", "hi", false)
	big.PadBytes = 1<<20 + 100
	return []harness.Request{
		ask("converted", harness.GroupConv, "/v1/messages", "hi", false),
		ask("converted-stream", harness.GroupConv, "/v1/messages", "hi", true),
		ask("same-protocol", harness.GroupPass, "/v1/messages", "hi", false),
		ask("passthrough", "fx-relay", "/v1/messages", "hi", false),
		ask("count-tokens", "fx-relay", "/v1/messages/count_tokens", "hi", false),
		ask("error", harness.GroupMulti, "/v1/messages", "#fail", false),
		big,
	}
}

var volatile = regexp.MustCompile(`(msg_|chatcmpl-)[A-Za-z0-9_-]+|"created":\d+`)

// canonical rewrites the JSON of a body or of each SSE data line with sorted keys: the two
// kernels order keys differently.
func canonical(s string) string {
	sorted := func(v string) (string, bool) {
		var x any
		if json.Unmarshal([]byte(v), &x) != nil {
			return v, false
		}
		b, _ := json.Marshal(x)
		return string(b), true
	}
	if out, ok := sorted(s); ok {
		return out
	}
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if data, ok := strings.CutPrefix(line, "data: "); ok {
			data, _ = sorted(data)
			lines[i] = "data: " + data
		}
	}
	return strings.Join(lines, "\n")
}

func locales(s string) map[string]string {
	out := map[string]string{}
	for _, l := range []string{"zh-Hans", "en-US", "ar-SA", "fr-FR", "de-DE", "ru-RU", "ja-JP", "es-ES"} {
		out[l] = s
	}
	return out
}

func writePackage(dir, id string, s scenario) (string, error) {
	sum := sha256.Sum256(s.module)
	manifest := map[string]any{"id": id, "name": locales(id), "version": "1.0.0", "author": locales("test"), "description": locales("test"),
		"engines": map[string]any{"aidog": ">=0.1.0"}, "permissions": []any{}, "entries": []any{map[string]any{
			"id": "filter", "kind": "middleware", "version": "1.0.0", "type": "hooks",
			"config": map[string]any{"hooks": []any{map[string]any{"phase": s.phase, "binding": "run"}}},
			"wasm":   map[string]any{"path": "filter.wasm", "interface_version": "1", "sha256": hex.EncodeToString(sum[:])}}}}
	b, err := json.Marshal(manifest)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "filter.wasm"), s.module, 0o644); err != nil {
		return "", err
	}
	digest := sha256.Sum256(b)
	return hex.EncodeToString(digest[:]), os.WriteFile(filepath.Join(dir, "package.json"), b, 0o644)
}

func seed(base string, mockPort int) error {
	if err := harness.Seed(base, mockPort); err != nil {
		return err
	}
	v, err := harness.MustRPC(base, "platform_create", map[string]any{"input": map[string]any{
		"name": "fx-relay", "platform_type": "passthrough", "base_url": fmt.Sprintf("http://127.0.0.1:%d", mockPort), "api_key": "",
		"models": map[string]any{}, "endpoints": []any{}, "auto_group": false, "quota_source": "manual"}})
	if err != nil {
		return err
	}
	pid := v.(map[string]any)["id"]
	g, err := harness.MustRPC(base, "group_create", map[string]any{"input": map[string]any{
		"name": "fx-relay", "group_key": "fx-relay", "routing_mode": "failover", "source_protocol": "anthropic", "model_mappings": []any{}}})
	if err != nil {
		return err
	}
	_, err = harness.MustRPC(base, "group_set_platforms", map[string]any{"input": map[string]any{"group_id": g.(map[string]any)["id"],
		"platforms": []any{map[string]any{"platform_id": pid, "priority": 1, "weight": 1}}}})
	return err
}

// run plays every scenario against one kernel; the result maps "scenario/request" to what
// the client got and what the upstream got.
func run(bin string, port, mockPort int, u *upstream, only string) (map[string]string, error) {
	home, err := os.MkdirTemp("", "aidog-wasmhooks-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(home)
	k, err := harness.StartKernel(bin, home, port)
	if err != nil {
		return nil, err
	}
	defer k.Stop()
	if err := seed(k.Base(), mockPort); err != nil {
		return nil, fmt.Errorf("seed: %w", err)
	}
	out := map[string]string{}
	play := func(label string) error {
		for _, r := range requests() {
			// The failing request walks every retry round, so only the scenarios about it send it.
			if r.Name == "error" && !strings.HasPrefix(label, "classify") && label != "uninstalled" {
				continue
			}
			u.take()
			resp, err := harness.Send(k.Base(), r)
			if err != nil {
				return fmt.Errorf("%s/%s: %w", label, r.Name, err)
			}
			seen := u.take()
			for i, s := range seen {
				path, body, _ := strings.Cut(s, " ")
				seen[i] = path + " " + canonical(body)
			}
			got := fmt.Sprintf("%d etag=%q %s\n  upstream: %s", resp.Status, resp.Headers.Get("etag"), canonical(string(resp.Body)), strings.Join(seen, "\n  upstream: "))
			if r.Name == "big" { // the padding itself is not interesting
				got = fmt.Sprintf("%d len=%d masked=%v", resp.Status, len(got), strings.Contains(got, "masked"))
			}
			out[label+"/"+r.Name] = volatile.ReplaceAllString(got, "X")
		}
		return nil
	}
	for i, s := range scenarios() {
		if only != "" && !strings.Contains(s.name, only) {
			continue
		}
		id := fmt.Sprintf("hook%c%c", 'a'+i/26, 'a'+i%26)
		dir := filepath.Join(home, "pkgs", id)
		digest, err := writePackage(dir, id, s)
		if err != nil {
			return nil, err
		}
		if _, err := harness.MustRPC(k.Base(), "plugin_install", map[string]any{"input": map[string]any{"path": dir, "confirm_sha256": digest}}); err != nil {
			return nil, fmt.Errorf("%s: %w", s.name, err)
		}
		if err := play(s.name); err != nil {
			return nil, err
		}
		if s.name == "block-group" {
			for _, on := range []bool{false, true} {
				if _, err := harness.MustRPC(k.Base(), "plugin_package_set_enabled", map[string]any{"packageId": id, "enabled": on}); err != nil {
					return nil, err
				}
				if err := play(fmt.Sprintf("%s-enabled-%v", s.name, on)); err != nil {
					return nil, err
				}
			}
		}
		if _, err := harness.MustRPC(k.Base(), "plugin_uninstall", map[string]any{"packageId": id}); err != nil {
			return nil, fmt.Errorf("%s: %w", s.name, err)
		}
	}
	return out, play("uninstalled")
}

func main() {
	a := flag.String("a", "", "kernel binary A")
	b := flag.String("b", "", "kernel binary B")
	port := flag.Int("port", 19861, "proxy port")
	mockPort := flag.Int("mock-port", 18861, "fake upstream port")
	only := flag.String("only", "", "run the scenarios whose name contains this")
	dump := flag.String("dump", "", "write side A's capture to this file")
	flag.Parse()
	u := &upstream{}
	lis, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *mockPort))
	check(err)
	go http.Serve(lis, u)
	left, err := run(*a, *port, *mockPort, u, *only)
	check(err)
	right, err := run(*b, *port+1, *mockPort, u, *only)
	check(err)
	if *dump != "" {
		j, _ := json.MarshalIndent(left, "", " ")
		check(os.WriteFile(*dump, j, 0o644))
	}
	diff := 0
	for key, want := range left {
		if right[key] != want {
			diff++
			fmt.Printf("DIFF %s\n A: %.400s\n B: %.400s\n", key, want, right[key])
		}
	}
	fmt.Printf("compared %d, different %d\n", len(left), diff)
	if diff > 0 || len(left) != len(right) {
		os.Exit(1)
	}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
}
