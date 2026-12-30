package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// No test may start a real program or reach the network: both seams fail unless a test replaces them.
func TestMain(m *testing.M) {
	run = func(_ string, argv []string) (output, error) {
		panic("unfaked command: " + strings.Join(argv, " "))
	}
	runtimePath = func() string { return "" }
	npmRegistry = "http://127.0.0.1:1"
	os.Exit(m.Run())
}

// fake answers commands from the table by their space-joined argv (absent: cannot start) and records them.
func fake(t *testing.T, path string, table map[string]output) *[]string {
	t.Helper()
	calls := &[]string{}
	oldRun, oldPath, oldCache := run, runtimePath, latestCache
	run = func(p string, argv []string) (output, error) {
		line := strings.Join(argv, " ")
		if p != "" {
			line = "PATH=" + p + " " + line
		}
		*calls = append(*calls, line)
		if o, ok := table[strings.Join(argv, " ")]; ok {
			return o, nil
		}
		return output{}, errNotFound
	}
	runtimePath = func() string { return path }
	latestCache = map[string]cached{}
	t.Cleanup(func() { run, runtimePath, latestCache = oldRun, oldPath, oldCache })
	return calls
}

var errNotFound = ioError(os.ErrNotExist)

func str(s string) *string { return &s }

func same(t *testing.T, got, want any) {
	t.Helper()
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Errorf("got  %s\nwant %s", g, w)
	}
}

func TestExtractVersion(t *testing.T) {
	for in, want := range map[string]*string{
		"2.1.156": str("2.1.156"), "claude 2.1.156 (build abc)": str("2.1.156"),
		"2.1.156-beta.1": str("2.1.156-beta.1"), "0.1.2505172116": str("0.1.2505172116"),
		"cli 2.1.156+build.5": str("2.1.156+build.5"), "v1.2": nil, "no version here": nil, "1.2.3.": str("1.2.3."),
	} {
		if got := extractVersion(in); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v", in, got)
		}
	}
}

func TestInferSource(t *testing.T) {
	for path, want := range map[string]string{
		"/home/u/.nvm/versions/node/v20/bin/claude": "nvm", "/opt/homebrew/Cellar/claude/1.0/bin/claude": "homebrew",
		"/opt/homebrew/bin/claude": "homebrew", "/Users/u/.volta/bin/claude": "volta", "/tmp/fnm_multishells/1/bin/x": "fnm",
		"/u/.local/share/mise/x": "mise", "/u/.bun/bin/x": "bun", "/u/pnpm/x": "pnpm", `C:\Users\u\scoop\shims\claude.exe`: "scoop",
		"/u/Library/Python/3/bin/x": "pip", "/Users/u/.local/share/claude/versions/2.1.156/claude": "native",
		"/u/.local/bin/x": "npm-global", "/usr/local/n/bin/x": "npm-global", "/usr/local/bin/claude": "system",
	} {
		if got := inferSource(path); got != want {
			t.Errorf("%s: %q want %q", path, got, want)
		}
	}
}

func TestIsConflicting(t *testing.T) {
	a := Installation{Path: "/a", Version: str("1.0.0"), Runnable: true}
	for _, c := range []struct {
		list []Installation
		want bool
	}{
		{[]Installation{a}, false},
		{[]Installation{a, a}, false},
		{[]Installation{a, {Version: str("2.0.0"), Runnable: true}}, true},
		{[]Installation{a, {}}, true},
	} {
		if isConflicting(c.list) != c.want {
			t.Errorf("%+v: want %v", c.list, c.want)
		}
	}
}

func TestUpdateArgv(t *testing.T) {
	check := func(tool, source, argv, manual string) {
		got, reason := updateArgv(tool, source)
		if strings.Join(got, " ") != argv || reason != manual {
			t.Errorf("%s/%s: %q %q", tool, source, got, reason)
		}
	}
	for _, src := range []string{"npm-global", "nvm", "fnm", "volta", "mise", "bun", "pnpm"} {
		check("claude", src, "npm install -g @anthropic-ai/claude-code@latest", "")
		check("codex", src, "npm install -g @openai/codex@latest", "")
		check("pi", src, "npm install -g --ignore-scripts @earendil-works/pi-coding-agent@latest", "")
	}
	check("claude", "homebrew", "brew upgrade --cask claude-code", "")
	check("codex", "homebrew", "brew upgrade --cask codex", "")
	check("pi", "homebrew", "", "manual: no homebrew cask for tool")
	check("other", "nvm", "", "manual: no npm package for tool")
	for _, src := range []string{"native", "pip", "scoop", "system", "totally-unknown"} {
		check("claude", src, "", "manual: unsupported install source")
	}
}

