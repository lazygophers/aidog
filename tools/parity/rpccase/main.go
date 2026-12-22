// rpccase replays command samples (testdata/rpc-cases/<command>/<name>.json) against a kernel's
// /api/rpc over HTTP, so the same files verify the Rust and the Go implementation.
//
// Case file: {"command": "...", "args": {...}, "expect": {"status": 200, "body": ...}, "mask": ["$.a[*].created_at"]}
// mask paths ($ root, .key, [*] every array element) are replaced by a placeholder on both sides
// before comparing; use them for timestamps and generated ids.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"

	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

type Expect struct {
	Status int `json:"status"`
	Body   any `json:"body"`
}

type Case struct {
	Command string   `json:"command"`
	Args    any      `json:"args"`
	Expect  *Expect  `json:"expect,omitempty"`
	Mask    []string `json:"mask,omitempty"`
}

func main() {
	dir := flag.String("cases", "", "testdata/rpc-cases")
	base := flag.String("base", "", "kernel base URL (use instead of -bin)")
	bin := flag.String("bin", "", "kernel binary to start in an isolated HOME, seed and test")
	mock := flag.String("mock", "", "scripts/perf/mock_upstream.mjs (needed with -bin)")
	port := flag.Int("port", 19971, "kernel port with -bin")
	mockPort := flag.Int("mock-port", 18971, "fake upstream port with -bin")
	record := flag.Bool("record", false, "fill expect (and time-like mask paths) from the target instead of comparing")
	only := flag.String("only", "", "only this command")
	flag.Parse()
	code, err := run(*dir, *base, *bin, *mock, *port, *mockPort, *record, *only)
	if err != nil {
		fmt.Fprintln(os.Stderr, "rpccase:", err)
		os.Exit(2)
	}
	os.Exit(code)
}

func run(dir, base, bin, mock string, port, mockPort int, record bool, only string) (int, error) {
	if dir == "" {
		return 0, fmt.Errorf("-cases is required")
	}
	if bin != "" {
		home := fmt.Sprintf("/tmp/aidog-rpccase-%d", time.Now().UnixNano())
		defer os.RemoveAll(home)
		m, err := harness.StartMock(mock, mockPort, home)
		if err != nil {
			return 0, err
		}
		defer m.Stop()
		k, err := harness.StartKernel(bin, home, port)
		if err != nil {
			return 0, err
		}
		defer k.Stop()
		if err := harness.Seed(k.Base(), mockPort); err != nil {
			return 0, err
		}
		base = k.Base()
	}
	if base == "" {
		return 0, fmt.Errorf("need -base or -bin")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*", "*.json"))
	sort.Strings(files)
	pass, fail := 0, 0
	for _, f := range files {
		var c Case
		b, err := os.ReadFile(f)
		if err != nil {
			return 0, err
		}
		if err := json.Unmarshal(b, &c); err != nil {
			return 0, fmt.Errorf("%s: %w", f, err)
		}
		if only != "" && c.Command != only {
			continue
		}
		st, body, err := harness.RPC(base, c.Command, c.Args)
		if err != nil {
			return 0, fmt.Errorf("%s: %w", f, err)
		}
		var got any
		_ = json.Unmarshal(body, &got)
		if got == nil && len(body) > 0 {
			got = string(body)
		}
		if record {
			c.Expect = &Expect{Status: st, Body: got}
			c.Mask = timeMasks(got)
			out, _ := json.MarshalIndent(c, "", "  ")
			if err := os.WriteFile(f, append(out, '\n'), 0o644); err != nil {
				return 0, err
			}
			fmt.Printf("recorded %s status=%d\n", rel(dir, f), st)
			pass++
			continue
		}
		if c.Expect == nil {
			return 0, fmt.Errorf("%s has no expect (run with -record)", f)
		}
		diffs := compare(c, st, got)
		if len(diffs) == 0 {
			pass++
			continue
		}
		fail++
		fmt.Printf("FAIL %s\n", rel(dir, f))
		for _, d := range diffs {
			fmt.Println("   ", d)
		}
	}
	fmt.Printf("rpccase: %d passed, %d failed\n", pass, fail)
	if fail > 0 {
		return 1, nil
	}
	return 0, nil
}

func rel(dir, f string) string { r, _ := filepath.Rel(dir, f); return r }

var timeKey = regexp.MustCompile(`(_at|At|_ms|Ms|_time|Time|timestamp)$`)

// timeMasks lists mask paths for time-like keys found in v.
func timeMasks(v any) []string {
	set := map[string]bool{}
	var walk func(v any, p string)
	walk = func(v any, p string) {
		switch x := v.(type) {
		case map[string]any:
			for k, c := range x {
				if timeKey.MatchString(k) {
					switch c.(type) {
					case float64, string:
						set[p+"."+k] = true
					}
				}
				walk(c, p+"."+k)
			}
		case []any:
			for _, c := range x {
				walk(c, p+"[*]")
			}
		}
	}
	walk(v, "$")
	var out []string
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func compare(c Case, status int, got any) []string {
	var diffs []string
	if status != c.Expect.Status {
		diffs = append(diffs, fmt.Sprintf("status: want %d got %d", c.Expect.Status, status))
	}
	want := harness.Clone(c.Expect.Body)
	got = harness.Clone(got)
	for _, m := range c.Mask {
		segs := harness.ParsePath(m)
		want = harness.MaskPath(want, segs)
		got = harness.MaskPath(got, segs)
	}
	harness.Diff("$", want, got, &diffs)
	return diffs
}

