package plugin

// Inspecting, installing, rolling back, listing and removing packages.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/db"
	pp "github.com/lazygophers/aidog/internal/db/ent/maindb/platformpreset"
	pk "github.com/lazygophers/aidog/internal/db/ent/maindb/pluginpackage"
	"github.com/lazygophers/aidog/internal/extconf"
	"github.com/lazygophers/aidog/internal/platform"
)

const (
	sideloadMax = 32 << 20
	moduleMax   = 16 << 20
)

// Report is what an install changed.
type Report struct {
	PackageID  string   `json:"package_id"`
	Version    string   `json:"version"`
	Official   bool     `json:"official"`
	Trusted    bool     `json:"trusted"`
	Platforms  []string `json:"platforms"`
	Middleware []string `json:"middleware"`
}

// Preview is the sideload inspection of a package before install.
type Preview struct {
	Source            string   `json:"source"`
	Name              any      `json:"name"`
	Version           string   `json:"version"`
	Author            any      `json:"author"`
	Description       any      `json:"description"`
	Permissions       []string `json:"permissions"`
	Protocols         []string `json:"protocols"`
	KnownProtocols    []string `json:"known_protocols"`
	Official          bool     `json:"official"`
	Trusted           bool     `json:"trusted"`
	AuthorFingerprint string   `json:"author_fingerprint"`
	SigState          string   `json:"sig_state"`
	SHA256            string   `json:"sha256"`
}

// Summary is one row of the package list.
type Summary struct {
	ID            string    `json:"id"`
	Name          any       `json:"name"`
	Description   any       `json:"description"`
	Features      []string  `json:"features"`
	Kind          string    `json:"kind"`
	Version       string    `json:"version"`
	Official      bool      `json:"official"`
	InstallSource string    `json:"install_source"`
	Trusted       bool      `json:"trusted"`
	Enabled       bool      `json:"enabled"`
	InstalledAt   int64     `json:"installed_at"`
	Platforms     []string  `json:"platforms"`
	Middleware    []string  `json:"middleware"`
	Pending       []Pending `json:"pending"`
}

// Pending is an entry registered but not run by this host.
type Pending struct {
	EntryID string `json:"entry_id"`
	Kind    string `json:"kind"`
	Type    string `json:"type"`
}

// Source says where a platform code's preset row came from.
type Source struct {
	Code   string `json:"code"`
	Source string `json:"source"`
}

// Detail is one package with its entries.
type Detail struct {
	Package        PackageRow `json:"package"`
	Entries        []EntryRow `json:"entries"`
	Sources        []Source   `json:"sources"`
	KnownProtocols []string   `json:"known_protocols"`
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// manifestEndpoints lists the protocols a manifest's presets declare.
func manifestEndpoints(doc any) (out []string) {
	top, _ := doc.(map[string]any)
	entries, _ := top["entries"].([]any)
	for _, e := range entries {
		entry, _ := e.(map[string]any)
		preset, _ := entry["preset"].(map[string]any)
		out = append(out, presetProtocols(preset)...)
	}
	return out
}

func presetProtocols(preset map[string]any) (out []string) {
	branches, _ := preset["endpoints"].(map[string]any)
	for _, b := range sortedKeys(branches) {
		list, _ := branches[b].([]any)
		for _, ep := range list {
			m, _ := ep.(map[string]any)
			if p, ok := m["protocol"].(string); ok {
				out = append(out, p)
			}
		}
	}
	return out
}

func knownProtocols(manifest []byte) []string {
	doc, _ := decodeJSON(manifest)
	return orEmpty(slices.DeleteFunc(manifestEndpoints(doc), func(p string) bool { return platform.WireName(p) == "unknown" }))
}

func parseUTF8(b []byte) (*Manifest, error) {
	if !utf8.Valid(b) {
		return nil, errors.New("包清单非 UTF-8：invalid utf-8 sequence")
	}
	return ParseManifest(b)
}

func (m *Manager) trustedKeys() (out []trustedKey, err error) {
	rows, err := trustedAuthors(m.d)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		k, err := PublicKeyFromB64(r.pubkey)
		if err != nil {
			return nil, err
		}
		out = append(out, trustedKey{r.fingerprint, k})
	}
	return out, nil
}

