package plugin

// The plugin markets: the built-in official one and the user's, their catalogs, installs from
// them, and the update check (Rust market.rs, update_check.rs, the catalog_* commands).

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lazygophers/aidog/internal/applog"
)

const (
	officialMarket = "official"
	githubCatalog  = "https://raw.githubusercontent.com/lazygophers/aidog/master/plugins/index.json"
	jsdelivrIndex  = "https://cdn.jsdelivr.net/gh/lazygophers/aidog@master/plugins/index.json"
)

// testCatalog replaces the official catalog URL and key in tests.
var testCatalog *struct {
	url, key string
}

func catalogURLs() []string {
	if testCatalog != nil {
		return []string{testCatalog.url}
	}
	if u := os.Getenv("AIDOG_PLUGIN_CATALOG_URL"); strings.TrimSpace(u) != "" {
		return []string{u}
	}
	return []string{githubCatalog, jsdelivrIndex}
}

func catalogKey() (PublicKey, error) {
	load := OfficialPublicKey
	if testCatalog != nil {
		load = func() (PublicKey, error) { return PublicKeyFromB64(testCatalog.key) }
	}
	k, err := load()
	if err != nil {
		err = fmt.Errorf("validation: %w", err)
	}
	return k, err
}

func unix() int64 { return time.Now().Unix() }

// Market is one configured market and the state of its index.
type Market struct {
	ID          string  `json:"id"`
	IndexURL    string  `json:"index_url"`
	Builtin     bool    `json:"builtin"`
	Name        any     `json:"name"`
	Description any     `json:"description"`
	KeySource   string  `json:"key_source"`
	PluginCount *uint32 `json:"plugin_count"`
	Error       *string `json:"error"`
	Offline     bool    `json:"offline"`
	RefreshedAt *int64  `json:"refreshed_at"`
}

// MarketRow is one plugin offered by a market.
type MarketRow struct {
	MarketID          string  `json:"market_id"`
	ID                string  `json:"id"`
	Version           string  `json:"version"`
	Name              any     `json:"name"`
	Description       any     `json:"description"`
	Author            any     `json:"author"`
	Verify            string  `json:"verify"`
	InstalledVersion  *string `json:"installed_version"`
	InstalledSource   *string `json:"installed_source"`
	InstalledMarketID *string `json:"installed_market_id"`
}

// MarketError is a market whose index could not be read.
type MarketError struct {
	MarketID string `json:"market_id"`
	Message  string `json:"message"`
}

// CatalogAll is every market's plugins.
type CatalogAll struct {
	Rows           []MarketRow   `json:"rows"`
	Errors         []MarketError `json:"errors"`
	OfflineMarkets []string      `json:"offline_markets"`
}

// MarketPreview is one market package before install.
type MarketPreview struct {
	ID                string   `json:"id"`
	Version           string   `json:"version"`
	Name              any      `json:"name"`
	Description       any      `json:"description"`
	Author            any      `json:"author"`
	Verify            string   `json:"verify"`
	Permissions       []string `json:"permissions"`
	Platforms         []string `json:"platforms"`
	InstalledRelation string   `json:"installed_relation"`
	InstalledVersion  *string  `json:"installed_version"`
}

type marketSource struct {
	id, url string
	builtin bool
	userKey *string
}

type loadedMarket struct {
	url       string
	key       *PublicKey
	keySource string
	index     *marketIndex
}

func (m *Manager) sources() ([]marketSource, error) {
	out := []marketSource{{id: officialMarket, url: catalogURLs()[0], builtin: true}}
	rows, err := marketRows(m.d)
	for _, r := range rows {
		out = append(out, marketSource{id: r.id, url: r.url, userKey: r.pubkey})
	}
	return out, err
}

func (m *Manager) findSource(id string) (marketSource, error) {
	all, err := m.sources()
	if err != nil {
		return marketSource{}, err
	}
	if i := slices.IndexFunc(all, func(s marketSource) bool { return s.id == id }); i >= 0 {
		return all[i], nil
	}
	return marketSource{}, errors.New("market_not_found")
}

func (m *Manager) load(src marketSource, revalidate bool) (*loadedMarket, error) {
	if src.builtin {
		u, idx, err := m.fetchIndex(catalogURLs(), unix(), revalidate)
		if err != nil {
			return nil, err
		}
		k, err := catalogKey()
		if err != nil {
			return nil, err
		}
		return &loadedMarket{u, &k, "official", idx}, nil
	}
	_, idx, err := m.fetchIndex([]string{src.url}, unix(), revalidate)
	if err != nil {
		return nil, err
	}
	l := &loadedMarket{url: src.url, keySource: "none", index: idx}
	switch {
	case src.userKey != nil:
		k, err := PublicKeyFromB64(*src.userKey)
		if err != nil {
			return nil, fmt.Errorf("public key: %w", err)
		}
		l.key, l.keySource = &k, "user"
	case idx.publicKeyURL != nil:
		k, err := m.fetchPublicKey(src.url, *idx.publicKeyURL)
		if err != nil {
			return nil, err
		}
		l.key, l.keySource = &k, "index"
	}
	return l, nil
}

