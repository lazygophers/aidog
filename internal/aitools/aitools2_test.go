package aitools

// Translations of the Rust tests of skills, context compression, plugin bundles and profiles.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/extconf"
)

// stubSpawn records every external command and answers with reply.
func stubSpawn(t *testing.T, reply func(cmdSpec) (string, bool)) *[]cmdSpec {
	calls := &[]cmdSpec{}
	old := spawn
	spawn = func(c cmdSpec) cmdOut {
		*calls = append(*calls, c)
		out, ok := reply(c)
		return cmdOut{stdout: out, ok: ok}
	}
	t.Cleanup(func() { spawn = old })
	return calls
}

func slurp(path string) string { b, _ := os.ReadFile(path); return string(b) }

func env2(t *testing.T) (*db.DB, string) {
	h, d := sandbox(t)
	t.Setenv("CODEX_HOME", filepath.Join(h, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(h, ".claude"))
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(h, ".pi", "agent"))
	return d, h
}

func TestSkillArgsAndLockList(t *testing.T) {
	d, h := env2(t)
	calls := stubSpawn(t, func(cmdSpec) (string, bool) { return "ok", true })
	proj := SkillScope{Kind: "project", Path: filepath.Join(h, "p")}
	SkillsInstallBatch(d, []string{"a/b@x", "a/b@y", "c/d", " "}, []SkillAgent{"claude", "gemini-cli"}, proj)
	var got []string
	for _, c := range *calls {
		got = append(got, strings.Join(c.args, " "))
	}
	want := []string{"--yes skills add a/b -a claude-code gemini-cli -s x y -y", "--yes skills add c/d -a claude-code gemini-cli -y"}
	if !slices.Equal(got, want) {
		t.Fatalf("args = %v", got)
	}
	write(t, filepath.Join(proj.Path, ".agents", ".skill-lock.json"), `{"version":3,"skills":{"z":{"source":" a/b "},"a":{}}}`)
	write(t, filepath.Join(proj.Path, ".agents", "skills", "a", "SKILL.md"), "---\ndescription: \"hi\"\n---\n")
	r := SkillsListRefresh(d, proj)
	if r.LoadFailed || len(r.Items) != 2 || r.Items[0].Name != "a" || *r.Items[0].Description != "hi" || *r.Items[1].Source != "a/b" || len(r.Items[0].EnabledAgents) != 4 {
		t.Fatalf("list = %+v", r)
	}
	if c := SkillsListInstalled(proj); c.Stale || len(c.Items) != 2 {
		t.Fatalf("cache = %+v", c)
	}
	write(t, filepath.Join(proj.Path, ".agents", ".skill-lock.json"), `{"version":2}`)
	if r := SkillsListRefresh(d, proj); !r.LoadFailed || len(r.Items) != 2 {
		t.Fatalf("bad lock = %+v", r)
	}
}

func TestSkillParsers(t *testing.T) {
	out := parseFindOutput("\x1b[38mowner/repo@skill\x1b[0m  1.2K installs\n└ https://skills.sh/owner/repo/skill\n")
	if len(out) != 1 || out[0].Name != "skill" || *out[0].RepoURL != "https://skills.sh/owner/repo/skill" || *out[0].Description != "1.2K installs" {
		t.Fatalf("find = %+v", out)
	}
	list := parseAddList("│  Available Skills\n│\n│    pdf\n│      Read PDF files\n│\n└  done\n", "o/r")
	if len(list) != 1 || list[0].ID != "o/r@pdf" || *list[0].Description != "Read PDF files" {
		t.Fatalf("add list = %+v", list)
	}
	up, fresh := parseCheckOutput("Checking for updates\n2 new skill(s) available: a, b\n- foo update available\n")
	if !slices.Equal(up, []string{"foo"}) || !slices.Equal(fresh, []string{"a", "b"}) {
		t.Fatalf("check = %v %v", up, fresh)
	}
	if _, err := SkillReadFile(t.TempDir(), "../x"); err == nil || err.Error() != "path traversal not allowed" {
		t.Fatal(err)
	}
}

