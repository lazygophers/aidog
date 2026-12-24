// devin compares two kernels (A, B) on the devin session platform against one scripted fake
// Devin API: HTTP answers, the calls the fake received and the proxy_log rows.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

// script is one platform's fake: the session answers repeat their last entry.
type script struct {
	create, send, messages reply
	states                 []reply
}

type reply struct {
	status int
	body   string
}

type fake struct {
	mu      sync.Mutex
	scripts map[string]script
	polls   map[string]int
	calls   []string
}

// A zero reply in a script means the default answer.
var unset reply

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 2)
	name, path := parts[0], ""
	if len(parts) > 1 {
		path = parts[1]
	}
	var headers []string
	for k, v := range r.Header {
		if k != "Content-Length" {
			headers = append(headers, k+"="+strings.Join(v, ","))
		}
	}
	sort.Strings(headers)
	f.calls = append(f.calls, fmt.Sprintf("%s %s %q %v", r.Method, r.URL.Path, body, headers))
	s := f.scripts[name]
	out := reply{404, "no script"}
	switch {
	case r.Method == "POST" && path == "sessions":
		out = s.create
		if out == unset {
			out = reply{200, `{"session_id":"devin-` + name + `"}`}
		}
	case r.Method == "POST":
		out = s.send
		if out == unset {
			out = reply{200, "{}"}
		}
	case strings.HasSuffix(path, "/messages"):
		out = s.messages
		if out == unset {
			out = reply{200, `[{"source":"devin","message":"old"},{"source":"devin","message":"done <é> \"q\"\nline"},{"source":"user","message":"u"}]`}
		}
	default:
		if n := len(s.states); n > 0 {
			i := f.polls[name]
			f.polls[name]++
			out = s.states[min(i, n-1)]
		}
	}
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(out.status)
	_, _ = io.WriteString(w, out.body)
}

func (f *fake) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.calls
	f.calls = nil
	return c
}

func (f *fake) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.polls, f.calls = map[string]int{}, nil
}

func state(body string) reply { return reply{200, body} }

var (
	exit    = state(`{"status":"exit","acus_consumed":1.25}`)
	running = state(`{"status":"running","acus_consumed":0.4}`)
)

type platform struct {
	name, extra, key string
	s                script
}

func platforms() []platform {
	p := func(name string, s script) platform {
		return platform{name, `{"devin":{"org_id":"org_1"}}`, "cog-fake", s}
	}
	st := func(r ...reply) script { return script{states: r} }
	out := []platform{
		p("exit", st(exit)),
		p("poll", st(running, exit)),
		p("error", st(state(`{"status":"error","acus_consumed":3}`))),
		p("credits", st(state(`{"status":"suspended","status_detail":"OUT_OF_CREDITS","acus_consumed":4}`))),
		p("idle", st(state(`{"status":"suspended","status_detail":"inactivity"}`))),
		p("odd", st(state(`{"status":"suspended","status_detail":"other <x>"}`))),
		p("nodetail", st(state(`{"status":"suspended"}`))),
		p("createfail", script{create: reply{401, `{"detail":"bad key"}`}}),
		p("createjunk", script{create: reply{200, "not json"}}),
		p("createnoid", script{create: reply{200, `{"z":1,"a":[ 2, "x" ]}`}}),
		p("pollfail", st(reply{500, "db gone"})),
		p("polljunk", st(state("garbage"))),
		p("msgfail", script{states: []reply{exit}, messages: reply{503, "later"}}),
		p("msgjunk", script{states: []reply{exit}, messages: reply{200, "{"}}),
		p("msgempty", script{states: []reply{exit}, messages: reply{200, "[]"}}),
		p("reuse", st(exit, running, exit)),
		p("renew", st(exit, exit, exit)),
		p("sendfail", script{states: []reply{exit, running}, send: reply{409, "busy"}}),
		p("timeout", st(running)),
		p("refused", script{}),
		p("timeoutstream", st(running)),
		{"noorg", `{}`, "cog-fake", script{}},
		{"toporg", `{"org_id":" org_2 "}`, "cog-fake", st(exit)},
		{"badblock", `{"org_id":"o","devin":{"dev_timeout":-1}}`, "cog-fake", script{}},
		{"nokey", `{"org_id":"o"}`, "  ", script{}},
	}
	for i := range out {
		if strings.HasPrefix(out[i].name, "timeout") {
			out[i].extra = `{"devin":{"org_id":"org_1","dev_timeout":1}}`
		}
	}
	return out
}

