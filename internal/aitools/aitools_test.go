package aitools

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/extconf"
)

// sandbox is a temporary HOME with its own database files; no program outside is run.
func sandbox(t *testing.T) (string, *db.DB) {
	t.Helper()
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", filepath.Join(h, ".aidog", "master.key"))
	for _, k := range []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR"} {
		t.Setenv(k, "")
	}
	d, err := db.OpenAll(filepath.Join(h, ".aidog"))
	must(t, err)
	t.Cleanup(func() { d.Close() })
	must(t, d.Migrate())
	must(t, setSetting(d, "app", "script_executor", "python3"))
	old := run
	run = func(string, string, ...string) (string, error) { return "", errText("not run in tests") }
	t.Cleanup(func() { run = old })
	return h, d
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(path...))
	must(t, err)
	return string(b)
}

func write(t *testing.T, path, content string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte(content), 0o600))
}

func TestMcpSecretsAreMaskedAndSurviveAnUpdate(t *testing.T) {
	h, d := sandbox(t)
	p := McpPayload{Name: "s", Transport: "stdio", Command: "c", Env: map[string]string{"API_TOKEN": "real", "PLAIN": "p"}}
	info, err := McpAdd(d, p)
	must(t, err)
	if info.Env["API_TOKEN"] != "***" || info.Env["PLAIN"] != "p" {
		t.Fatalf("env not masked: %v", info.Env)
	}
	var raw string
	must(t, d.Main.Read.QueryRow("SELECT env_json FROM mcp_server").Scan(&raw))
	if strings.Contains(raw, "real") {
		t.Fatalf("secret stored in clear: %s", raw)
	}
	must(t, McpSetAgent(d, "s", "claude-code", true))
	p.Env["API_TOKEN"] = "***"
	_, err = McpUpdate(d, "s", p)
	must(t, err)
	if got := read(t, h, ".claude.json"); !strings.Contains(got, `"API_TOKEN": "real"`) {
		t.Fatalf("masked value overwrote the secret: %s", got)
	}
}

func TestMcpTransportChangeDropsAgentsThatCannotUseIt(t *testing.T) {
	_, d := sandbox(t)
	p := McpPayload{Name: "s", Transport: "http", URL: "u"}
	_, err := McpAdd(d, p)
	must(t, err)
	must(t, McpSetAgent(d, "s", "codex", true))
	p.Transport = "sse"
	info, err := McpUpdate(d, "s", p)
	must(t, err)
	if len(info.EnabledAgents) != 0 {
		t.Fatalf("codex cannot use sse: %v", info.EnabledAgents)
	}
	if err := McpSetAgent(d, "s", "codex", true); err == nil || err.Error() != "transport sse not supported by Codex" {
		t.Fatalf("err = %v", err)
	}
}

// An entry a bundle wrote and the user then edited is neither removed nor rewritten.
func TestMcpBundleEntryEditedByTheUserIsKept(t *testing.T) {
	h, d := sandbox(t)
	_, err := McpAdd(d, McpPayload{Name: "s", Transport: "stdio", Command: "c"})
	must(t, err)
	must(t, McpSetAgent(d, "s", "claude-code", true))
	must(t, MarkBundleEntry(d, "s", "claude-code", "b"))
	write(t, filepath.Join(h, ".claude.json"), `{"mcpServers":{"s":{"type":"stdio","command":"mine","args":[]}}}`)
	st, err := McpStatus(d)
	must(t, err)
	if st.OK || st.Drift[0].Reason != "modified" {
		t.Fatalf("status = %+v", st)
	}
	n, err := McpResync(d)
	must(t, err)
	must(t, McpDelete(d, "s"))
	if got := read(t, h, ".claude.json"); n != 0 || !strings.Contains(got, "mine") {
		t.Fatalf("user entry touched (resynced %d): %s", n, got)
	}
}