func TestHasUpdate(t *testing.T) {
	yes, no := true, false
	for _, c := range []struct {
		local, latest string
		want          *bool
	}{
		{"1.0.0", "2.0.0", &yes}, {"2.0.0", "2.0.0", &no}, {"3.0.0", "2.0.0", &no}, {"1.0.0-beta.1", "1.0.0", &yes},
		{"1.0.0", "0.1.2505172116", &no}, {"not-semver", "1.0.0", nil}, {"1.0.0", "also-not", nil},
		{"1.0.0", "1.0.0+1", &yes}, {"1.0.0-2", "1.0.0-10", &yes}, {"1.0.0-10", "1.0.0-a", &yes},
		{"1.0.0-a", "1.0.0-a.1", &yes}, {"01.0.0", "2.0.0", nil}, {"1.2.3.", "2.0.0", nil},
	} {
		if got := hasUpdate(c.local, c.latest); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s<%s: %v", c.local, c.latest, got)
		}
	}
}

func TestRunCheckedMessages(t *testing.T) {
	fake(t, "", map[string]output{"ok": {stderr: "noise"}, "bad": {stdout: "o", stderr: " boom\n", code: 3}, "out": {stdout: "stdout only\n", stderr: " \n", code: 1}})
	for argv, want := range map[string]string{"ok": "", "bad": "label failed: boom", "out": "label failed: stdout only", "missing": "spawn label: " + errNotFound.Error()} {
		got := ""
		if err := runChecked("", []string{argv}, "label"); err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("%s: %q want %q", argv, got, want)
		}
	}
}

// script writes a local shell fixture.
func script(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// real uses the real runner for absolute fixture paths only.
func real(t *testing.T, dir string) {
	old := run
	run = func(path string, argv []string) (output, error) {
		if !strings.HasPrefix(argv[0], dir) {
			panic("not a fixture: " + argv[0])
		}
		return execRun(path, argv)
	}
	t.Cleanup(func() { run = old })
}

func TestRunUpdate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runs sh scripts")
	}
	dir := t.TempDir()
	real(t, dir)
	out, err := runUpdate(10*time.Second, "", []string{script(t, dir, "ok", "echo updated; echo noise >&2\n")})
	if err != nil || out != "updated\nnoise\n" {
		t.Errorf("ok: %q %v", out, err)
	}
	fail := func(body string, timeout time.Duration, path, want string) {
		_, err := runUpdate(timeout, path, []string{script(t, dir, "f", body)})
		if err == nil || err.Error() != want {
			t.Errorf("%q: %v", body, err)
		}
	}
	fail("echo boom >&2; exit 3\n", 10*time.Second, "", "exit 3: boom")
	fail("kill -9 $$\n", 10*time.Second, "", "exit signal: ")
	fail("exec /bin/sleep 2\n", 300*time.Millisecond, "", "timeout after 0s")
	fail("echo \"PATH=$PATH\"; exit 1\n", 10*time.Second, "aidog-test-path", "exit 1: PATH=aidog-test-path")
	fail("i=0; while [ $i -lt 60 ]; do echo aaaaaaaaaaaaaaaaaa; i=$((i+1)); done; exit 7\n", 10*time.Second, "",
		"exit 7: "+tail400(strings.TrimSpace(strings.Repeat("aaaaaaaaaaaaaaaaaa\n", 60))))
	if n := len([]rune(tail400(strings.Repeat("中", 500)))); n != 400 {
		t.Errorf("tail: %d", n)
	}
	if _, err := runUpdate(time.Second, "", nil); err == nil || err.Error() != "empty argv" {
		t.Errorf("empty: %v", err)
	}
	if _, err := runUpdate(time.Second, "", []string{filepath.Join(dir, "missing")}); err == nil || err.Error() != "spawn failed: No such file or directory (os error 2)" {
		t.Errorf("spawn: %v", err)
	}
}

func TestVersionAtAndCanonical(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runs sh scripts")
	}
	dir := t.TempDir()
	real(t, dir)
	bin := script(t, dir, "tool", "echo 'fake-tool 1.2.3'\n")
	same(t, versionAt(bin), str("1.2.3"))
	same(t, versionAt(filepath.Join(dir, "missing")), nil)
	link := filepath.Join(dir, "link")
	if err := os.Symlink(bin, link); err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(bin)
	if canonical(link) != want || canonical(link+"nope") != link+"nope" {
		t.Errorf("canonical: %s %s", canonical(link), canonical(link+"nope"))
	}
}