type step struct {
	group, path, session string
	body                 map[string]any
}

func steps() []step {
	msg := func(role string, content any) any { return map[string]any{"role": role, "content": content} }
	chat := func(stream bool) map[string]any {
		return map[string]any{"model": "devin-fast", "stream": stream, "max_tokens": 5,
			"messages": []any{msg("user", "hi <&> é"), msg("assistant", "yes"), msg("user", "again")}}
	}
	const completions, anthropic, responses, legacy = "/v1/chat/completions", "/v1/messages", "/v1/responses", "/v1/completions"
	var out []step
	add := func(group, path, session string, body map[string]any) {
		out = append(out, step{group, path, session, body})
	}
	for _, stream := range []bool{false, true} {
		for _, g := range []string{"exit", "error", "credits", "msgempty"} {
			add(g, completions, "", chat(stream))
			add(g, anthropic, "", chat(stream))
			add(g, responses, "", map[string]any{"model": "devin-ultra", "stream": stream, "input": "hello"})
			add(g, legacy, "", map[string]any{"model": "devin-lite", "stream": stream, "prompt": "hello"})
			if stream { // Gemini streaming by path is an intended difference: frozen Rust answers JSON
				continue
			}
			add(g, "/v1beta/models/devin-fusion:generateContent", "", map[string]any{"contents": []any{map[string]any{"role": "user", "parts": []any{map[string]any{"text": "hello"}}}}})
		}
	}
	// system blocks, non text blocks, tools and tool results
	add("exit", anthropic, "", map[string]any{"model": "devin", "max_tokens": 5,
		"system": []any{map[string]any{"type": "text", "text": "a"}, map[string]any{"type": "text", "text": "b  "}},
		"tools":  []any{map[string]any{"name": "t", "input_schema": map[string]any{"type": "object"}}},
		"messages": []any{msg("user", []any{map[string]any{"type": "text", "text": "first"},
			map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/png", "data": "AA=="}},
			map[string]any{"type": "text", "text": "second\n\n"}}),
			msg("assistant", []any{map[string]any{"type": "tool_use", "id": "t1", "name": "t", "input": map[string]any{}}}),
			msg("user", []any{map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": "r"}})}})
	add("exit", completions, "", map[string]any{"model": "devin", "messages": []any{msg("system", "sys"), msg("user", "u"),
		map[string]any{"role": "tool", "tool_call_id": "c", "content": "result"}, msg("user", "  ")}})
	add("exit", completions, "", map[string]any{"model": "devin", "messages": []any{}})
	for _, g := range []string{"poll", "idle", "odd", "nodetail", "createfail", "createjunk", "createnoid", "pollfail", "polljunk",
		"msgfail", "msgjunk", "refused", "noorg", "toporg", "badblock", "nokey", "timeout"} {
		add(g, completions, "", chat(false))
	}
	add("createfail", completions, "keep-me", chat(true))
	add("timeoutstream", anthropic, "", chat(true))
	add("reuse", completions, "client-1", chat(false))
	add("reuse", completions, "client-1", chat(false))
	add("renew", completions, "client-2", chat(false))
	add("renew", completions, "client-2", chat(false))
	add("sendfail", completions, "client-3", chat(false))
	add("sendfail", completions, "client-3", chat(false))
	return out
}

func seed(base, up string) error {
	call := func(cmd string, args any) (map[string]any, error) {
		v, err := harness.MustRPC(base, cmd, args)
		m, _ := v.(map[string]any)
		return m, err
	}
	if _, err := call("proxy_log_settings_set", map[string]any{"settings": map[string]any{"enabled": true, "log_user_request": true, "log_upstream_request": true}}); err != nil {
		return err
	}
	for _, p := range platforms() {
		url := up + "/" + p.name
		if p.name == "refused" { // nothing listens there
			url = "http://127.0.0.1:18812/refused"
		}
		created, err := call("platform_create", map[string]any{"input": map[string]any{
			"name": "d-" + p.name, "platform_type": "devin", "base_url": url + "/", "api_key": p.key, "extra": p.extra,
			"models":    map[string]any{"default": "devin"},
			"endpoints": []any{}, "auto_group": false, "quota_source": "manual"}})
		if err != nil {
			return err
		}
		g, err := call("group_create", map[string]any{"input": map[string]any{
			"name": "g-" + p.name, "group_key": "g-" + p.name, "routing_mode": "failover", "source_protocol": "anthropic", "model_mappings": []any{}}})
		if err != nil {
			return err
		}
		if _, err := call("group_set_platforms", map[string]any{"input": map[string]any{"group_id": g["id"],
			"platforms": []any{map[string]any{"platform_id": created["id"], "priority": 1, "weight": 1}}}}); err != nil {
			return err
		}
	}
	return nil
}

var volatile = regexp.MustCompile(`^(id|ts|trace_id|created|created_at|updated_at|duration_ms|eval_ms|.*_at|.*_ms|.*At)$`)

// stable makes ids, ports and timings comparable.
var replacers = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`(resp|msg|fc|rs)_[0-9a-f]{16,}`), "${1}_X"},
	{regexp.MustCompile(`(created|created_at)(\\*"):\d+`), "${1}${2}:0"},
	{regexp.MustCompile(`127\.0\.0\.1:1981\d`), "127.0.0.1:PORT"},
}

func stable(s string) string {
	for _, r := range replacers {
		s = r.re.ReplaceAllString(s, r.with)
	}
	return s
}

// frames re-marshals the data lines of a stream: the Go converters write sorted keys (allowed, JSON
// equal), everything else is compared byte for byte.
func frames(b []byte) []byte {
	lines := strings.Split(string(b), "\n")
	for i, l := range lines {
		data, found := strings.CutPrefix(l, "data: ")
		var v any
		if found && json.Unmarshal([]byte(data), &v) == nil {
			c, _ := json.Marshal(v)
			lines[i] = "data: " + string(c)
		}
	}
	return []byte(strings.Join(lines, "\n"))
}

// rows returns the proxy_log rows oldest first, volatile keys masked.
func rows(base string, want int) ([]string, error) {
	var list []any
	for range 40 {
		v, err := harness.MustRPC(base, "proxy_log_list", map[string]any{"limit": 500, "offset": 0})
		if err != nil {
			return nil, err
		}
		if list, _ = v.([]any); len(list) >= want {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	time.Sleep(time.Second)
	var out []string
	for i := len(list) - 1; i >= 0; i-- {
		m, _ := list[i].(map[string]any)
		v, err := harness.MustRPC(base, "proxy_log_get", map[string]any{"id": m["id"]})
		if err != nil {
			return nil, err
		}
		// Header order is the client library's: Go logs them sorted.
		if row, isRow := v.(map[string]any); isRow {
			for key, val := range row {
				var h map[string]any
				if s, isText := val.(string); isText && strings.HasSuffix(key, "_headers") && json.Unmarshal([]byte(s), &h) == nil {
					c, _ := json.Marshal(h)
					row[key] = string(c)
				}
			}
		}
		b, _ := json.Marshal(harness.MaskKeys(v, volatile))
		out = append(out, stable(string(b)))
	}
	sort.Strings(out) // rows written in the same millisecond list in either order
	return out, nil
}

type result struct {
	answers, calls, rows []string
}

func run(bin string, port int, f *fake, up string) (result, error) {
	var res result
	home := fmt.Sprintf("/tmp/aidog-bbox-devin-%d", time.Now().UnixNano())
	k, err := harness.StartKernel(bin, home, port)
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(home)
	defer k.Stop()
	if err := seed(k.Base(), up); err != nil {
		return res, fmt.Errorf("seed: %w", err)
	}
	f.reset()
	for _, s := range steps() {
		headers := map[string]string{"authorization": "Bearer g-" + s.group, "user-agent": "curl/8.0"}
		if s.session != "" {
			headers["x-devin-session-id"] = s.session
		}
		r, err := harness.Send(k.Base(), harness.Request{Method: "POST", Path: s.path, Headers: headers, Body: s.body})
		if err != nil {
			return res, fmt.Errorf("%s: %w", s.group, err)
		}
		name := fmt.Sprintf("%s %s stream=%v", s.group, s.path, s.body["stream"])
		if strings.Contains(r.Headers.Get("content-type"), "event-stream") {
			r.Body = frames(r.Body)
		}
		res.answers = append(res.answers, stable(fmt.Sprintf("%s: %d type=%q cache=%q session=%q %q", name, r.Status,
			r.Headers.Get("content-type"), r.Headers.Get("cache-control"), r.Headers.Get("x-devin-session-id"), r.Body)))
		// The port differs between nothing here: both kernels talk to the same fake, one at a time.
		res.calls = append(res.calls, name+": "+strings.Join(f.take(), " | "))
	}
	res.rows, err = rows(k.Base(), len(steps()))
	return res, err
}

func main() {
	a := flag.String("a", "", "kernel binary A")
	b := flag.String("b", "", "kernel binary B")
	portA := flag.Int("port-a", 19811, "")
	portB := flag.Int("port-b", 19812, "")
	mockPort := flag.Int("mock-port", 18811, "")
	flag.Parse()
	f := &fake{scripts: map[string]script{}}
	for _, p := range platforms() {
		f.scripts[p.name] = p.s
	}
	addr := fmt.Sprintf("127.0.0.1:%d", *mockPort)
	srv := &http.Server{Addr: addr, Handler: f}
	go func() {
		if err := srv.ListenAndServe(); err != http.ErrServerClosed {
			fmt.Fprintln(os.Stderr, "fake:", err)
			os.Exit(2)
		}
	}()
	defer srv.Close()
	var out [2]result
	for i, side := range []struct {
		bin  string
		port int
	}{{*a, *portA}, {*b, *portB}} {
		var err error
		if out[i], err = run(side.bin, side.port, f, "http://"+addr); err != nil {
			fmt.Fprintln(os.Stderr, "blackbox-devin:", err)
			os.Exit(2)
		}
	}
	diffs := 0
	for _, part := range []struct {
		name string
		a, b []string
	}{{"answer", out[0].answers, out[1].answers}, {"upstream", out[0].calls, out[1].calls}, {"proxy_log", out[0].rows, out[1].rows}} {
		if len(part.a) != len(part.b) || len(part.a) == 0 {
			diffs++
			fmt.Printf("%s: count A=%d B=%d\n", part.name, len(part.a), len(part.b))
		}
		for i := 0; i < len(part.a) && i < len(part.b); i++ {
			if part.a[i] != part.b[i] {
				diffs++
				fmt.Printf("%s %d:\n  A=%s\n  B=%s\n", part.name, i, part.a[i], part.b[i])
			}
		}
		fmt.Printf("%s: %d compared\n", part.name, len(part.a))
	}
	if diffs > 0 {
		fmt.Printf("blackbox-devin: %d difference(s)\n", diffs)
		os.Exit(1)
	}
	fmt.Println("blackbox-devin: zero differences")
}
