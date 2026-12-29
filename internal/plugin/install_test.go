package plugin

// Sideload installs, versions, WASM modules.

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// echoModule exports memory, alloc (returns 0) and run, which returns its input unchanged.
var echoModule = []byte{0, 97, 115, 109, 1, 0, 0, 0, 1, 12, 2, 96, 1, 127, 1, 127, 96, 2, 127, 127, 1, 126, 3, 3, 2, 0, 1, 5, 3, 1, 0, 1, 7, 24, 3, 6,
	109, 101, 109, 111, 114, 121, 2, 0, 5, 97, 108, 108, 111, 99, 0, 0, 3, 114, 117, 110, 0, 1, 10, 12, 2, 4, 0, 65, 0, 11, 5, 0, 32, 1, 173, 11}

// otherModule is echoModule with a trailing custom section.
var otherModule = append(append([]byte{}, echoModule...), 0, 3, 1, 120, 0)

// wasmPkg is sample@version whose sample/demo entry converts requests with module.
func wasmPkg(version string, module []byte) doc {
	d := with(pkg("sample", "sample/demo"), "version", version)
	e := entry(d, 0)
	e["wasm"], e["exports"] = wasm("adapter.wasm", "1", sha256Hex(module)), []any{"run"}
	contract := []any{}
	for _, op := range operations {
		for _, f := range clientFormats {
			c := doc{"endpoint": "default/0", "operation": op, "client_format": f, "state": "unsupported"}
			if op == "convert_request" && f == "default" {
				c["state"], c["binding"] = "supported", "run"
			}
			contract = append(contract, c)
		}
	}
	e["contract"] = contract
	return d
}

func writeWasm(t *testing.T, d doc, module []byte) string {
	t.Helper()
	dir := writePackage(t, d)
	must(t, os.WriteFile(filepath.Join(dir, "adapter.wasm"), module, 0o644))
	return dir
}

func install2(t *testing.T, m *Manager, dir string) error {
	t.Helper()
	_, err := installDir(t, m, dir)
	return err
}

func echo(t *testing.T, m *Manager) {
	t.Helper()
	out, ok, err := m.AdaptInstalled("sample/demo", "default/0", "convert_request", "default", map[string]any{"message": "hello"})
	must(t, err)
	if !ok || string(encodeJSON(out)) != `{"message":"hello"}` {
		t.Errorf("adapt %v %v", out, ok)
	}
}

func TestWasmInstallAndAdapt(t *testing.T) {
	m := testManager(t)
	must(t, install2(t, m, writeWasm(t, wasmPkg("1.0.0", echoModule), echoModule)))
	saved, err := os.ReadFile(filepath.Join(m.root, "platform/sample/1.0.0/adapter.wasm"))
	must(t, err)
	if string(saved) != string(echoModule) {
		t.Error("module bytes changed")
	}
	echo(t, m)
	_, _, err = m.AdaptInstalled("sample/demo", "default/0", "convert_response", "default", map[string]any{})
	wantErr(t, err, "Unsupported")

	bad := wasmPkg("2.0.0", echoModule)
	entry(bad, 0)["wasm"].(doc)["interface_version"] = "2"
	wantErr(t, install2(t, m, writeWasm(t, bad, echoModule)), "interface_version")
	missing := wasmPkg("2.0.0", echoModule)
	entry(missing, 0)["exports"] = []any{"missing"}
	for _, c := range entry(missing, 0)["contract"].([]any) {
		if c.(doc)["state"] == "supported" {
			c.(doc)["binding"] = "missing"
		}
	}
	wantErr(t, install2(t, m, writeWasm(t, missing, echoModule)), "missing function export")
	wantErr(t, install2(t, m, writeWasm(t, wasmPkg("2.0.0", echoModule), make([]byte, 8))), "SHA-256")
	if v := versionOf(t, m, "sample"); v != "1.0.0" {
		t.Errorf("version %s", v)
	}
	if exists(filepath.Join(m.root, "platform/sample/2.0.0")) {
		t.Error("rejected version left files")
	}
}

