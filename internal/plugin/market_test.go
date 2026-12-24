package plugin

// Rust plugin_cmd/test_market.rs, test_index_cache.rs, test_update.rs and the catalog tests of
// test_plugin_cmd.rs. Every market here is a local fake server.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// publish serves one package version as the market under dir ("/m" or "/o"), signed when key is set.
func publish(t *testing.T, f *fake, dir string, d doc, key *testKeyPair, extra doc) []byte {
	t.Helper()
	b := text(t, d)
	row := doc{"id": d["id"], "version": d["version"], "url": "package", "sha256": sha256Hex(b), "name": "Acme"}
	if key != nil {
		row["signature_url"] = "sig"
		f.put(dir+"/sig", []byte(key.sign(b)))
	}
	index := doc{"name": "Test Market", "plugins": []any{row}}
	for k, v := range extra {
		index[k] = v
	}
	f.put(dir+"/package", b)
	f.put(dir+"/index.json", encodeJSON(index))
	return b
}

// marketFixture is a fake server whose official catalog is empty and whose /m market offers d.
func marketFixture(t *testing.T, d doc, key *testKeyPair, extra doc) *fake {
	t.Helper()
	f := serveFiles(t)
	f.put("/o/index.json", []byte("[]"))
	publish(t, f, "/m", d, key, extra)
	useCatalog(t, f.URL+"/o/index.json")
	return f
}

func addMarket(t *testing.T, m *Manager, f *fake, userKey *testKeyPair) (*Market, error) {
	t.Helper()
	var k *string
	if userKey != nil {
		k = ptr(userKey.b64())
	}
	return m.MarketAdd(f.URL+"/m/index.json", k)
}

func mustAdd(t *testing.T, m *Manager, f *fake, userKey *testKeyPair) string {
	t.Helper()
	added, err := addMarket(t, m, f, userKey)
	must(t, err)
	return added.ID
}

var userKey, wrongKey = testKeyPair{21, 0xAB}, testKeyPair{22, 0xAB}

func TestParseIndex(t *testing.T) {
	i, err := parseIndex([]byte(`[{"id":"a","version":"1.0.0","url":"p","signature_url":"s","sha256":"00"}]`))
	must(t, err)
	if len(i.plugins) != 1 || i.name != nil || i.publicKeyURL != nil || i.plugins[0].name != nil {
		t.Errorf("array form %+v", i)
	}
	i, err = parseIndex([]byte(`{"name":{"en-US":"M"},"description":"d","public_key_url":"pub","plugins":[
		{"id":"a","version":"1.0.0","url":"p","sha256":"00","name":"A","description":{"en-US":"x"},"author":"me"}]}`))
	must(t, err)
	e := i.plugins[0]
	if *i.publicKeyURL != "pub" || i.name == nil || i.description == nil || e.SignatureURL != "" || e.name == nil || e.author == nil {
		t.Errorf("object form %+v", i)
	}
	_, err = parseIndex([]byte("{}"))
	wantErr(t, err, "catalog")
}

func TestMarketAddRemoveList(t *testing.T) {
	m := testManager(t)
	f := marketFixture(t, pkg("acme", "acme/a"), nil, nil)
	added, err := addMarket(t, m, f, nil)
	must(t, err)
	if added.Builtin || added.KeySource != "none" || added.PluginCount == nil || *added.PluginCount != 1 || added.Error != nil {
		t.Errorf("added %+v", added)
	}
	_, err = addMarket(t, m, f, nil)
	wantErr(t, err, "market_already_exists")
	_, err = m.MarketAdd("http://example.invalid/x.json", nil)
	wantErr(t, err, "HTTPS")
	_, err = m.MarketAdd(f.URL+"/m/missing.json", nil)
	wantErr(t, err, "404")
	list, err := m.Markets()
	must(t, err)
	if len(list) != 2 || !list[0].Builtin || list[0].ID != "official" || list[0].KeySource != "official" || list[1].ID != added.ID {
		t.Errorf("list %+v", list)
	}
	wantErr(t, m.MarketRemove("official"), "builtin_market_not_removable")
	must(t, m.MarketRemove(added.ID))
	wantErr(t, m.MarketRemove(added.ID), "market_not_found")
	if count(t, m, "SELECT COUNT(*) FROM plugin_index_cache WHERE url = ?", f.URL+"/m/index.json") != 0 {
		t.Error("cache row kept")
	}
}

