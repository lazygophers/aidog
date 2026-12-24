package main

// Export / import round trips between the frozen Rust kernel and the Go kernel. Runs only with
//
//	AIDOG_FROZEN_KERNEL=<rust> AIDOG_GO_KERNEL=<go> go test -run FrozenImportExport ./tools/parity/blackbox/

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/importexport"
	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

func TestFrozenImportExport(t *testing.T) {
	rust, gobin := os.Getenv("AIDOG_FROZEN_KERNEL"), os.Getenv("AIDOG_GO_KERNEL")
	if rust == "" || gobin == "" {
		t.Skip("AIDOG_FROZEN_KERNEL / AIDOG_GO_KERNEL not set")
	}
	n := 0
	start := func(bin string) (*harness.Kernel, string) {
		home, err := os.MkdirTemp("/tmp", "aidog-ie-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(home) })
		// Rust does not create $CODEX_HOME when it restores a codex file.
		if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o755); err != nil {
			t.Fatal(err)
		}
		k, err := harness.StartKernel(bin, home, 19801+n)
		n++
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { k.Stop() })
		return k, home
	}
	call := func(k *harness.Kernel, cmd string, args any) any {
		v, err := harness.MustRPC(k.Base(), cmd, args)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	mock, err := harness.StartMock("../../../scripts/perf/mock_upstream.mjs", 18801, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mock.Stop() })
	seeded := func(bin string) (*harness.Kernel, string) {
		k, home := start(bin)
		if err := harness.Seed(k.Base(), 18801); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{".codex/config.toml", ".claude/settings.json"} {
			os.MkdirAll(filepath.Dir(filepath.Join(home, f)), 0o755)
			os.WriteFile(filepath.Join(home, f), []byte("x = 1\n"), 0o600)
		}
		return k, home
	}
	// what an import leaves behind, without ids, times and generated values.
	volatile := regexp.MustCompile(`"(id|group_id|platform_id|[a-z_]*_at|manifest_created)":\s*-?\d+`)
	state := func(k *harness.Kernel) map[string]string {
		out := map[string]string{}
		for _, cmd := range []string{"platform_list", "group_list", "group_detail_list"} {
			st, body, err := harness.RPC(k.Base(), cmd, nil)
			if err != nil {
				t.Fatal(err)
			}
			var v any
			json.Unmarshal(body, &v)
			b, _ := json.Marshal(v)
			out[cmd] = fmt.Sprint(st) + " " + volatile.ReplaceAllString(string(b), `"$1":0`)
		}
		return out
	}
	// both imports the file on a fresh kernel of each kind and compares preview, report and state.
	both := func(name, path string, wantScopes []string) {
		rk, _ := start(rust)
		gk, _ := start(gobin)
		var got [2][]string
		for i, k := range []*harness.Kernel{rk, gk} {
			preview := call(k, "import_read_file", map[string]any{"path": path}).(map[string]any)
			report := call(k, "import_apply", map[string]any{"path": path, "decisions": []any{}}).(map[string]any)
			// A fresh kernel of each kind writes different startup rows (db:compact_migrated_v1 only
			// Rust, pricing:sync only Go at this point); conflicts on them say nothing about the import.
			startup := func(c any) bool {
				k := c.(map[string]any)["key"]
				return k == "db:compact_migrated_v1" || k == "pricing:sync"
			}
			preview["conflicts"] = slices.DeleteFunc(preview["conflicts"].([]any), startup)
			for _, item := range preview["items"].([]any) {
				if startup(item) {
					item.(map[string]any)["conflict"] = false
				}
			}
			p, _ := json.Marshal(preview)
			r, _ := json.Marshal(report)
			s := state(k)
			got[i] = []string{string(p), string(r), s["platform_list"], s["group_list"], s["group_detail_list"]}
			if errs := report["errors"].([]any); len(errs) != 0 {
				t.Errorf("%s kernel %d errors: %v", name, i, errs)
			}
			counts := preview["counts"].(map[string]any)
			for _, s := range wantScopes {
				if counts[s] == nil {
					t.Errorf("%s: scope %s not in the file: %v", name, s, counts)
				}
			}
			t.Logf("%s kernel %d counts=%v report=%s", name, i, counts, r)
		}
		for i, what := range []string{"preview", "report", "platform_list", "group_list", "group_detail_list"} {
			if got[0][i] != got[1][i] {
				t.Errorf("%s %s differs\nrust %.1500s\ngo   %.1500s", name, what, got[0][i], got[1][i])
			}
		}
	}

	// Frozen export (the scheduled backup is the one export its management API offers).
	src, _ := seeded(rust)
	backup := call(src, "backup_run_now", nil).(map[string]any)
	if backup["ok"] != true {
		t.Fatal(backup)
	}
	both("rust file", backup["path"].(string), []string{"platform", "group", "group_platform", "setting", "codex", "claude_code"})

	// Go export of every scope.
	gsrc, home := seeded(gobin)
	call(gsrc, "mcp_add", map[string]any{"payload": map[string]any{"name": "s1", "transport": "stdio", "command": "run", "args": []any{}, "url": "", "headers": map[string]any{}, "env": map[string]any{"K": "v"}}})
	call(gsrc, "middleware_create_rule", map[string]any{"input": map[string]any{"name": "mine",
		"conditions": map[string]any{"kind": "leaf", "target": "request_body", "match_type": "exact", "pattern": "z"},
		"actions":    []any{map[string]any{"kind": "mask", "params": map[string]any{"budget_usd": 2}}}}})
	gsrc.Stop()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", filepath.Join(home, ".aidog", "master.key"))
	d, err := db.OpenAll(filepath.Join(home, ".aidog"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	path := filepath.Join(t.TempDir(), "go.aidogx")
	scopes := []string{"platform", "group", "group_platform", "setting", "codex", "claude_code", "skills", "mcp", "middleware", "model_price"}
	if err := importexport.ExportToFile(d, scopes, path, nil); err != nil {
		t.Fatal(err)
	}
	both("go file", path, []string{"platform", "group", "group_platform", "setting", "codex", "claude_code", "mcp", "middleware", "model_price"})

	// cc-switch detection and reading, then both foreign imports with real rows.
	js, lite := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(js, "config.json"), []byte(`{"claudeConfig":{"providers":[{"name":"c","settingsConfig":{"env":{"ANTHROPIC_BASE_URL":"u","ANTHROPIC_API_KEY":"k"},"z":1.5,"a":2}}]},"codexConfig":{"providers":[{"id":"x","websiteUrl":"w"}]}}`), 0o600)
	h, err := sql.Open("sqlite3", filepath.Join(lite, "cc-switch.db"))
	if err != nil {
		t.Fatal(err)
	}
	config, _ := json.Marshal(map[string]any{"auth": map[string]any{"OPENAI_API_KEY": "sk"},
		"config": "model = 'm' # c\nmodel_provider = \"p\"\n[model_providers.p]\nbase_url = \"http://h/#v1\"\nwire_api = responses # c\nname = \"P\"\n"})
	for _, q := range []string{
		"CREATE TABLE providers (id TEXT, app_type TEXT, name TEXT, settings_config TEXT, website_url TEXT, sort_index INTEGER)",
		"INSERT INTO providers VALUES ('3', 'claude', 'bad', 'not json', 'w', 2), ('2', 'gemini', 'g', '{}', NULL, 1)",
	} {
		if _, err := h.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.Exec("INSERT INTO providers VALUES ('1', 'codex', 'n', ?, NULL, 1)", string(config)); err != nil {
		t.Fatal(err)
	}
	h.Close()
	rk, _ := start(rust)
	gk, _ := start(gobin)
	groupKeys := regexp.MustCompile(`gk_[0-9a-f]{32}`)
	same := func(cmd string, args any) {
		var got [2]string
		for i, k := range []*harness.Kernel{rk, gk} {
			st, body, err := harness.RPC(k.Base(), cmd, args)
			if err != nil {
				t.Fatal(err)
			}
			// Key order is an allowed difference (ADR 0018).
			var v any
			json.Unmarshal(body, &v)
			b, _ := json.Marshal(v)
			got[i] = fmt.Sprint(st, " ", string(b))
		}
		if got[0] != got[1] {
			t.Errorf("%s %v\nrust %.1500s\ngo   %.1500s", cmd, args, got[0], got[1])
		}
	}
	for _, dir := range []string{js, lite} {
		same("ccswitch_detect", map[string]any{"overridePath": dir})
		same("ccswitch_read", map[string]any{"path": dir})
	}
	same("ccswitch_read", map[string]any{"path": filepath.Join(js, "config.json")})
	row := map[string]any{"name": "imported", "platform_type": "openai", "base_url": "http://127.0.0.1:1/v1", "api_key": "sk-x",
		"models": `{"default":"m"}`, "extra": `{"a":1}`, "quota_source": "manual", "breaker_failure_threshold": 3}
	for _, cmd := range []string{"ccswitch_import", "sub2api_import", "sub2api_import"} {
		var got [2]string
		for i, k := range []*harness.Kernel{rk, gk} {
			report, _ := json.Marshal(call(k, cmd, map[string]any{"platformPayload": []any{row}, "decisions": []any{}, "autoGroup": true}))
			s := state(k)
			got[i] = string(report) + s["platform_list"] + s["group_list"] + s["group_detail_list"]
			// Ids, times, random group keys and name suffixes differ by nature.
			got[i] = groupKeys.ReplaceAllString(got[i], "gk_x")
			got[i] = regexp.MustCompile(`imported-[0-9a-f]{8}`).ReplaceAllString(got[i], "imported-x")
		}
		if got[0] != got[1] {
			t.Errorf("%s\nrust %.3000s\ngo   %.3000s", cmd, got[0], got[1])
		}
	}
}