// download is a GET that refuses redirects and bodies over limit.
func download(c *http.Client, url string, limit int64) ([]byte, error) {
	resp, err := c.Get(url)
	if err != nil {
		return nil, fmt.Errorf("下载失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("下载失败：HTTP %s", resp.Status)
	}
	if resp.ContentLength > limit {
		return nil, fmt.Errorf("包超过大小上限（%d > %d 字节）", resp.ContentLength, limit)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("读取响应失败：%w", err)
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("包超过大小上限（%d > %d 字节）", len(b), limit)
	}
	return b, nil
}

// fetchURL downloads package.json and, when present, package.json.sig.
func (m *Manager) fetchURL(url string) ([]byte, *string, error) {
	if !strings.HasPrefix(url, "https://") && !(allowLoopbackHTTP && strings.HasPrefix(url, "http://127.0.0.1:")) {
		return nil, nil, errors.New("URL 安装仅支持 HTTPS")
	}
	c, err := m.client(nil)
	if err != nil {
		return nil, nil, err
	}
	body, err := download(c, url, sideloadMax)
	if err != nil {
		return nil, nil, err
	}
	raw, err := download(c, url+".sig", sideloadMax)
	if err != nil {
		return body, nil, nil
	}
	if !utf8.Valid(raw) {
		return nil, nil, errors.New("签名文件非 UTF-8：invalid utf-8 sequence")
	}
	sig := string(raw)
	return body, &sig, nil
}

func optionalFile(path string) *string {
	b, err := os.ReadFile(path)
	if err != nil || !utf8.Valid(b) {
		return nil
	}
	s := string(b)
	return &s
}

// Inspect reads a package directory or URL and reports what installing it would mean.
func (m *Manager) Inspect(source string) (*Preview, error) {
	official, err := OfficialPublicKey()
	if err != nil {
		return nil, err
	}
	trusted, err := m.trustedKeys()
	if err != nil {
		return nil, err
	}
	var data []byte
	var sig *string
	if strings.HasPrefix(source, "https://") {
		data, sig, err = m.fetchURL(source)
	} else {
		p := filepath.Join(source, packageFile)
		if data, err = os.ReadFile(p); err != nil {
			err = fmt.Errorf("读取 %s: %w", p, osErr(err))
		}
		sig = optionalFile(filepath.Join(source, sigFile))
	}
	if err != nil {
		return nil, err
	}
	return inspect(data, sig, official, trusted, source)
}

func inspect(data []byte, sig *string, official PublicKey, trusted []trustedKey, source string) (*Preview, error) {
	man, err := parseUTF8(data)
	if err != nil {
		return nil, err
	}
	o, err := classify(data, sig, official, trusted)
	if err != nil {
		return nil, err
	}
	protocols := []string{}
	for _, e := range man.Entries {
		protocols = append(protocols, presetProtocols(e.Preset)...)
	}
	return &Preview{source, man.Name, man.Version.String(), man.Author, man.Description, orEmpty(man.Permissions), protocols,
		knownProtocols(data), o.official, o.trusted, o.authorFP, o.state, sha256Hex(data)}, nil
}

// request is one install of package bytes.
type request struct {
	data      []byte
	sig       *string
	sourceDir string // where WASM modules are read from; "" when there is none
	key       PublicKey
	trusted   []trustedKey
	confirm   []string
	expectSHA string
	expect    *[2]string // id, version
	source    string     // builtin, sideload, official_catalog, market, unknown
}

var installLock sync.Mutex

// InstallDir installs from a local directory.
func (m *Manager) InstallDir(dir string, confirm []string, expectSHA string) (*Report, error) {
	r, err := m.sideloadRequest(confirm, expectSHA)
	if err != nil {
		return nil, err
	}
	switchLock.Lock()
	defer switchLock.Unlock()
	return m.installStaged(dir, r)
}

// InstallURL installs from an https URL.
func (m *Manager) InstallURL(url string, confirm []string, expectSHA string) (*Report, error) {
	r, err := m.sideloadRequest(confirm, expectSHA)
	if err != nil {
		return nil, err
	}
	if r.data, r.sig, err = m.fetchURL(url); err != nil {
		return nil, err
	}
	switchLock.Lock()
	defer switchLock.Unlock()
	return m.install(r)
}

func (m *Manager) sideloadRequest(confirm []string, expectSHA string) (request, error) {
	key, err := OfficialPublicKey()
	if err != nil {
		return request{}, err
	}
	trusted, err := m.trustedKeys()
	return request{key: key, trusted: trusted, confirm: confirm, expectSHA: expectSHA, source: "sideload"}, err
}

// installStaged copies dir first, so the files checked are the files installed. switchLock held.
func (m *Manager) installStaged(dir string, r request) (*Report, error) {
	stage, err := stagePackage(m.root, dir)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	p := filepath.Join(stage, packageFile)
	if r.data, err = os.ReadFile(p); err != nil {
		return nil, fmt.Errorf("读取 %s: %w", p, osErr(err))
	}
	r.sig, r.sourceDir = optionalFile(filepath.Join(stage, sigFile)), stage
	return m.install(r)
}

// Rollback reinstalls a version kept on disk.
func (m *Manager) Rollback(id, version string, confirm []string) (*Report, error) {
	key, err := OfficialPublicKey()
	if err != nil {
		return nil, err
	}
	switchLock.Lock()
	defer switchLock.Unlock()
	p, err := getPackage(m.d, id)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, errors.New("package is not installed")
	}
	dir, err := findVersion(m.root, id, version)
	if err != nil {
		return nil, err
	}
	return m.installStaged(dir, request{key: key, confirm: confirm, expect: &[2]string{id, version}, source: "unknown"})
}