// latest keeps the newest entry of each id, in first-seen order.
func latest(entries []marketEntry) (out []marketEntry) {
	for _, e := range entries {
		i := slices.IndexFunc(out, func(o marketEntry) bool { return o.ID == e.ID })
		if i < 0 {
			out = append(out, e)
			continue
		}
		a, errA := ParseVersion(e.Version)
		b, errB := ParseVersion(out[i].Version)
		if errA != nil || errB != nil || a.Compare(b) > 0 {
			out[i] = e
		}
	}
	return out
}

func verifyLevel(keySource string) string {
	switch keySource {
	case "official":
		return "official"
	case "none":
		return "sha256_only"
	}
	return "signed"
}

func (m *Manager) rowsOf(market string, l *loadedMarket) ([]MarketRow, error) {
	var out []MarketRow
	for _, e := range latest(l.index.plugins) {
		o, err := packageOrigin(m.d, e.ID)
		if err != nil {
			return nil, err
		}
		row := MarketRow{MarketID: market, ID: e.ID, Version: e.Version, Name: e.name, Description: e.description, Author: e.author, Verify: verifyLevel(l.keySource)}
		if o != nil {
			row.InstalledVersion, row.InstalledSource = &o.version, &o.source
			switch o.source {
			case "official_catalog":
				id := officialMarket
				row.InstalledMarketID = &id
			case "market":
				row.InstalledMarketID = &o.market
			}
		}
		out = append(out, row)
	}
	return out, nil
}

func (m *Manager) refreshedAt(u string) *int64 {
	c, err := getIndexCache(m.d, u)
	if err != nil || c == nil || c.fetchedAt <= 0 {
		return nil
	}
	ms := c.fetchedAt * 1000
	return &ms
}

func (m *Manager) describe(src marketSource) Market {
	out := Market{ID: src.id, IndexURL: src.url, Builtin: src.builtin}
	l, err := m.load(src, false)
	if err != nil {
		text := err.Error()
		out.Error, out.KeySource = &text, "none"
		if src.userKey != nil {
			out.KeySource = "user"
		}
		if src.builtin {
			out.KeySource = "official"
		}
	} else {
		n := uint32(len(latest(l.index.plugins)))
		out.IndexURL, out.Name, out.Description, out.KeySource = l.url, l.index.name, l.index.description, l.keySource
		out.PluginCount, out.Offline = &n, l.index.offline
	}
	out.RefreshedAt = m.refreshedAt(out.IndexURL)
	return out
}

// parallel runs f over every source at once and keeps the order.
func parallel[T any](sources []marketSource, f func(marketSource) T) []T {
	out := make([]T, len(sources))
	var wg sync.WaitGroup
	for i, s := range sources {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer applog.Keep()
			out[i] = f(s)
		}()
	}
	wg.Wait()
	return out
}

// Markets lists the configured markets.
func (m *Manager) Markets() ([]Market, error) {
	all, err := m.sources()
	if err != nil {
		return nil, err
	}
	return parallel(all, m.describe), nil
}

// MarketAdd adds a user market after one successful load.
func (m *Manager) MarketAdd(indexURL string, pubkey *string) (*Market, error) {
	indexURL = strings.TrimSpace(indexURL)
	if pubkey != nil {
		k := strings.TrimSpace(*pubkey)
		pubkey = &k
		if k == "" {
			pubkey = nil
		} else if _, err := PublicKeyFromB64(k); err != nil {
			return nil, fmt.Errorf("public key: %w", err)
		}
	}
	sum := sha256.Sum256([]byte(indexURL))
	src := marketSource{id: hex.EncodeToString(sum[:6]), url: indexURL, userKey: pubkey}
	if slices.Contains(catalogURLs(), indexURL) {
		return nil, errors.New("market_already_exists")
	}
	if _, err := m.load(src, false); err != nil {
		return nil, err
	}
	res, err := m.d.Main.Write.Exec("INSERT OR IGNORE INTO plugin_market (id, index_url, pubkey_b64, created_at) VALUES (?, ?, ?, ?)", src.id, indexURL, pubkey, now())
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, errors.New("market_already_exists")
	}
	out := m.describe(src)
	return &out, nil
}

