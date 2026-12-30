package plugin

// Catalog index fetching and caching, downloads, and the official catalog install paths.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/maindb"
	pic "github.com/lazygophers/aidog/internal/db/ent/maindb/pluginindexcache"
	pk "github.com/lazygophers/aidog/internal/db/ent/maindb/pluginpackage"
)

// allowLoopbackHTTP lets tests use a local fake market; production is https only.
var allowLoopbackHTTP = false

const (
	indexTTL   = 24 * 3600
	indexLimit = 2 << 20
)

// CatalogEntry is one downloadable package version.
type CatalogEntry struct {
	ID           string `json:"id"`
	Version      string `json:"version"`
	URL          string `json:"url"`
	SignatureURL string `json:"signature_url"`
	SHA256       string `json:"sha256"`
}

type marketEntry struct {
	CatalogEntry
	name, description, author any
}

type marketIndex struct {
	name, description any
	publicKeyURL      *string
	plugins           []marketEntry
	offline           bool
}

func parseEntries(v any) (out []marketEntry, err error) {
	list, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("invalid type: %s, expected a sequence", jsonKind(v))
	}
	for _, item := range list {
		o, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("invalid type: %s, expected struct MarketEntry", jsonKind(item))
		}
		r := &reader{o: o}
		e := marketEntry{CatalogEntry: CatalogEntry{ID: r.text("id", true), Version: r.text("version", true), URL: r.text("url", true),
			SignatureURL: r.text("signature_url", false), SHA256: r.text("sha256", true)}}
		for k, dst := range map[string]*any{"name": &e.name, "description": &e.description, "author": &e.author} {
			if o[k] == nil {
				continue
			}
			*dst = r.localized(k)
		}
		if r.err != nil {
			return nil, r.err
		}
		out = append(out, e)
	}
	return out, nil
}

// parseIndex accepts the bare array form and the object form.
func parseIndex(data []byte) (*marketIndex, error) {
	fail := func(err any) (*marketIndex, error) { return nil, fmt.Errorf("catalog: %v", err) }
	v, ok := decodeJSON(data)
	if !ok {
		return fail("invalid JSON")
	}
	idx := &marketIndex{}
	o, isObject := v.(map[string]any)
	list := v
	if isObject {
		r := &reader{o: o}
		if o["name"] != nil {
			idx.name = r.localized("name")
		}
		if o["description"] != nil {
			idx.description = r.localized("description")
		}
		if o["public_key_url"] != nil {
			s := r.text("public_key_url", false)
			idx.publicKeyURL = &s
		}
		list = r.list("plugins", true)
		if r.err != nil {
			return fail(r.err)
		}
	}
	var err error
	if idx.plugins, err = parseEntries(list); err != nil {
		return fail(err)
	}
	return idx, nil
}

func catalogBase(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("catalog: invalid URL: %w", err)
	}
	if u.Scheme == "" {
		return nil, errors.New("catalog: invalid URL: relative URL without a base")
	}
	allowed := u.Scheme == "https" || allowLoopbackHTTP && u.Scheme == "http" && u.Hostname() == "127.0.0.1"
	if !allowed || u.User != nil || strings.ContainsAny(raw, "?#") || u.Host == "" {
		return nil, errors.New("catalog: URL must be HTTPS without credentials, query or fragment")
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u, nil
}

func sameOrigin(a, b *url.URL) bool { return a.Scheme == b.Scheme && strings.EqualFold(a.Host, b.Host) }

// resolvePath joins a plain relative path under the catalog's directory.
func resolvePath(base *url.URL, rel string) (*url.URL, error) {
	for _, s := range strings.Split(rel, "/") {
		if s == "" || s == "." || s == ".." || strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_.") != "" {
			return nil, errors.New("validation: invalid relative catalog path")
		}
	}
	u := base.ResolveReference(&url.URL{Path: rel})
	dir := "/"
	if i := strings.LastIndex(base.Path, "/"); i >= 0 {
		dir = base.Path[:i] + "/"
	}
	if !sameOrigin(u, base) || !strings.HasPrefix(u.Path, dir) {
		return nil, errors.New("validation: catalog path outside directory")
	}
	return u, nil
}

type fetched struct {
	data               []byte
	etag, lastModified string
}

