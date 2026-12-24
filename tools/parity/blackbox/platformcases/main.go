// platformcases checks the platform and group commands on two kernels. Both get the same platforms
// and groups (the part of harness.Seed the Go kernel already serves). With -cases it replays the
// sample files through rpccase; without, it plays one write scenario on each and compares.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"time"

	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

type step struct{ cmd, args string }

// seed mirrors the platforms and groups of harness.Seed, so the samples recorded with it hold here.
func seed() (out []step) {
	const up = "http://127.0.0.1:18971"
	for _, p := range [][5]string{{"fx-openai", "openai", up + "/v1", "sk-fixture-fake-0001", "mock-gpt"},
		{"fx-anthropic", "anthropic", up, "sk-ant-fixture-fake-0002", "mock-claude"},
		{"fx-openai-backup", "openai", up + "/v1", "sk-fixture-fake-0003", "mock-gpt-b"}} {
		out = append(out, step{"platform_create", fmt.Sprintf(`{"input":{"name":%q,"platform_type":%q,"base_url":%q,"api_key":%q,"models":{"default":%[5]q,"sonnet":%[5]q,"opus":%[5]q,"haiku":%[5]q},"endpoints":[{"protocol":%[2]q,"base_url":%[3]q,"client_type":"default"}],"auto_group":false,"quota_source":"manual"}}`, p[0], p[1], p[2], p[3], p[4])})
	}
	for i, g := range []struct{ key, members, mappings string }{
		{harness.GroupConv, `[{"platform_id":1,"priority":1,"weight":1}]`, `[{"source_model":"claude-fx","target_platform_id":1,"target_model":"mock-gpt-mapped"}]`},
		{harness.GroupPass, `[{"platform_id":2,"priority":1,"weight":1}]`, "[]"},
		{harness.GroupMulti, `[{"platform_id":1,"priority":1,"weight":1},{"platform_id":3,"priority":2,"weight":1}]`, "[]"},
	} {
		out = append(out, step{"group_create", fmt.Sprintf(`{"input":{"name":%q,"group_key":%[1]q,"routing_mode":"failover","source_protocol":"anthropic","model_mappings":%s}}`, g.key, g.mappings)},
			step{"group_set_platforms", fmt.Sprintf(`{"input":{"group_id":%d,"platforms":%s}}`, i+1, g.members)})
	}
	return out
}

var reads = []step{{"platform_list", "{}"}, {"group_detail_list", "{}"}}

var scenario = []step{
	{"platform_create", `{"input":{"name":"fx-openai","platform_type":"openrouter","base_url":"http://a","api_key":" sk-new ","extra":"{\"z\":1,\"a\":\"b\"}"}}`},
	{"platform_create", `{"input":{"name":"Mine (A)","platform_type":"nope","base_url":"","api_key":"","manual_budgets":[{"id":"b","kind":"total","unit":"usd","amount":5}],"join_group_ids":[2]}}`},
	{"platform_get", `{"id":4}`}, {"platform_get", `{"id":99}`}, {"platform_get", `{"id":-1}`}, {"platform_get", "{}"},
	{"platform_update", `{"input":{"id":4,"api_key":"***","extra":"{\"k\":1,\"b\":2}","status":"disabled","join_group_ids":[1]}}`},
	{"platform_update", `{"input":{"id":5,"enabled":false,"name":"fx-1x","platform_type":"openrouter","quota_source":"manual"}}`},
	{"platform_update", `{"input":{"id":1,"platform_type":"nope"}}`},
	{"platform_update", `{"input":{"id":1,"status":"gone"}}`},
	{"set_ui_extra", `{"target":"platform","id":4,"key":"b","value":[1,2]}`},
	{"set_ui_extra", `{"target":"group","id":1,"key":"note","value":"n"}`},
	{"set_ui_extra", `{"target":"platform","id":99,"key":"b","value":1}`},
	{"platform_reorder", `{"orderedIds":[5,4,3,2,1]}`},
	{"platform_ensure_auto_group", `{"id":3}`}, {"platform_ensure_auto_group", `{"id":3}`},
	{"platform_set_tray", `{"platformId":2,"trayDisplay":"coding","enabled":true}`},
	{"tray_config_get", "{}"},
	{"popover_data", "{}"},
	{"tray_config_set", `{"config":{"items":[{"item_type":"separator","order":1},{"item_type":"separator","order":2},{"item_type":"platform","platform_id":1,"order":3,"metrics":["balance","today_cost","today_tokens"],"label":"L"},{"item_type":"today_usage","metric":"requests","order":4},{"item_type":"today_usage","metric":"cache_rate","order":5},{"item_type":"today_usage","order":6},{"item_type":"routed_platform","order":7}]}}`},
	{"tray_config_get", "{}"}, {"popover_data", "{}"},
	{"popover_config_set", `{"config":{"items":[{"id":"x"}],"rows":[{}]}}`}, {"popover_config_get", "{}"},
	{"popover_platform_today", "{}"},
	{"group_create", `{"input":{"name":"g3","group_key":"fx-pass","routing_mode":"failover"}}`},
	{"group_create", `{"input":{"name":"g3","routing_mode":"nope"}}`},
	{"group_create", `{"input":{"name":"g3","routing_mode":"sticky","max_retries":0}}`},
	{"group_update", `{"input":{"id":1,"name":"renamed","routing_mode":"smart","request_timeout_secs":9,"model_mappings":[{"source_model":"a","target_platform_id":1,"target_model":"b"}]}}`},
	{"group_get", `{"id":1}`}, {"group_set_default", `{"id":2}`}, {"group_set_purpose", `{"id":2,"purpose":"code"}`},
	{"group_reorder", `{"orderedIds":[2,1]}`}, {"group_list", "{}"},
	{"group_platform_reorder", `{"groupId":1,"orderedIds":[2,1]}`},
	{"group_platform_set_level_priority", `{"groupId":1,"platformId":2,"levelPriority":42}`},
	{"group_platform_move", `{"platformId":1,"fromGroupId":1,"toGroupId":2}`},
	{"group_get_platforms", `{"groupId":2}`}, {"group_detail", `{"id":1}`}, {"group_detail_list_paged", `{"offset":1,"limit":2}`},
	{"batch_override_models", `{"ids":[1,2],"models":{"default":["x","x"," y "],"opus":"z"}}`},
	{"batch_set_status", `{"ids":[1],"status":"disabled"}`}, {"batch_set_status", `{"ids":[1],"status":"auto_disabled"}`}, {"batch_set_status", `{"ids":[1],"status":"x"}`},
	{"batch_move_group", `{"ids":[2],"targetGroupId":2,"mode":"add"}`}, {"batch_move_group", `{"ids":[2,3],"targetGroupId":1,"mode":"move"}`},
	{"batch_move_group", `{"ids":[2],"targetGroupId":99,"mode":"move"}`},
	{"platform_error_status", "{}"},
	{"platform_purge_disabled_preview", "{}"}, {"platform_purge_disabled", "{}"},
	{"batch_delete_platforms", `{"ids":[4,5]}`}, {"platform_delete", `{"id":3}`}, {"group_delete", `{"id":2}`},
	{"group_detail_list", "{}"}, {"platform_list", "{}"},
	{"platform_share_parse", `{"text":"{\"aidog_platform_share\":0,\"name\":\"n\",\"platform_type\":\"openai\",\"base_url\":\"\",\"api_key\":\"\"}"}`},
	{"settings_preset_list", `{"kind":"claude"}`}, {"settings_preset_list", `{"kind":"codex"}`}, {"settings_preset_list", `{"kind":"pi"}`},
}

