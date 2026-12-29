package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

var sampleFiles = []string{"aidog.db", "platform.db", "log.db", "client_usage.db", "redaction.db"}

// sampleDir copies one frozen v0.1.22 sample set into an isolated ~/.aidog.
func sampleDir(t *testing.T, variant string) string {
	t.Helper()
	dir := env(t)
	src := filepath.Join("..", "..", "testdata", "frozen-v0.1.22", variant)
	for _, f := range append([]string{"master-key.bin", "db-cipher.json"}, sampleFiles...) {
		b, err := os.ReadFile(filepath.Join(src, f))
		must(t, err)
		to := strings.Replace(f, "master-key.bin", "master.key", 1)
		must(t, os.WriteFile(filepath.Join(dir, to), b, 0o600))
	}
	return dir
}

func query(t *testing.T, q *sql.DB, s string, args ...any) []string {
	t.Helper()
	rows, err := q.Query(s, args...)
	must(t, err)
	defer rows.Close()
	cols, err := rows.Columns()
	must(t, err)
	var out []string
	for rows.Next() {
		v := make([]any, len(cols))
		p := make([]any, len(cols))
		for i := range v {
			p[i] = &v[i]
		}
		must(t, rows.Scan(p...))
		out = append(out, strings.TrimSuffix(fmt.Sprintln(v...), "\n"))
	}
	must(t, rows.Err())
	return out
}

func handles(d *DB) map[string]*sql.DB {
	return map[string]*sql.DB{"aidog.db": d.Main.Write, "platform.db": d.Platform.Write,
		"log.db": d.Log.Write, "client_usage.db": d.ClientUsage.Write, "redaction.db": d.Redaction}
}

// schemaOf describes tables, columns and indexes, independent of the DDL text.
func schemaOf(t *testing.T, q *sql.DB) string {
	t.Helper()
	var b []string
	for _, tb := range query(t, q, "SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name") {
		b = append(b, "table "+tb)
		cols := query(t, q, `SELECT name, type, "notnull", dflt_value, pk FROM pragma_table_info(?)`, tb)
		sort.Strings(cols)
		b = append(b, cols...)
		b = append(b, query(t, q, `SELECT l.name, l."unique", l.partial, group_concat(i.name) FROM pragma_index_list(?) l,
			pragma_index_info(l.name) i GROUP BY l.name ORDER BY l.name`, tb)...)
	}
	return strings.Join(b, "\n")
}

// commonShape is schemaOf without what the ent schemas write differently on purpose: bool columns,
// key columns that are NOT NULL, the id in place of a multi-column key, index names, and the
// useless ” defaults of the unique group columns.
func commonShape(t *testing.T, q *sql.DB) string {
	t.Helper()
	surrogate := []string{"model_entry", "plugin_entry", "plugin_middleware_rule", "session_name_cache", "quota_window_usage", "client_session_hidden", "middleware_hit_stat"}
	var b []string
	for _, tb := range query(t, q, "SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name") {
		b = append(b, "table "+tb)
		for _, l := range query(t, q, `SELECT name, replace(upper(type), 'BOOL', 'INTEGER'), pk OR "notnull",
			replace(replace(dflt_value, 'true', '1'), 'false', '0') FROM pragma_table_info(?) ORDER BY name`, tb) {
			switch {
			case strings.HasPrefix(l, "id ") && slices.Contains(surrogate, tb), strings.HasPrefix(l, "auto_group "):
				continue
			case tb == "group" && (strings.HasPrefix(l, "name ") || strings.HasPrefix(l, "group_key ")):
				l = strings.Replace(l, "''", "<nil>", 1)
			}
			b = append(b, l)
		}
		idx := query(t, q, `SELECT l."unique", l.partial, group_concat(i.name || i."desc") FROM pragma_index_list(?) l,
			pragma_index_xinfo(l.name) i WHERE i.key AND i.name IS NOT NULL GROUP BY l.name`, tb)
		sort.Strings(idx)
		b = append(b, idx...)
	}
	return strings.Join(b, "\n")
}

func migrated(t *testing.T, dir string) *DB {
	t.Helper()
	d := openAll(t, dir)
	must(t, d.Migrate())
	return d
}