func TestMarketSignedInstall(t *testing.T) {
	m := testManager(t)
	f := marketFixture(t, pkg("acme", "acme/a"), &userKey, nil)
	id := mustAdd(t, m, f, &userKey)
	rows, err := m.MarketPlugins(id)
	must(t, err)
	if rows[0].Verify != "signed" || rows[0].InstalledVersion != nil {
		t.Errorf("row %+v", rows[0])
	}
	p, err := m.MarketPreviewOf(id, "acme")
	must(t, err)
	if p.Verify != "signed" || p.InstalledRelation != "not_installed" || strings.Join(p.Platforms, ",") != "acme/a" || exists(m.root) {
		t.Errorf("preview %+v", p)
	}
	r, err := m.MarketInstall(id, "acme", nil)
	must(t, err)
	o, err := packageOrigin(m.d, "acme")
	must(t, err)
	if r.Official || o.source != "market" || o.market != id {
		t.Errorf("origin %+v", o)
	}
	rows, err = m.MarketPlugins(id)
	must(t, err)
	if *rows[0].InstalledMarketID != id {
		t.Errorf("row %+v", rows[0])
	}
	all, err := m.CatalogAll()
	must(t, err)
	if len(all.Rows) != 1 || len(all.Errors) != 0 {
		t.Errorf("catalog %+v", all)
	}
	for version, relation := range map[string]string{"1.0.0": "same_version", "2.0.0": "upgrade", "0.9.0": "downgrade"} {
		publish(t, f, "/m", with(pkg("acme", "acme/a"), "version", version), &userKey, nil)
		_, err := m.MarketRefresh()
		must(t, err)
		p, err := m.MarketPreviewOf(id, "acme")
		must(t, err)
		if p.InstalledRelation != relation {
			t.Errorf("%s: %s", version, p.InstalledRelation)
		}
	}
	_, err = m.MarketPlugins("nope")
	wantErr(t, err, "market_not_found")
	_, err = m.MarketInstall(id, "nope", nil)
	wantErr(t, err, "plugin_not_found")
}

func TestMarketRejectsBadSignatureAndDigest(t *testing.T) {
	m := testManager(t)
	f := marketFixture(t, pkg("acme", "acme/a"), &wrongKey, nil)
	id := mustAdd(t, m, f, &userKey)
	for _, run := range []func() error{
		func() error { _, err := m.MarketInstall(id, "acme", nil); return err },
		func() error { _, err := m.MarketPreviewOf(id, "acme"); return err },
	} {
		wantErr(t, run(), "validation")
	}
	must(t, m.MarketRemove(id))
	publish(t, f, "/m", pkg("acme", "acme/a"), nil, nil)
	id = mustAdd(t, m, f, nil)
	f.put("/m/package", []byte("{}"))
	_, err := m.MarketInstall(id, "acme", nil)
	wantErr(t, err, "SHA-256")
	_, err = m.MarketPreviewOf(id, "acme")
	wantErr(t, err, "SHA-256")
	if sourceOf(t, m, "acme") != "" || exists(m.root) {
		t.Error("rejected package left traces")
	}
}

func TestMarketIndexPublicKey(t *testing.T) {
	signer := testKeyPair{31, 0xAB}
	extra := doc{"public_key_url": "pub"}
	f := marketFixture(t, pkg("acme", "acme/a"), &signer, extra)
	f.put("/m/pub", []byte(signer.text()))
	m := testManager(t)
	added, err := addMarket(t, m, f, nil)
	must(t, err)
	if added.KeySource != "index" {
		t.Errorf("key source %s", added.KeySource)
	}
	_, err = m.MarketInstall(added.ID, "acme", nil)
	must(t, err)

	m = testManager(t)
	publish(t, f, "/m", pkg("acme", "acme/a"), nil, extra)
	_, err = m.MarketInstall(mustAdd(t, m, f, nil), "acme", nil)
	wantErr(t, err, "signature required")

	m = testManager(t)
	publish(t, f, "/m", pkg("acme", "acme/a"), nil, doc{"public_key_url": "missing-key"})
	if _, err := addMarket(t, m, f, nil); err == nil {
		t.Error("market with an unreadable key added")
	}
}

