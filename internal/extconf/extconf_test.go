package extconf

// The testdata files were written by the frozen Rust kernel (tools/parity/blackbox/extconf).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/platform"
)

// sandbox points every file location at a temp HOME and returns it.
func sandbox(t *testing.T) string {
	t.Helper()
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", filepath.Join(h, ".aidog", "master.key"))
	return h
}

func testDB(t *testing.T) (string, *db.DB) {
	t.Helper()
	h := sandbox(t)
	d, err := db.OpenAll(filepath.Join(h, ".aidog"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	must(t, setSetting(d, "app", "script_executor", "python3"))
	return h, d
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func same(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s:\n--- got\n%q\n--- want\n%q", what, got, want)
	}
}

func fixtureJSON(t *testing.T, name string, out any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	must(t, err)
	must(t, json.Unmarshal(b, out))
}

func parsed(t *testing.T, s string) any {
	t.Helper()
	v, err := Parse([]byte(s))
	must(t, err)
	return v
}

func put(t *testing.T, path, content string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte(content), 0o600))
}

// Numbers, escapes and removal order as serde_json with preserve_order writes them.
func TestJSONLikeSerde(t *testing.T) {
	v := parsed(t, `{"a":1e2,"b":2.5e-7,"c":1e22,"d":1e16,"e":1e15,"f":0.000001,"g":-0,"h":18446744073709551615,"i":18446744073709551616,"j":0.00001,"s":"<>\u2028\u0001","k":{},"l":[]}`)
	same(t, "compact", Compact(v), "{\"a\":100.0,\"b\":2.5e-7,\"c\":1e+22,\"d\":1e+16,\"e\":1000000000000000.0,\"f\":1e-6,\"g\":-0.0,\"h\":18446744073709551615,\"i\":1.8446744073709552e+19,\"j\":0.00001,\"s\":\"<>\u2028\\u0001\",\"k\":{},\"l\":[]}")
	o := NewObject("a", "1", "b", "2", "c", "3", "d", "4")
	o.Del("b")
	same(t, "swap remove", strings.Join(o.Keys(), ""), "adc")
	same(t, "pretty", Pretty(NewObject("x", []any{true, nil})), "{\n  \"x\": [\n    true,\n    null\n  ]\n}")
}

func TestCodexWriteMatchesRust(t *testing.T) {
	sandbox(t)
	in, err := os.ReadFile("testdata/codex_write.json")
	must(t, err)
	want, err := os.ReadFile("testdata/codex_write.toml")
	must(t, err)
	must(t, CodexConfigWrite(parsed(t, string(in))))
	path, _ := CodexConfigPath()
	same(t, "config.toml", readOr(path), string(want))
	// Reading it back and writing again changes nothing.
	back, err := CodexConfigRead()
	must(t, err)
	must(t, CodexConfigWrite(back))
	same(t, "round trip", readOr(path), string(want))
}

var (
	mcpStdio = MCPServer{Transport: "stdio", Command: "npx", Args: []string{"-y", "a b", `q"uote`, `back\slash`, "it's"}, Env: map[string]string{"B": "2", "A": "x\ny"}}
	mcpHTTP  = MCPServer{Transport: "http", URL: "http://127.0.0.1:1/mcp", Headers: map[string]string{"Authorization": "Bearer x", "X-Y": "1"}}
)

func TestCodexMCPMatchesRust(t *testing.T) {
	var cases []struct{ Name, Input, Set, Removed string }
	fixtureJSON(t, "mcp_codex.json", &cases)
	for _, c := range cases {
		sandbox(t)
		path, _ := CodexConfigPath()
		put(t, path, c.Input)
		must(t, SetMCPServer("codex", "fx", mcpStdio))
		must(t, SetMCPServer("codex", "h.t p", mcpHTTP))
		same(t, c.Name+" set", readOr(path), c.Set)
		must(t, RemoveMCPServer("codex", "fx"))
		same(t, c.Name+" removed", readOr(path), c.Removed)
	}
}