// The ent schemas must describe exactly what the old migrations left behind, and a new file must
// equal an upgraded one.
func TestSchemasMatchUpgradedFiles(t *testing.T) {
	d := openAll(t, sampleDir(t, "default"))
	must(t, d.migrateLegacy())
	legacy := map[string]string{}
	for name, q := range handles(d) {
		legacy[name] = commonShape(t, q)
	}
	must(t, d.Migrate())
	upgraded := map[string]string{}
	for name, q := range handles(d) {
		upgraded[name] = schemaOf(t, q)
		if got := commonShape(t, q); got != legacy[name] {
			t.Errorf("%s: the definition differs from the old tables\n%s\n--- old\n%s", name, got, legacy[name])
		}
	}
	must(t, d.Close())

	d = migrated(t, env(t))
	for name, q := range handles(d) {
		if got := schemaOf(t, q); got != upgraded[name] {
			t.Errorf("%s: a new file differs from an upgraded one\n%s\n--- upgraded\n%s", name, got, upgraded[name])
		}
	}
	if n := query(t, d.Main.Write, "SELECT count(*) FROM middleware_rule WHERE is_builtin=1")[0]; n == "0" {
		t.Error("no builtin middleware rules seeded")
	}
}

func TestMigrateFrozenSampleKeepsData(t *testing.T) {
	for _, variant := range []string{"default", "page4096-hmac"} {
		t.Run(variant, func(t *testing.T) {
			dir := sampleDir(t, variant)
			d := openAll(t, dir)
			cols := map[string]string{} // of the old tables
			snapshot := func(d *DB) map[string]string {
				out := map[string]string{}
				for name, q := range handles(d) {
					for _, tb := range query(t, q, "SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'") {
						if tb == "migration_done" || tb == "middleware_rule" { // rules are re-seeded every start
							continue
						}
						if cols[name+tb] == "" {
							cols[name+tb] = strings.Join(query(t, q, "SELECT '\"' || name || '\"' FROM pragma_table_info(?)", tb), ",")
						}
						out[name+"/"+tb] = strings.Join(query(t, q, "SELECT "+cols[name+tb]+` FROM "`+tb+`" ORDER BY rowid`), "\n")
					}
				}
				return out
			}
			before := snapshot(d)
			must(t, d.Migrate())
			must(t, d.Migrate())
			after := snapshot(d)
			if len(before) != len(after) {
				t.Errorf("tables %d -> %d", len(before), len(after))
			}
			for k, v := range before {
				if after[k] != v {
					t.Errorf("%s changed:\n%s\n->\n%s", k, v, after[k])
				}
			}
			if got := query(t, d.Main.Write, "SELECT count(*) FROM migration_done WHERE id='go-first-start'")[0]; got != "1" {
				t.Errorf("first start marker = %s", got)
			}
		})
	}
}

func TestMigrateRefusesOlderThanFrozen(t *testing.T) {
	for db, id := range map[string]string{"aidog.db": "20261114-01", "log.db": "20261207-01-purge-cc", "platform.db": "20261110-12"} {
		t.Run(db, func(t *testing.T) {
			dir := sampleDir(t, "default")
			d := openAll(t, dir)
			_, err := handles(d)[db].Exec("DELETE FROM migration_done WHERE id=?", id)
			must(t, err)
			err = d.Migrate()
			if !errors.Is(err, ErrNeedsFrozenVersion) || !strings.Contains(err.Error(), "github.com/lazygophers/aidog/releases") {
				t.Fatalf("Migrate = %v, want ErrNeedsFrozenVersion with download address", err)
			}
			if got := query(t, d.Main.Write, "SELECT count(*) FROM migration_done WHERE id LIKE 'go-%'")[0]; got != "0" {
				t.Error("first start marker written by a refused start")
			}
			if _, err := os.Stat(filepath.Join(dir, backupDirName)); err == nil {
				t.Error("backup written by a refused start")
			}
		})
	}
}

