// blackbox runs two kernel binaries (A, B) in isolated HOMEs on different ports against one
// fake upstream, seeds both identically, plays the same requests and compares HTTP answers,
// proxy_log rows (via proxy_log_get) and the external config files written under HOME.
// Allowed differences come from a config file (testdata/blackbox/allowed-diff.json).
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

type Allowed struct {
	HTTP struct {
		CompareHeaders []string `json:"compare_headers"`
		BodyIgnoreKey  []string `json:"body_ignore_key_re"`
		SSEIgnoreKey   []string `json:"sse_ignore_key_re"`
	} `json:"http"`
	ProxyLog struct {
		IgnoreKey []string `json:"ignore_key_re"`
	} `json:"proxy_log"`
	Files struct {
		IgnorePaths   []string `json:"ignore_paths"`
		JSONIgnoreKey []string `json:"json_ignore_key_re"`
	} `json:"files"`
}

func main() {
	a := flag.String("a", "", "kernel binary A")
	b := flag.String("b", "", "kernel binary B")
	mock := flag.String("mock", "", "scripts/perf/mock_upstream.mjs")
	reqDir := flag.String("requests", "", "testdata/blackbox/requests")
	allowed := flag.String("allowed", "", "testdata/blackbox/allowed-diff.json")
	portA := flag.Int("port-a", 19981, "")
	portB := flag.Int("port-b", 19982, "")
	mockPort := flag.Int("mock-port", 18981, "")
	forward := flag.Bool("forward", false, "same-protocol forwarding comparison (uses -a -b -port-a -mock-port)")
	routing := flag.Bool("routing", false, "-forward with the routing and scheduling scenarios")
	convertMode := flag.Bool("convert", false, "protocol conversion and count_tokens comparison (uses -a -b -port-a -mock-port)")
	billing := flag.Bool("billing", false, "price, est_cost and estimate comparison (uses -a -b -port-a -mock-port)")
	middlewareMode := flag.Bool("middleware", false, "rules, redaction and platform adapter comparison (uses -a -b -port-a -mock-port)")
	endpointsMode := flag.Bool("endpoints", false, "non-chat endpoints, local endpoints and outbound proxy comparison (uses -a -b -port-a -mock-port)")
	subMode := flag.Bool("subendpoints", false, "gateway sub-endpoint comparison (uses -a -b -port-a -mock-port)")
	mgmtMode := flag.Bool("mgmt", false, "management interface comparison (uses -a -b -port-a -port-b)")
	dump := flag.String("dump", "", "-forward: write everything captured to this file")
	logUser := flag.Bool("log-user", true, "-forward: log_user_request")
	logUp := flag.Bool("log-upstream", true, "-forward: log_upstream_request")
	flag.Parse()
	var n int
	var err error
	if *mgmtMode {
		n, err = runMgmt(*a, *b, *portA, *portB, *dump)
	} else if *endpointsMode {
		var px *socks
		var web *webFake
		if px, err = startSocks(); err == nil {
			web, err = startWebFake()
		}
		if err == nil {
			reqs, before := web.cases()
			n, err = runForward(*a, *b, *portA, *mockPort, *dump, *logUser, *logUp, append(endpointsRequests(), reqs...), endpointsSeed,
				&capture{reply: endpointsReply, prepare: endpointsData(px.addr), queries: endpointsQueries,
					before:       func(name, base, home string) error { return writeSettings(base, home, before[name]) },
					restartAfter: func(name string) bool { return len(before[name]) > 0 },
					extra:        func() []string { return append(px.take(), web.take()...) }})
		}
	} else if *subMode {
		n, err = runForward(*a, *b, *portA, *mockPort, *dump, *logUser, *logUp, subendpointsRequests(), subendpointsSeed,
			&capture{reply: subendpointsReply, prepare: subendpointsData(*mockPort)})
	} else if *middlewareMode {
		n, err = runForward(*a, *b, *portA, *mockPort, *dump, *logUser, *logUp, middlewareRequests(), middlewareSeed,
			&capture{reply: middlewareReply, prepare: middlewareData, queries: middlewareQueries})
	} else if *billing {
		n, err = runForward(*a, *b, *portA, *mockPort, *dump, *logUser, *logUp, billingRequests(), billingSeed,
			&capture{reply: billingReply, prepare: billingPrices, queries: estimateQueries})
	} else if *convertMode {
		n, err = runForward(*a, *b, *portA, *mockPort, *dump, *logUser, *logUp, convertRequests(), convertSeed, &capture{reply: fakeConvert})
	} else if *forward {
		reqs, seed := forwardRequests(), forwardSeed
		if *routing {
			reqs, seed = routingRequests(), routingSeed
		}
		n, err = runForward(*a, *b, *portA, *mockPort, *dump, *logUser, *logUp, reqs, seed, &capture{})
	} else {
		n, err = run(*a, *b, *mock, *reqDir, *allowed, *portA, *portB, *mockPort)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "blackbox:", err)
		os.Exit(2)
	}
	if n > 0 {
		fmt.Printf("blackbox: %d difference(s)\n", n)
		os.Exit(1)
	}
	fmt.Println("blackbox: zero differences")
}