// MarketRemove removes a user market and its cached index.
func (m *Manager) MarketRemove(id string) error {
	if id == officialMarket {
		return errors.New("builtin_market_not_removable")
	}
	var u string
	_ = m.d.Main.Read.QueryRow("SELECT index_url FROM plugin_market WHERE id = ?", id).Scan(&u)
	res, err := m.d.Main.Write.Exec("DELETE FROM plugin_market WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errors.New("market_not_found")
	}
	if u != "" {
		_, err = m.d.Main.Write.Exec("DELETE FROM plugin_index_cache WHERE url = ?", u)
	}
	return err
}

// MarketRefresh expires every cached index; the next read revalidates.
func (m *Manager) MarketRefresh() (uint32, error) {
	res, err := m.d.Main.Write.Exec("UPDATE plugin_index_cache SET fetched_at = 0")
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return uint32(n), err
}

// MarketPlugins lists one market.
func (m *Manager) MarketPlugins(id string) ([]MarketRow, error) {
	src, err := m.findSource(id)
	if err != nil {
		return nil, err
	}
	l, err := m.load(src, false)
	if err != nil {
		return nil, err
	}
	rows, err := m.rowsOf(id, l)
	return orEmpty(rows), err
}

// CatalogAll lists every market; a failing one is reported, not fatal.
func (m *Manager) CatalogAll() (*CatalogAll, error) {
	all, err := m.sources()
	if err != nil {
		return nil, err
	}
	type result struct {
		rows    []MarketRow
		offline bool
		err     error
	}
	results := parallel(all, func(s marketSource) result {
		l, err := m.load(s, false)
		if err != nil {
			return result{err: err}
		}
		rows, err := m.rowsOf(s.id, l)
		return result{rows, l.index.offline, err}
	})
	out := &CatalogAll{Rows: []MarketRow{}, Errors: []MarketError{}, OfflineMarkets: []string{}}
	for i, r := range results {
		if r.err != nil {
			out.Errors = append(out.Errors, MarketError{all[i].id, r.err.Error()})
			continue
		}
		out.Rows = append(out.Rows, r.rows...)
		if r.offline {
			out.OfflineMarkets = append(out.OfflineMarkets, all[i].id)
		}
	}
	return out, nil
}

func sameMarket(market string, o *origin) bool {
	if market == officialMarket {
		return o.source == "official_catalog" || o.source == "builtin"
	}
	return o.source == "market" && o.market == market
}

// installedHere reports whether the package is installed, refusing one from another source.
func (m *Manager) installedHere(market, id string) (bool, error) {
	o, err := packageOrigin(m.d, id)
	if err != nil || o == nil {
		return false, err
	}
	if !sameMarket(market, o) {
		return false, errors.New("installed_from_other_source")
	}
	return true, nil
}

func (m *Manager) resolve(market, id string) (marketSource, *loadedMarket, CatalogEntry, error) {
	var e CatalogEntry
	src, err := m.findSource(market)
	if err != nil {
		return src, nil, e, err
	}
	l, err := m.load(src, false)
	if err != nil {
		return src, nil, e, err
	}
	for _, x := range latest(l.index.plugins) {
		if x.ID == id {
			return src, l, x.CatalogEntry, nil
		}
	}
	return src, nil, e, errors.New("plugin_not_found")
}

// MarketPreviewOf inspects a market package and relates it to the installed one.
func (m *Manager) MarketPreviewOf(market, id string) (*MarketPreview, error) {
	_, l, e, err := m.resolve(market, id)
	if err != nil {
		return nil, err
	}
	_, _, man, err := m.verifiedManifest(l.url, e, l.key)
	if err != nil {
		return nil, err
	}
	o, err := packageOrigin(m.d, id)
	if err != nil {
		return nil, err
	}
	out := &MarketPreview{ID: man.ID, Version: man.Version.String(), Name: man.Name, Description: man.Description, Author: man.Author,
		Verify: verifyLevel(l.keySource), Permissions: orEmpty(man.Permissions), Platforms: []string{}, InstalledRelation: "not_installed"}
	for _, entry := range man.Entries {
		if entry.Kind == "platform" {
			out.Platforms = append(out.Platforms, entry.Code)
		}
	}
	if o != nil {
		out.InstalledVersion, out.InstalledRelation = &o.version, "installed_from_other_source"
		if sameMarket(market, o) {
			out.InstalledRelation = "upgrade"
			if cur, err := ParseVersion(o.version); err == nil && cur.Compare(man.Version) == 0 {
				out.InstalledRelation = "same_version"
			} else if err == nil && cur.Compare(man.Version) > 0 {
				out.InstalledRelation = "downgrade"
			}
		}
	}
	return out, nil
}

