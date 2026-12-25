package plugin

// Rust plugin_cmd/builtin.rs, missing.rs, the builtin tests of test_plugin_cmd.rs and
// middleware_hooks.rs.

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The embedded packages are a copy of the repository's plugins/.
func TestEmbeddedMatchesPlugins(t *testing.T) {
	ids := []string{}
	entries, err := builtinFS.ReadDir("builtin")
	must(t, err)
	for _, e := range entries {
		if e.IsDir() {
			ids = append(ids, e.Name())
		}
	}
	want := slices.Sorted(slices.Values(builtinIDs))
	if !slices.Equal(ids, want) {
		t.Errorf("embedded %v, built-in ids %v", ids, want)
	}
	must(t, fs.WalkDir(builtinFS, "builtin", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		got, _ := builtinFS.ReadFile(path)
		repo, err := os.ReadFile(filepath.Join("../../plugins", strings.TrimPrefix(path, "builtin/")))
		if err != nil || !bytes.Equal(got, repo) {
			t.Errorf("%s differs from plugins/: %v", path, err)
		}
		return nil
	}))
}

// The id list matches Rust's aidog_core/build.rs::BUILTIN_IDS, plus the date rewrite package Rust
// still seeds from the host (decision of 2026-12-25).
func TestBuiltinIDsMatchRust(t *testing.T) {
	src, err := os.ReadFile("../../src-tauri/crates/aidog_core/build.rs")
	must(t, err)
	_, list, ok := strings.Cut(string(src), "BUILTIN_IDS")
	if !ok {
		t.Fatal("BUILTIN_IDS not found")
	}
	_, list, _ = strings.Cut(list, "= &[")
	list, _, _ = strings.Cut(list, "];")
	var rust []string
	for i, part := range strings.Split(list, "\"") {
		if i%2 == 1 {
			rust = append(rust, part)
		}
	}
	if !slices.Equal(rust, slices.DeleteFunc(slices.Clone(builtinIDs), func(id string) bool { return id == "mw-date-rewrite" })) {
		t.Errorf("rust %v, go %v", rust, builtinIDs)
	}
}

func TestBuiltinSignaturesAndCodes(t *testing.T) {
	key, err := OfficialPublicKey()
	must(t, err)
	codes := map[string]bool{}
	for _, id := range builtinIDs {
		data, sig := builtinPackage(id)
		if err := verifySignature(data, sig, key); err != nil {
			t.Errorf("%s: %v", id, err)
		}
		man, err := ParseManifest(data)
		if err != nil || man.ID != id {
			t.Errorf("%s: %v", id, err)
			continue
		}
		for _, e := range man.Entries {
			if e.Kind == "platform" {
				codes[e.Code] = true
			}
		}
	}
	if !slices.Equal(sortedKeys(codes), sortedKeys(builtinCodes())) {
		t.Errorf("reserved codes %v", sortedKeys(builtinCodes()))
	}
}