func TestSameVersionCannotChange(t *testing.T) {
	m := testManager(t)
	plain := pkg("sample", "sample/demo")
	plainDir := writePackage(t, plain)
	must(t, install2(t, m, plainDir))
	wantErr(t, install2(t, m, writeWasm(t, wasmPkg("1.0.0", echoModule), echoModule)), "不一致")
	if exists(filepath.Join(m.root, "platform/sample/1.0.0/adapter.wasm")) {
		t.Error("wasm written over a declarative version")
	}
	must(t, install2(t, m, plainDir))
	v2 := writeWasm(t, wasmPkg("2.0.0", echoModule), echoModule)
	must(t, install2(t, m, v2))
	if err := install2(t, m, writePackage(t, with(clone(t, plain), "version", "2.0.0"))); err == nil {
		t.Error("declarative overwrite of a wasm version accepted")
	}
	must(t, install2(t, m, v2))
	// Version 1.0.0 is history now; its content still cannot change.
	if err := install2(t, m, writeWasm(t, wasmPkg("1.0.0", otherModule), otherModule)); err == nil {
		t.Error("history version overwritten")
	}
	changed := clone(t, plain)
	entry(changed, 0)["models"].([]any)[0].(doc)["price"] = doc{"input": 9.0}
	if err := install2(t, m, writePackage(t, changed)); err == nil {
		t.Error("history version content changed")
	}
	if v := versionOf(t, m, "sample"); v != "2.0.0" {
		t.Errorf("version %s", v)
	}
}

func TestPinnedEntryOutlivesUpgrade(t *testing.T) {
	m := testManager(t)
	must(t, install2(t, m, writeWasm(t, wasmPkg("1.0.0", echoModule), echoModule)))
	old, err := m.Pin("sample/demo")
	must(t, err)
	defer old.Release()
	must(t, install2(t, m, writePackage(t, with(pkg("sample", "sample/demo"), "version", "2.0.0"))))
	latest, err := m.Pin("sample/demo")
	must(t, err)
	defer latest.Release()
	if latest.Entry.Wasm != nil || old.Entry.Wasm == nil {
		t.Fatal("pinned entry changed")
	}
	a, err := old.Load()
	must(t, err)
	if a.PackageID != "sample" {
		t.Error("package id")
	}
}

func TestDBFailureKeepsPriorVersion(t *testing.T) {
	m := testManager(t)
	must(t, install2(t, m, writeWasm(t, wasmPkg("1.0.0", echoModule), echoModule)))
	trigger := "CREATE TRIGGER fail_plugin BEFORE UPDATE ON plugin_package BEGIN SELECT RAISE(ABORT, 'test failure'); END;"
	exec(t, m, trigger)
	v2 := writeWasm(t, wasmPkg("2.0.0", echoModule), echoModule)
	wantErr(t, install2(t, m, v2), "test failure")
	if versionOf(t, m, "sample") != "1.0.0" || exists(filepath.Join(m.root, "platform/sample/2.0.0")) {
		t.Error("failed install not rolled back")
	}
	exec(t, m, "DROP TRIGGER fail_plugin")
	must(t, install2(t, m, v2))
	exec(t, m, trigger)
	wantErr(t, install2(t, m, writeWasm(t, wasmPkg("1.0.0", echoModule), echoModule)), "test failure")
	if !exists(filepath.Join(m.root, "platform/sample/1.0.0/adapter.wasm")) {
		t.Error("committed version dir removed by a failed install")
	}
}