// volatile values differ between two runs.
var volatile = []struct {
	re  *regexp.Regexp
	new string
}{
	{regexp.MustCompile(`"(created_at|updated_at|last_error_at|until_ms)":\d+`), `"$1":0`},
	{regexp.MustCompile(`gk_[0-9a-f]{32}`), "gk_X"},
	{regexp.MustCompile(`-[0-9a-f]{8}(-auto)?"`), `-X${1}"`},
}

func call(base string, s step) (string, error) {
	var args any
	if err := json.Unmarshal([]byte(s.args), &args); err != nil {
		return "", fmt.Errorf("%s: %w", s.cmd, err)
	}
	st, body, err := harness.RPC(base, s.cmd, args)
	if err != nil {
		return "", err
	}
	var v any
	if json.Unmarshal(body, &v) == nil {
		body, _ = json.Marshal(v)
	}
	out := string(body)
	for _, m := range volatile {
		out = m.re.ReplaceAllString(out, m.new)
	}
	return fmt.Sprintf("%d %s", st, out), nil
}

func run(bin string, port int, cases string, record bool) (answers []string, err error) {
	home := fmt.Sprintf("/tmp/aidog-platformcases-%d", time.Now().UnixNano())
	defer os.RemoveAll(home)
	k, err := harness.StartKernel(bin, home, port)
	if err != nil {
		return nil, err
	}
	defer k.Stop()
	for _, s := range seed() {
		if a, err := call(k.Base(), s); err != nil || a[:3] != "200" {
			return nil, fmt.Errorf("seed %s: %s %v", s.cmd, a, err)
		}
	}
	if cases != "" {
		args := []string{"run", "./tools/parity/rpccase", "-cases", cases, "-base", k.Base()}
		if record {
			args = append(args, "-record")
		}
		cmd := exec.Command("go", args...)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		return nil, cmd.Run()
	}
	for _, s := range append(append([]step{}, reads...), scenario...) {
		a, err := call(k.Base(), s)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.cmd, err)
		}
		answers = append(answers, a)
	}
	return answers, nil
}

func main() {
	a := flag.String("a", "", "kernel binary A (the reference)")
	b := flag.String("b", "", "kernel binary B; empty runs only A")
	port := flag.Int("port", 19960, "kernel port")
	cases := flag.String("cases", "", "replay these sample files through rpccase (run from the repo root)")
	record := flag.Bool("record", false, "with -cases: record the expectations from -a")
	flag.Parse()
	var all [][]string
	for _, bin := range []string{*a, *b} {
		if bin == "" {
			continue
		}
		fmt.Println("kernel:", bin)
		answers, err := run(bin, *port, *cases, *record)
		if err != nil {
			fmt.Fprintln(os.Stderr, "platformcases:", err)
			os.Exit(1)
		}
		all = append(all, answers)
	}
	if *cases != "" || len(all) < 2 {
		return
	}
	diffs := 0
	for i, s := range append(append([]step{}, reads...), scenario...) {
		if all[0][i] != all[1][i] {
			diffs++
			fmt.Printf("DIFF #%d %s %s\n  A: %.1500s\n  B: %.1500s\n", i, s.cmd, s.args, all[0][i], all[1][i])
		}
	}
	fmt.Printf("platformcases: %d steps, %d differences\n", len(all[0]), diffs)
	if diffs > 0 {
		os.Exit(1)
	}
}