// fetch downloads u; nil means "not modified" for a conditional request.
func fetch(c *http.Client, u, stage string, limit int, etag, lastModified string) (*fetched, error) {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", stage, err)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if lastModified != "" {
		req.Header.Set("If-Modified-Since", lastModified)
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", stage, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified && (etag != "" || lastModified != "") {
		return nil, nil
	}
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("%s: HTTP %s", stage, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", stage, err)
	}
	if len(data) > limit {
		return nil, fmt.Errorf("%s: response exceeds %d bytes", stage, limit)
	}
	return &fetched{data, resp.Header.Get("ETag"), resp.Header.Get("Last-Modified")}, nil
}

func (m *Manager) fetchBytes(u, stage string, limit int) ([]byte, error) {
	c, err := m.client(nil)
	if err != nil {
		return nil, err
	}
	f, err := fetch(c, u, stage, limit, "", "")
	if err != nil {
		return nil, err
	}
	return f.data, nil
}

// fetchIndex tries each URL, then falls back to a cached copy marked offline. ignoreTTL still
// sends the cached validators.
func (m *Manager) fetchIndex(urls []string, at int64, ignoreTTL bool) (string, *marketIndex, error) {
	var failures []string
	for _, u := range urls {
		idx, err := m.loadIndex(u, at, ignoreTTL)
		if err == nil {
			return u, idx, nil
		}
		failures = append(failures, err.Error())
	}
	for _, u := range urls {
		row, err := getIndexCache(m.d, u)
		if err != nil || row == nil {
			continue
		}
		if idx, err := parseIndex(row.body); err == nil {
			slog.Warn("plugin market unreachable; using the locally cached index", "url", u)
			idx.offline = true
			return u, idx, nil
		}
	}
	return "", nil, errors.New(strings.Join(failures, "; "))
}

func (m *Manager) loadIndex(u string, at int64, ignoreTTL bool) (*marketIndex, error) {
	parsed, err := catalogBase(u)
	if err != nil {
		return nil, err
	}
	cached, err := getIndexCache(m.d, u)
	if err != nil {
		return nil, err
	}
	if cached != nil && !ignoreTTL && at-cached.fetchedAt >= 0 && at-cached.fetchedAt < indexTTL && cached.fetchedAt > 0 {
		if idx, err := parseIndex(cached.body); err == nil {
			return idx, nil
		}
	}
	c, err := m.client(nil)
	if err != nil {
		return nil, err
	}
	var etag, modified string
	if cached != nil {
		etag, modified = cached.etag, cached.lastModified
	}
	f, err := fetch(c, parsed.String(), "catalog", indexLimit, etag, modified)
	if err != nil {
		return nil, err
	}
	if f == nil {
		if cached == nil {
			return nil, errors.New("catalog: unexpected 304")
		}
		idx, err := parseIndex(cached.body)
		if err != nil {
			return nil, err
		}
		if _, err := m.d.Main.Writer.PluginIndexCache.Update().Where(pic.ID(u)).SetFetchedAt(at).Save(db.Bg); err != nil {
			slog.Warn("plugin index cache touch failed", "error", err)
		}
		return idx, nil
	}
	idx, err := parseIndex(f.data)
	if err != nil {
		return nil, err
	}
	if err := m.d.Main.Writer.PluginIndexCache.Create().SetID(u).SetBody(f.data).SetEtag(f.etag).SetLastModified(f.lastModified).
		SetFetchedAt(at).OnConflictColumns(pic.FieldID).Update(func(u *maindb.PluginIndexCacheUpsert) {
		u.UpdateBody().UpdateEtag().UpdateLastModified().UpdateFetchedAt()
	}).Exec(db.Bg); err != nil {
		slog.Warn("plugin index cache write failed", "error", err)
	}
	return idx, nil
}

func (m *Manager) fetchPublicKey(indexURL, keyURL string) (PublicKey, error) {
	var k PublicKey
	base, err := catalogBase(indexURL)
	if err != nil {
		return k, err
	}
	rel, err := url.Parse(keyURL)
	if err != nil {
		return k, fmt.Errorf("public key: %w", err)
	}
	u, err := catalogBase(base.ResolveReference(rel).String())
	if err != nil {
		return k, err
	}
	if !sameOrigin(u, base) {
		return k, errors.New("public key: URL must share the catalog origin")
	}
	data, err := m.fetchBytes(u.String(), "public key", 4<<10)
	if err != nil {
		return k, err
	}
	if !utf8.Valid(data) {
		return k, errors.New("public key: invalid utf-8 sequence")
	}
	if k, err = decodePublicKey(string(data)); err != nil {
		return k, fmt.Errorf("public key: %w", err)
	}
	return k, nil
}