func TestConcurrentSameVersion(t *testing.T) {
	m := testManager(t)
	a := writeWasm(t, wasmPkg("1.0.0", echoModule), echoModule)
	b := writeWasm(t, wasmPkg("1.0.0", otherModule), otherModule)
	run := func(x, y string) (errs [2]error) {
		var wg sync.WaitGroup
		for i, dir := range []string{x, y} {
			wg.Add(1)
			go func() { defer wg.Done(); errs[i] = install2(t, m, dir) }()
		}
		wg.Wait()
		return errs
	}
	errs := run(a, b)
	winner, loser := a, errs[1]
	if errs[0] != nil {
		winner, loser = b, errs[0]
	}
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("want one winner: %v", errs)
	}
	wantErr(t, loser, "不一致")
	want, _ := os.ReadFile(filepath.Join(winner, packageFile))
	got, _ := os.ReadFile(filepath.Join(m.root, "platform/sample/1.0.0/package.json"))
	if string(want) != string(got) {
		t.Error("published manifest is not the winner's")
	}
	if errs = run(winner, winner); errs[0] != nil || errs[1] != nil {
		t.Errorf("identical reinstall: %v", errs)
	}
}

func TestSaveFilesIdempotent(t *testing.T) {
	root := t.TempDir()
	files := map[string][]byte{packageFile: []byte("{}")}
	for _, want := range []bool{true, false} {
		published, err := saveFiles(root, "sample", "1.0.0", files, errVersionContent)
		must(t, err)
		if published != want {
			t.Errorf("published %v", published)
		}
	}
	_, err := saveFiles(root, "sample", "1.0.0", map[string][]byte{packageFile: []byte("different")}, errVersionContent)
	if !errors.Is(err, errVersionContent) {
		t.Errorf("err %v", err)
	}
}

func TestInstallRejections(t *testing.T) {
	m := testManager(t)
	for want, d := range map[string]doc{
		"缺少命名空间前缀":                pkg("acme", "bare"),
		"duplicate platform code": func() doc { d := pkg("acme", "acme/a", "acme/a"); entry(d, 1)["id"] = "dup"; return d }(),
		"cannot mix platform and middleware": func() doc {
			d := pkg("acme", "acme/a")
			d["entries"] = append(d["entries"].([]any), middlewareEntry("logger", "example.http-logger"))
			return d
		}(),
		"builtin_reserved":                        pkg("acme", "kimi"),
		"package id or platform code is reserved": pkg("zhipu", "zhipu/a"),
	} {
		key := []testKeyPair{officialTest}
		if want == "缺少命名空间前缀" {
			key = nil // only unofficial packages need the prefix
		}
		_, err := installDir(t, m, writePackage(t, d, key...))
		wantErr(t, err, want)
	}
	for _, f := range []string{"name", "author", "description"} {
		seven := allLocales("x")
		delete(seven, "es-ES")
		for _, bad := range []any{"plain", seven} {
			_, err := installDir(t, m, writePackage(t, with(pkg("acme", "acme/a"), f, bad), officialTest))
			wantErr(t, err, "package."+f)
		}
	}
	if s := summaries(t, m); len(s) != 0 {
		t.Errorf("rejected packages were stored: %+v", s)
	}
}

func TestCrossPackageConflict(t *testing.T) {
	m := testManager(t)
	mustInstall(t, m, pkg("first", "shared/x"), officialTest)
	_, err := installDir(t, m, writePackage(t, pkg("other", "shared/x"), officialTest))
	wantErr(t, err, "跨包同 code 冲突")
	if len(summaries(t, m)) != 1 {
		t.Error("package list changed")
	}
}

func TestSignatureStates(t *testing.T) {
	m := testManager(t)
	opt := opts{trusted: []testKeyPair{authorTest}}
	for _, c := range []struct {
		id                string
		key               testKeyPair
		official, trusted bool
	}{{"off", officialTest, true, false}, {"auth", authorTest, false, true}, {"stranger", testKeyPair{11, 0x11}, false, false}} {
		r, err := installDir(t, m, writePackage(t, pkg(c.id, c.id+"/a"), c.key), opt)
		must(t, err)
		if r.Official != c.official || r.Trusted != c.trusted {
			t.Errorf("%s: %+v", c.id, r)
		}
	}
	// A tampered manifest no longer matches its signature: installed as untrusted.
	dir := writePackage(t, pkg("evil", "evil/x"), officialTest)
	must(t, os.WriteFile(filepath.Join(dir, packageFile), text(t, with(pkg("evil", "evil/x"), "description", "tampered")), 0o644))
	r, err := installDir(t, m, dir)
	must(t, err)
	if r.Official || r.Trusted {
		t.Errorf("tampered: %+v", r)
	}
	for _, s := range summaries(t, m) {
		if s.Trusted != (s.ID == "auth") || s.Official != (s.ID == "off") {
			t.Errorf("summary %+v", s)
		}
	}
}