// MarketInstall installs or updates a package from a market.
func (m *Manager) MarketInstall(market, id string, confirm []string) (*Report, error) {
	src, l, e, err := m.resolve(market, id)
	if err != nil {
		return nil, err
	}
	installed, err := m.installedHere(market, id)
	if err != nil {
		return nil, err
	}
	if src.builtin {
		return m.catalogInstall(l.url, e, *l.key, confirm, installed)
	}
	data, _, man, err := m.verifiedManifest(l.url, e, l.key)
	if err != nil {
		return nil, err
	}
	dir, err := m.stageModules(l.url, e, man)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	switchLock.Lock()
	defer switchLock.Unlock()
	if _, err := m.installedHere(market, id); err != nil {
		return nil, err
	}
	key, err := OfficialPublicKey()
	if err != nil {
		return nil, err
	}
	report, err := m.install(request{data: data, sourceDir: dir, key: key, source: "market"})
	if err != nil {
		return nil, fmt.Errorf("installation: %w", err)
	}
	_, err = m.d.Main.Write.Exec("UPDATE plugin_package SET market_id = ? WHERE id = ?", market, id)
	return report, err
}

// ---- official catalog commands ----

func (m *Manager) catalog() (string, []CatalogEntry, error) {
	u, idx, err := m.fetchIndex(catalogURLs(), unix(), false)
	if err != nil {
		return "", nil, err
	}
	out := []CatalogEntry{}
	for _, p := range idx.plugins {
		out = append(out, p.CatalogEntry)
	}
	return u, out, nil
}

// CatalogList is the official catalog.
func (m *Manager) CatalogList() ([]CatalogEntry, error) {
	_, l, err := m.catalog()
	return l, err
}

func (m *Manager) selected(id, version, sha string) (string, []CatalogEntry, CatalogEntry, error) {
	u, entries, err := m.catalog()
	if err != nil {
		return "", nil, CatalogEntry{}, err
	}
	for _, e := range entries {
		if e.ID == id && e.Version == version && e.SHA256 == sha {
			return u, entries, e, nil
		}
	}
	return "", nil, CatalogEntry{}, errors.New("catalog: selected package version has changed")
}

// CatalogPreview verifies the package; the codes it would override are bundled ones, of which the
// compiled registry has none.
func (m *Manager) CatalogPreview(id, version, sha string) ([]string, error) {
	u, _, e, err := m.selected(id, version, sha)
	if err != nil {
		return nil, err
	}
	key, err := catalogKey()
	if err != nil {
		return nil, err
	}
	if _, _, _, err := m.verifiedManifest(u, e, &key); err != nil {
		return nil, err
	}
	return []string{}, nil
}

// CatalogInstall installs or updates from the official catalog.
func (m *Manager) CatalogInstall(id, version, sha string, confirm []string, update bool) (*Report, error) {
	u, _, e, err := m.selected(id, version, sha)
	if err != nil {
		return nil, err
	}
	key, err := catalogKey()
	if err != nil {
		return nil, err
	}
	return m.catalogInstall(u, e, key, confirm, update)
}

// CatalogAdopt marks an installed unknown-source package as an official catalog one.
func (m *Manager) CatalogAdopt(id, version, sha string) error {
	u, entries, e, err := m.selected(id, version, sha)
	if err != nil {
		return err
	}
	installed, err := installIdentity(m.d, id)
	if err != nil {
		return err
	}
	if installed == nil {
		return errors.New("package is not installed")
	}
	if i := slices.IndexFunc(entries, func(x CatalogEntry) bool { return x.ID == id && x.Version == installed.version }); i >= 0 {
		e = entries[i]
	}
	key, err := catalogKey()
	if err != nil {
		return err
	}
	return m.adopt(u, e, key)
}

// ---- update check ----

// UpdateInfo is a newer version a market offers.
type UpdateInfo struct {
	PackageID        string `json:"package_id"`
	InstalledVersion string `json:"installed_version"`
	LatestVersion    string `json:"latest_version"`
	MarketID         string `json:"market_id"`
}

var (
	availableMu sync.Mutex
	available   []UpdateInfo
)

// AutoUpdateIDs are the packages that update themselves.
func (m *Manager) AutoUpdateIDs() ([]string, error) {
	ids, err := column[string](m.d.Main.Read, "SELECT id FROM plugin_package WHERE auto_update = 1 ORDER BY id")
	return orEmpty(ids), err
}