// A corrupt proxy_client setting stops 0.1.22 from recording 20261114-01; that data still
// starts and the setting is left alone.
func TestMigrateCorruptProxyClient(t *testing.T) {
	const bad = "{not json"
	for name, extra := range map[string]string{"starts": "", "other record missing": "20261110-12"} {
		t.Run(name, func(t *testing.T) {
			dir := sampleDir(t, "default")
			d := openAll(t, dir)
			_, err := d.Main.Write.Exec("INSERT OR REPLACE INTO setting (scope, key, value) VALUES ('proxy', 'proxy_client', ?)", bad)
			must(t, err)
			for db, id := range map[string]string{"aidog.db": "20261114-01", "platform.db": "20261114-01"} {
				_, err = handles(d)[db].Exec("DELETE FROM migration_done WHERE id=?", id)
				must(t, err)
			}
			if extra != "" {
				_, err = d.Platform.Write.Exec("DELETE FROM migration_done WHERE id=?", extra)
				must(t, err)
				if err := d.Migrate(); !errors.Is(err, ErrNeedsFrozenVersion) || !strings.Contains(err.Error(), extra) {
					t.Fatalf("Migrate = %v, want ErrNeedsFrozenVersion for %s", err, extra)
				}
				return
			}
			if err := d.Migrate(); err != nil {
				t.Fatalf("Migrate with corrupt proxy_client = %v, want nil", err)
			}
			if got := query(t, d.Main.Write, "SELECT value FROM setting WHERE scope='proxy' AND key='proxy_client'")[0]; got != bad {
				t.Errorf("setting = %q, want %q", got, bad)
			}
		})
	}
}