// machine is claude twice (nvm default, homebrew older), codex broken, pi absent.
func machine() map[string]output {
	return map[string]output{
		"claude --version":                 {stdout: "2.0.0 (Claude Code)\n"},
		"which claude":                     {stdout: "/x/.nvm/bin/claude\n"},
		"which -a claude":                  {stdout: "/x/homebrew/bin/claude\n /x/.nvm/bin/claude \n/x/.nvm/bin/claude\n"},
		"/x/.nvm/bin/claude --version":     {stdout: "2.0.0 (Claude Code)\n"},
		"/x/homebrew/bin/claude --version": {stderr: "1.0.0\n"},
		"codex --version":                  {code: 1},
		"which codex":                      {stdout: "/x/codex\n"},
		"which -a codex":                   {stdout: "/x/codex\n"},
		"/x/codex --version":               {code: 1},
		"which pi":                         {code: 1},
		"which -a pi":                      {code: 1},
	}
}

func TestCheckVersionsAndConflicts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fakes which, not where")
	}
	calls := fake(t, "/p", machine())
	same(t, CheckVersions(), []ToolStatus{
		{Name: "claude", Installed: true, Version: str("2.0.0"), Path: str("/x/.nvm/bin/claude"), Conflict: true},
		{Name: "codex", Installed: true, Path: str("/x/codex"), Broken: true},
		{Name: "pi"},
	})
	// Installed binaries are probed by their own path without the merged PATH.
	for _, want := range []string{"PATH=/p claude --version", "PATH=/p which claude", "PATH=/p which -a claude", "/x/.nvm/bin/claude --version"} {
		if !slices.Contains(*calls, want) {
			t.Errorf("missing call %q in %q", want, *calls)
		}
	}
	same(t, DiagnoseConflicts(), []Conflict{
		{Tool: "claude", IsConflicting: true, Suggestion: "建议保留 PATH 默认 (/x/.nvm/bin/claude) 并卸载其他安装，避免版本遮蔽；可用 `npm uninstall -g` / `brew uninstall` 等对应 source 命令清理。", Installations: []Installation{
			{Path: "/x/.nvm/bin/claude", Version: str("2.0.0"), Runnable: true, Source: "nvm", IsPathDefault: true},
			{Path: "/x/homebrew/bin/claude", Version: str("1.0.0"), Runnable: true, Source: "homebrew"},
		}},
		{Tool: "codex", Installations: []Installation{{Path: "/x/codex", Source: "system", IsPathDefault: true}}},
	})
}

func TestSuggestions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fakes which, not where")
	}
	fake(t, "", map[string]output{"which -a claude": {stdout: "/a\n/b\n"}, "/a --version": {stdout: "1.0.0"}, "/b --version": {stdout: "1.0.0"}, "which -a pi": {stdout: "/c\n/d\n"}, "/c --version": {stdout: "1.0.0"}})
	got := DiagnoseConflicts()
	if len(got) != 2 || got[0].Suggestion != "多处安装但版本一致且均可运行，无需处理。" || got[1].Suggestion != "多处安装版本分歧或运行态混合，建议卸载旧版本以避免遮蔽。" {
		t.Errorf("%+v", got)
	}
	fake(t, "", map[string]output{})
	same(t, DiagnoseConflicts(), []Conflict{})
}