func TestJSONMCPMatchesRust(t *testing.T) {
	var cases []struct{ Agent, Path, Input, Set, Removed string }
	fixtureJSON(t, "mcp_json.json", &cases)
	for _, c := range cases {
		path := filepath.Join(sandbox(t), c.Path)
		put(t, path, c.Input)
		must(t, SetMCPServer(c.Agent, "fx", mcpStdio))
		must(t, SetMCPServer(c.Agent, "h.t p", mcpHTTP))
		same(t, c.Agent+" set", readOr(path), c.Set)
		same(t, c.Agent+" backup exists", map[bool]string{true: "yes"}[exists(path+".aidog-bak")], "yes")
		must(t, RemoveMCPServer(c.Agent, "fx"))
		same(t, c.Agent+" removed", readOr(path), c.Removed)
	}
}

func TestMCPRefusesBrokenFiles(t *testing.T) {
	h := sandbox(t)
	for agent, f := range map[string][2]string{
		"claude-code": {".claude.json", "[1]"},
		"gemini-cli":  {".gemini/settings.json", "{"},
		"codex":       {".codex/config.toml", "a = "},
	} {
		path := filepath.Join(h, f[0])
		put(t, path, f[1])
		if err := SetMCPServer(agent, "fx", mcpStdio); err == nil || !strings.HasPrefix(err.Error(), path+": ") {
			t.Errorf("%s: %v", agent, err)
		}
		same(t, agent+" untouched", readOr(path), f[1])
	}
	for _, in := range []string{"mcp_servers = 1\n", "mcp_servers = { a = { command = \"x\" } }\n"} {
		path := filepath.Join(h, ".codex", "config.toml")
		put(t, path, in)
		if err := SetMCPServer("codex", "fx", mcpStdio); err == nil {
			t.Errorf("%q accepted", in)
		}
		same(t, "untouched", readOr(path), in)
	}
}

func TestStatuslineMatchesRust(t *testing.T) {
	var cases []struct {
		Locale, Kind, Script string
		Stored               json.RawMessage
	}
	fixtureJSON(t, "statusline.json", &cases)
	for _, c := range cases {
		_, d := testDB(t)
		must(t, setSetting(d, "app", "locale", NewObject("locale", c.Locale)))
		got := PreviewStatusline(d, parsed(t, string(c.Stored)), c.Kind != "subagent")
		same(t, c.Locale+" "+c.Kind, got, strings.NewReplacer("<engine>", enginePy, "<fallback>", fallbackPy).Replace(c.Script))
	}
}

// The embedded scripts are copies; the prefixes are the Rust locale texts.
func TestAssetsMatchSources(t *testing.T) {
	for asset, source := range map[string]string{
		"engine.py":              "scripts/statusline-golden/engine.py",
		"fallback.py":            "scripts/statusline-golden/fallback.py",
		"aidog-subagent-cap.mjs": "src-tauri/crates/aidog_hooks/scripts/aidog-subagent-cap.mjs",
	} {
		want, err := os.ReadFile("../../" + source)
		must(t, err)
		got, err := os.ReadFile("assets/" + asset)
		must(t, err)
		same(t, asset, string(got), string(want))
	}
	for code, p := range prefixes {
		b, err := os.ReadFile("../../src-tauri/crates/aidog_i18n/locales/" + code + ".json")
		must(t, err)
		var m map[string]any
		must(t, json.Unmarshal(b, &m))
		for i, key := range []string{"balance", "windowCost", "cache"} {
			text, ok := m["statusline.prefix."+key].(string)
			if !ok {
				s, _ := m["statusline"].(map[string]any)
				px, _ := s["prefix"].(map[string]any)
				text, _ = px[key].(string)
			}
			same(t, code+" "+key, p[i], text)
		}
	}
}