// Every repository package parses and installs under a test signature.
func TestEveryRepoPackageInstalls(t *testing.T) {
	m := testManager(t)
	paths, err := filepath.Glob("../../plugins/*/package.json")
	must(t, err)
	if len(paths) < 42 {
		t.Fatalf("only %d packages", len(paths))
	}
	key := officialTest.public(t)
	for _, p := range paths {
		data, err := os.ReadFile(p)
		must(t, err)
		source := "official_catalog"
		if isBuiltinID(filepath.Base(filepath.Dir(p))) {
			source = "builtin"
		}
		switchLock.Lock()
		_, err = m.install(request{data: data, sig: ptr(officialTest.sign(data)), key: key, source: source})
		switchLock.Unlock()
		if err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
}

// zhipu is the embedded package renumbered.
func zhipu(t *testing.T, version string) []byte {
	t.Helper()
	data, _ := builtinPackage("zhipu")
	head, rest, ok := strings.Cut(string(data), `"version": "`)
	if !ok {
		t.Fatal("no version")
	}
	_, rest, _ = strings.Cut(rest, `"`)
	return []byte(head + `"version": "` + version + `"` + rest)
}

func installZhipu(t *testing.T, m *Manager, version string) *Report {
	t.Helper()
	b := zhipu(t, version)
	r, err := m.installBuiltin(b, officialTest.sign(b), officialTest.public(t))
	must(t, err)
	return r
}

func TestBuiltinInstallRules(t *testing.T) {
	m := testManager(t)
	b := zhipu(t, "9.0.0")
	_, err := m.installBuiltin(b, officialTest.sign(zhipu(t, "9.9.9")), officialTest.public(t))
	wantErr(t, err, "signature")
	if versionOf(t, m, "zhipu") != "" {
		t.Fatal("installed with a bad signature")
	}
	r := installZhipu(t, m, "9.0.0")
	if r == nil || !r.Official || sourceOf(t, m, "zhipu") != "builtin" || !summaries(t, m)[0].Enabled {
		t.Fatalf("first install %+v", r)
	}
	if n := count(t, m, "SELECT COUNT(*) FROM platform_preset WHERE source = 'builtin' AND deleted_at = 0 AND code IN ('glm','glm_coding','glm_en','glm_coding_en')"); n != 4 {
		t.Errorf("preset rows %d", n)
	}
	if ids, _ := m.InstalledPlatformIDs(); len(ids) != 0 {
		t.Errorf("platform rows created %v", ids)
	}
	before, _ := getPackage(m.d, "zhipu")
	if installZhipu(t, m, "9.0.0") != nil {
		t.Error("same version reinstalled")
	}
	if after, _ := getPackage(m.d, "zhipu"); after.UpdatedAt != before.UpdatedAt {
		t.Error("row written")
	}
	must(t, m.SetEnabled("zhipu", false))
	if installZhipu(t, m, "9.0.2") == nil || versionOf(t, m, "zhipu") != "9.0.2" || summaries(t, m)[0].Enabled {
		t.Error("upgrade must apply and keep the package disabled")
	}
	exec(t, m, "UPDATE plugin_package SET install_source = 'official_catalog' WHERE id = 'zhipu'")
	if installZhipu(t, m, "9.0.1") != nil || versionOf(t, m, "zhipu") != "9.0.2" || sourceOf(t, m, "zhipu") != "official_catalog" {
		t.Error("downgraded")
	}
}

func TestBuiltinReserved(t *testing.T) {
	m := testManager(t)
	installZhipu(t, m, "9.0.0")
	wantErr(t, m.Uninstall("zhipu"), "builtin_not_removable")
	_, err := m.UninstallImpact("zhipu")
	wantErr(t, err, "builtin_not_removable")
	spoof := zhipu(t, "9.0.3")
	for _, data := range [][]byte{spoof, []byte(strings.Replace(string(spoof), `"id": "zhipu"`, `"id": "acme"`, 1))} {
		dir := t.TempDir()
		must(t, os.WriteFile(filepath.Join(dir, packageFile), data, 0o644))
		must(t, os.WriteFile(filepath.Join(dir, sigFile), []byte(officialTest.sign(data)), 0o644))
		_, err := installDir(t, m, dir)
		wantErr(t, err, "builtin_reserved")
	}
}

func TestInstallBuiltinAll(t *testing.T) {
	m := testManager(t)
	matchesKey := func() bool {
		var c string
		must(t, m.d.Main.Read.QueryRow("SELECT conditions FROM middleware_rule WHERE name = '内置·云厂商密钥脱敏'").Scan(&c))
		var cond struct{ Children []struct{ Pattern string } }
		must(t, json.Unmarshal([]byte(c), &cond))
		return regexp.MustCompile(cond.Children[0].Pattern).MatchString("token sk-ant-api03-abcdefghijklmnopqrstuvwx")
	}
	exec(t, m, "UPDATE middleware_rule SET user_modified = 1, description = 'user description', enabled = 1 WHERE priority = 32 AND is_builtin = 1")
	edited := count(t, m, "SELECT id FROM middleware_rule WHERE description = 'user description'")
	if matchesKey() {
		t.Fatal("prefix present before the packages")
	}
	must(t, m.InstallBuiltinMiddleware())
	must(t, m.InstallBuiltin())
	must(t, m.InstallBuiltinMiddleware())
	for _, id := range builtinIDs {
		if versionOf(t, m, id) == "" || sourceOf(t, m, id) != "builtin" {
			t.Errorf("%s not installed as built-in", id)
		}
	}
	if !matchesKey() {
		t.Error("the secret rule lacks the package key prefixes")
	}
	if n := count(t, m, "SELECT COUNT(*) FROM plugin_middleware_rule"); n != 18 {
		t.Errorf("plugin rules %d", n)
	}
	if n := count(t, m, "SELECT COUNT(*) FROM middleware_rule WHERE id = ? AND is_builtin = 0 AND enabled = 1 AND description = 'user description'", edited); n != 1 {
		t.Error("the edited rule was not kept as the user's")
	}
	if count(t, m, "SELECT COUNT(*) FROM middleware_rule WHERE priority IN (33, 35)") != 0 {
		t.Error("retired rules left")
	}
}

func TestMissingPlatforms(t *testing.T) {
	m := testManager(t)
	for _, code := range []string{"openrouter", "glm", "mock", "my-custom"} {
		must(t, createPlatformRow(m.d, code, "[]", false))
	}
	missing := func() string {
		list, err := m.MissingPlatforms()
		must(t, err)
		return string(encodeJSON(list))
	}
	if got := missing(); got != `[{"code":"glm","package_id":"zhipu"},{"code":"openrouter","package_id":"openrouter"}]` {
		t.Errorf("before %s", got)
	}
	installZhipu(t, m, "9.0.0")
	if got := missing(); got != `[{"code":"openrouter","package_id":"openrouter"}]` {
		t.Errorf("after %s", got)
	}
}

// ---- WASM middleware hooks ----

// verdictModule answers every call with the same verdict.
func verdictModule(verdict string) []byte {
	n := byte(len(verdict))
	module := []byte{0, 97, 115, 109, 1, 0, 0, 0, 1, 12, 2, 96, 1, 127, 1, 127, 96, 2, 127, 127, 1, 126, 3, 3, 2, 0, 1, 5, 3, 1, 0, 1,
		7, 24, 3, 6, 109, 101, 109, 111, 114, 121, 2, 0, 5, 97, 108, 108, 111, 99, 0, 0, 3, 114, 117, 110, 0, 1,
		10, 12, 2, 5, 0, 65, 128, 32, 11, 4, 0, 66, n, 11,
		11, 6 + n, 1, 0, 65, 0, 11, n}
	return append(module, verdict...)
}

func hook(t *testing.T, phase, verdict string) []loadedHook {
	t.Helper()
	rt, err := newRuntime(verdictModule(verdict), []string{"run"})
	must(t, err)
	return []loadedHook{{"test", phase, "run", rt}}
}

func TestHookVerdicts(t *testing.T) {
	const rewrite = `{"action":"rewrite","pointer":"/text","replacement":"masked"}`
	body := map[string]any{"model": "demo", "text": "original"}
	changed := false
	if v := applyHooks(hook(t, Outbound, rewrite), Outbound, "demo", nil, body, nil, &changed); v != nil || !changed || body["text"] != "masked" {
		t.Errorf("rewrite: %v %v %v", v, changed, body)
	}
	for _, c := range []struct {
		verdict, phase string
		ends           bool
	}{
		{`{"action":"block"}`, InboundGroup, true}, {`{"action":"block"}`, Outbound, false},
		{`{"action":"classify","retryable":false}`, PhaseClassify, true}, {`{"action":"classify","retryable":false}`, InboundGroup, false},
		{rewrite, PhaseClassify, false},
	} {
		body, changed := map[string]any{"text": "original"}, false
		v := applyHooks(hook(t, c.phase, c.verdict), c.phase, "demo", nil, body, nil, &changed)
		if (v != nil) != c.ends || changed {
			t.Errorf("%s in %s: %+v changed=%v", c.verdict, c.phase, v, changed)
		}
	}
	for _, bad := range []string{`{"action":"rewrite","pointer":"/content","replacement":"ok","x":1}`, `{"action":"rewrite"}`, `[1]`} {
		if _, ok := parseVerdict([]byte(bad)); ok {
			t.Errorf("accepted %s", bad)
		}
	}
	other := map[string]any{"model": "demo"}
	if rewriteText(other, "/model", "x") {
		t.Error("rewrote a field that is not content or text")
	}
}

// An installed hooks package is loaded, runs, and is dropped when disabled.
func TestHookPackage(t *testing.T) {
	m := testManager(t)
	module := verdictModule(`{"action":"block"}`)
	d := pkg("acmehook")
	e := middlewareEntry("filter", "hooks")
	e["wasm"] = wasm("filter.wasm", "1", sha256Hex(module))
	e["config"] = doc{"hooks": []any{doc{"phase": "inbound_group", "binding": "run"}}}
	d["entries"] = []any{e}
	dir := writePackage(t, d)
	must(t, os.WriteFile(filepath.Join(dir, "filter.wasm"), module, 0o644))
	_, err := installDir(t, m, dir)
	must(t, err)
	t.Cleanup(func() { loadedHooks.Store(nil) })
	if blocked, _ := ApplyRequest(InboundGroup, "demo", map[string]any{}, nil); !blocked || !HasPhase(InboundGroup) || HasPhase(Outbound) {
		t.Error("hook not loaded")
	}
	must(t, m.SetEnabled("acmehook", false))
	if HasPhase(InboundGroup) {
		t.Error("disabled hook still loaded")
	}
}
