// quota runs the quota parity checks against the frozen Rust kernel and the Go kernel, each in
// its own temporary HOME: the rpc-cases through rpccase, then every catalog quota script against
// a local fake upstream, comparing the two answers.
//
//	go run ./tools/parity/blackbox/quota -rust <bin> -go <bin> -rpccase <bin> -cases <dir>
//
// -cases is a directory holding the platform_quota_*, platform_query_quota* and
// platform_magpie_* folders of testdata/rpc-cases; they need no upstream.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

// Every answer carries all the fields any script reads; variant picks the edge values.
var bodies = []string{
	`{}`,
	`{"success":false,"msg":"nope","message":"nope","error":{"message":"nope"},"code":500}`,
	`{"success":true,"code":0,"status":true,"is_available":true,"is_active":true,
	"balance":"12.5","total_balance":30,"used_balance":"1.5","total_credits":20,"total_usage":3,"total_acus":7.5,
	"balance_infos":[{"total_balance":"10.5","currency":"CNY"}],
	"data":{"level":"Max","balance":"8","total_balance":"9","available_balance":4,"cash_balance":1,"voucher_balance":2,"chargeBalance":"3","totalBalance":"5",
	"total_credits":20,"total_usage":3,"unlimited_quota":false,"total_available":1000000,"total_used":500000,"total_granted":1500000,"quota":2500000,"used_quota":500000,"id":7,
	"limit":100,"usage":10,"remaining":90,"limit_remaining":5,"is_free_tier":false,"name":"n",
	"limits":[{"type":"TOKENS_LIMIT","unit":3,"percentage":42,"nextResetTime":1750000000000},{"type":"TOKENS_LIMIT","unit":6,"percentage":80,"nextResetTime":1750000000123},{"type":"TIME_LIMIT","percentage":10,"usage":"5","remaining":"2"}]},
	"limits":[{"window":{"duration":300,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"limit":"100","remaining":"40","resetTime":"2027-01-01T00:00:00Z"}}],
	"usage":{"limit":"1000","remaining":"250","resetTime":"2027-01-02T00:00:00Z"},
	"model_remains":[{"model_name":"m","current_interval_total_count":100,"current_interval_usage_count":40,"current_weekly_total_count":1000,"current_weekly_usage_count":900,"start_time":1750000000000,"end_time":1750018000000,"weekly_start_time":1750000000000,"weekly_end_time":1750600000000,"remains_time":1000}],
	"base_resp":{"status_code":0,"status_msg":"ok"}}`,
}

var host = regexp.MustCompile(`https://[A-Za-z0-9.-]+`)

func scripts(root string) map[string]string {
	out := map[string]string{}
	files, _ := filepath.Glob(filepath.Join(root, "internal/plugin/builtin/*/package.json"))
	more, _ := filepath.Glob(filepath.Join(root, "plugins/*/package.json"))
	for _, f := range append(files, more...) {
		b, err := os.ReadFile(f)
		if err != nil {
			log.Fatal(err)
		}
		var m struct {
			Entries []struct {
				Code   string
				Preset struct {
					Scripts []struct{ ID, Script string } `json:"quota_scripts"`
				}
			}
		}
		if err := json.Unmarshal(b, &m); err != nil {
			log.Fatal(f, err)
		}
		for _, e := range m.Entries {
			for _, s := range e.Preset.Scripts {
				out[e.Code+"/"+s.ID] = s.Script
			}
		}
	}
	return out
}

func main() {
	rust := flag.String("rust", "", "frozen Rust kernel")
	goBin := flag.String("go", "", "Go kernel")
	rpccase := flag.String("rpccase", "", "rpccase binary")
	cases := flag.String("cases", "", "directory with this area's rpc-cases")
	upstream := flag.String("upstream-cases", "tools/parity/blackbox/quota/cases", "cases that call the upstream and write request_log rows")
	root := flag.String("root", ".", "repository root")
	flag.Parse()

	variant := 0
	mock, err := net.Listen("tcp", "127.0.0.1:18910")
	if err != nil {
		log.Fatal(err)
	}
	go http.Serve(mock, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/variant/") {
			fmt.Sscanf(r.URL.Path, "/variant/%d", &variant)
			return
		}
		// The rpc-cases expect an upstream without any of these routes.
		if variant < 0 {
			if r.Method == http.MethodPost && r.URL.Path == "/v1/messages" {
				io.WriteString(w, "data: not json")
				return
			}
			w.WriteHeader(404)
			fmt.Fprintf(w, `{"error":"mock: no route %s %s"}`, r.Method, r.URL.Path)
			return
		}
		io.WriteString(w, bodies[variant])
	}))
	base := "http://127.0.0.1:18910"
	set := func(v int) {
		resp, err := http.Get(fmt.Sprintf("%s/variant/%d", base, v))
		if err != nil {
			log.Fatal(err)
		}
		resp.Body.Close()
	}

	all := scripts(*root)
	names := make([]string, 0, len(all))
	for n := range all {
		names = append(names, n)
	}
	sort.Strings(names)
	answers := map[string][]string{}
	failed := false
	for i, bin := range []string{*rust, *goBin} {
		home, err := os.MkdirTemp("", "aidog-quota-parity-")
		if err != nil {
			log.Fatal(err)
		}
		k, err := harness.StartKernel(bin, home, 19910+i)
		if err != nil {
			log.Fatal(err)
		}
		set(-1)
		for _, dir := range []string{*cases, *upstream} {
			out, err := exec.Command(*rpccase, "-cases", dir, "-base", k.Base()).CombinedOutput()
			fmt.Printf("== %s %s\n%s", []string{"rust", "go"}[i], filepath.Base(dir), out)
			failed = failed || err != nil
		}
		for v := range bodies {
			set(v)
			for _, n := range names {
				script := host.ReplaceAllString(all[n], base)
				if strings.Contains(script, "https://") {
					log.Fatal("not retargeted: ", n)
				}
				extra, _ := json.Marshal(map[string]any{"quota_custom_script": script, "org_id": "o", "newapi_user_id": "7", "balance_api_key": "b"})
				status, body, err := harness.RPC(k.Base(), "platform_query_quota_newapi",
					map[string]any{"baseUrl": base + "/v1", "apiKey": "sk-parity", "extra": string(extra)})
				if err != nil {
					log.Fatal(n, err)
				}
				var got map[string]any
				_ = json.Unmarshal(body, &got)
				delete(got, "queried_at")
				canon, _ := json.Marshal(got)
				answers[fmt.Sprintf("%s#%d", n, v)] = append(answers[fmt.Sprintf("%s#%d", n, v)], fmt.Sprintf("%d %s", status, canon))
			}
		}
		if err := k.Stop(); err != nil {
			log.Fatal(err)
		}
		os.RemoveAll(home)
	}
	keys := make([]string, 0, len(answers))
	for k := range answers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	same, ok := 0, 0
	for _, k := range keys {
		a := answers[k]
		if a[0] == a[1] {
			same++
			if strings.Contains(a[0], `"success":true`) {
				ok++
			}
			continue
		}
		failed = true
		fmt.Printf("DIFF %s\n  rust %s\n  go   %s\n", k, a[0], a[1])
	}
	fmt.Printf("scripts: %d scripts x %d bodies, %d identical (%d successful), %d different\n", len(names), len(bodies), same, ok, len(keys)-same)
	if failed {
		os.Exit(1)
	}
}
