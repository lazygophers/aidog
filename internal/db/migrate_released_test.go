package db

import (
	"database/sql"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const releasedDir = "../../testdata/released-schemas"

// releasedData writes the plaintext files of one released version, filled with rows.json as far as
// that version has the tables and columns.
func releasedData(t *testing.T, dir, version string) (tables map[string]string) {
	t.Helper()
	ddl, err := os.ReadFile(filepath.Join(releasedDir, version+".sql"))
	must(t, err)
	raw, err := os.ReadFile(filepath.Join(releasedDir, "rows.json"))
	must(t, err)
	var rows map[string][]map[string]any
	must(t, json.Unmarshal(raw, &rows))
	tables = map[string]string{}
	for _, part := range regexp.MustCompile(`(?m)^-- `).Split(string(ddl), -1)[1:] {
		file, stmts, _ := strings.Cut(part, "\n")
		q := sql.OpenDB(connector{drv: newDriver(), path: filepath.Join(dir, file)})
		_, err := q.Exec(stmts)
		must(t, err)
		for _, table := range query(t, q, "SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'") {
			tables[table] = file
			have := query(t, q, "SELECT name FROM pragma_table_info(?)", table)
			for _, r := range rows[table] {
				cols := slices.DeleteFunc(slices.Sorted(maps.Keys(r)), func(c string) bool { return !slices.Contains(have, c) })
				var args []any
				for _, c := range cols {
					args = append(args, r[c])
				}
				_, err := q.Exec(`INSERT OR IGNORE INTO "`+table+`" (`+strings.Join(cols, ",")+") VALUES (?"+strings.Repeat(",?", len(cols)-1)+")", args...)
				must(t, err)
			}
		}
		must(t, q.Close())
	}
	return tables
}

// Every released version starts directly in this one, with the user's data intact.
func TestMigrateReleasedVersions(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(releasedDir, "v*.sql"))
	must(t, err)
	if len(files) != 19 {
		t.Fatalf("%d released versions, want 19", len(files))
	}
	for _, f := range files {
		version := strings.TrimSuffix(filepath.Base(f), ".sql")
		t.Run(version, func(t *testing.T) {
			dir := env(t)
			had := releasedData(t, dir, version)
			d := openAll(t, dir)
			if version == "v0.1.11" { // what a failed start of 0.1.22 leaves: new columns, rules not translated
				_, err := d.Main.Write.Exec(`ALTER TABLE middleware_rule ADD COLUMN user_modified INTEGER NOT NULL DEFAULT 0;
					ALTER TABLE middleware_rule ADD COLUMN conditions TEXT NOT NULL DEFAULT '';
					ALTER TABLE middleware_rule ADD COLUMN actions TEXT NOT NULL DEFAULT '[]'`)
				must(t, err)
			}
			must(t, d.Migrate())
			check := func(what string, q *sql.DB, s string, want ...string) {
				t.Helper()
				got := query(t, q, s)
				for i, g := range got {
					got[i] = regexp.MustCompile(`-[0-9a-f]{8}\b`).ReplaceAllString(g, "-RANDOM")
				}
				if !slices.Equal(got, want) {
					t.Errorf("%s\n got %q\nwant %q", what, got, want)
				}
			}
			stats := []string{"m1 work 1 4 3 1 100 50 20 1.5"}
			if had["stats_agg_hourly"] == "" { // up to 0.1.3: counted from the request log
				stats = []string{"m1 main 1 1 1 0 10 5 2 0.5", "m1 work 2 1 0 1 0 0 0 0", "m1  1 1 1 0 0 0 0 0"}
			}
			var logs, requests []string
			if had["proxy_log"] == "log.db" { // before 0.1.9 the log stays in the backup
				logs, requests = []string{"a1 main 200 1", "a2 work 500 1"}, []string{"a3 test 1"}
			}
			all := func() {
				t.Helper()
				breaker := ""
				if version <= "v0.1.1" {
					breaker = `"breaker":{"failure_threshold":4,"half_open_max":2},`
				}
				check("platforms", d.Platform.Write, "SELECT id, name, platform_type, base_url, models, extra, quota_source, status, sort_order, deleted_at FROM platform ORDER BY id",
					`1 main "openai" https://api.openai.com/v1 {"default":["m1"]} {`+breaker+`"note":"keep","proxy_enabled":true} manual enabled 1 0`,
					`2 main-RANDOM "anthropic" https://api.anthropic.com {}   manual_disabled 2 0`,
					`3 gone "openai"  {}   enabled 0 1790000000005`)
				for i, v := range query(t, d.Platform.Write, "SELECT api_key FROM platform ORDER BY id") {
					if got, err := d.DecryptField(v); err != nil || got != "sk-fixture-"+string(rune('1'+i)) || !strings.HasPrefix(v, encPrefix) {
						t.Errorf("api key %d = %q, %v", i+1, got, err)
					}
				}
				groups := []string{"2 work work 10 0 ", "3 main main 10 0 1"}
				if version <= "v0.1.1" { // the last ones without a unique name
					groups = append(groups, "4 work-RANDOM work-RANDOM 10 1790000000005 ")
				}
				check("groups", d.Platform.Write, `SELECT id, name, group_key, max_retries, deleted_at, auto_from_platform FROM "group" ORDER BY id`, groups...)
				check("mappings", d.Platform.Write, `SELECT model_mappings, request_timeout_secs, routing_mode FROM "group" WHERE id = 2`,
					`[{"source_model":"claude","target_platform_id":1,"target_model":"m1"}] 60 "failover"`)
				check("group platforms", d.Platform.Write, "SELECT id, group_id, platform_id, priority, weight, level_priority FROM group_platform ORDER BY id",
					"1 2 1 1 3 5", "2 2 2 2 1 5", "3 3 1 0 1 5")
				check("settings", d.Main.Write, "SELECT scope, key, value FROM setting WHERE scope IN ('global', 'proxy', 'mitm') ORDER BY key",
					`global coding_tools_settings {"a":true}`, `global locale "ja-JP"`, `proxy proxy_client {"host":"127.0.0.1","others_enabled":true,"port":7890}`)
				check("rules", d.Main.Write, `SELECT name, conditions ->> '$.children[0].target', conditions ->> '$.children[0].match_type',
					conditions ->> '$.children[0].pattern', actions ->> '$[0].kind', applies_to, priority, enabled, failed FROM middleware_rule WHERE is_builtin = 0`,
					`block words request_body contains forbidden block {"groups":["work"]} 7 1 0`)
				env := query(t, d.Main.Write, "SELECT env_json FROM mcp_server")
				if got, err := d.DecryptField(env[0]); len(env) != 1 || err != nil || got != `{"TOKEN":"fixture"}` {
					t.Errorf("mcp env = %q, %v", got, err)
				}
				check("stats", d.Main.Write, `SELECT model, group_key, platform_id, request_count, success_count, error_count, sum_input_tokens,
					sum_output_tokens, sum_cache_tokens, sum_est_cost FROM stats_agg_hourly ORDER BY sum_input_tokens DESC, platform_id DESC`, stats...)
				check("request log", d.Log.Write, "SELECT id, group_key, status_code, done FROM proxy_log ORDER BY id", logs...)
				check("other requests", d.Log.Write, "SELECT id, kind, platform_id FROM request_log", requests...)
				check("notifications", d.Log.Write, "SELECT notif_type, title, body, created_at FROM notification", "done hello world 1790000000000")
			}
			all()
			must(t, d.Close())
			d = openAll(t, dir)
			must(t, d.Migrate())
			all()
		})
	}
}

// Data without any statistics, which 0.1.4 and 0.1.5 keep in a table of the old shape, starts too.
func TestMigrateReleasedWithoutStats(t *testing.T) {
	for _, version := range []string{"v0.1.0", "v0.1.4", "v0.1.5", "v0.1.9", "v0.1.21"} {
		t.Run(version, func(t *testing.T) {
			dir := env(t)
			tables := releasedData(t, dir, version)
			for _, table := range []string{"stats_agg_hourly", "proxy_log"} {
				if tables[table] == "" {
					continue
				}
				q := sql.OpenDB(connector{drv: newDriver(), path: filepath.Join(dir, tables[table])})
				_, err := q.Exec("DELETE FROM " + table)
				must(t, err)
				must(t, q.Close())
			}
			d := openAll(t, dir)
			must(t, d.Migrate())
			if got := query(t, d.Platform.Write, "SELECT COUNT(*) FROM platform"); got[0] != "3" {
				t.Errorf("platforms = %v, want 3", got)
			}
		})
	}
}