func TestInspectPreview(t *testing.T) {
	d := pkg("acme", "acme/glm")
	entry(d, 0)["preset"].(doc)["endpoints"].(doc)["default"] = []any{doc{"protocol": "openai"}, doc{"protocol": "glm"},
		doc{"protocol": " glm "}, doc{"protocol": "unknown"}, doc{"base_url": "https://x"}}
	data := text(t, d)
	official := officialTest.public(t)
	author := []trustedKey{{"abc", authorTest.public(t)}}
	p, err := inspect(data, ptr(authorTest.sign(data)), official, author, "src")
	must(t, err)
	if p.SigState != "trusted" || !p.Trusted || p.Official || p.AuthorFingerprint != "abc" || p.SHA256 != sha256Hex(data) || p.Version != "1.0.0" {
		t.Errorf("preview %+v", p)
	}
	if got := strings.Join(p.Protocols, "|"); got != "openai|glm| glm |unknown" {
		t.Errorf("protocols %q", got)
	}
	if got := strings.Join(p.KnownProtocols, "|"); got != "openai|glm| glm " {
		t.Errorf("known %q", got)
	}
	p, err = inspect(data, nil, official, nil, "src")
	must(t, err)
	if p.SigState != "unsigned" || p.Trusted || p.Official {
		t.Errorf("unsigned %+v", p)
	}
}

func TestDigestMismatch(t *testing.T) {
	m := testManager(t)
	d := pkg("acme", "acme/glm")
	sha := sha256Hex(text(t, d))
	dir := writePackage(t, d)
	must(t, os.WriteFile(filepath.Join(dir, packageFile), []byte(`{"tampered":true}`), 0o644))
	_, err := installDir(t, m, dir, opts{sha: sha})
	wantErr(t, err, "摘要变化")
	_, err = installDir(t, m, writePackage(t, d), opts{sha: sha})
	must(t, err)
}

func TestDetailAndPendingMiddleware(t *testing.T) {
	m := testManager(t)
	mustInstall(t, m, pkg("acme", "acme/models"))
	detail, err := m.PackageDetail("acme")
	must(t, err)
	if detail.Package.ID != "acme" || detail.Package.Official || len(detail.Entries) != 1 || len(detail.Sources) != 1 || detail.Sources[0] != (Source{"acme/models", "sideload"}) {
		t.Errorf("detail %+v", detail)
	}
	_, err = m.PackageDetail("missing")
	wantErr(t, err, "plugin package not found")

	d := pkg("acmelog")
	d["entries"] = []any{middlewareEntry("logger", "example.http-logger")}
	r := mustInstall(t, m, d)
	if strings.Join(r.Middleware, ",") != "example.http-logger" {
		t.Errorf("report %+v", r)
	}
	for _, s := range summaries(t, m) {
		if s.ID == "acmelog" && (s.Kind != "middleware" || len(s.Pending) != 1 || s.Pending[0] != (Pending{"logger", "middleware", "example.http-logger"})) {
			t.Errorf("summary %+v", s)
		}
	}
	entries, err := entriesOf(m.d, "acmelog")
	must(t, err)
	if entries[0].Status != "registered" {
		t.Errorf("status %s", entries[0].Status)
	}
}