func TestFirstStartBackup(t *testing.T) {
	dir := sampleDir(t, "default")
	d := migrated(t, dir)
	must(t, d.Close())
	b := filepath.Join(dir, backupDirName)
	entries, err := os.ReadDir(b)
	must(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if got := strings.Join(names, " "); got != "aidog.db client_usage.db platform.db" {
		t.Fatalf("backup files = %q", got)
	}
	key, err := os.ReadFile(filepath.Join(dir, "master.key"))
	must(t, err)
	q, err := Open(filepath.Join(b, "platform.db"), key, 16384, true)
	must(t, err)
	defer q.Close()
	if got := query(t, q, "SELECT count(*) FROM platform")[0]; got != "3" {
		t.Errorf("backup platform rows = %s", got)
	}
	// An existing backup is never overwritten.
	dir = sampleDir(t, "default")
	b = filepath.Join(dir, backupDirName)
	must(t, os.MkdirAll(b, 0o700))
	must(t, os.WriteFile(filepath.Join(b, "aidog.db"), []byte("keep"), 0o600))
	migrated(t, dir)
	if got, _ := os.ReadFile(filepath.Join(b, "aidog.db")); string(got) != "keep" {
		t.Error("backup overwritten")
	}
	// A fresh install has nothing to back up.
	fresh := env(t)
	migrated(t, fresh)
	if _, err := os.Stat(filepath.Join(fresh, backupDirName)); err == nil {
		t.Error("fresh install made a backup")
	}
}

func TestSettingsRenameRunsOnce(t *testing.T) {
	dir := sampleDir(t, "default")
	d := openAll(t, dir)
	seed := func() {
		_, err := d.Main.Write.Exec(`INSERT INTO setting (scope,key,value) VALUES ('global','cc_codex_settings','{"a":true}')`)
		must(t, err)
	}
	keys := func() string {
		return strings.Join(query(t, d.Main.Write, "SELECT key FROM setting WHERE scope='global' AND key LIKE '%_settings' AND key LIKE 'c%' ORDER BY key"), ",")
	}
	seed()
	must(t, d.Migrate())
	if got := keys(); got != "coding_tools_settings" {
		t.Fatalf("after first start: %q", got)
	}
	seed()
	must(t, d.Migrate())
	if got := keys(); got != "cc_codex_settings,coding_tools_settings" {
		t.Errorf("rename ran twice: %q", got)
	}
}

// Data migrations that have no marker run on every start.
func TestDataMigrations(t *testing.T) {
	d := migrated(t, env(t))
	p := d.Platform.Write
	exec := func(q *sql.DB, s string, args ...any) {
		t.Helper()
		_, err := q.Exec(s, args...)
		must(t, err)
	}
	exec(p, `INSERT INTO platform (id,name,platform_type,api_key,models,extra,endpoints,last_error) VALUES
		(1,'a','kimi','sk-plain','{"default":" m1 ","opus":""}',
		 '{"time_models":[{"models":{"default":"m2"}}],"disabled_slots":["opus","x"],"peak_hours":[{"multiplier":3.0}],"rate_limits":{"rpm":5,"models":{"m":{"tpm":7}}}}',
		 '[{"protocol":"openai","base_url":"u","client_type":"codex_tui","coding_plan":true}]',
		 'HTTP 429: {"error":{"message":"quota"}}'),
		(2,'a','openai','','{}','','[]','')`)
	exec(d.Main.Write, `INSERT INTO mcp_server (name,env_json,created_at,updated_at) VALUES ('s','{"K":"v"}',0,0)`)
	must(t, d.Migrate())
	got := query(t, p, "SELECT models, extra, endpoints, last_error FROM platform WHERE id=1")[0]
	want := `{"default":["m1"]} {"disabled_slots":["opus","x"],"peak":[{"multiplier":3.0}],"rate_limits":{"rpm":5,"rules":[{"models":["m"],"tpm":7}]},"time_windows":[{"disabled_slots":["opus"],"models":{"default":["m2"]}}]} ` +
		`[{"protocol":"openai","base_url":"u","client_type":"claude_code","coding_plan":true}] HTTP 429: quota`
	if got != want {
		t.Errorf("platform row\n got %s\nwant %s", got, want)
	}
	for _, c := range []struct{ q, db string }{{"SELECT api_key FROM platform WHERE id=1", "p"}, {"SELECT env_json FROM mcp_server", "m"}, {"SELECT headers_json FROM mcp_server", "m"}} {
		h := p
		if c.db == "m" {
			h = d.Main.Write
		}
		v := query(t, h, c.q)[0]
		if !strings.HasPrefix(v, "enc1:") {
			t.Errorf("%s not encrypted: %q", c.q, v)
		}
		_, err := d.DecryptField(v)
		must(t, err)
	}
	if n := query(t, p, "SELECT name FROM platform WHERE id=2")[0]; !regexp.MustCompile(`^a-[0-9a-f]{8}$`).MatchString(n) {
		t.Errorf("duplicate name = %q", n)
	}
}

func TestLegacyMiddlewareTranslation(t *testing.T) {
	dir := env(t)
	d := openAll(t, dir)
	_, err := d.Main.Write.Exec(`CREATE TABLE migration_done (id TEXT PRIMARY KEY); INSERT INTO migration_done VALUES ('go-first-start');
		CREATE TABLE middleware_rule (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '',
		rule_type TEXT NOT NULL, scope TEXT NOT NULL DEFAULT 'global', scope_ref TEXT NOT NULL DEFAULT '', match_type TEXT NOT NULL DEFAULT 'contains',
		pattern TEXT NOT NULL DEFAULT '', action TEXT NOT NULL DEFAULT 'warn', config TEXT NOT NULL DEFAULT '{}', priority INTEGER NOT NULL DEFAULT 0,
		enabled INTEGER NOT NULL DEFAULT 1, is_builtin INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
		INSERT INTO middleware_rule (name, rule_type, scope, scope_ref, match_type, pattern, action, created_at, updated_at) VALUES
		('block','request_filter','group','gk1','contains','bad','block',0,0), ('unknown','weird','global','','contains','p','warn',0,0)`)
	must(t, err)
	must(t, d.Migrate())
	got := query(t, d.Main.Write, "SELECT conditions, actions, applies_to, failed FROM middleware_rule WHERE name='block'")[0]
	want := `{"children":[{"field":"","kind":"leaf","match_type":"contains","pattern":"bad","target":"request_body"}],"kind":"all"} [{"kind":"block","params":{}}] {"groups":["gk1"]} 0`
	if got != want {
		t.Errorf("translated\n got %s\nwant %s", got, want)
	}
	if f := query(t, d.Main.Write, "SELECT failed FROM middleware_rule WHERE name='unknown'")[0]; f != "1" {
		t.Errorf("unknown rule failed = %s", f)
	}
}

// The embedded copy of the middleware packages must follow plugins/.
func TestBuiltinRulesMatchPackages(t *testing.T) {
	var want []any
	for _, id := range []string{"contact-pii", "content-filter", "date-rewrite", "error-classify", "fin-intl", "id-cn", "id-us", "phone", "secrets"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "plugins", "mw-"+id, "package.json"))
		must(t, err)
		var m struct {
			Entries []struct {
				Config struct{ Rules []map[string]any }
			}
		}
		must(t, json.Unmarshal(b, &m))
		for _, e := range m.Entries {
			for _, r := range e.Config.Rules {
				want = append(want, map[string]any{"name": r["name"], "description": r["description"], "conditions": r["conditions"],
					"actions": r["actions"], "priority": r["priority"], "enabled": r["enabled"]})
			}
		}
	}
	var got []any
	_ = json.Unmarshal(builtinRulesJSON, &got)
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(want)
	if string(a) != string(b) {
		t.Errorf("builtin_rules.json is stale (%d rules, packages have %d)", len(got), len(want))
	}
}