// verifiedManifest downloads a package and checks digest, signature (when key is set) and identity.
func (m *Manager) verifiedManifest(catalogURL string, e CatalogEntry, key *PublicKey) ([]byte, *string, *Manifest, error) {
	base, err := catalogBase(catalogURL)
	if err != nil {
		return nil, nil, nil, err
	}
	pkgURL, err := resolvePath(base, e.URL)
	if err != nil {
		return nil, nil, nil, err
	}
	var sigURL *url.URL
	if key != nil {
		if e.SignatureURL == "" {
			return nil, nil, nil, errors.New("validation: signature required")
		}
		if sigURL, err = resolvePath(base, e.SignatureURL); err != nil {
			return nil, nil, nil, err
		}
	}
	data, err := m.fetchBytes(pkgURL.String(), "download", moduleMax)
	if err != nil {
		return nil, nil, nil, err
	}
	if !strings.EqualFold(sha256Hex(data), e.SHA256) {
		return nil, nil, nil, errors.New("validation: SHA-256 mismatch")
	}
	var sig *string
	if key != nil {
		if sig, err = m.fetchSignature(sigURL.String(), "download signature", data, *key); err != nil {
			return nil, nil, nil, err
		}
	}
	man, err := validManifest(data)
	if err != nil {
		return nil, nil, nil, err
	}
	if man.ID != e.ID || man.Version.String() != e.Version {
		return nil, nil, nil, errors.New("validation: catalog id or version does not match signed manifest")
	}
	return data, sig, man, nil
}

func (m *Manager) fetchSignature(u, stage string, data []byte, key PublicKey) (*string, error) {
	raw, err := m.fetchBytes(u, stage, 16<<10)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(raw) {
		return nil, errors.New("validation: signature UTF-8: invalid utf-8 sequence")
	}
	sig := string(raw)
	if err := verifySignature(data, sig, key); err != nil {
		return nil, fmt.Errorf("validation: %w", err)
	}
	return &sig, nil
}

func validManifest(data []byte) (*Manifest, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("validation: manifest UTF-8: invalid utf-8 sequence")
	}
	man, err := ParseManifest(data)
	if err != nil {
		return nil, fmt.Errorf("validation: %w", err)
	}
	return man, nil
}

// stageModules downloads the WASM files of a package into a temporary directory.
func (m *Manager) stageModules(catalogURL string, e CatalogEntry, man *Manifest) (dir string, err error) {
	if dir, err = os.MkdirTemp("", "aidog-plugin-"); err != nil {
		return "", fmt.Errorf("staging: %w", err)
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(dir)
		}
	}()
	base, err := catalogBase(catalogURL)
	if err != nil {
		return dir, err
	}
	prefix := path.Dir(e.URL)
	for _, item := range man.Entries {
		if item.Wasm == nil {
			continue
		}
		rel := item.Wasm.Path
		if prefix != "." {
			rel = prefix + "/" + rel
		}
		u, err := resolvePath(base, rel)
		if err != nil {
			return dir, err
		}
		module, err := m.fetchBytes(u.String(), "download WASM", moduleMax)
		if err != nil {
			return dir, err
		}
		sum := sha256.Sum256(module)
		if hex.EncodeToString(sum[:]) != item.Wasm.SHA256 {
			return dir, errors.New("validation: WASM SHA-256 mismatch")
		}
		if err := os.WriteFile(filepath.Join(dir, item.Wasm.Path), module, 0o644); err != nil {
			return dir, fmt.Errorf("staging WASM: %w", err)
		}
	}
	return dir, nil
}