func TestMarketUnsignedAndReserved(t *testing.T) {
	m := testManager(t)
	f := marketFixture(t, pkg("acme", "acme/a"), nil, nil)
	id := mustAdd(t, m, f, nil)
	rows, err := m.MarketPlugins(id)
	must(t, err)
	r, err := m.MarketInstall(id, "acme", nil)
	must(t, err)
	if rows[0].Verify != "sha256_only" || r.Official || r.Trusted {
		t.Errorf("report %+v", r)
	}
	for _, c := range [][2]string{{"other", "glm_x"}, {"zhipu", "zhipu/a"}, {"bare", "unprefixed"}} {
		publish(t, f, "/m", pkg(c[0], c[1]), nil, nil)
		_, err := m.MarketRefresh()
		must(t, err)
		if _, err := m.MarketInstall(id, c[0], nil); err == nil || sourceOf(t, m, c[0]) != "" {
			t.Errorf("%v installed", c)
		}
	}
}

func TestMarketOtherSourceRefused(t *testing.T) {
	m := testManager(t)
	d := pkg("acme", "acme/a")
	mustInstall(t, m, d)
	f := marketFixture(t, d, nil, nil)
	id := mustAdd(t, m, f, nil)
	_, err := m.MarketInstall(id, "acme", nil)
	wantErr(t, err, "installed_from_other_source")
	rows, err := m.MarketPlugins(id)
	must(t, err)
	p, err := m.MarketPreviewOf(id, "acme")
	must(t, err)
	if *rows[0].InstalledSource != "sideload" || rows[0].InstalledMarketID != nil || p.InstalledRelation != "installed_from_other_source" {
		t.Errorf("row %+v preview %+v", rows[0], p)
	}
}

// ---- index cache ----

func TestIndexCache(t *testing.T) {
	const day, t0 = int64(24 * 3600), int64(1_800_000_000)
	m := testManager(t)
	f := serveFiles(t)
	index := func(id string) []byte {
		return []byte(`{"name":"M","plugins":[{"id":"` + id + `","version":"1.0.0","url":"package","sha256":"00"}]}`)
	}
	f.put("/m/index.json", index("a"))
	url := f.URL + "/m/index.json"
	get := func(at int64, want string, offline bool, urls ...string) string {
		t.Helper()
		if len(urls) == 0 {
			urls = []string{url}
		}
		u, idx, err := m.fetchIndex(urls, at, false)
		must(t, err)
		if idx.plugins[0].ID != want || idx.offline != offline {
			t.Errorf("at +%d: %s offline=%v", at-t0, idx.plugins[0].ID, idx.offline)
		}
		return u
	}
	hits := func(want int) {
		t.Helper()
		if got := f.hit("/m/index.json"); got != want {
			t.Errorf("hits %d, want %d", got, want)
		}
	}
	get(t0, "a", false)
	get(t0+day-1, "a", false)
	hits(1)
	get(t0+day, "a", false) // expired: conditional request, 304 reuses the copy
	get(t0+day+100, "a", false)
	hits(2)
	if f.hit("304") != 1 {
		t.Error("no conditional request")
	}
	f.put("/m/index.json", index("b"))
	get(t0+2*day, "b", false)
	row, err := getIndexCache(m.d, url)
	must(t, err)
	if row.fetchedAt != t0+2*day || !strings.Contains(string(row.body), `"b"`) {
		t.Errorf("cache %+v", row)
	}
	f.put("/m/index.json", index("c"))
	if n, err := m.MarketRefresh(); err != nil || n != 1 {
		t.Errorf("refresh %d %v", n, err)
	}
	get(t0+2*day+10, "c", false)
	f.setDown(true)
	get(t0+5*day, "c", true)
	if _, _, err := testManager(t).fetchIndex([]string{url}, t0, false); err == nil {
		t.Error("offline without cache succeeded")
	}
	// A reachable later URL beats a stale copy of an earlier one.
	g := serveFiles(t)
	g.put("/m/index.json", index("z"))
	second := g.URL + "/m/index.json"
	if u := get(t0+7*day, "z", false, url, second); u != second {
		t.Errorf("url %s", u)
	}
	g.setDown(true)
	if u := get(t0+9*day, "c", true, url, second); u != url {
		t.Errorf("url %s", u)
	}
	f.setDown(false)
	f.put("/bad.json", []byte("not json"))
	if _, _, err := m.fetchIndex([]string{f.URL + "/bad.json"}, t0, false); err == nil || count(t, m, "SELECT COUNT(*) FROM plugin_index_cache WHERE url = ?", f.URL+"/bad.json") != 0 {
		t.Error("invalid body cached")
	}
}

