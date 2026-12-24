// logdiff compares the log, statistics and request record commands of two kernels on the same data:
// the first (frozen Rust) seeds it and serves real proxy requests, then each answers the same calls
// on its own copy of HOME. With -cases it also runs rpccase against each on an empty HOME.
//
//	go run ./tools/parity/blackbox/logdiff -rust BIN -go BIN -mock scripts/perf/mock_upstream.mjs -calls calls.json
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

type call struct {
	Command string   `json:"command"`
	Args    any      `json:"args"`
	Mask    []string `json:"mask"`
}

func main() {
	rust := flag.String("rust", "", "frozen Rust kernel")
	gobin := flag.String("go", "", "Go kernel")
	mock := flag.String("mock", "", "scripts/perf/mock_upstream.mjs")
	calls := flag.String("calls", "", "JSON array of {command, args, mask}")
	cases := flag.String("cases", "", "rpccase case directory to run against each kernel on an empty HOME")
	rpccase := flag.String("rpccase", "", "built rpccase binary")
	record := flag.Bool("record", false, "record the case expectations from the Rust kernel first")
	port := flag.Int("port", 19980, "kernel port")
	mockPort := flag.Int("mock-port", 18980, "fake upstream port")
	flag.Parse()
	code, err := run(*rust, *gobin, *mock, *calls, *cases, *rpccase, *record, *port, *mockPort)
	if err != nil {
		fmt.Fprintln(os.Stderr, "logdiff:", err)
		os.Exit(2)
	}
	os.Exit(code)
}