func group(t *testing.T, d *db.DB, key string) platform.Group {
	t.Helper()
	g, err := platform.CreateGroupChecked(d, platform.CreateGroup{Name: key, GroupKey: &key, RoutingMode: "failover", MaxRetries: 3})
	must(t, err)
	return g
}

const claudeSetting = `{"env":{"HTTPS_PROXY":"http://g:p@127.0.0.1:19960","ANTHROPIC_CUSTOM_HEADERS":"X-A: 1\nx-aidog-group: old"},"model":"opus","_aidog_hooks":{"enabled":true},"_aidog_claude_json":{"diffTool":"auto"},"_aidog_preset_name":"mine"}`

func TestSyncWritesEveryFile(t *testing.T) {
	h, d := testDB(t)
	a := group(t, d, "g-one")
	group(t, d, "g_two")
	must(t, platform.SetDefaultGroup(d, &a.ID))
	must(t, setSetting(d, "global", "claude_code", parsed(t, claudeSetting)))
	put(t, filepath.Join(h, ".claude.json"), `{"keep":1}`)
	put(t, filepath.Join(h, ".aidog", "settings.gone.json"), "{}")
	put(t, filepath.Join(h, ".codex", "gone.config.toml"), "a=1")

	written, err := Sync(d, 19960)
	must(t, err)
	if len(written) == 0 {
		t.Fatal("nothing written")
	}
	group := parsed(t, readOr(filepath.Join(h, ".aidog", "settings.g_two.json")))
	env := obj(get(group, "env"))
	// Removing the proxy moves the last key into its place, as serde_json does.
	same(t, "env keys", strings.Join(env.Keys(), " "), "ANTHROPIC_AUTH_TOKEN ANTHROPIC_CUSTOM_HEADERS ANTHROPIC_BASE_URL CLAUDE_CODE_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT")
	same(t, "base url", str(env.Get("ANTHROPIC_BASE_URL")), "http://127.0.0.1:19960/proxy")
	same(t, "token", str(env.Get("ANTHROPIC_AUTH_TOKEN")), "g_two")
	same(t, "headers", str(env.Get("ANTHROPIC_CUSTOM_HEADERS")), "X-A: 1\nX-Aidog-Group: g_two")
	for _, k := range []string{markerHooks, claudeJSONKey, presetNameKey} {
		if obj(group).Has(k) {
			t.Errorf("%s left in the group settings", k)
		}
	}
	same(t, "stop hook", str(get(get(get(group, "hooks"), "Stop").([]any)[0].(*Object).Get("hooks").([]any)[0], "command")),
		"python3 "+filepath.Join(h, ".aidog", "scripts", "aidog-notify.py"))
	same(t, "global settings", readOr(filepath.Join(h, ".claude", "settings.json")), readOr(filepath.Join(h, ".aidog", "settings.g-one.json")))
	same(t, "claude.json", readOr(filepath.Join(h, ".claude.json")), "{\n  \"keep\": 1,\n  \"diffTool\": \"auto\"\n}")
	if m := ManagedPaths(d); !slices.Contains(m, "env.ANTHROPIC_AUTH_TOKEN") {
		t.Errorf("managed paths %v", m)
	}
	same(t, "codex profile", readOr(filepath.Join(h, ".codex", "g-one.config.toml")),
		"model_provider = \"aidog\"\n\n[model_providers.aidog]\nbase_url = \"http://127.0.0.1:19960/proxy\"\nenv_key = \"AIDOG_KEY\"\nname = \"aidog proxy\"\nwire_api = \"responses\"\n")
	codex, err := CodexConfigRead()
	must(t, err)
	if codex.Get("model_provider") != "aidog" || len(arr(codex.Get("notify"))) != 1 {
		t.Errorf("codex config %s", Compact(codex))
	}
	pi := parsed(t, readOr(filepath.Join(h, ".pi", "agent", "models.json")))
	same(t, "pi providers", strings.Join(obj(get(pi, "providers")).Keys(), " "), "aidog-g-one aidog-g_two")
	same(t, "pi default", str(get(parsed(t, readOr(filepath.Join(h, ".pi", "agent", "settings.json"))), "defaultProvider")), "aidog-g-one")
	for _, gone := range []string{".aidog/settings.gone.json", ".codex/gone.config.toml"} {
		if exists(filepath.Join(h, gone)) {
			t.Errorf("%s kept", gone)
		}
	}
	// A second run changes nothing.
	written, err = Sync(d, 19960)
	must(t, err)
	if len(written) != 0 {
		t.Errorf("rewrote %v", written)
	}
	// Without a default group the codex and pi defaults are taken back.
	must(t, platform.SetDefaultGroup(d, nil))
	_, err = Sync(d, 19960)
	must(t, err)
	codex, err = CodexConfigRead()
	must(t, err)
	if codex.Has("model_provider") || codex.Has("model_providers") {
		t.Errorf("codex default kept: %s", Compact(codex))
	}
	if strings.Contains(readOr(filepath.Join(h, ".pi", "agent", "settings.json")), "defaultProvider") {
		t.Error("pi default kept")
	}
}

