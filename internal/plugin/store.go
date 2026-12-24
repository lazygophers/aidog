package plugin

// plugin_* tables (main database) and the platform rows plugins touch (platform database).
// Port of Rust aidog_db/src/plugin_pkg.rs.

import (
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/db"
)

// PackageRow is one installed package.
type PackageRow struct {
	ID              string `json:"id"`
	Version         string `json:"version"`
	Official        bool   `json:"official"`
	TrustedAuthorFP string `json:"trusted_author_fp"`
	Enabled         bool   `json:"enabled"`
	ManifestJSON    string `json:"manifest_json"`
	InstalledAt     int64  `json:"installed_at"`
	UpdatedAt       int64  `json:"updated_at"`
	InstallSource   string `json:"install_source"`
}

// EntryRow is one entry of an installed package.
type EntryRow struct {
	PackageID  string `json:"package_id"`
	EntryID    string `json:"entry_id"`
	Kind       string `json:"kind"`
	Status     string `json:"status"`
	Code       string `json:"code"`
	Type       string `json:"type"`
	ConfigJSON string `json:"config_json"`
}

// The two database errors Rust shows with tokio_rusqlite's wrapper.
var (
	errNoRows   = errors.New(`Error("Query returned no rows")`)
	errConflict = errors.New(`Error("Query is not read-only")`)
)

func now() int64 { return time.Now().UnixMilli() }

const packageColumns = "id, version, official, manifest_json, installed_at, updated_at, trusted_author_fp, enabled, install_source"