// readModules loads and checks the WASM files of a package.
func readModules(man *Manifest, dir string) (map[string][]byte, error) {
	modules := map[string][]byte{}
	for i := range man.Entries {
		e := &man.Entries[i]
		if e.Wasm == nil {
			continue
		}
		if dir == "" {
			return nil, errors.New("catalog 包不支持 WASM 条目")
		}
		p := filepath.Join(dir, e.Wasm.Path)
		info, err := os.Lstat(p)
		if err != nil {
			return nil, fmt.Errorf("读取 WASM 元数据失败：%w", osErr(err))
		}
		if !info.Mode().IsRegular() {
			return nil, errors.New("WASM 路径必须是普通文件")
		}
		module, err := readCapped(p, moduleMax)
		if err != nil {
			return nil, fmt.Errorf("读取 WASM 失败：%w", err)
		}
		if len(module) > moduleMax {
			return nil, errors.New("WASM 文件超过大小上限")
		}
		if sha256Hex(module) != e.Wasm.SHA256 {
			return nil, errors.New("WASM SHA-256 不匹配")
		}
		bindings := e.bindings()
		rt, err := newRuntime(module, bindings)
		if err == nil {
			err = rt.validateABI(bindings)
			rt.close()
		}
		if err != nil {
			return nil, fmt.Errorf("无效 WASM：%w", err)
		}
		if old, ok := modules[e.Wasm.Path]; ok && string(old) != string(module) {
			return nil, errors.New("同名 WASM 模块内容不一致")
		}
		modules[e.Wasm.Path] = module
	}
	return modules, nil
}