// A rejected update leaves the active version and its entries untouched.
func TestRejectedUpdatePreservesActive(t *testing.T) {
	m := testManager(t)
	mustInstall(t, m, pkg("acmever", "acmever/a", "acmever/b"))
	next := func() doc { return with(pkg("acmever", "acmever/a", "acmever/b"), "version", "2.0.0") }
	bad := next()
	entry(bad, 1)["contract"] = []any{}
	_, err := installDir(t, m, writePackage(t, bad))
	wantErr(t, err, "acmever", "acmever/b", "default/0", "convert_request")
	_, err = installDir(t, m, writePackage(t, with(next(), "engines", doc{"aidog": ">=99.0.0"})))
	wantErr(t, err, "package.engines.aidog", "99.0.0")
	if versionOf(t, m, "acmever") != "1.0.0" || count(t, m, "SELECT COUNT(*) FROM plugin_entry WHERE status = 'active'") != 2 {
		t.Error("active version changed")
	}
	mustInstall(t, m, next())
	if versionOf(t, m, "acmever") != "2.0.0" {
		t.Error("good update refused")
	}
}

func TestUpgradeKeepsUserRowsAndUpdatesPrice(t *testing.T) {
	m := testManager(t)
	v := func(version string, price float64) doc {
		d := with(pkg("acme", "acme/a"), "version", version)
		entry(d, 0)["models"].([]any)[0].(doc)["price"] = doc{"input": price, "output": 2.0}
		return d
	}
	mustInstall(t, m, v("1.0.0", 1.0))
	platforms := func() (n int) {
		must(t, m.d.Platform.Read.QueryRow("SELECT COUNT(*) FROM platform").Scan(&n))
		return n
	}
	before := platforms()
	mustInstall(t, m, v("1.1.0", 2.5))
	var price string
	must(t, m.d.Main.Read.QueryRow("SELECT price_data FROM model_entry WHERE platform_code = 'acme/a' AND deleted_at = 0").Scan(&price))
	if !strings.Contains(price, `"input":2.5`) || platforms() != before || before != 1 {
		t.Errorf("price %s, platform rows %d -> %d", price, before, platforms())
	}
}

func TestRollback(t *testing.T) {
	m := testManager(t)
	v2 := with(pkg("acme", "acme/new"), "version", "2.0.0")
	mustInstall(t, m, pkg("acme", "acme/old"))
	before := time.Now().Unix()
	mustInstall(t, m, v2)
	mark, err := os.ReadFile(filepath.Join(m.root, "platform/acme/.retired-1.0.0"))
	must(t, err)
	if n := atoi(string(mark)); n < before || n > time.Now().Unix() {
		t.Errorf("retired at %s", mark)
	}
	_, err = m.Rollback("acme", "missing", nil)
	wantErr(t, err, "not found")
	_, err = m.Rollback("nope", "1.0.0", nil)
	wantErr(t, err, "package is not installed")
	_, err = m.Rollback("acme", "1.0.0", nil)
	must(t, err)
	if versionOf(t, m, "acme") != "1.0.0" || sourceOf(t, m, "acme") != "unknown" {
		t.Error("rollback did not restore 1.0.0 as unknown")
	}
	if count(t, m, "SELECT COUNT(*) FROM platform_preset WHERE code = 'acme/new'") != 0 || count(t, m, "SELECT COUNT(*) FROM platform_preset WHERE code = 'acme/old'") != 1 {
		t.Error("preset rows not switched back")
	}
}

func atoi(s string) (n int64) {
	for _, c := range s {
		n = n*10 + int64(c-'0')
	}
	return n
}

func TestUpgradeNeedsCurrentSnapshot(t *testing.T) {
	m := testManager(t)
	v1 := pkg("acme", "acme/old")
	v2 := writePackage(t, with(pkg("acme", "acme/new"), "version", "2.0.0"))
	signed := writePackage(t, v1, officialTest)
	must(t, install2(t, m, signed))
	saved := filepath.Join(m.root, "platform/acme/1.0.0")
	must(t, os.Rename(saved, filepath.Join(t.TempDir(), "moved")))
	wantErr(t, install2(t, m, v2), "current package version cannot be preserved")
	wantErr(t, install2(t, m, writePackage(t, v1)), "conflicts with installed manifest or trust")
	wantErr(t, install2(t, m, writePackage(t, with(clone(t, v1), "description", allLocales("changed")), officialTest)), "conflicts with installed manifest or trust")
	if versionOf(t, m, "acme") != "1.0.0" {
		t.Fatal("version changed")
	}
	must(t, install2(t, m, signed))
	must(t, install2(t, m, v2))
	if versionOf(t, m, "acme") != "2.0.0" {
		t.Error("upgrade after restore")
	}
}