func TestMcpReadsEveryAgentFile(t *testing.T) {
	_, d := sandbox(t)
	want := extconf.MCPServer{Transport: "stdio", Command: "c", Args: []string{"a"}, Env: map[string]string{"K": "v"}}
	for _, a := range agents {
		must(t, extconf.SetMCPServer(a.slug, "s", want))
	}
	items, err := McpScan(d)
	must(t, err)
	if len(items) != 1 || len(items[0].FoundInAgents) != 5 || items[0].Command != "c" || !slices.Equal(items[0].Args, want.Args) {
		t.Fatalf("scan = %+v", items)
	}
	for _, a := range agents {
		e, err := a.find("s")
		must(t, err)
		if e == nil || !sameConfig(want, e.cfg) {
			t.Fatalf("%s reads back %+v", a.slug, e)
		}
	}
}

func TestRecommendedListRefreshesFromAFakeSource(t *testing.T) {
	_, d := sandbox(t)
	bundled, err := McpRecommendedList(d)
	must(t, err)
	body := `{"schema_version":1,"updated_at":9999999999999,"entries":[]}`
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls++; w.Write([]byte(body)) }))
	defer srv.Close()
	down := httptest.NewServer(http.NotFoundHandler())
	defer down.Close()
	changed, err := SyncRecommended(d, srv.Client(), []string{down.URL, srv.URL})
	must(t, err)
	got, err := McpRecommendedList(d)
	must(t, err)
	if !changed || len(got) != 0 || len(bundled) == 0 {
		t.Fatalf("changed=%v got=%d bundled=%d", changed, len(got), len(bundled))
	}
	// Fresh cache: no second request.
	_, err = SyncRecommended(d, srv.Client(), []string{srv.URL})
	must(t, err)
	if calls != 1 {
		t.Fatalf("calls = %d", calls)
	}
}

// The bundled list equals the file the daily refresh downloads from the repository.
func TestBundledRecommendedMatchesRepository(t *testing.T) {
	src, err := os.ReadFile("../../defaults/mcp/recommended.json")
	must(t, err)
	if string(src) != string(bundledRecommended) {
		t.Fatal("recommended.json differs from defaults/mcp")
	}
	// Versions up to 0.1.22 download the list from the old path.
	old, err := os.ReadFile("../../src-tauri/defaults/mcp/recommended.json")
	must(t, err)
	if string(old) != string(src) {
		t.Fatal("src-tauri/defaults/mcp/recommended.json differs from defaults/mcp")
	}
}

func TestSubagentFilesTheUserChangedAreLeftAlone(t *testing.T) {
	h, d := sandbox(t)
	s := Subagent{Name: "a", Description: "d", Prompt: "p", Agents: []string{"claude-code"}}
	_, err := SubagentsSave(d, nil, s)
	must(t, err)
	file := filepath.Join(h, ".claude", "agents", "a.md")
	write(t, file, "mine")
	s.Prompt = "new"
	old := "a"
	views, err := SubagentsSave(d, &old, s)
	must(t, err)
	kept, err := SubagentsDelete(d, "a")
	must(t, err)
	if views[0].Status["claude-code"] != "modified" || read(t, file) != "mine" || len(kept) != 1 {
		t.Fatalf("status=%v kept=%v", views[0].Status, kept)
	}
}

func TestSubagentImportUpdatesOnlyUntouchedEntries(t *testing.T) {
	h, d := sandbox(t)
	src := filepath.Join(h, "src")
	write(t, filepath.Join(src, "x.md"), "---\nname: X Y\ndescription: one\n---\nbody")
	write(t, filepath.Join(src, "skill", "SKILL.md"), "---\ndescription: skip\n---\n")
	rep, err := SubagentsImport(d, src, nil, nil)
	must(t, err)
	if !slices.Equal(rep.Added, []string{"x-y"}) {
		t.Fatalf("added = %v", rep.Added)
	}
	write(t, filepath.Join(src, "x.md"), "---\nname: X Y\ndescription: two\n---\nbody")
	rep, err = SubagentsImport(d, src, nil, nil)
	must(t, err)
	if !slices.Equal(rep.Updated, []string{"x-y"}) {
		t.Fatalf("report = %+v", rep)
	}
}