func TestEncryptsPlaintextDatabase(t *testing.T) {
	dir := env(t)
	path := filepath.Join(dir, "aidog.db")
	plain := sql.OpenDB(connector{drv: newDriver(), path: path})
	_, err := plain.Exec("PRAGMA journal_mode=WAL; CREATE TABLE a(x); INSERT INTO a VALUES (1),(x'00ff'),('t')")
	must(t, err)
	must(t, plain.Close())
	d := openAll(t, dir)
	if got := query(t, d.Main.Write, "SELECT count(*) FROM a")[0]; got != "3" {
		t.Errorf("rows = %s", got)
	}
	if isPlaintext(path) {
		t.Error("still plaintext")
	}
	assertNoLeftovers(t, dir)
}

func assertNoLeftovers(t *testing.T, dir string) {
	t.Helper()
	for _, pat := range []string{"*.cipher-mig*", "*aidog-cipher-backup-*", "*aidog-cipher-migration.json*"} {
		if m, _ := filepath.Glob(filepath.Join(dir, pat)); len(m) != 0 {
			t.Errorf("leftovers: %v", m)
		}
	}
}

func TestRewritesCipherParams(t *testing.T) {
	dir := sampleDir(t, "default")
	must(t, os.WriteFile(filepath.Join(dir, "db-cipher.json"), []byte(`{"page_size":4096,"hmac_off":false}`), 0o600))
	d := openAll(t, dir)
	if got := query(t, d.Platform.Write, "SELECT count(*) FROM platform")[0]; got != "3" {
		t.Errorf("platform rows = %s", got)
	}
	key, err := os.ReadFile(filepath.Join(dir, "master.key"))
	must(t, err)
	for _, f := range sampleFiles[:4] {
		page, off, err := probeCipher(filepath.Join(dir, f), key)
		if err != nil || page != 4096 || off {
			t.Errorf("%s: page=%d hmacOff=%v %v", f, page, off, err)
		}
	}
	assertNoLeftovers(t, dir)
}

func TestRecoversInterruptedMigration(t *testing.T) {
	dir := env(t)
	d := openAll(t, dir)
	_, err := d.Main.Write.Exec("CREATE TABLE a(x); INSERT INTO a VALUES (1),(2)")
	must(t, err)
	must(t, d.Close())
	path := filepath.Join(dir, "aidog.db")
	good, err := os.ReadFile(path)
	must(t, err)
	bak := path + ".aidog-cipher-backup-1"
	must(t, os.WriteFile(bak, good, 0o600))
	must(t, os.WriteFile(path, []byte("half written"), 0o600))
	must(t, os.WriteFile(path+".aidog-cipher-migration.json", []byte(`{"backup_file":"aidog.db.aidog-cipher-backup-1","verified":false}`), 0o600))
	d = openAll(t, dir)
	if got := query(t, d.Main.Write, "SELECT count(*) FROM a")[0]; got != "2" {
		t.Errorf("rows = %s", got)
	}
	assertNoLeftovers(t, dir)
}

func TestMigrateFillsFileSession(t *testing.T) {
	dir := sampleDir(t, "default")
	d := openAll(t, dir)
	_, err := d.ClientUsage.Write.Exec(`DELETE FROM client_call; DELETE FROM client_file_progress;
		INSERT INTO client_file_progress (client_code, path) VALUES ('c','one'),('c','two'),('c','none'),('c','blank');
		INSERT INTO client_call (client_code, session_id, source_file_id, file_pos) VALUES
			('c','a','one',1),('c','a','one',2),('c','a','two',1),('c','b','two',2),('c','','blank',1)`)
	must(t, err)
	must(t, d.Close())
	for range 2 {
		d = migrated(t, dir)
		if got := strings.Join(query(t, d.ClientUsage.Write, "SELECT path, session_id FROM client_file_progress ORDER BY id"), ","); got != "one a,two *,none ,blank *" {
			t.Errorf("sessions %q", got)
		}
		if got := query(t, d.ClientUsage.Write, "SELECT name FROM sqlite_master WHERE name = 'idx_client_call_session'"); len(got) != 0 {
			t.Error("old index kept")
		}
		must(t, d.Close())
	}
}