func TestHooks(t *testing.T) {
	h, d := testDB(t)
	group(t, d, "g")
	settings := filepath.Join(h, ".aidog", "settings.g.json")
	hooked := func() bool { return strings.Contains(readOr(settings), "aidog-notify.py") }
	if !DefaultHooksEnabled(d) {
		t.Fatal("the bundled preset turns the hooks on")
	}
	must(t, SetDefaultHooksEnabled(d, false))
	if DefaultHooksEnabled(d) || hooked() {
		t.Error("hooks still on")
	}
	must(t, InjectHooks(d, "claude_code"))
	if !DefaultHooksEnabled(d) || !hooked() {
		t.Error("hooks not injected")
	}
	must(t, RemoveHooks(d, "claude_code"))
	if hooked() {
		t.Error("hooks not removed")
	}
	path, _ := CodexConfigPath()
	put(t, path, "notify = [\"mine\"]\n")
	must(t, RemoveHooks(d, "codex"))
	same(t, "user notify", readOr(path), "notify = [\"mine\"]\n")
	must(t, InjectHooks(d, "codex"))
	if !strings.Contains(readOr(path), "aidog-notify-complete.py") {
		t.Error("codex notify not injected")
	}
	must(t, RemoveHooks(d, "codex"))
	same(t, "codex notify removed", readOr(path), "")
	same(t, "unknown client", InjectHooks(d, "vim").Error(), "unknown hook client: vim")
	v, err := NotifyHooksFragment(d)
	must(t, err)
	same(t, "fragment events", strings.Join(obj(v).Keys(), " "), "Stop PermissionRequest")
}

func TestClaudeFiles(t *testing.T) {
	h, d := testDB(t)
	path := filepath.Join(h, ".claude.json")
	put(t, path, "not json")
	got, err := ExportClaudeConfig(d, 1234)
	must(t, err)
	same(t, "path", got, path)
	same(t, "export", readOr(path), "{\n  \"ANTHROPIC_BASE_URL\": \"http://localhost:1234/claude/v1/messages\"\n}")
	put(t, path, "not json")
	if mergeClaudeJSON(path, NewObject("a", true)) == nil {
		t.Error("merged into a broken file")
	}
	same(t, "untouched", readOr(path), "not json")
	if _, err := ReadClaudeSettings(); err == nil || err.Error() != "~/.claude/settings.json not found" {
		t.Error(err)
	}
	put(t, filepath.Join(h, ".claude", "output-styles", "b.md"), "no front matter")
	put(t, filepath.Join(h, ".claude", "output-styles", "a.md"), "---\nname: Zed\n---\n")
	names, err := OutputStyles()
	must(t, err)
	same(t, "styles", strings.Join(names, ","), "Zed,b")
}