func TestSubagentImportClonesThroughTheRunner(t *testing.T) {
	_, d := sandbox(t)
	var args []string
	run = func(_, name string, a ...string) (string, error) {
		args = append([]string{name}, a...)
		return "fatal: nope\n", errText("exit 128")
	}
	_, err := SubagentsImport(d, " https://example.invalid/r ", nil, nil)
	if err == nil || err.Error() != "git clone failed: fatal: nope" || !slices.Equal(args[:5], []string{"git", "clone", "--depth", "1", "--"}) {
		t.Fatalf("err=%v args=%v", err, args)
	}
}

func TestDroppedVariablesRestoreWhatTheyReplaced(t *testing.T) {
	h, d := sandbox(t)
	codex := filepath.Join(h, ".codex", "config.toml")
	write(t, codex, "# mine\n[shell_environment_policy.set]\nFOO = \"before\"\n")
	must(t, setSetting(d, "global", "claude_code", map[string]any{"env": map[string]any{"FOO": "before"}}))
	must(t, VariablesSave(d, []Variable{{Key: "FOO", Value: "1"}, {Key: "BAR", Value: "2"}}))
	must(t, VariablesSave(d, nil))
	cfg, _ := extconf.GetSetting(d, "global", "claude_code")
	if got := extconf.Compact(cfg); got != `{"env":{"FOO":"before"}}` {
		t.Fatalf("claude = %s", got)
	}
	got := read(t, codex)
	if !strings.Contains(got, `FOO = "before"`) || strings.Contains(got, "BAR") {
		t.Fatalf("codex = %q", got)
	}
	if st, err := os.Stat(codex); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v %v", st.Mode(), err)
	}
	if h := VariablesHistory(d); len(h) != 2 || h[0].Changes[0].Kind != "removed" {
		t.Fatalf("history = %+v", h)
	}
}

func TestUninstallRestoresTheValuesFromBeforeAiDog(t *testing.T) {
	h, d := sandbox(t)
	config := filepath.Join(h, ".claude", "config.json")
	write(t, config, `{"primaryApiKey":"mine"}`)
	EnsureCodingDefaults(d)
	if got := read(t, config); !strings.Contains(got, `"any"`) {
		t.Fatalf("default not written: %s", got)
	}
	plan, err := AgentConfigUninstall(d, true)
	must(t, err)
	if len(plan) != 2 || !strings.Contains(read(t, config), "any") {
		t.Fatalf("dry run changed files or planned %+v", plan)
	}
	_, err = AgentConfigUninstall(d, false)
	must(t, err)
	if got := read(t, config); !strings.Contains(got, `"mine"`) {
		t.Fatalf("old value not restored: %s", got)
	}
	if got := read(t, h, ".claude.json"); strings.Contains(got, "hasCompletedOnboarding") {
		t.Fatalf("onboarding flag left: %s", got)
	}
}

func TestInstallUVNeverDownloadsWhenPresent(t *testing.T) {
	_, d := sandbox(t)
	var calls []string
	run = func(_, name string, _ ...string) (string, error) { calls = append(calls, name); return "", nil }
	ok, err := InstallUV(d)
	must(t, err)
	var executor string
	getSetting(d, "app", "script_executor", &executor)
	if !ok || executor != "uv" || !slices.Equal(calls, []string{"uv"}) {
		t.Fatalf("ok=%v executor=%s calls=%v", ok, executor, calls)
	}
	run = func(_, name string, _ ...string) (string, error) { return "boom\n", errText("exit 1") }
	if _, err := InstallUV(d); err == nil || err.Error() != "uv install failed: boom" {
		t.Fatalf("err = %v", err)
	}
}