func TestDisableUninstallAndPlatformRows(t *testing.T) {
	m := testManager(t)
	mustInstall(t, m, pkg("acme", "acme/a"))
	ids, err := m.InstalledPlatformIDs()
	must(t, err)
	if len(ids) != 1 {
		t.Fatalf("ids %v", ids)
	}
	must(t, m.SetEnabled("acme", false))
	if ids, _ = m.InstalledPlatformIDs(); len(ids) != 0 || summaries(t, m)[0].Enabled {
		t.Error("still enabled")
	}
	p, err := m.Pin("acme/a")
	must(t, err)
	if p != nil {
		t.Error("disabled package is pinned")
	}
	impact, err := m.UninstallImpact("acme")
	must(t, err)
	if got := string(encodeJSON(impact)); got != `[["acme/a",[]]]` {
		t.Errorf("impact %s", got)
	}
	must(t, m.Uninstall("acme"))
	if len(summaries(t, m)) != 0 || count(t, m, "SELECT COUNT(*) FROM platform_preset WHERE code = 'acme/a'") != 0 || count(t, m, "SELECT COUNT(*) FROM model_entry WHERE platform_code = 'acme/a'") != 0 {
		t.Error("rows left after uninstall")
	}
	wantErr(t, m.Uninstall("acme"), "Query returned no rows")
	wantErr(t, m.SetEnabled("acme", true), "Query returned no rows")
}

func TestTrustedAuthors(t *testing.T) {
	m := testManager(t)
	a, err := m.TrustedAdd(" me ", authorTest.b64())
	must(t, err)
	if a.Alias != "me" || len(a.Fingerprint) != 16 {
		t.Errorf("author %+v", a)
	}
	_, err = m.TrustedAdd("x", "not base64 !!")
	wantErr(t, err, "官方公钥解不开")
	list, err := m.TrustedList()
	must(t, err)
	keys, err := m.trustedKeys()
	must(t, err)
	if len(list) != 1 || len(keys) != 1 || keys[0].fingerprint != a.Fingerprint {
		t.Errorf("list %+v", list)
	}
	must(t, m.TrustedRemove(a.Fingerprint))
	if list, _ = m.TrustedList(); len(list) != 0 {
		t.Error("not removed")
	}
}

// Command errors keep the 0.1.22 wording.
func TestErrorTextMatchesFrozen(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("system error wording recorded on macOS")
	}
	m := testManager(t)
	_, err := m.InstallDir("/nonexistent/aidog-plugin", nil, "")
	if err == nil || err.Error() != "No such file or directory (os error 2)" {
		t.Errorf("install: %v", err)
	}
	_, err = m.Inspect("/nonexistent/aidog-plugin")
	wantErr(t, err, "/nonexistent/aidog-plugin/package.json: No such file or directory (os error 2)")
	if err := m.Uninstall("nope"); err == nil || err.Error() != `Error("Query returned no rows")` {
		t.Errorf("uninstall: %v", err)
	}
}

func TestInstallURL(t *testing.T) {
	m := testManager(t)
	f := serveFiles(t)
	d := text(t, pkg("acme", "acme/a"))
	f.put("/m/package", d)
	f.put("/m/package.sig", []byte(authorTest.sign(d)))
	_, err := m.InstallURL("http://example.invalid/package", nil, "")
	wantErr(t, err, "URL 安装仅支持 HTTPS")
	_, err = m.InstallURL(f.URL+"/redirect", nil, "")
	wantErr(t, err, "307")
	_, err = m.InstallURL(f.URL+"/m/missing", nil, "")
	wantErr(t, err, "404")
	r, err := m.InstallURL(f.URL+"/m/package", nil, "")
	must(t, err)
	if r.PackageID != "acme" || sourceOf(t, m, "acme") != "sideload" {
		t.Errorf("report %+v", r)
	}
}