func registry(t *testing.T, status int, body string) *[]string {
	paths := &[]string{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*paths = append(*paths, r.URL.EscapedPath())
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	old := npmRegistry
	npmRegistry = s.URL
	t.Cleanup(func() { s.Close(); npmRegistry = old })
	return paths
}

func TestCheckUpdatesFetchesThenCaches(t *testing.T) {
	fake(t, "", machine())
	paths := registry(t, 200, `{"version":"3.0.0"}`)
	yes := true
	for range 2 {
		got := CheckUpdates(nil)
		same(t, got[0].LatestVersion, str("3.0.0"))
		same(t, got[0].HasUpdate, &yes)
		same(t, got[2], ToolStatus{Name: "pi", LatestVersion: str("3.0.0")})
	}
	want := []string{"/@anthropic-ai/claude-code/latest", "/@openai/codex/latest", "/@earendil-works/pi-coding-agent/latest"}
	if !slices.Equal(*paths, want) {
		t.Errorf("requests: %q", *paths)
	}
}

func TestCheckUpdatesFailedFetch(t *testing.T) {
	for _, c := range []struct {
		status int
		body   string
	}{{500, `{"version":"1.0.0"}`}, {200, "x"}, {200, `{"version":1}`}} {
		fake(t, "", machine())
		registry(t, c.status, c.body)
		got := CheckUpdates(nil)
		if got[0].LatestVersion != nil || got[0].HasUpdate != nil || len(latestCache) != 0 {
			t.Errorf("%v: %+v", c, got[0])
		}
	}
}

func TestInstallAndUpgradeCommands(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fakes the bash installer")
	}
	const native = "bash -c tmp=$(mktemp) && curl -fsSL https://claude.ai/install.sh -o $tmp && bash $tmp; status=$?; rm -f $tmp; exit $status"
	const claude, codex, pi = "npm i -g @anthropic-ai/claude-code@latest", "npm i -g @openai/codex@latest", "npm i -g --ignore-scripts @earendil-works/pi-coding-agent@latest"
	ok, bad := output{}, output{code: 1, stderr: "no"}
	for _, c := range []struct {
		f     func(string) error
		tool  string
		table map[string]output
		calls []string
		err   string
	}{
		{Install, "claude", map[string]output{native: ok}, []string{native}, ""},
		{Install, "claude", map[string]output{native: bad, claude: ok}, []string{native, claude}, ""},
		{Install, "claude", map[string]output{claude: bad}, []string{native, claude}, "claude install (npm) failed: no"},
		{Install, "codex", map[string]output{codex: ok}, []string{codex}, ""},
		{Install, "pi", map[string]output{pi: bad}, []string{pi}, "pi install (npm) failed: no"},
		{Install, "powershell", nil, nil, "unsupported tool: powershell"},
		{Upgrade, "claude", map[string]output{"claude update": ok}, []string{"claude update"}, ""},
		{Upgrade, "claude", map[string]output{"claude update": bad, claude: ok}, []string{"claude update", claude}, ""},
		{Upgrade, "claude", map[string]output{claude: bad}, []string{"claude update", claude}, "claude upgrade (npm) failed: no"},
		{Upgrade, "codex", map[string]output{"codex update": ok}, []string{"codex update"}, ""},
		{Upgrade, "codex", map[string]output{codex: bad}, []string{"codex update", "npm uninstall -g @openai/codex", codex}, "codex upgrade (npm reinstall) failed: no"},
		{Upgrade, "pi", map[string]output{"pi update --self": ok}, []string{"pi update --self"}, ""},
		{Upgrade, "pi", map[string]output{pi: ok}, []string{"pi update --self", pi}, ""},
		{Upgrade, "npm", nil, nil, "unsupported tool: npm"},
	} {
		calls := fake(t, "/p", c.table)
		got := ""
		if err := c.f(c.tool); err != nil {
			got = err.Error()
		}
		var want []string
		for _, l := range c.calls {
			want = append(want, "PATH=/p "+l)
		}
		if got != c.err || !slices.Equal(*calls, want) {
			t.Errorf("%s: err %q calls %q", c.tool, got, *calls)
		}
	}
}

func TestAgentUpdate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fakes which, not where")
	}
	table := machine()
	table["npm install -g @anthropic-ai/claude-code@latest"] = output{stdout: "added 1\n", stderr: "warn\n"}
	calls := fake(t, "/p", table)
	registry(t, 200, `{"version":"2.0.0"}`)
	no := false
	got := AgentUpdateCheck(nil)
	same(t, got[0], UpdateStatus{Tool: "claude", Installed: true, Version: str("2.0.0"), LatestVersion: str("2.0.0"), HasUpdate: &no, Source: str("nvm"), Updatable: true})
	same(t, got[1], UpdateStatus{Tool: "codex", Installed: true, LatestVersion: str("2.0.0"), Source: str("system"), ManualHint: str("manual: unsupported install source")})
	same(t, got[2], UpdateStatus{Tool: "pi", LatestVersion: str("2.0.0")})

	r, err := AgentUpdateApply("claude")
	if err != nil {
		t.Fatal(err)
	}
	same(t, r, UpdateResult{Tool: "claude", Source: "nvm", BeforeVersion: str("2.0.0"), AfterVersion: str("2.0.0"), Success: true, Message: "added 1\nwarn"})
	if !slices.Contains(*calls, "PATH=/p npm install -g @anthropic-ai/claude-code@latest") {
		t.Errorf("calls: %q", *calls)
	}
	for tool, want := range map[string]string{"brew": "unsupported tool: brew", "pi": "pi not installed", "codex": "manual: unsupported install source"} {
		if _, err := AgentUpdateApply(tool); err == nil || err.Error() != want {
			t.Errorf("%s: %v", tool, err)
		}
	}
}