func TestSqzWrapRoundTrip(t *testing.T) {
	root, _ := extconf.Parse([]byte(`{"mcpServers":{"a":{"command":"npx","args":["x"]},"u":{"url":"http://x"}},"projects":{"/p":{"mcpServers":{"b":{"command":"uvx"}}}}}`))
	l := newSqzLedger()
	if ch, err := sqzApplyClaude(root, true, l); err != nil || !ch {
		t.Fatal(ch, err)
	}
	want := `{"mcpServers":{"a":{"command":"sqz-mcp","args":["proxy","--","npx","x"]},"u":{"url":"http://x"},"sqz":{"type":"stdio","command":"sqz-mcp","args":["--transport","stdio"]}},"projects":{"/p":{"mcpServers":{"b":{"command":"sqz-mcp","args":["proxy","--","uvx"]}}}}}`
	if got := extconf.Compact(root); got != want {
		t.Fatalf("wrapped = %s", got)
	}
	if ch, err := sqzApplyClaude(root, false, l); err != nil || !ch {
		t.Fatal(ch, err)
	}
	// The unwrap writes args back even when there were none.
	back := `{"mcpServers":{"a":{"command":"npx","args":["x"]},"u":{"url":"http://x"}},"projects":{"/p":{"mcpServers":{"b":{"command":"uvx","args":[]}}}}}`
	if got := extconf.Compact(root); got != back {
		t.Fatalf("restored = %s", got)
	}
}

func TestSqzCodexAndRtkDisable(t *testing.T) {
	d, h := env2(t)
	stubSpawn(t, func(c cmdSpec) (string, bool) { return c.name + " 1.0", true })
	write(t, filepath.Join(h, ".codex", "config.toml"), "[mcp_servers.a]\ncommand = \"npx\"\n")
	st, err := CompressSqzSet(d, true)
	must(t, err)
	if !st.SqzEnabled || !st.SqzCodex {
		t.Fatalf("status = %+v", st)
	}
	want := "[mcp_servers.a]\nargs = [\n    \"proxy\",\n    \"--\",\n    \"npx\",\n]\ncommand = \"sqz-mcp\"\n\n[mcp_servers.sqz]\nargs = [\n    \"--transport\",\n    \"stdio\",\n]\ncommand = \"sqz-mcp\"\n"
	if got := slurp(filepath.Join(h, ".codex", "config.toml")); !strings.HasSuffix(got, want) { // the hook sync adds notify
		t.Fatalf("toml = %q", got)
	}
	st, err = CompressSqzSet(d, false)
	must(t, err)
	if st.SqzEnabled || strings.Contains(slurp(filepath.Join(h, ".codex", "config.toml")), "sqz") {
		t.Fatalf("off = %+v", st)
	}
	before, after := "mine\n", "mine\n@x\n"
	rec := map[string]fileRec{"AGENTS.md": {Before: &before, After: &after}}
	agentsMd := filepath.Join(h, ".codex", "AGENTS.md")
	write(t, agentsMd, "mine\n@"+filepath.Join(h, ".codex", "RTK.md")+"\nmore\n")
	must(t, rtkCodexDisable(filepath.Join(h, ".codex"), rec))
	if got := slurp(agentsMd); got != "mine\nmore\n" {
		t.Fatalf("agents = %q", got)
	}
}

func TestCompressStats(t *testing.T) {
	d, h := env2(t)
	stubSpawn(t, func(c cmdSpec) (string, bool) {
		switch strings.Join(append([]string{c.name}, c.args...), " ") {
		case "rtk gain -d --format json":
			return `{"summary":{"total_commands":1,"total_input":2,"total_output":3,"total_saved":4,"avg_savings_pct":5},"daily":[{"date":"d","commands":1,"input_tokens":2,"output_tokens":3,"saved_tokens":4,"savings_pct":5.5}]}`, true
		case "sqz gain --days 3650":
			return "01-02 │ x │ 1,234 saved\n", true
		}
		return "", false
	})
	write(t, filepath.Join(h, ".claude", "context-mode", "sessions", "stats-s1.json"), `{"total_calls":2,"kept_out":1,"total_processed":3,"tokens_saved":7,"dollars_saved_session":0.5,"tokens_saved_lifetime":9,"dollars_saved_lifetime":1}`)
	s := CompressStats(d)
	if s.Rtk == nil || s.Rtk.TotalSaved != 4 || len(s.RtkDaily) != 1 || s.Sqz != nil || len(s.SqzDaily) != 1 || s.SqzDaily[0].SavedTokens != 1234 || s.ContextMode.Sessions != 1 {
		t.Fatalf("stats = %+v", s)
	}
	if c := CompressStatsCached(d); c == nil || c.Stats.Rtk.TotalSaved != 4 {
		t.Fatalf("cached = %+v", c)
	}
	if r := ContextModeSessions(); len(r) != 1 || r[0].SessionID != "s1" || r[0].ReductionPct != 33.3 {
		t.Fatalf("sessions = %+v", r)
	}
}