func TestRefreshedAt(t *testing.T) {
	m := testManager(t)
	url := "http://127.0.0.1:1/index.json"
	if m.refreshedAt(url) != nil {
		t.Error("no row")
	}
	exec(t, m, "INSERT INTO plugin_index_cache (url, body, etag, last_modified, fetched_at) VALUES (?, X'7B7D', '', '', 1700000000)", url)
	if got := m.refreshedAt(url); got == nil || *got != 1_700_000_000_000 {
		t.Errorf("refreshed at %v", got)
	}
	_, err := m.MarketRefresh()
	must(t, err)
	if m.refreshedAt(url) != nil {
		t.Error("expired marker shown")
	}
}

// ---- updates ----

func installedFromMarket(t *testing.T) (*Manager, *fake, string) {
	t.Helper()
	m := testManager(t)
	f := marketFixture(t, pkg("acme", "acme/a"), nil, nil)
	id := mustAdd(t, m, f, nil)
	_, err := m.MarketInstall(id, "acme", nil)
	must(t, err)
	return m, f, id
}

func v2(t *testing.T, f *fake) {
	publish(t, f, "/m", with(pkg("acme", "acme/a"), "version", "2.0.0"), nil, nil)
}

func autoIDs(t *testing.T, m *Manager) string {
	t.Helper()
	ids, err := m.AutoUpdateIDs()
	must(t, err)
	return strings.Join(ids, ",")
}

func available_(t *testing.T, m *Manager) []UpdateInfo {
	t.Helper()
	u, err := m.UpdatesAvailable()
	must(t, err)
	return u
}

func check(t *testing.T, m *Manager) []UpdateInfo {
	t.Helper()
	u, err := m.CheckUpdates()
	must(t, err)
	return u
}

func TestAutoUpdateSwitch(t *testing.T) {
	m, f, _ := installedFromMarket(t)
	if autoIDs(t, m) != "acme" {
		t.Error("default is on")
	}
	must(t, m.SetAutoUpdate("acme", false))
	if autoIDs(t, m) != "" {
		t.Error("off")
	}
	must(t, m.SetAutoUpdate("acme", true))
	wantErr(t, m.SetAutoUpdate("nope", true), "not installed")
	v2(t, f)
	check(t, m)
	if versionOf(t, m, "acme") != "2.0.0" || autoIDs(t, m) != "acme" || len(available_(t, m)) != 0 {
		t.Error("switch on installs and survives the reinstall")
	}
	side := testManager(t)
	mustInstall(t, side, pkg("acme", "acme/a"))
	if autoIDs(t, side) != "" {
		t.Error("sideload has no switch")
	}
	wantErr(t, side.SetAutoUpdate("acme", true), "only builtin and market")
}