// catalogInstall downloads an official package and installs it; update requires a newer version.
func (m *Manager) catalogInstall(catalogURL string, e CatalogEntry, key PublicKey, confirm []string, update bool) (*Report, error) {
	var before *identity
	if update {
		id, err := installIdentity(m.d, e.ID)
		if err != nil {
			return nil, err
		}
		if id == nil {
			return nil, errors.New("package is not installed")
		}
		if id.source != "official_catalog" && id.source != "builtin" || id.generation == "" {
			return nil, errors.New("package is not installed from the official catalog")
		}
		current, err := ParseVersion(id.version)
		if err != nil {
			return nil, fmt.Errorf("invalid installed version: %w", err)
		}
		target, err := ParseVersion(e.Version)
		if err != nil {
			return nil, fmt.Errorf("invalid target version: %w", err)
		}
		if target.Compare(current) <= 0 {
			return nil, errors.New("update requires a newer version")
		}
		before = id
	}
	data, sig, man, err := m.verifiedManifest(catalogURL, e, &key)
	if err != nil {
		return nil, err
	}
	dir, err := m.stageModules(catalogURL, e, man)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	switchLock.Lock()
	defer switchLock.Unlock()
	after, err := installIdentity(m.d, e.ID)
	if err != nil {
		return nil, err
	}
	if update && (after == nil || *after != *before) {
		return nil, errors.New("package changed during update")
	}
	if !update && after != nil {
		return nil, errors.New("package is already installed; use update")
	}
	report, err := m.install(request{data: data, sig: sig, sourceDir: dir, key: key, confirm: confirm, source: "official_catalog"})
	if err != nil {
		return nil, fmt.Errorf("installation: %w", err)
	}
	return report, nil
}

// verifiedHistory is the signed manifest of an older published version.
func (m *Manager) verifiedHistory(catalogURL, id, version string, key PublicKey) ([]byte, error) {
	if _, err := ParseVersion(version); err != nil {
		return nil, fmt.Errorf("invalid installed version: %w", err)
	}
	base, err := catalogBase(catalogURL)
	if err != nil {
		return nil, err
	}
	prefix := "packages/" + id + "/" + version
	pkgURL, err := resolvePath(base, prefix+"/package.json")
	if err != nil {
		return nil, err
	}
	sigURL, err := resolvePath(base, prefix+"/package.sig")
	if err != nil {
		return nil, err
	}
	data, err := m.fetchBytes(pkgURL.String(), "historical package", moduleMax)
	if err != nil {
		return nil, err
	}
	if _, err := m.fetchSignature(sigURL.String(), "historical signature", data, key); err != nil {
		return nil, err
	}
	man, err := validManifest(data)
	if err != nil {
		return nil, err
	}
	if man.ID != id || !man.Version.EqualsText(version) {
		return nil, errors.New("validation: historical id or version does not match signed manifest")
	}
	return data, nil
}

// adopt marks an unknown-source package as coming from the official catalog.
func (m *Manager) adopt(catalogURL string, e CatalogEntry, key PublicKey) error {
	id, err := installIdentity(m.d, e.ID)
	if err != nil {
		return err
	}
	if id == nil {
		return errors.New("package is not installed")
	}
	if id.source != "unknown" {
		return errors.New("only an unknown-source package can be adopted")
	}
	installed, err := getPackage(m.d, e.ID)
	if err != nil {
		return err
	}
	if installed == nil {
		return errors.New("package is not installed")
	}
	var data []byte
	if id.version == e.Version {
		data, _, _, err = m.verifiedManifest(catalogURL, e, &key)
	} else {
		data, err = m.verifiedHistory(catalogURL, e.ID, id.version, key)
	}
	if err != nil {
		return err
	}
	saved, ok := decodeJSON([]byte(installed.ManifestJSON))
	if !ok {
		return errors.New("invalid installed manifest: not JSON")
	}
	official, ok := decodeJSON(data)
	if !ok {
		return errors.New("invalid catalog manifest: not JSON")
	}
	if string(encodeJSON(saved)) != string(encodeJSON(official)) {
		return errors.New("installed manifest differs from catalog manifest")
	}
	switchLock.Lock()
	defer switchLock.Unlock()
	n, err := m.d.Main.Writer.PluginPackage.Update().Where(pk.ID(e.ID), pk.Version(id.version), pk.InstallSource("unknown"),
		pk.InstallGeneration(id.generation), pk.ManifestJSON(installed.ManifestJSON)).
		SetInstallSource("official_catalog").SetInstallGeneration(newID()).Save(db.Bg)
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("package changed or source is not unknown")
	}
	return nil
}