func makeBundle(t *testing.T, dir string) {
	write(t, filepath.Join(dir, ".claude-plugin", "plugin.json"), `{"name":"demo","version":"1.0.0"}`)
	write(t, filepath.Join(dir, "skills", "s1", "SKILL.md"), "root=${CLAUDE_PLUGIN_ROOT}\n")
	write(t, filepath.Join(dir, "agents", "helper.md"), "---\nname: helper\ndescription: helps\n---\nbody\n")
	write(t, filepath.Join(dir, "hooks", "hooks.json"), `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo ${CLAUDE_PLUGIN_ROOT}"}]}],"Notification":[{"hooks":[{"command":"echo n"}]}]}}`)
	write(t, filepath.Join(dir, ".mcp.json"), `{"mcpServers":{"srv":{"command":"${CLAUDE_PLUGIN_ROOT}/bin","args":["a"]}}}`)
	write(t, filepath.Join(dir, "commands", "c.md"), "x")
}

func TestBundleInstallToggleRemove(t *testing.T) {
	d, h := env2(t)
	stubSpawn(t, func(cmdSpec) (string, bool) { return "[]", true })
	src := filepath.Join(h, "src")
	makeBundle(t, src)
	c, err := BundleProbe(d, src)
	must(t, err)
	if len(c) != 1 || c[0].Name != "demo" || c[0].Installed {
		t.Fatalf("probe = %+v", c)
	}
	v, err := BundleInstall(d, src, []string{"claude-code", "codex", "bogus"}, nil)
	must(t, err)
	p := v.Plugins[0]
	if len(v.Warnings) != 0 || p.Version != "1.0.0" || !p.On || !slices.Equal(p.Skills, []string{"s1"}) || !slices.Equal(p.Subagents, []string{"helper"}) || !slices.Equal(p.Servers, []string{"srv"}) || len(p.Left) != 2 {
		t.Fatalf("install = %+v %+v", p, v.Warnings)
	}
	root := filepath.Join(h, ".aidog", "plugins", "demo")
	if got := slurp(filepath.Join(h, ".codex", "skills", "s1", "SKILL.md")); got != "root="+root+"\n" {
		t.Fatalf("skill = %q", got)
	}
	if !strings.Contains(slurp(filepath.Join(h, ".claude.json")), root+"/bin") || !strings.Contains(slurp(filepath.Join(h, ".codex", "hooks.json")), "echo "+root) {
		t.Fatal("mcp or hooks not written")
	}
	_, err = BundleSet(d, "demo", false)
	must(t, err)
	if exists(filepath.Join(h, ".claude", "skills", "s1")) || strings.Contains(slurp(filepath.Join(h, ".claude.json")), "srv") || strings.Contains(slurp(filepath.Join(h, ".codex", "hooks.json")), "echo") {
		t.Fatal("off left parts behind")
	}
	_, err = BundleSet(d, "demo", true)
	must(t, err)
	// A skill the user edited survives removal.
	write(t, filepath.Join(h, ".claude", "skills", "s1", "SKILL.md"), "mine")
	v, err = BundleRemove(d, "demo")
	must(t, err)
	if len(v.Plugins) != 0 || len(v.Warnings) != 1 || v.Warnings[0].Code != "skill_modified" || exists(root) || slurp(filepath.Join(h, ".claude", "skills", "s1", "SKILL.md")) != "mine" {
		t.Fatalf("remove = %+v", v)
	}
	if list, _ := McpList(d); len(list) != 0 {
		t.Fatalf("mcp rows = %+v", list)
	}
}

