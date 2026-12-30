package plugin

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
)

// Each rewritten join, aggregate and upsert is held against the SQL it replaced.

func sqlRows(t *testing.T, h db.Handle, q string, a ...any) []string {
	t.Helper()
	rows, err := h.Read.Query(q, a...)
	must(t, err)
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		must(t, rows.Scan(&s))
		out = append(out, s)
	}
	return out
}

func same(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: got %#v want %#v", what, got, want)
	}
}

func pwrite(t *testing.T, m *Manager, q string, a ...any) {
	t.Helper()
	_, err := m.d.Platform.Write.Exec(q, a...)
	must(t, err)
}

func TestJoinsMatchSQL(t *testing.T) {
	m := testManager(t)
	exec(t, m, "DELETE FROM plugin_entry")
	exec(t, m, "DELETE FROM plugin_package")
	for _, p := range []struct {
		id      string
		enabled int
	}{{"on", 1}, {"off", 0}} {
		exec(t, m, "INSERT INTO plugin_package (id, enabled, manifest_json) VALUES (?, ?, '{')", p.id, p.enabled)
	}
	for i, e := range [][4]string{{"on", "platform", "active", "a"}, {"on", "platform", "disabled", "b"}, {"off", "platform", "active", "c"},
		{"on", "middleware", "active", "d"}, {"on", "platform", "active", ""}} {
		exec(t, m, "INSERT INTO plugin_entry (package_id, entry_id, kind, status, code) VALUES (?,?,?,?,?)", e[0], fmt.Sprint(i), e[1], e[2], e[3])
	}
	for i, p := range []struct {
		kind    string
		deleted int
	}{{"a", 0}, {`"a"`, 0}, {"a", 5}, {"b", 0}, {"c", 0}} {
		pwrite(t, m, "INSERT INTO platform (id, name, platform_type, deleted_at) VALUES (?, ?, ?, ?)", 100+i, fmt.Sprint("p", i), p.kind, p.deleted)
	}
	for i, g := range []struct {
		name    string
		deleted int
	}{{"zz", 0}, {"aa", 0}, {"gone", 3}, {"left", 0}} {
		pwrite(t, m, `INSERT INTO "group" (id, name, group_key, deleted_at) VALUES (?, ?, ?, ?)`, 100+i, g.name, g.name, g.deleted)
	}
	for _, x := range [][3]int{{100, 100, 0}, {101, 100, 0}, {101, 101, 0}, {102, 100, 0}, {103, 100, 7}} {
		pwrite(t, m, "INSERT INTO group_platform (group_id, platform_id, deleted_at) VALUES (?,?,?)", x[0], x[1], x[2])
	}

	ids, err := installedPlatformIDs(m.d)
	must(t, err)
	got := []string{}
	for _, id := range ids {
		got = append(got, fmt.Sprint(id))
	}
	same(t, "installed ids", got, sqlRows(t, m.d.Platform.Handle, `SELECT id FROM platform WHERE deleted_at = 0 AND platform_type IN ('a', '"a"')`))

	groups, err := groupsUsing(m.d, "a")
	must(t, err)
	same(t, "groups", groups, sqlRows(t, m.d.Platform.Handle, `SELECT DISTINCT g.name FROM platform p JOIN group_platform gp ON gp.platform_id = p.id JOIN "group" g ON g.id = gp.group_id
		WHERE p.platform_type IN ('a', '"a"') AND p.deleted_at = 0 AND gp.deleted_at = 0 AND g.deleted_at = 0 ORDER BY g.name`))

	for _, code := range []string{"b", "c", "d", "x"} {
		pin, err := m.Pin(code)
		must(t, err)
		same(t, "no pin "+code, pin == nil, true)
	}
	if _, err := m.Pin("a"); err == nil {
		t.Error("the manifest of the joined package is read")
	}
}