func res(ss []string) ([]*regexp.Regexp, error) {
	var out []*regexp.Regexp
	for _, s := range ss {
		r, err := regexp.Compile(s)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func maskAll(v any, rs []*regexp.Regexp) any {
	for _, r := range rs {
		v = harness.MaskKeys(v, r)
	}
	return v
}

type side struct {
	k    *harness.Kernel
	name string
}

func run(binA, binB, mock, reqDir, allowedPath string, portA, portB, mockPort int) (int, error) {
	raw, err := os.ReadFile(allowedPath)
	if err != nil {
		return 0, err
	}
	var al Allowed
	if err := json.Unmarshal(raw, &al); err != nil {
		return 0, err
	}
	bodyRe, err := res(al.HTTP.BodyIgnoreKey)
	if err != nil {
		return 0, err
	}
	sseRe, _ := res(al.HTTP.SSEIgnoreKey)
	logRe, err := res(al.ProxyLog.IgnoreKey)
	if err != nil {
		return 0, err
	}
	fileKeyRe, err := res(al.Files.JSONIgnoreKey)
	if err != nil {
		return 0, err
	}
	reqs, err := harness.LoadRequests(reqDir)
	if err != nil {
		return 0, err
	}
	stamp := time.Now().UnixNano()
	homeA := fmt.Sprintf("/tmp/aidog-bbox-a-%d", stamp)
	homeB := fmt.Sprintf("/tmp/aidog-bbox-b-%d", stamp)
	defer os.RemoveAll(homeA)
	defer os.RemoveAll(homeB)
	m, err := harness.StartMock(mock, mockPort, homeA)
	if err != nil {
		return 0, err
	}
	defer m.Stop()
	var sides []side
	for _, s := range []struct {
		bin, home string
		port      int
		name      string
	}{{binA, homeA, portA, "A"}, {binB, homeB, portB, "B"}} {
		k, err := harness.StartKernel(s.bin, s.home, s.port)
		if err != nil {
			return 0, fmt.Errorf("%s: %w", s.name, err)
		}
		defer k.Stop()
		if err := harness.Seed(k.Base(), mockPort); err != nil {
			return 0, fmt.Errorf("%s seed: %w", s.name, err)
		}
		sides = append(sides, side{k, s.name})
	}
	var diffs []string
	add := func(format string, args ...any) { diffs = append(diffs, fmt.Sprintf(format, args...)) }

	// 1. HTTP
	for _, r := range reqs {
		var out [2]*harness.Response
		for i, s := range sides {
			out[i], err = harness.Send(s.k.Base(), r)
			if err != nil {
				return 0, fmt.Errorf("%s %s: %w", s.name, r.Name, err)
			}
		}
		norm := func(i int, b []byte) []byte { return normText(b, sides[i].k) }
		if out[0].Status != out[1].Status {
			add("http %s: status A=%d B=%d", r.Name, out[0].Status, out[1].Status)
		}
		for _, h := range al.HTTP.CompareHeaders {
			if x, y := out[0].Headers.Get(h), out[1].Headers.Get(h); x != y {
				add("http %s: header %s A=%q B=%q", r.Name, h, x, y)
			}
		}
		ct := out[0].Headers.Get("content-type")
		var da []string
		if strings.Contains(ct, "event-stream") {
			da = cmpSSE(norm(0, out[0].Body), norm(1, out[1].Body), sseRe)
		} else {
			da = cmpBody(norm(0, out[0].Body), norm(1, out[1].Body), bodyRe)
		}
		for _, d := range da {
			add("http %s: %s", r.Name, d)
		}
	}

	// 2. proxy_log rows
	logs := make([][]any, 2)
	for i, s := range sides {
		logs[i], err = fetchLogs(s.k)
		if err != nil {
			return 0, fmt.Errorf("%s logs: %w", s.name, err)
		}
	}
	if len(logs[0]) != len(logs[1]) {
		add("proxy_log: row count A=%d B=%d", len(logs[0]), len(logs[1]))
	}
	if len(logs[0]) == 0 {
		add("proxy_log: no rows recorded (check the harness, nothing to compare)")
	}
	for i, s := range sides {
		for j := range logs[i] {
			logs[i][j] = normJSON(maskAll(harness.Clone(logs[i][j]), logRe), s.k)
		}
		normRows(logs[i])
	}
	for i := 0; i < len(logs[0]) && i < len(logs[1]); i++ {
		var ds []string
		harness.Diff("$", logs[0][i], logs[1][i], &ds)
		for _, d := range ds {
			add("proxy_log row %d: %s", i, d)
		}
	}

	// 3. files under HOME
	fa, err := readTree(sides[0].k, al.Files.IgnorePaths, fileKeyRe)
	if err != nil {
		return 0, err
	}
	fb, err := readTree(sides[1].k, al.Files.IgnorePaths, fileKeyRe)
	if err != nil {
		return 0, err
	}
	var names []string
	seen := map[string]bool{}
	for k := range fa {
		seen[k] = true
	}
	for k := range fb {
		seen[k] = true
	}
	for k := range seen {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, n := range names {
		x, okA := fa[n]
		y, okB := fb[n]
		switch {
		case !okA:
			add("file %s: only in B", n)
		case !okB:
			add("file %s: only in A", n)
		case x != y:
			add("file %s: content differs\n      A: %s\n      B: %s", n, clip(x), clip(y))
		}
	}
	fmt.Printf("compared: %d requests, %d proxy_log rows, %d files\n", len(reqs), len(logs[0]), len(names))
	for _, d := range diffs {
		fmt.Println("DIFF", d)
	}
	return len(diffs), nil
}

func clip(s string) string {
	if len(s) > 300 {
		return s[:300] + "..."
	}
	return s
}

var timingKeys = regexp.MustCompile("^(ts|duration_ms|ttfb_ms|eval_ms|retry_at_s)$")

var randMask = regexp.MustCompile("PII_MASK_[0-9a-f]+") // redaction placeholders carry a random id

func normText(b []byte, k *harness.Kernel) []byte {
	b = randMask.ReplaceAll(b, []byte("PII_MASK_<ID>"))
	b = bytes.ReplaceAll(b, []byte(k.Home), []byte("<HOME>"))
	return bytes.ReplaceAll(b, []byte(fmt.Sprintf("127.0.0.1:%d", k.Port)), []byte("127.0.0.1:<PORT>"))
}

func normJSON(v any, k *harness.Kernel) any {
	b, _ := json.Marshal(v)
	var o any
	_ = json.Unmarshal(normText(b, k), &o)
	return o
}

// The fake upstream (mock_upstream.mjs) sends the wall clock as its date header.
var dateRe = regexp.MustCompile(`"date":"[^"]*"`)

// normRows rewrites proxy_log rows in place. JSON kept inside string columns (headers, bodies,
// SSE data lines) is re-encoded with sorted keys: field order and escaping are allowed
// differences (ADR 0018 item 7). Rows are then put in content order: the requests run back to
// back, so created_at ties and proxy_log_list may return them either way round.
func normRows(rows []any) {
	key := func(v any) string {
		m, _ := v.(map[string]any)
		b, _ := json.Marshal([]any{m["request_url"], m["request_body"], m["status_code"], m["request_headers"]})
		return string(b)
	}
	for _, row := range rows {
		m, _ := row.(map[string]any)
		for c, v := range m {
			if s, ok := v.(string); ok {
				s = canon(s)
				if strings.HasSuffix(c, "_headers") {
					s = dateRe.ReplaceAllString(s, `"date":"*"`)
				}
				m[c] = s
			}
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return key(rows[i]) < key(rows[j]) })
}

func cmpBody(a, b []byte, re []*regexp.Regexp) []string {
	var ja, jb any
	ea, eb := json.Unmarshal(a, &ja), json.Unmarshal(b, &jb)
	if ea != nil || eb != nil {
		if bytes.Equal(a, b) {
			return nil
		}
		return []string{fmt.Sprintf("raw body differs\n      A: %s\n      B: %s", clip(string(a)), clip(string(b)))}
	}
	var ds []string
	harness.Diff("$", maskAll(ja, re), maskAll(jb, re), &ds)
	return ds
}

func cmpSSE(a, b []byte, re []*regexp.Regexp) []string {
	la, lb := strings.Split(string(a), "\n"), strings.Split(string(b), "\n")
	if len(la) != len(lb) {
		return []string{fmt.Sprintf("sse line count A=%d B=%d", len(la), len(lb))}
	}
	var ds []string
	for i := range la {
		x, y := la[i], lb[i]
		if x == y {
			continue
		}
		dx, okx := strings.CutPrefix(x, "data:")
		dy, oky := strings.CutPrefix(y, "data:")
		if okx && oky {
			ds = append(ds, cmpBody([]byte(strings.TrimSpace(dx)), []byte(strings.TrimSpace(dy)), re)...)
			continue
		}
		ds = append(ds, fmt.Sprintf("sse line %d: A=%q B=%q", i, x, y))
	}
	return ds
}

// fetchLogs waits for the async log queue to settle, then returns every row as proxy_log_get JSON, oldest first.
func fetchLogs(k *harness.Kernel) ([]any, error) {
	var list []any
	last := -1
	for i := 0; i < 40; i++ {
		v, err := harness.MustRPC(k.Base(), "proxy_log_list", map[string]any{"limit": 500, "offset": 0})
		if err != nil {
			return nil, err
		}
		var ok bool
		if list, ok = v.([]any); !ok {
			b, _ := json.Marshal(v)
			return nil, fmt.Errorf("proxy_log_list: unexpected shape %.300s", b)
		}
		if len(list) > 0 && len(list) == last && i > 3 {
			break
		}
		last = len(list)
		time.Sleep(500 * time.Millisecond)
	}
	// ids are random hex strings; the list is newest first, so reverse for oldest first
	var ids []string
	for i := len(list) - 1; i >= 0; i-- {
		if m, ok := list[i].(map[string]any); ok {
			if id, ok := m["id"].(string); ok {
				ids = append(ids, id)
			}
		}
	}
	var rows []any
	for _, id := range ids {
		v, err := harness.MustRPC(k.Base(), "proxy_log_get", map[string]any{"id": id})
		if err != nil {
			return nil, err
		}
		rows = append(rows, v)
	}
	return rows, nil
}

func globRe(p string) *regexp.Regexp {
	s := regexp.QuoteMeta(p)
	s = strings.ReplaceAll(s, "\\*\\*", ".*")
	s = strings.ReplaceAll(s, "\\*", "[^/]*")
	return regexp.MustCompile("^" + s + "$")
}

// readTree returns rel path -> normalised content for every non-ignored file under k.Home.
func readTree(k *harness.Kernel, ignore []string, keyRe []*regexp.Regexp) (map[string]string, error) {
	var ig []*regexp.Regexp
	for _, p := range ignore {
		ig = append(ig, globRe(p))
	}
	out := map[string]string{}
	err := filepath.WalkDir(k.Home, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(k.Home, p)
		for _, r := range ig {
			if r.MatchString(rel) {
				return nil
			}
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		b = normText(b, k)
		var v any
		if json.Unmarshal(b, &v) == nil {
			v = maskAll(v, keyRe)
			nb, _ := json.Marshal(v)
			out[rel] = string(nb)
		} else {
			out[rel] = string(b)
		}
		return nil
	})
	return out, err
}