// SetAutoUpdate switches one package; only built-in and market packages have the switch.
func (m *Manager) SetAutoUpdate(id string, enabled bool) error {
	o, err := packageOrigin(m.d, id)
	if err != nil {
		return err
	}
	if o == nil {
		return fmt.Errorf("plugin package not installed: %s", id)
	}
	if o.source != "builtin" && o.source != "official_catalog" && o.source != "market" {
		return errors.New("only builtin and market packages support auto update")
	}
	return changedOne(m.d.Main.Write.Exec("UPDATE plugin_package SET auto_update = ? WHERE id = ?", enabled, id))
}

// CheckUpdates revalidates the markets, records newer versions and installs the automatic ones.
func (m *Manager) CheckUpdates() ([]UpdateInfo, error) {
	auto, err := m.AutoUpdateIDs()
	if err != nil {
		return nil, err
	}
	packages, err := listPackages(m.d)
	if err != nil {
		return nil, err
	}
	type installed struct {
		id string
		v  Version
	}
	byMarket := map[string][]installed{}
	for _, p := range packages {
		o, err := packageOrigin(m.d, p.ID)
		if err != nil {
			return nil, err
		}
		if o == nil {
			continue
		}
		market := ""
		switch {
		case o.source == "builtin" || o.source == "official_catalog":
			market = officialMarket
		case o.source == "market" && o.market != "":
			market = o.market
		default:
			continue
		}
		if v, err := ParseVersion(o.version); err == nil {
			byMarket[market] = append(byMarket[market], installed{p.ID, v})
		}
	}
	found := []UpdateInfo{}
	var toInstall [][2]string
	for _, market := range sortedKeys(byMarket) {
		var l *loadedMarket
		src, err := m.findSource(market)
		if err == nil {
			l, err = m.load(src, true)
		}
		if err != nil {
			slog.Warn("plugin update check: market unavailable", "market", market, "error", err)
			continue
		}
		newest := latest(l.index.plugins)
		for _, p := range byMarket[market] {
			i := slices.IndexFunc(newest, func(e marketEntry) bool { return e.ID == p.id })
			if i < 0 {
				continue
			}
			v, err := ParseVersion(newest[i].Version)
			if err != nil || v.Compare(p.v) <= 0 {
				continue
			}
			found = append(found, UpdateInfo{p.id, p.v.String(), v.String(), market})
			if slices.Contains(auto, p.id) && !l.index.offline {
				toInstall = append(toInstall, [2]string{market, p.id})
			}
		}
	}
	availableMu.Lock()
	available = slices.Clone(found)
	availableMu.Unlock()
	for _, t := range toInstall {
		report, err := m.MarketInstall(t[0], t[1], nil)
		if err != nil {
			slog.Warn("plugin auto-update failed", "package", t[1], "error", err)
			continue
		}
		slog.Info("plugin auto-updated", "package", t[1], "version", report.Version)
		availableMu.Lock()
		available = slices.DeleteFunc(available, func(u UpdateInfo) bool { return u.PackageID == t[1] })
		availableMu.Unlock()
	}
	return found, nil
}

// UpdatesAvailable is what the last check found and is still newer than installed.
func (m *Manager) UpdatesAvailable() ([]UpdateInfo, error) {
	availableMu.Lock()
	recorded := slices.Clone(available)
	availableMu.Unlock()
	out := []UpdateInfo{}
	for _, u := range recorded {
		o, err := packageOrigin(m.d, u.PackageID)
		if err != nil {
			return nil, err
		}
		if o == nil {
			continue
		}
		have, errA := ParseVersion(o.version)
		want, errB := ParseVersion(u.LatestVersion)
		if errA == nil && errB == nil && have.Compare(want) < 0 {
			u.InstalledVersion = o.version
			out = append(out, u)
		}
	}
	return out, nil
}

// StartupTasks retires the removed claude-code package, clears orphan files and checks updates.
func (m *Manager) StartupTasks() {
	const retired = "claude-code"
	if p, err := getPackage(m.d, retired); err != nil {
		slog.Warn("retire plugin package claude-code: lookup failed", "error", err)
	} else if p != nil {
		if err := m.uninstall(retired); err != nil {
			slog.Warn("retire plugin package claude-code failed", "error", err)
		}
	}
	if removed, err := m.CleanupOrphans(); err != nil {
		slog.Warn("plugin orphan cleanup failed", "error", err)
	} else if removed.Dirs > 0 {
		slog.Info("plugin orphan directories removed", "dirs", removed.Dirs, "bytes", removed.Bytes)
	}
	if _, err := m.CheckUpdates(); err != nil {
		slog.Warn("plugin update check failed", "error", err)
	}
}