// queryAll collects the rows of one query.
func queryAll[T any](h *sql.DB, q string, scan func(*sql.Rows, *T) error, args ...any) (out []T, err error) {
	rows, err := h.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var v T
		if err := scan(rows, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func column[T any](h *sql.DB, q string, args ...any) ([]T, error) {
	return queryAll(h, q, func(r *sql.Rows, v *T) error { return r.Scan(v) }, args...)
}

func scanPackage(r *sql.Rows, p *PackageRow) error {
	return r.Scan(&p.ID, &p.Version, &p.Official, &p.ManifestJSON, &p.InstalledAt, &p.UpdatedAt, &p.TrustedAuthorFP, &p.Enabled, &p.InstallSource)
}

func listPackages(d *db.DB) ([]PackageRow, error) {
	return queryAll(d.Main.Read, "SELECT "+packageColumns+" FROM plugin_package ORDER BY installed_at ASC", scanPackage)
}

// getPackage is nil when the package is not installed.
func getPackage(d *db.DB, id string) (*PackageRow, error) {
	l, err := queryAll(d.Main.Read, "SELECT "+packageColumns+" FROM plugin_package WHERE id = ?", scanPackage, id)
	if err != nil || len(l) == 0 {
		return nil, err
	}
	return &l[0], nil
}

type identity struct{ version, source, generation string }

func installIdentity(d *db.DB, id string) (*identity, error) {
	var v identity
	err := d.Main.Read.QueryRow("SELECT version, install_source, install_generation FROM plugin_package WHERE id = ?", id).Scan(&v.version, &v.source, &v.generation)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &v, err
}

type origin struct{ version, source, market string }

func packageOrigin(d *db.DB, id string) (*origin, error) {
	var v origin
	err := d.Main.Read.QueryRow("SELECT version, install_source, market_id FROM plugin_package WHERE id = ?", id).Scan(&v.version, &v.source, &v.market)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &v, err
}

func scanEntry(r *sql.Rows, e *EntryRow) error {
	return r.Scan(&e.PackageID, &e.EntryID, &e.Kind, &e.Status, &e.Code, &e.Type, &e.ConfigJSON)
}

const entryColumns = "SELECT package_id, entry_id, kind, status, code, type, config_json FROM plugin_entry"

func entriesOf(d *db.DB, id string) ([]EntryRow, error) {
	return queryAll(d.Main.Read, entryColumns+" WHERE package_id = ? ORDER BY entry_id ASC", scanEntry, id)
}

func listEntries(d *db.DB) ([]EntryRow, error) {
	return queryAll(d.Main.Read, entryColumns+" ORDER BY package_id ASC, entry_id ASC", scanEntry)
}

func platformCodes(entries []EntryRow) []string {
	out := []string{}
	for _, e := range entries {
		if e.Kind == "platform" && e.Code != "" {
			out = append(out, e.Code)
		}
	}
	return out
}

func changedOne(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNoRows
	}
	return nil
}

// rule is one rule of a "rules" middleware entry, ready to store.
type rule struct {
	key, name, description, conditions, actions, applies string
	priority                                             int64
	enabled                                              bool
}

type packageInstall struct {
	pkg     PackageRow
	entries []EntryRow
	rules   map[string][]rule // by entry id
	presets [][2]string       // code, preset JSON
	models  []modelRow
}

type modelRow struct {
	code, id, display, canonical, family, version, predecessor, capabilities, excluded string
	maxIn, maxOut, window                                                              any
	official                                                                           bool
	price                                                                              string
}

const insertModel = `INSERT INTO model_entry (platform_code, model_id, canonical_model, family, version, predecessor,
	capabilities, builtin_tools_excluded, max_input_tokens, max_output_tokens, context_window, official, price_data,
	created_at, updated_at, deleted_at, display_name, source)
	VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?14, 0, ?15, ?16)
	ON CONFLICT(platform_code, model_id) DO UPDATE SET canonical_model = ?3, family = ?4, version = ?5, predecessor = ?6,
	capabilities = ?7, builtin_tools_excluded = ?8, max_input_tokens = ?9, max_output_tokens = ?10, context_window = ?11,
	official = ?12, price_data = ?13, updated_at = ?14, display_name = ?15, deleted_at = 0, source = ?16`

// storePackage writes the package, its entries, preset and model mirror rows and rules.
func storePackage(d *db.DB, in packageInstall, source string) error {
	mirror := "sideload"
	if source == "builtin" {
		mirror = "builtin"
	}
	tx, err := d.Main.Write.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ts, p := now(), in.pkg
	autoUpdate := 1
	if source == "sideload" {
		autoUpdate = 0
	}
	if _, err := tx.Exec(`INSERT INTO plugin_package (id, version, official, manifest_json, installed_at, updated_at, trusted_author_fp, enabled, install_source, install_generation, auto_update)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, 1, ?8, ?9, ?10)
		ON CONFLICT(id) DO UPDATE SET version = ?2, official = ?3, manifest_json = ?4, updated_at = ?6, trusted_author_fp = ?7, install_source = ?8, install_generation = ?9, market_id = ''`,
		p.ID, p.Version, p.Official, p.ManifestJSON, p.InstalledAt, ts, p.TrustedAuthorFP, source, newID(), autoUpdate); err != nil {
		return err
	}
	for _, e := range in.entries {
		if e.Kind != "platform" {
			continue
		}
		var conflict bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM plugin_entry WHERE kind = 'platform' AND code = ? AND package_id != ?)", e.Code, p.ID).Scan(&conflict); err != nil {
			return err
		}
		if conflict {
			return errConflict
		}
	}
	old, err := txStrings(tx, "SELECT DISTINCT code FROM plugin_entry WHERE package_id = ? AND code != ''", p.ID)
	if err != nil {
		return err
	}
	for _, code := range old {
		if slices.ContainsFunc(in.entries, func(e EntryRow) bool { return e.Kind == "platform" && e.Code == code }) {
			continue
		}
		for _, q := range []string{"DELETE FROM platform_preset WHERE code = ? AND source = ?", "DELETE FROM model_entry WHERE platform_code = ? AND source = ?"} {
			if _, err := tx.Exec(q, code, mirror); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec("DELETE FROM plugin_entry WHERE package_id = ?", p.ID); err != nil {
		return err
	}
	for _, e := range in.entries {
		if _, err := tx.Exec("INSERT INTO plugin_entry (package_id, entry_id, kind, status, code, type, config_json) VALUES (?,?,?,?,?,?,?)",
			e.PackageID, e.EntryID, e.Kind, e.Status, e.Code, e.Type, e.ConfigJSON); err != nil {
			return err
		}
	}
	for _, pr := range in.presets {
		if _, err := tx.Exec(`INSERT INTO platform_preset (code, preset_data, created_at, updated_at, deleted_at, source) VALUES (?1, ?2, ?3, ?3, 0, ?4)
			ON CONFLICT(code) DO UPDATE SET preset_data = ?2, updated_at = ?3, deleted_at = 0, source = ?4`, pr[0], pr[1], ts, mirror); err != nil {
			return err
		}
	}
	for _, m := range in.models {
		if _, err := tx.Exec(insertModel, m.code, m.id, m.canonical, m.family, m.version, m.predecessor, m.capabilities, m.excluded,
			m.maxIn, m.maxOut, m.window, m.official, m.price, ts, m.display, mirror); err != nil {
			return err
		}
	}
	if err := syncRules(tx, p.ID, in.entries, in.rules, ts, source == "builtin"); err != nil {
		return err
	}
	return tx.Commit()
}

func txStrings(tx *sql.Tx, q string, args ...any) (out []string, err error) {
	rows, err := tx.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func syncRules(tx *sql.Tx, pkg string, entries []EntryRow, rules map[string][]rule, ts int64, builtin bool) error {
	keep := map[[2]string]bool{}
	for _, entry := range entries {
		if entry.Kind != "middleware" || entry.Type != "rules" {
			continue
		}
		for _, r := range rules[entry.EntryID] {
			keep[[2]string{entry.EntryID, r.key}] = true
			var old sql.NullInt64
			err := tx.QueryRow("SELECT middleware_rule_id FROM plugin_middleware_rule WHERE package_id=? AND entry_id=? AND rule_key=?", pkg, entry.EntryID, r.key).Scan(&old)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			enabled, ruleID := r.enabled, old
			if !old.Valid && builtin {
				// Take over the rule the host seeded under the same name, unless the user edited it.
				var id int64
				var modified bool
				err := tx.QueryRow(`SELECT id, user_modified FROM middleware_rule r WHERE name = ? AND is_builtin = 1
					AND NOT EXISTS (SELECT 1 FROM plugin_middleware_rule pm WHERE pm.middleware_rule_id = r.id) ORDER BY id LIMIT 1`, r.name).Scan(&id, &modified)
				switch {
				case errors.Is(err, sql.ErrNoRows):
				case err != nil:
					return err
				case modified:
					if _, err := tx.Exec("UPDATE middleware_rule SET is_builtin = 0, user_modified = 0 WHERE id = ?", id); err != nil {
						return err
					}
					enabled = false
				default:
					ruleID = sql.NullInt64{Int64: id, Valid: true}
				}
			}
			if ruleID.Valid {
				if _, err := tx.Exec("UPDATE middleware_rule SET name=?2, description=?3, conditions=?4, actions=?5, applies_to=?6, priority=?7, updated_at=?8, failed=0 WHERE id=?1",
					ruleID.Int64, r.name, r.description, r.conditions, r.actions, r.applies, r.priority, ts); err != nil {
					return err
				}
			} else {
				res, err := tx.Exec(`INSERT INTO middleware_rule (name, description, conditions, actions, applies_to, priority, enabled, is_builtin, failed, created_at, updated_at)
					VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, 0, ?9, ?9)`, r.name, r.description, r.conditions, r.actions, r.applies, r.priority, enabled, builtin, ts)
				if err != nil {
					return err
				}
				ruleID.Int64, err = res.LastInsertId()
				if err != nil {
					return err
				}
			}
			if !old.Valid {
				if _, err := tx.Exec("INSERT INTO plugin_middleware_rule (package_id, entry_id, rule_key, middleware_rule_id) VALUES (?,?,?,?)", pkg, entry.EntryID, r.key, ruleID.Int64); err != nil {
					return err
				}
			}
		}
	}
	type link struct {
		entry, key string
		id         int64
	}
	rows, err := tx.Query("SELECT entry_id, rule_key, middleware_rule_id FROM plugin_middleware_rule WHERE package_id=?", pkg)
	if err != nil {
		return err
	}
	var old []link
	for rows.Next() {
		var l link
		if err := rows.Scan(&l.entry, &l.key, &l.id); err != nil {
			rows.Close()
			return err
		}
		old = append(old, l)
	}
	rows.Close()
	for _, l := range old {
		if keep[[2]string{l.entry, l.key}] {
			continue
		}
		for _, q := range []string{"DELETE FROM plugin_middleware_rule WHERE middleware_rule_id=?", "DELETE FROM middleware_rule WHERE id=?"} {
			if _, err := tx.Exec(q, l.id); err != nil {
				return err
			}
		}
	}
	return nil
}

// createPlatformRow adds a keyless platform for a new plugin code, once.
func createPlatformRow(d *db.DB, code, endpoints string, quota bool) error {
	var id int64
	err := d.Platform.Read.QueryRow("SELECT id FROM platform WHERE deleted_at = 0 AND platform_type IN (?, ?) LIMIT 1", code, quote(code)).Scan(&id)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return errors.New("create plugin platform row: " + err.Error())
	}
	source, ts := "manual", now()
	if quota {
		source = "auto"
	}
	if _, err := d.Platform.Write.Exec("INSERT INTO platform (name, platform_type, base_url, api_key, extra, models, available_models, endpoints, enabled, created_at, updated_at, quota_script, quota_source) VALUES (?, ?, '', '', '{}', '{}', '[]', ?, 1, ?, ?, '', ?)",
		code, code, endpoints, ts, ts, source); err != nil {
		return errors.New("create plugin platform row: " + err.Error())
	}
	return nil
}

const errBuiltinNotRemovable = "builtin_not_removable: built-in plugin cannot be uninstalled"

func removePackage(d *db.DB, id string) error {
	var source string
	if err := d.Main.Read.QueryRow("SELECT install_source FROM plugin_package WHERE id = ?", id).Scan(&source); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if source == "builtin" {
		return errors.New(errBuiltinNotRemovable)
	}
	tx, err := d.Main.Write.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM plugin_package WHERE id = ?)", id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return errNoRows
	}
	codes, err := txStrings(tx, "SELECT DISTINCT code FROM plugin_entry WHERE package_id = ? AND kind = 'platform' AND code != ''", id)
	if err != nil {
		return err
	}
	// The compiled registry has no platform, so there is nothing bundled to restore.
	for _, code := range codes {
		var conflict bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM plugin_entry WHERE kind = 'platform' AND code = ? AND package_id != ?)", code, id).Scan(&conflict); err != nil {
			return err
		}
		if conflict {
			return errConflict
		}
		for _, q := range []string{"DELETE FROM platform_preset WHERE code = ? AND source = 'sideload'", "DELETE FROM model_entry WHERE platform_code = ? AND source = 'sideload'"} {
			if _, err := tx.Exec(q, code); err != nil {
				return err
			}
		}
	}
	for _, q := range []string{
		"DELETE FROM middleware_rule WHERE id IN (SELECT middleware_rule_id FROM plugin_middleware_rule WHERE package_id = ?)",
		"DELETE FROM plugin_middleware_rule WHERE package_id = ?",
		"DELETE FROM plugin_entry WHERE package_id = ?",
		"DELETE FROM plugin_package WHERE id = ?",
	} {
		if _, err := tx.Exec(q, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// uninstallImpact lists per platform code the groups that use it.
func uninstallImpact(d *db.DB, id string) ([][2]any, error) {
	p, err := getPackage(d, id)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, errors.New("plugin package not found")
	}
	if p.InstallSource == "builtin" {
		return nil, errors.New(errBuiltinNotRemovable)
	}
	entries, err := entriesOf(d, id)
	if err != nil {
		return nil, err
	}
	out := [][2]any{}
	for _, code := range platformCodes(entries) {
		groups, err := column[string](d.Platform.Read, `SELECT DISTINCT g.name FROM platform p JOIN group_platform gp ON gp.platform_id = p.id JOIN "group" g ON g.id = gp.group_id
			WHERE p.platform_type IN (?, ?) AND p.deleted_at = 0 AND gp.deleted_at = 0 AND g.deleted_at = 0 ORDER BY g.name`, code, quote(code))
		if err != nil {
			return nil, err
		}
		out = append(out, [2]any{code, orEmpty(groups)})
	}
	return out, nil
}

func installedPlatformIDs(d *db.DB) ([]int64, error) {
	codes, err := column[string](d.Main.Read, `SELECT DISTINCT e.code FROM plugin_entry e JOIN plugin_package p ON p.id = e.package_id
		WHERE e.kind = 'platform' AND e.status = 'active' AND e.code != '' AND p.enabled = 1`)
	if err != nil || len(codes) == 0 {
		return []int64{}, err
	}
	var args []any
	for _, c := range codes {
		args = append(args, c, `"`+c+`"`)
	}
	ids, err := column[int64](d.Platform.Read, "SELECT id FROM platform WHERE deleted_at = 0 AND platform_type IN (?"+strings.Repeat(", ?", len(args)-1)+")", args...)
	return orEmpty(ids), err
}

func codesInUse(d *db.DB) ([]string, error) {
	types, err := column[string](d.Platform.Read, "SELECT DISTINCT platform_type FROM platform WHERE deleted_at = 0")
	var out []string
	for _, t := range types {
		if t = strings.Trim(strings.TrimSpace(t), `"`); t != "" {
			out = append(out, t)
		}
	}
	return out, err
}

type trustedRow struct {
	fingerprint, alias, pubkey string
	added                      int64
}

func trustedAuthors(d *db.DB) ([]trustedRow, error) {
	return queryAll(d.Main.Read, "SELECT fingerprint, alias, pubkey_b64, added_at FROM plugin_trusted_author ORDER BY added_at ASC",
		func(r *sql.Rows, t *trustedRow) error { return r.Scan(&t.fingerprint, &t.alias, &t.pubkey, &t.added) })
}

type marketRow struct {
	id, url string
	pubkey  *string
}

func marketRows(d *db.DB) ([]marketRow, error) {
	return queryAll(d.Main.Read, "SELECT id, index_url, pubkey_b64 FROM plugin_market ORDER BY created_at, id",
		func(r *sql.Rows, m *marketRow) error { return r.Scan(&m.id, &m.url, &m.pubkey) })
}

type indexCache struct {
	body               []byte
	etag, lastModified string
	fetchedAt          int64
}

func getIndexCache(d *db.DB, url string) (*indexCache, error) {
	var c indexCache
	err := d.Main.Read.QueryRow("SELECT body, etag, last_modified, fetched_at FROM plugin_index_cache WHERE url = ?", url).Scan(&c.body, &c.etag, &c.lastModified, &c.fetchedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &c, err
}