func run(rust, gobin, mock, callsFile, cases, rpccase string, record bool, port, mockPort int) (int, error) {
	root, err := os.MkdirTemp("/tmp", "aidog-logdiff-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(root)
	failed := 0
	if cases != "" {
		for _, k := range []struct {
			name, bin string
			record    bool
		}{{"rust-record", rust, true}, {"rust", rust, false}, {"go", gobin, false}} {
			if k.record && !record {
				continue
			}
			kernel, err := harness.StartKernel(k.bin, filepath.Join(root, "case-"+k.name), port)
			if err != nil {
				return 0, err
			}
			args := []string{"-cases", cases, "-base", kernel.Base()}
			if k.record {
				args = append(args, "-record")
			}
			out, err := exec.Command(rpccase, args...).CombinedOutput()
			fmt.Printf("== rpccase %s\n%s", k.name, out)
			if err != nil {
				failed++
			}
			if err := kernel.Stop(); err != nil {
				return 0, err
			}
		}
	}
	if callsFile == "" {
		return min(failed, 1), nil
	}
	raw, err := os.ReadFile(callsFile)
	if err != nil {
		return 0, err
	}
	var list []call
	if err := json.Unmarshal(raw, &list); err != nil {
		return 0, err
	}
	seed := filepath.Join(root, "seed")
	if err := prepare(rust, seed, mock, port, mockPort); err != nil {
		return 0, err
	}
	answers := [2][]string{}
	values := [2][]any{}
	for i, bin := range []string{rust, gobin} {
		home := filepath.Join(root, fmt.Sprintf("copy-%d", i))
		if out, err := exec.Command("cp", "-R", seed, home).CombinedOutput(); err != nil {
			return 0, fmt.Errorf("copy home: %v %s", err, out)
		}
		kernel, err := harness.StartKernel(bin, home, port)
		if err != nil {
			return 0, err
		}
		time.Sleep(time.Second) // startup repairs
		var ids []string        // of proxy_log, newest first; args may name them "$id0".."$id9"
		var probe string
		for _, c := range list {
			encoded, err := json.Marshal(c.Args)
			if err != nil {
				return 0, err
			}
			text := string(encoded)
			for n, id := range ids {
				text = strings.ReplaceAll(text, fmt.Sprintf("$id%d", n), id)
			}
			text = strings.ReplaceAll(text, "$probe", probe)
			status, body, err := harness.RPC(kernel.Base(), c.Command, json.RawMessage(text))
			if err != nil {
				_ = kernel.Stop()
				return 0, err
			}
			var v any
			if json.Unmarshal(body, &v) != nil {
				v = string(body)
			}
			if rows, ok := v.([]any); ok && (c.Command == "proxy_log_list" || c.Command == "request_log_list") {
				for _, row := range rows {
					id, _ := row.(map[string]any)["id"].(string)
					if c.Command == "request_log_list" {
						probe = id
					} else if len(ids) < 10 {
						ids = append(ids, id)
					}
				}
			}
			for _, m := range c.Mask {
				v = harness.MaskPath(v, harness.ParsePath(m))
			}
			short := string(body)
			if len(short) > 160 {
				short = short[:160]
			}
			answers[i] = append(answers[i], fmt.Sprintf("%d %s", status, short))
			values[i] = append(values[i], []any{float64(status), v})
		}
		if err := kernel.Stop(); err != nil {
			return 0, err
		}
	}
	same, floats, nonEmpty := 0, 0, 0
	for i, c := range list {
		if t := strings.Fields(answers[0][i]); len(t) > 1 && !strings.Contains("[] {} null 0", t[1]) {
			nonEmpty++
		}
		if reflect.DeepEqual(values[0][i], values[1][i]) {
			same++
			continue
		}
		// SQLite 3.43 changed how SUM adds floats; the two builds differ in the last bit.
		if reflect.DeepEqual(rounded(values[0][i]), rounded(values[1][i])) {
			floats++
			continue
		}
		failed++
		var diffs []string
		harness.Diff("$", values[0][i], values[1][i], &diffs)
		args, _ := json.Marshal(c.Args)
		fmt.Printf("DIFF %s %s\n  %s\n  rust %s\n  go   %s\n", c.Command, args, strings.Join(diffs, "\n  "), answers[0][i], answers[1][i])
	}
	fmt.Printf("logdiff: %d same, %d same but for the last float bits, %d differ, %d calls with data\n", same, floats, len(list)-same-floats, nonEmpty)
	return min(failed, 1), nil
}

// rounded cuts every number to 12 significant digits.
func rounded(v any) any {
	switch x := v.(type) {
	case float64:
		return fmt.Sprintf("%.12g", x)
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = rounded(x[i])
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for k := range x {
			out[k] = rounded(x[k])
			// Rust orders dimensions with equal totals by hash iteration.
			if list, ok := out[k].([]any); ok && (k == "series" || k == "dimension_data") {
				slices.SortFunc(list, func(a, b any) int {
					name := func(v any) string { s, _ := v.(map[string]any)["name"].(string); return s }
					return strings.Compare(name(a), name(b))
				})
			}
		}
		return out
	}
	return v
}

// prepare seeds HOME through the Rust kernel and sends proxy traffic of each outcome.
func prepare(bin, home, mock string, port, mockPort int) error {
	m, err := harness.StartMock(mock, mockPort, home)
	if err != nil {
		return err
	}
	defer m.Stop()
	k, err := harness.StartKernel(bin, home, port)
	if err != nil {
		return err
	}
	defer k.Stop()
	if err := harness.Seed(k.Base(), mockPort); err != nil {
		return err
	}
	big := strings.Repeat("lorem ipsum dolor sit amet ", 400)
	for _, r := range []struct {
		group, model, session, agent, content string
		stream                                bool
	}{
		{harness.GroupConv, "claude-fx", "s-1", "claude-cli/2.0.0 (external, cli)", "hello world", false},
		{harness.GroupConv, "claude-fx", "s-1", "claude-cli/2.0.0 (external, cli)", big, true},
		{harness.GroupPass, "claude-sonnet-4", "s-2", "codex_cli_rs/1.0", "short", false},
		{harness.GroupMulti, "claude-opus-4", "", "curl/8", "no session", false},
		{"no-such-group", "x", "", "curl/8", "rejected", false},
	} {
		headers := map[string]string{"x-api-key": r.group, "user-agent": r.agent}
		if r.session != "" {
			headers["x-claude-code-session-id"] = r.session
		}
		if _, err := harness.Send(k.Base(), harness.Request{Method: http.MethodPost, Path: "/proxy/v1/messages", Headers: headers,
			Body: map[string]any{"model": r.model, "max_tokens": 64, "stream": r.stream, "messages": []any{map[string]any{"role": "user", "content": r.content}}}}); err != nil {
			return err
		}
	}
	if _, err := harness.Send(k.Base(), harness.Request{Method: http.MethodGet, Path: "/api/hello"}); err != nil {
		return err
	}
	time.Sleep(2 * time.Second) // the log queue
	return nil
}