func TestStoreUpsertsKeepColumns(t *testing.T) {
	m := testManager(t)
	in := packageInstall{
		pkg:     PackageRow{ID: "p", Version: "1", InstalledAt: 7, ManifestJSON: "{}"},
		entries: []EntryRow{{PackageID: "p", EntryID: "e", Kind: "middleware", Type: "rules"}},
		rules:   map[string][]rule{"e": {{key: "k", name: "mine", conditions: "c", actions: "[]", applies: "{}", priority: 1, enabled: true}}},
		presets: [][2]string{{"code", `{"a":1}`}},
		models:  []modelRow{{code: "code", id: "m", price: "{}", maxIn: new(int64)}},
	}
	must(t, storePackage(m.d, in, "sideload"))
	exec(t, m, "UPDATE plugin_package SET installed_at = 7, enabled = 0, auto_update = 1, market_id = 'mk' WHERE id = 'p'")
	exec(t, m, "UPDATE model_entry SET created_at = 1, deleted_at = 9 WHERE model_id = 'm'")
	exec(t, m, "UPDATE platform_preset SET created_at = 1, deleted_at = 9 WHERE code = 'code'")
	exec(t, m, "UPDATE middleware_rule SET enabled = 0, failed = 1 WHERE name = 'mine'")
	in.pkg.Version, in.pkg.InstalledAt = "2", 99
	in.models[0].maxIn, in.rules["e"][0].priority = nil, 2
	must(t, storePackage(m.d, in, "builtin"))
	h := m.d.Main.Handle
	same(t, "package", sqlRows(t, h, "SELECT version || ' ' || installed_at || ' ' || enabled || ' ' || auto_update || ' [' || market_id || '] ' || install_source FROM plugin_package WHERE id = 'p'"), []string{"2 7 0 1 [] builtin"})
	same(t, "model", sqlRows(t, h, "SELECT created_at || ' ' || deleted_at || ' ' || COALESCE(max_input_tokens, 'null') || ' ' || source FROM model_entry WHERE model_id = 'm'"), []string{"1 0 null builtin"})
	same(t, "preset", sqlRows(t, h, "SELECT created_at || ' ' || deleted_at || ' ' || source FROM platform_preset WHERE code = 'code'"), []string{"1 0 builtin"})
	same(t, "rule", sqlRows(t, h, "SELECT enabled || ' ' || failed || ' ' || priority FROM middleware_rule WHERE name = 'mine'"), []string{"0 0 2"})

	in.rules = nil
	in.entries, in.presets, in.models = nil, nil, nil
	must(t, storePackage(m.d, in, "builtin"))
	same(t, "dropped rules", count(t, m, "SELECT COUNT(*) FROM middleware_rule WHERE name = 'mine'")+count(t, m, "SELECT COUNT(*) FROM plugin_middleware_rule WHERE package_id = 'p'"), 0)
}

func TestSeededRuleTakeover(t *testing.T) {
	m := testManager(t)
	for i, modified := range []int{0, 1} {
		exec(t, m, "INSERT INTO middleware_rule (id, name, is_builtin, user_modified, created_at, updated_at) VALUES (?, ?, 1, ?, 1, 1)", 900+i, fmt.Sprint("seed", i), modified)
	}
	in := packageInstall{
		pkg:     PackageRow{ID: "t", ManifestJSON: "{}"},
		entries: []EntryRow{{PackageID: "t", EntryID: "e", Kind: "middleware", Type: "rules"}},
		rules:   map[string][]rule{"e": {{key: "0", name: "seed0", enabled: true}, {key: "1", name: "seed1", enabled: true}}},
	}
	must(t, storePackage(m.d, in, "builtin"))
	same(t, "rules", sqlRows(t, m.d.Main.Handle, `SELECT r.name || ' ' || (r.id >= 900 AND r.id < 902) || ' ' || r.is_builtin || ' ' || r.user_modified || ' ' || r.enabled || ' ' || (pm.id IS NOT NULL)
		FROM middleware_rule r LEFT JOIN plugin_middleware_rule pm ON pm.middleware_rule_id = r.id WHERE r.name LIKE 'seed%' ORDER BY r.name, r.id`),
		[]string{"seed0 1 1 0 1 1", "seed1 1 0 0 1 0", "seed1 0 1 0 0 1"})
}

func TestCacheAndMarketMatchSQL(t *testing.T) {
	m := testManager(t)
	exec(t, m, "DELETE FROM plugin_index_cache")
	empty, err := m.ClearCache()
	must(t, err)
	same(t, "empty cache", empty.IndexEntries, uint32(0))
	exec(t, m, "INSERT INTO plugin_index_cache (url, body) VALUES ('u', x'0102'), ('v', x'')")
	r, err := m.ClearCache()
	must(t, err)
	same(t, "cache entries", []any{r.IndexEntries, r.Bytes}, []any{uint32(2), uint64(2)})

	key := "k"
	must(t, storeMarket(m.d, "id", "url", &key))
	for _, dup := range [][2]string{{"id", "other"}, {"other", "url"}} {
		same(t, "duplicate market", fmt.Sprint(storeMarket(m.d, dup[0], dup[1], nil)), "market_already_exists")
	}
	rows, err := marketRows(m.d)
	must(t, err)
	same(t, "market", []any{len(rows), *rows[0].pubkey}, []any{1, "k"})
}