// bindings are the exports an entry's module must have.
func (e *Entry) bindings() (out []string) {
	if hooks, err := e.hooks(); err == nil {
		for _, h := range hooks {
			out = append(out, h.Binding)
		}
		return out
	}
	for _, c := range e.Contract {
		if c.Binding != nil {
			out = append(out, *c.Binding)
		}
	}
	return out
}

func readCapped(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit+1))
}

func modelRowOf(code string, model any) (modelRow, bool) {
	v, _ := model.(map[string]any)
	id, ok := v["model_id"].(string)
	if !ok {
		return modelRow{}, false
	}
	text := func(k string) string { s, _ := v[k].(string); return s }
	list := func(k string) string {
		l, _ := v[k].([]any)
		out := []string{}
		for _, x := range l {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return string(encodeJSON(out))
	}
	num := func(k string) *int64 {
		if n, ok := v[k].(interface{ Int64() (int64, error) }); ok {
			if i, err := n.Int64(); err == nil {
				return &i
			}
		}
		return nil
	}
	canonical := text("canonical_model")
	if canonical == "" {
		canonical = id
	}
	official, _ := v["official"].(bool)
	return modelRow{code, id, text("display_name"), strings.ToLower(canonical), text("family"), text("version"),
		strings.ToLower(text("predecessor")), list("capabilities"), list("builtin_tools_excluded"),
		num("max_input_tokens"), num("max_output_tokens"), num("context_window"), official, ""}, true
}

type seed struct {
	code, endpoints string
	quota           bool
}

// install validates package bytes, publishes the files and writes the rows. switchLock held.
func (m *Manager) install(r request) (*Report, error) {
	installLock.Lock()
	defer installLock.Unlock()
	if r.expectSHA != "" && r.expectSHA != sha256Hex(r.data) {
		return nil, errors.New("包内容与检查结果不一致（摘要变化）：包在检查后被替换或篡改，拒绝安装")
	}
	man, err := parseUTF8(r.data)
	if err != nil {
		return nil, err
	}
	builtin := r.source == "builtin"
	if !builtin && (isBuiltinID(man.ID) || slices.ContainsFunc(man.Entries, func(e Entry) bool { return builtinCodes()[e.Code] })) {
		return nil, errors.New("builtin_reserved: package id or platform code is reserved by the built-in plugin")
	}
	version := man.Version.String()
	if r.expect != nil && (man.ID != r.expect[0] || !man.Version.EqualsText(r.expect[1])) {
		return nil, errors.New("saved package id or version does not match requested version")
	}
	o, err := classify(r.data, r.sig, r.key, r.trusted)
	if err != nil {
		return nil, err
	}
	if builtin && !o.official {
		return nil, errors.New("builtin package signature is not official")
	}
	if o.official {
		if err := errors.Join(checkOfficial(man.Name, "package.name"), checkOfficial(man.Author, "package.author"),
			checkOfficial(man.Description, "package.description")); err != nil {
			return nil, errors.New(strings.SplitN(err.Error(), "\n", 2)[0])
		}
	}
	modules, err := readModules(man, r.sourceDir)
	if err != nil {
		return nil, err
	}

	in := packageInstall{rules: map[string][]rule{}}
	platforms, middleware := []string{}, []string{}
	var seeds []seed
	// The stored JSON is taken from a second, order-preserving parse: serde_json keeps key order.
	ordered, err := extconf.Parse(r.data)
	if err != nil {
		return nil, err
	}
	rawEntries, _ := ordered.(*extconf.Object).Get("entries").([]any)
	rawEntry := func(i int, key string) any { o, _ := rawEntries[i].(*extconf.Object); return o.Get(key) }
	for i := range man.Entries {
		e := &man.Entries[i]
		if e.Kind == "middleware" {
			if e.Type == "rules" {
				rules, err := parseRules(e.Config)
				if err != nil {
					return nil, fmt.Errorf("middleware entry %s: %w", e.ID, err)
				}
				in.rules[e.ID] = rules
			}
			middleware = append(middleware, e.Type)
			continue
		}
		if err := checkPlatformCode(o.official, man.ID, e.Code); err != nil {
			return nil, fmt.Errorf("条目 %s：%w", e.ID, err)
		}
		var raw [][2]string
		branches, _ := e.Preset["endpoints"].(map[string]any)
		for _, b := range sortedKeys(branches) {
			list, _ := branches[b].([]any)
			for i, ep := range list {
				obj, _ := ep.(map[string]any)
				if p, ok := obj["protocol"].(string); ok && platform.WireName(p) == "unknown" && strings.TrimSpace(p) != "unknown" {
					raw = append(raw, [2]string{fmt.Sprintf("%s/%d", b, i), p})
				}
			}
		}
		if len(raw) > 0 {
			if err := validateRawContract(e.Code, e.Contract, raw); err != nil {
				return nil, fmt.Errorf("条目 %s：%w", e.ID, err)
			}
		}
		models, _ := rawEntry(i, "models").([]any)
		for j, model := range e.Models {
			row, ok := modelRowOf(e.Code, model)
			if !ok {
				return nil, fmt.Errorf("条目 %s models[%d]：缺少 model_id，无法登记", e.ID, j)
			}
			row.price = extconf.Compact(models[j])
			in.models = append(in.models, row)
		}
		preset, _ := rawEntry(i, "preset").(*extconf.Object)
		preset.Set("last_updated", json.Number(strconv.FormatInt(now()/1000, 10)))
		in.presets = append(in.presets, [2]string{e.Code, extconf.Compact(preset)})
		platforms = append(platforms, e.Code)
		if !builtin {
			var endpoints []platform.Endpoint
			if platform.Decode(branches["default"], &endpoints) != nil {
				endpoints = nil
			}
			seeds = append(seeds, seed{e.Code, string(encodeJSON(orEmpty(endpoints))), e.Quota != nil})
		}
	}

	existing, err := listEntries(m.d)
	if err != nil {
		return nil, err
	}
	for _, code := range platforms {
		i := slices.IndexFunc(existing, func(e EntryRow) bool { return e.Kind == "platform" && e.Code == code })
		if i >= 0 && existing[i].PackageID != man.ID {
			return nil, fmt.Errorf("平台 code \"%s\" 已由包 \"%s\" 登记：跨包同 code 冲突，拒绝激活", code, existing[i].PackageID)
		}
	}
	// The compiled registry has no platform, so an official package never overrides a bundled one.

	ts := now()
	text := strings.ToValidUTF8(string(r.data), "\uFFFD")
	installed, err := getPackage(m.d, man.ID)
	if err != nil {
		return nil, err
	}
	if installed != nil && installed.Version == version && sameVersionConflict(installed.ManifestJSON, text) {
		return nil, errors.New("同版本插件包内容不一致，拒绝安装")
	}
	for i, e := range man.Entries {
		row := EntryRow{PackageID: man.ID, EntryID: e.ID, Kind: e.Kind, Status: "active", ConfigJSON: "{}"}
		if e.Kind == "platform" {
			row.Code = e.Code
		} else {
			if e.Type != "rules" && e.Type != "hooks" {
				row.Status = "registered"
			}
			row.Type, row.ConfigJSON = e.Type, extconf.Compact(rawEntry(i, "config"))
		}
		in.entries = append(in.entries, row)
	}

	kind, other := "platform", "middleware"
	if len(platforms) == 0 {
		kind, other = other, kind
	}
	previous := ""
	if installed != nil {
		if installed.Version != version {
			if previous, err = findVersion(m.root, man.ID, installed.Version); err != nil {
				return nil, fmt.Errorf("current package version cannot be preserved: %w", err)
			}
		} else if installed.ManifestJSON != string(r.data) || installed.Official != o.official {
			return nil, errors.New("package version conflicts with installed manifest or trust")
		}
	}
	if _, err := os.Stat(filepath.Join(m.root, other, man.ID, version)); err == nil {
		return nil, errors.New("package version already exists in another kind")
	}
	if previous != "" {
		if err := clearRetirement(previous); err != nil {
			return nil, err
		}
	}
	files := map[string][]byte{packageFile: r.data}
	if r.sig != nil {
		files[sigFile] = []byte(*r.sig)
	}
	conflict := errVersionContent
	for name, module := range modules {
		files[name], conflict = module, errors.New("已存在的插件版本内容不一致")
	}
	kindRoot := filepath.Join(m.root, kind)
	published, err := saveFiles(kindRoot, man.ID, version, files, conflict)
	if err != nil {
		return nil, err
	}
	in.pkg = PackageRow{ID: man.ID, Version: version, Official: o.official, TrustedAuthorFP: o.authorFP, ManifestJSON: text, InstalledAt: ts}
	if err := storePackage(m.d, in, r.source); err != nil {
		if published {
			_ = os.RemoveAll(filepath.Join(kindRoot, man.ID, version))
		}
		m.invalidate()
		return nil, err
	}
	m.invalidate()
	if previous != "" {
		if err := markRetired(previous, now()/1000); err != nil {
			slog.Warn("cannot record plugin version retirement; version will be retained", "error", err)
		}
	}
	for _, s := range seeds {
		if err := createPlatformRow(m.d, s.code, s.endpoints, s.quota); err != nil {
			return nil, err
		}
	}
	m.invalidate()
	m.reloadRules()
	appctx.Emit("registry-updated", nil)
	return &Report{man.ID, version, o.official, o.trusted, platforms, middleware}, nil
}

// sameVersionConflict: a version with WASM must not change its manifest.
func sameVersionConflict(previous, current string) bool {
	a, _ := decodeJSON([]byte(previous))
	b, _ := decodeJSON([]byte(current))
	hasWasm := func(v any) bool {
		o, _ := v.(map[string]any)
		entries, _ := o["entries"].([]any)
		return slices.ContainsFunc(entries, func(e any) bool { m, _ := e.(map[string]any); return m["wasm"] != nil })
	}
	return (hasWasm(a) || hasWasm(b)) && string(encodeJSON(a)) != string(encodeJSON(b))
}

// presetKeyPrefixes are the key prefixes of every installed preset.
func presetKeyPrefixes(d *db.DB) []string {
	docs, err := d.Main.Reader.PlatformPreset.Query().Where(pp.DeletedAt(0)).Select(pp.FieldPresetData).Strings(db.Bg)
	if err != nil {
		slog.Warn("read platform presets", "error", err)
	}
	var out []string
	for _, doc := range docs {
		v, _ := decodeJSON([]byte(doc))
		o, _ := v.(map[string]any)
		list, _ := o["key_prefixes"].([]any)
		for _, p := range list {
			if s, ok := p.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func (m *Manager) reloadRules() {
	if err := m.d.RefreshPluginKeyPrefixes(presetKeyPrefixes(m.d)); err != nil {
		slog.Warn("refresh middleware key prefixes after plugin change failed", "error", err)
	}
	m.invalidate()
	if err := m.reloadHooks(); err != nil {
		slog.Warn("reload middleware WASM modules after plugin change failed", "error", err)
	}
}

// Uninstall removes a package, its rows and its files.
func (m *Manager) Uninstall(id string) error {
	if err := m.uninstall(id); err != nil {
		return err
	}
	appctx.Emit("registry-updated", nil)
	return nil
}

func (m *Manager) uninstall(id string) error {
	switchLock.Lock()
	defer switchLock.Unlock()
	if err := removePackage(m.d, id); err != nil {
		return err
	}
	m.invalidate()
	m.reloadRules()
	if _, err := removePackageFiles(m.root, id); err != nil {
		slog.Warn("remove uninstalled plugin files failed", "package", id, "error", err)
	}
	return nil
}

// SetEnabled turns a package on or off.
func (m *Manager) SetEnabled(id string, enabled bool) error {
	switchLock.Lock()
	defer switchLock.Unlock()
	if err := changedOne(m.d.Main.Writer.PluginPackage.Update().Where(pk.ID(id)).SetEnabled(enabled).SetUpdatedAt(now()).Save(db.Bg)); err != nil {
		return err
	}
	m.invalidate()
	m.reloadRules()
	appctx.Emit("registry-updated", nil)
	return nil
}

// Summaries is the installed package list.
func (m *Manager) Summaries() ([]Summary, error) {
	packages, err := listPackages(m.d)
	if err != nil {
		return nil, err
	}
	out := []Summary{}
	for _, p := range packages {
		entries, err := entriesOf(m.d, p.ID)
		if err != nil {
			return nil, err
		}
		doc, _ := decodeJSON([]byte(p.ManifestJSON))
		top, _ := doc.(map[string]any)
		s := Summary{ID: p.ID, Features: []string{}, Version: p.Version, Official: p.Official, InstallSource: p.InstallSource,
			Trusted: p.TrustedAuthorFP != "", Enabled: p.Enabled, InstalledAt: p.InstalledAt, Platforms: []string{}, Middleware: []string{}, Pending: []Pending{}}
		if localized(top["name"]) {
			s.Name = top["name"]
		}
		if localized(top["description"]) {
			s.Description = top["description"]
		}
		declared, _ := top["entries"].([]any)
		has := func(f func(e, preset map[string]any) bool) bool {
			return slices.ContainsFunc(declared, func(v any) bool {
				e, _ := v.(map[string]any)
				preset, _ := e["preset"].(map[string]any)
				return f(e, preset)
			})
		}
		notEmpty := func(v any) bool { l, _ := v.([]any); return len(l) > 0 }
		if has(func(e, _ map[string]any) bool { return notEmpty(e["models"]) }) {
			s.Features = append(s.Features, "models")
		}
		if has(func(e, p map[string]any) bool { return e["quota"] != nil || notEmpty(p["quota_scripts"]) }) {
			s.Features = append(s.Features, "quota")
		}
		if has(func(e, _ map[string]any) bool { return e["wasm"] != nil }) {
			s.Features = append(s.Features, "wasm")
		}
		if slices.ContainsFunc(entries, func(e EntryRow) bool { return e.Kind == "middleware" && e.Status == "active" }) {
			s.Features = append(s.Features, "middleware")
		}
		if len(entries) > 0 && !slices.ContainsFunc(entries, func(e EntryRow) bool { return e.Kind != entries[0].Kind }) {
			s.Kind = entries[0].Kind
		}
		for _, e := range entries {
			switch e.Kind {
			case "platform":
				s.Platforms = append(s.Platforms, e.Code)
			case "middleware":
				s.Middleware = append(s.Middleware, e.EntryID)
			}
			if e.Status == "registered" {
				s.Pending = append(s.Pending, Pending{e.EntryID, e.Kind, e.Type})
			}
		}
		out = append(out, s)
	}
	return out, nil
}

// PackageDetail is one package with its entries and preset sources.
func (m *Manager) PackageDetail(id string) (*Detail, error) {
	p, err := getPackage(m.d, id)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, errors.New("plugin package not found")
	}
	entries, err := entriesOf(m.d, id)
	if err != nil {
		return nil, err
	}
	sources := []Source{}
	for _, code := range platformCodes(entries) {
		s, err := m.d.Main.Reader.PlatformPreset.Query().Where(pp.DeletedAt(0), pp.ID(code)).Select(pp.FieldSource).Strings(db.Bg)
		if err == nil && len(s) > 0 {
			sources = append(sources, Source{code, s[0]})
		}
	}
	return &Detail{*p, orEmpty(entries), sources, knownProtocols([]byte(p.ManifestJSON))}, nil
}