func TestBundleNativeAndVersions(t *testing.T) {
	d, h := env2(t)
	calls := stubSpawn(t, func(cmdSpec) (string, bool) {
		return `noise [{"id":"a@m","scope":"user","enabled":true,"version":"1.0","installPath":"/x"},{"id":"p@m","scope":"project","projectPath":"/other"}]`, true
	})
	write(t, filepath.Join(h, ".claude", "plugins", "installed_plugins.json"), "{}")
	write(t, filepath.Join(h, ".claude", "plugins", "marketplaces", "m", ".claude-plugin", "marketplace.json"), `{"plugins":[{"name":"a","version":"1.2"}]}`)
	u, err := BundleCheckUpdates(d)
	must(t, err)
	if len(u) != 1 || !u[0].UpdateAvailable || *u[0].Latest != "1.2" {
		t.Fatalf("updates = %+v", u)
	}
	_, err = BundleSet(d, "a@m", false)
	must(t, err)
	if !slices.ContainsFunc(*calls, func(c cmdSpec) bool { return strings.Join(c.args, " ") == "plugin disable a@m --scope user" }) {
		t.Fatalf("calls = %+v", *calls)
	}
	if !versionIsNewer("1.10", "1.9") || versionIsNewer("1.0.0", "1.0") || !versionIsNewer("b", "a") {
		t.Fatal("version compare")
	}
}

func TestCodexPlugins(t *testing.T) {
	env2(t)
	stubSpawn(t, func(c cmdSpec) (string, bool) {
		if c.args[1] == "marketplace" {
			return `x {"marketplaces":[{"name":"m","root":"/r","marketplaceSource":{"source":"s"}}]}`, true
		}
		return `{"installed":[{"pluginId":"b","enabled":true},{"pluginId":"a"}]}`, true
	})
	v, err := CodexPlugins()
	must(t, err)
	if len(v.Installed) != 2 || v.Installed[0].PluginID != "a" || v.Marketplaces[0].Source != "s" {
		t.Fatalf("view = %+v", v)
	}
}

func TestProfileSaveApply(t *testing.T) {
	d, h := env2(t)
	write(t, filepath.Join(h, ".claude", "settings.json"), "one")
	insertGroup := `INSERT INTO "group" (name, group_key, routing_mode, auto_from_platform, sort_order, created_at, updated_at) VALUES (?, ?, '"load_balance"', '', 0, 1, 1)`
	_, err := d.Platform.Write.Exec(insertGroup, "g1", "k1")
	must(t, err)
	if _, err := ProfileSave(d, "../x", false); err == nil {
		t.Fatal("name accepted")
	}
	_, err = ProfileSave(d, "p1", false)
	must(t, err)
	if _, err := ProfileSave(d, "p1", false); err == nil || !strings.HasPrefix(err.Error(), "profile already exists: p1") {
		t.Fatal(err)
	}
	write(t, filepath.Join(h, ".claude", "settings.json"), "two")
	write(t, filepath.Join(h, ".claude", "config.json"), "{}")
	write(t, filepath.Join(h, ".aidog", "settings.g2.json"), "{}")
	_, err = d.Platform.Write.Exec(insertGroup, "g2", "k2")
	must(t, err)
	dry, err := ProfileApply(d, "p1", true)
	must(t, err)
	var got []string
	for _, i := range dry {
		got = append(got, i.Op+" "+i.Target)
	}
	want := []string{"update claude_settings_json", "skip claude_config_json", "delete aidog_settings:settings.g2.json", "update db:groups"}
	if !slices.Equal(got, want) || slurp(filepath.Join(h, ".claude", "settings.json")) != "two" {
		t.Fatalf("dry = %v", got)
	}
	out, err := ProfileApply(d, "p1", false)
	must(t, err)
	for _, i := range out {
		if i.Error != nil {
			t.Fatal(*i.Error)
		}
	}
	var n int
	must(t, d.Platform.Read.QueryRow(`SELECT COUNT(*) FROM "group" WHERE deleted_at = 0 AND group_key = 'k2'`).Scan(&n))
	if n != 0 || slurp(filepath.Join(h, ".claude", "settings.json")) != "one" || exists(filepath.Join(h, ".aidog", "settings.g2.json")) {
		t.Fatal("not restored")
	}
	list, err := ProfileList()
	must(t, err)
	if len(list) != 1 || list[0].Name != "p1" {
		t.Fatalf("list = %+v", list)
	}
	must(t, ProfileDelete("p1"))
	if err := ProfileDelete("p1"); err == nil || err.Error() != "profile not found: p1" {
		t.Fatal(err)
	}
}