func TestUpdateCheckSwitchOff(t *testing.T) {
	m, f, id := installedFromMarket(t)
	if len(check(t, m)) != 0 {
		t.Error("already latest")
	}
	must(t, m.SetAutoUpdate("acme", false))
	v2(t, f)
	found := check(t, m)
	want := UpdateInfo{"acme", "1.0.0", "2.0.0", id}
	if len(found) != 1 || found[0] != want || versionOf(t, m, "acme") != "1.0.0" || len(available_(t, m)) != 1 {
		t.Errorf("found %+v", found)
	}
	// A stale offline index records the update but never installs it.
	must(t, m.SetAutoUpdate("acme", true))
	f.remove("/m/index.json") // only the index fails: the package stays downloadable
	if len(check(t, m)) != 1 || versionOf(t, m, "acme") != "1.0.0" {
		t.Error("installed from an offline index")
	}
	must(t, m.MarketRemove(id))
	if len(check(t, m)) != 0 {
		t.Error("removed market still reported")
	}
}

func TestStartupTasks(t *testing.T) {
	m, f, _ := installedFromMarket(t)
	mustInstall(t, m, pkg("claude-code", "claude-code/cc"))
	ghost := filepath.Join(m.root, "platform/ghost/1.0.0")
	must(t, os.MkdirAll(ghost, 0o755))
	v2(t, f)
	m.StartupTasks()
	if exists(filepath.Dir(ghost)) || versionOf(t, m, "acme") != "2.0.0" || versionOf(t, m, "claude-code") != "" {
		t.Error("startup tasks")
	}
	if exists(filepath.Join(m.root, "platform/claude-code")) || count(t, m, "SELECT COUNT(*) FROM platform_preset WHERE code = 'claude-code/cc'") != 0 {
		t.Error("retired package left behind")
	}
	m.StartupTasks() // idempotent
}

func TestBuiltinUpdatesFromOfficialCatalog(t *testing.T) {
	m := testManager(t)
	f := serveFiles(t)
	publish(t, f, "/o", with(pkg("acme", "acme/a"), "version", "2.0.0"), &officialTest, nil)
	useCatalog(t, f.URL+"/o/index.json")
	mustInstall(t, m, pkg("acme", "acme/a"))
	exec(t, m, "UPDATE plugin_package SET install_source = 'builtin' WHERE id = 'acme'")
	must(t, m.SetAutoUpdate("acme", true))
	found := check(t, m)
	if len(found) != 1 || found[0].MarketID != "official" || versionOf(t, m, "acme") != "2.0.0" || len(available_(t, m)) != 0 {
		t.Errorf("found %+v", found)
	}
}

// ---- official catalog ----

