// rpccase replays command samples (testdata/rpc-cases/<command>/<name>.json) against a kernel's
// /api/rpc over HTTP, so the same files verify the Rust and the Go implementation.
//
// Case file: {"command": "...", "args": {...}, "expect": {"status": 200, "body": ...}, "mask": ["$.a[*].created_at"]}
// mask paths ($ root, .key, [*] every array element) are replaced by a placeholder on both sides
// before comparing; use them for timestamps and generated ids.
//
// Allowed differences of the Go kernel (ADR 0018) are written in the case and applied only with
// -impl go: "go_diff": [{"path": "$.a[0].b", "value": true}, {"path": "$.ids", "insert": 2, "value": "x"}]
// with the reason in "go_why". A patch sets the value at path, or inserts it into the array at path;
// numeric indexes only, no [*].
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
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
	GoDiff  []Patch  `json:"go_diff,omitempty"`
	GoWhy   string   `json:"go_why,omitempty"`
}

type Patch struct {
	Path   string `json:"path"`
	Insert *int   `json:"insert,omitempty"`
	Value  any    `json:"value"`
}

var pathStep = regexp.MustCompile(`\.([^.\[\]]+)|\[(\d+)\]`)

// forGo returns c with its go_diff applied to a copy of the expected body.
func forGo(c Case) (Case, error) {
	if len(c.GoDiff) == 0 {
		return c, nil
	}
	body := harness.Clone(c.Expect.Body)
	for _, p := range c.GoDiff {
		var err error
		if body, err = patch(body, pathStep.FindAllStringSubmatch(p.Path, -1), p); err != nil {
			return c, fmt.Errorf("go_diff %s: %w", p.Path, err)
		}
	}
	c.Expect = &Expect{Status: c.Expect.Status, Body: body}
	return c, nil
}

func patch(v any, steps [][]string, p Patch) (any, error) {
	if len(steps) == 0 {
		if p.Insert == nil {
			return p.Value, nil
		}
		a, ok := v.([]any)
		if !ok || *p.Insert < 0 || *p.Insert > len(a) {
			return nil, fmt.Errorf("cannot insert at %d", *p.Insert)
		}
		return slices.Insert(a, *p.Insert, p.Value), nil
	}
	var err error
	if key := steps[0][1]; key != "" {
		m, ok := v.(map[string]any)
		if _, found := m[key]; !ok || !found {
			return nil, fmt.Errorf("no key %s", key)
		}
		m[key], err = patch(m[key], steps[1:], p)
		return m, err
	}
	a, ok := v.([]any)
	i, _ := strconv.Atoi(steps[0][2])
	if !ok || i >= len(a) {
		return nil, fmt.Errorf("no element %d", i)
	}
	a[i], err = patch(a[i], steps[1:], p)
	return a, err
}

// impl is the -impl flag.
var impl string

func main() {
	dir := flag.String("cases", "", "testdata/rpc-cases")
	base := flag.String("base", "", "kernel base URL (use instead of -bin)")
	bin := flag.String("bin", "", "kernel binary to start in an isolated HOME, seed and test")
	mock := flag.String("mock", "", "scripts/perf/mock_upstream.mjs (needed with -bin)")
	port := flag.Int("port", 19971, "kernel port with -bin")
	mockPort := flag.Int("mock-port", 18971, "fake upstream port with -bin")
	record := flag.Bool("record", false, "fill expect (and time-like mask paths) from the target instead of comparing")
	only := flag.String("only", "", "only this command")
	flag.StringVar(&impl, "impl", "rust", "kernel under test: rust, or go (applies go_diff)")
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
		if impl == "go" {
			if c, err = forGo(c); err != nil {
				return 0, fmt.Errorf("%s: %w", f, err)
			}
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