func TestCatalog(t *testing.T) {
	m := testManager(t)
	f := serveFiles(t)
	d := pkg("acme", "acme/a")
	b := publish(t, f, "/o", d, &officialTest, nil)
	useCatalog(t, f.URL+"/o/index.json")
	list, err := m.CatalogList()
	must(t, err)
	e := list[0]
	codes, err := m.CatalogPreview(e.ID, e.Version, e.SHA256)
	must(t, err)
	if len(codes) != 0 || len(summaries(t, m)) != 0 {
		t.Error("preview")
	}
	_, err = m.CatalogPreview("acme", "1.0.0", "0")
	wantErr(t, err, "has changed")
	_, err = m.CatalogInstall(e.ID, e.Version, e.SHA256, nil, true)
	wantErr(t, err, "not installed")

	key := officialTest.public(t)
	catalogURL := f.URL + "/o/index.json"
	before := f.hit("/o/package")
	for _, invalid := range []string{"../outside", "/outside", "https://example.invalid/package", "%2e%2e/package", "folder//package"} {
		bad := e
		bad.SignatureURL = invalid
		if _, _, _, err := m.verifiedManifest(catalogURL, bad, &key); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
	if f.hit("/o/package") != before {
		t.Error("downloaded before the paths were checked")
	}
	f.put("/o/bad-signature", []byte("bad"))
	for want, mutate := range map[string]func(*CatalogEntry){
		"SHA-256":    func(e *CatalogEntry) { e.SHA256 = "0" },
		"validation": func(e *CatalogEntry) { e.SignatureURL = "bad-signature" },
		"version":    func(e *CatalogEntry) { e.Version = "2.0.0" },
		"download":   func(e *CatalogEntry) { e.URL = "missing" },
	} {
		bad := e
		mutate(&bad)
		_, err := m.catalogInstall(catalogURL, bad, key, nil, false)
		wantErr(t, err, want)
	}

	r, err := m.CatalogInstall(e.ID, e.Version, e.SHA256, nil, false)
	must(t, err)
	if !r.Official || sourceOf(t, m, "acme") != "official_catalog" {
		t.Errorf("report %+v", r)
	}
	_, err = m.CatalogInstall(e.ID, e.Version, e.SHA256, nil, false)
	wantErr(t, err, "use update")
	_, err = m.CatalogInstall(e.ID, e.Version, e.SHA256, nil, true)
	wantErr(t, err, "newer")

	// Adoption: only an unknown-source package whose manifest matches the signed one.
	setSource := func(s string) { exec(t, m, "UPDATE plugin_package SET install_source = ? WHERE id = 'acme'", s) }
	setSource("sideload")
	wantErr(t, m.CatalogAdopt(e.ID, e.Version, e.SHA256), "unknown-source")
	setSource("unknown")
	exec(t, m, "UPDATE plugin_package SET manifest_json = '{}' WHERE id = 'acme'")
	wantErr(t, m.CatalogAdopt(e.ID, e.Version, e.SHA256), "differs")
	exec(t, m, "UPDATE plugin_package SET manifest_json = ? WHERE id = 'acme'", string(b))
	must(t, m.CatalogAdopt(e.ID, e.Version, e.SHA256))
	if sourceOf(t, m, "acme") != "official_catalog" {
		t.Error("not adopted")
	}
	// Installed 1.0.0 is older than the catalog's 2.0.0: the signed history file proves it.
	publish(t, f, "/o", with(clone(t, d), "version", "2.0.0"), &officialTest, nil)
	_, err = m.MarketRefresh()
	must(t, err)
	list, err = m.CatalogList()
	must(t, err)
	next := list[0]
	setSource("unknown")
	f.put("/o/packages/acme/1.0.0/package.json", b)
	f.put("/o/packages/acme/1.0.0/package.sig", []byte("bad"))
	if m.CatalogAdopt(next.ID, next.Version, next.SHA256) == nil || sourceOf(t, m, "acme") != "unknown" {
		t.Error("adopted with a bad history signature")
	}
	f.put("/o/packages/acme/1.0.0/package.sig", []byte(officialTest.sign(b)))
	must(t, m.CatalogAdopt(next.ID, next.Version, next.SHA256))

	// Update to the newer signed version.
	_, err = m.CatalogInstall(next.ID, next.Version, next.SHA256, nil, true)
	must(t, err)
	if versionOf(t, m, "acme") != "2.0.0" {
		t.Error("not updated")
	}
	setSource("sideload")
	publish(t, f, "/o", with(clone(t, d), "version", "3.0.0"), &officialTest, nil)
	_, err = m.MarketRefresh()
	must(t, err)
	list, err = m.CatalogList()
	must(t, err)
	_, err = m.CatalogInstall(list[0].ID, list[0].Version, list[0].SHA256, nil, true)
	wantErr(t, err, "official catalog")
}

func TestCatalogWasm(t *testing.T) {
	m := testManager(t)
	f := serveFiles(t)
	b := publish(t, f, "/o", wasmPkg("1.0.0", echoModule), &officialTest, nil)
	useCatalog(t, f.URL+"/o/index.json")
	sha := sha256Hex(b)
	f.put("/o/adapter.wasm", []byte("bad"))
	_, err := m.CatalogInstall("sample", "1.0.0", sha, nil, false)
	wantErr(t, err, "WASM SHA-256")
	f.put("/o/adapter.wasm", echoModule)
	// An official package needs all locales, which pkg provides.
	_, err = m.CatalogInstall("sample", "1.0.0", sha, nil, false)
	must(t, err)
	echo(t, m)
	_ = context.Background
}
