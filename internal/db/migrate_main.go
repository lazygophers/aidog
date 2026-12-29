package db

// aidog.db.

import (
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

type tableRows struct {
	table string
	cols  []string
	rows  [][]any
}

// movedData is what aidog.db hands over to the other databases.
type movedData struct {
	cpaPids       []int64
	notifications [][]any
	tables        []tableRows
}

// 20261030-02 / 20261110-02: the current shape of stats_agg_hourly (20260727-16).
const statsAggSQL = `CREATE TABLE IF NOT EXISTS stats_agg_hourly (
	id INTEGER PRIMARY KEY AUTOINCREMENT, time_hour TEXT NOT NULL, model TEXT NOT NULL DEFAULT '',
	group_key TEXT NOT NULL DEFAULT '', platform_id INTEGER NOT NULL DEFAULT 0, client TEXT NOT NULL DEFAULT '',
	req_model TEXT NOT NULL DEFAULT '', request_class TEXT NOT NULL DEFAULT '', request_count INTEGER NOT NULL DEFAULT 0,
	success_count INTEGER NOT NULL DEFAULT 0, error_count INTEGER NOT NULL DEFAULT 0, sum_input_tokens INTEGER NOT NULL DEFAULT 0,
	sum_output_tokens INTEGER NOT NULL DEFAULT 0, sum_cache_tokens INTEGER NOT NULL DEFAULT 0, sum_est_cost REAL NOT NULL DEFAULT 0,
	sum_duration_ms INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0,
	deleted_at INTEGER NOT NULL DEFAULT 0,
	UNIQUE(time_hour, model, group_key, platform_id, client, req_model, request_class));
	CREATE INDEX IF NOT EXISTS idx_stats_agg_time ON stats_agg_hourly(time_hour);
	CREATE INDEX IF NOT EXISTS idx_stats_agg_platform ON stats_agg_hourly(platform_id);`

const statsAggMetrics = "request_count, success_count, error_count, sum_input_tokens, sum_output_tokens, " +
	"sum_cache_tokens, sum_est_cost, sum_duration_ms, created_at, updated_at, deleted_at"

var delistedPlatformCodes = []string{"aicodemirror", "aigocode", "ccsub", "relaxycode", "ctok", "cubence",
	"rightcode", "micu", "lemondata", "apikeyfun", "claudeapi", "claudecn", "eflowcode", "packycode", "runapi",
	"sudocode", "sssaicode", "pateway", "dmxapi", "cherryin"}

func (d *DB) migrateMain(c, logc *mconn) (moved movedData, err error) {
	// 20260727-01 setting, 20260727-05 middleware_rule
	if err = c.each(
		`CREATE TABLE IF NOT EXISTS setting (id INTEGER PRIMARY KEY AUTOINCREMENT, scope TEXT NOT NULL DEFAULT '',
			key TEXT NOT NULL DEFAULT '', value TEXT NOT NULL DEFAULT '{}', created_at INTEGER NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL DEFAULT 0, deleted_at INTEGER NOT NULL DEFAULT 0, UNIQUE(scope, key))`,
		`CREATE TABLE IF NOT EXISTS middleware_rule (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '', conditions TEXT NOT NULL DEFAULT '', actions TEXT NOT NULL DEFAULT '[]',
			applies_to TEXT NOT NULL DEFAULT '{}', priority INTEGER NOT NULL DEFAULT 0, enabled INTEGER NOT NULL DEFAULT 1,
			is_builtin INTEGER NOT NULL DEFAULT 0, failed INTEGER NOT NULL DEFAULT 0, user_modified INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
		CREATE INDEX IF NOT EXISTS idx_mw_rule_lookup ON middleware_rule(enabled, priority);`,
	); err != nil {
		return
	}
	c.try("ALTER TABLE middleware_rule ADD COLUMN user_modified INTEGER NOT NULL DEFAULT 0") // 20261111-01
	// 20260727-11
	if err = c.exec(`CREATE TABLE IF NOT EXISTS mcp_server (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE,
		transport TEXT NOT NULL DEFAULT 'stdio', command TEXT NOT NULL DEFAULT '', args_json TEXT NOT NULL DEFAULT '[]',
		env_json TEXT NOT NULL DEFAULT '{}', url TEXT NOT NULL DEFAULT '', headers_json TEXT NOT NULL DEFAULT '{}',
		enabled_agents TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL)`); err != nil {
		return
	}
	c.try("ALTER TABLE mcp_server ADD COLUMN description TEXT NOT NULL DEFAULT ''") // 20261128-01

	// 20260727-12 (model_price only exists in old databases)
	for _, col := range []string{"max_input_tokens", "max_output_tokens", "context_window"} {
		c.try("ALTER TABLE model_price ADD COLUMN " + col + " INTEGER")
	}
	// 20260727-13: 0.1.22 names the table "settings", so it never ran there. Run it once on the
	// real table; a value the user has saved since under the new key wins.
	c.runOnce("20260727-13", func() error {
		return c.exec("UPDATE OR IGNORE setting SET key = 'coding_tools_settings' WHERE scope = 'global' AND key = 'cc_codex_settings'")
	})
	c.try("DROP INDEX IF EXISTS idx_model_price_name") // 20260727-14, 20260727-15
	if err = c.exec(statsAggSQL); err != nil {         // 20260727-16
		return
	}
	if c.tableExists("proxy_log") {
		if err = backfillStats(c); err != nil {
			return
		}
	}
	if err := moveStats(c, logc); err != nil { // 20260727-17
		slog.Warn("migration 20260727-17: moving stats_agg_hourly from log.db failed", "error", err)
	}
	c.try("DROP TABLE IF EXISTS proxy_log")                 // 20260727-18
	if err = rebuildStatsAgg(c, "client", ""); err != nil { // 20261030-02
		return
	}
	if err = rebuildStatsAgg(c, "request_class", "client, req_model, "); err != nil { // 20261110-02
		return
	}
	if c.tableExists("middleware_rule") && !c.hasColumn("middleware_rule", "conditions") { // 20260824-02
		if err = translateMiddlewareRules(c); err != nil {
			return
		}
	}
	// 20260826-01
	if err = c.exec(`CREATE TABLE IF NOT EXISTS model_entry (platform_code TEXT NOT NULL, model_id TEXT NOT NULL,
		canonical_model TEXT NOT NULL DEFAULT '', family TEXT NOT NULL DEFAULT '', version TEXT NOT NULL DEFAULT '',
		predecessor TEXT NOT NULL DEFAULT '', capabilities TEXT NOT NULL DEFAULT '[]', builtin_tools_excluded TEXT NOT NULL DEFAULT '[]',
		max_input_tokens INTEGER, max_output_tokens INTEGER, context_window INTEGER, official INTEGER NOT NULL DEFAULT 0,
		price_data TEXT NOT NULL DEFAULT '{}', created_at INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0,
		deleted_at INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (platform_code, model_id));
	CREATE INDEX IF NOT EXISTS idx_model_entry_canonical ON model_entry(canonical_model);
	CREATE TABLE IF NOT EXISTS platform_preset (code TEXT NOT NULL PRIMARY KEY, preset_data TEXT NOT NULL DEFAULT '{}',
		created_at INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0, deleted_at INTEGER NOT NULL DEFAULT 0);`); err != nil {
		return
	}
	c.try("ALTER TABLE model_entry ADD COLUMN display_name TEXT NOT NULL DEFAULT ''") // 20260826-02
	if err = c.each(
		"DROP TABLE IF EXISTS model_price", // 20260826-03
		// 20260913-01
		`CREATE TABLE IF NOT EXISTS quota_snapshot (id INTEGER PRIMARY KEY AUTOINCREMENT, platform_id INTEGER NOT NULL,
			est_balance_remaining REAL NOT NULL DEFAULT 0, created_at INTEGER NOT NULL DEFAULT 0);
		CREATE INDEX IF NOT EXISTS idx_quota_snapshot_platform ON quota_snapshot(platform_id, created_at);`,
		// 20261127-01
		`CREATE TABLE IF NOT EXISTS quota_tier_snapshot (id INTEGER PRIMARY KEY AUTOINCREMENT, platform_id INTEGER NOT NULL,
			tier_name TEXT NOT NULL DEFAULT '', unit TEXT NOT NULL DEFAULT '', utilization REAL NOT NULL DEFAULT 0,
			limit_value REAL, remaining REAL, resets_at TEXT NOT NULL DEFAULT '', queried_at INTEGER NOT NULL DEFAULT 0,
			UNIQUE(platform_id, tier_name, unit, queried_at));
		CREATE INDEX IF NOT EXISTS idx_quota_tier_snapshot_platform ON quota_tier_snapshot(platform_id, tier_name, queried_at);`,
	); err != nil {
		return
	}
	// 20261130-01
	c.try("ALTER TABLE model_entry ADD COLUMN source TEXT NOT NULL DEFAULT 'bundled'")
	c.try("ALTER TABLE platform_preset ADD COLUMN source TEXT NOT NULL DEFAULT 'bundled'")
	if err = c.each(
		// 20261201-01
		`CREATE TABLE IF NOT EXISTS plugin_package (id TEXT NOT NULL PRIMARY KEY, version TEXT NOT NULL DEFAULT '',
			official INTEGER NOT NULL DEFAULT 0, manifest_json TEXT NOT NULL DEFAULT '{}', installed_at INTEGER NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL DEFAULT 0);
		CREATE TABLE IF NOT EXISTS plugin_entry (package_id TEXT NOT NULL, entry_id TEXT NOT NULL, kind TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'registered', code TEXT NOT NULL DEFAULT '', type TEXT NOT NULL DEFAULT '',
			config_json TEXT NOT NULL DEFAULT '{}', PRIMARY KEY (package_id, entry_id));
		CREATE TABLE IF NOT EXISTS plugin_middleware_rule (package_id TEXT NOT NULL, entry_id TEXT NOT NULL,
			rule_key TEXT NOT NULL, middleware_rule_id INTEGER NOT NULL UNIQUE, PRIMARY KEY (package_id, entry_id, rule_key));`,
	); err != nil {
		return
	}
	c.try("ALTER TABLE plugin_package ADD COLUMN trusted_author_fp TEXT NOT NULL DEFAULT ''") // 20261202-01
	c.try("ALTER TABLE plugin_package ADD COLUMN enabled INTEGER NOT NULL DEFAULT 1")         // 20261203-01
	for _, col := range []string{"install_source TEXT NOT NULL DEFAULT 'unknown'", "install_generation TEXT NOT NULL DEFAULT ''"} {
		if name, _, _ := strings.Cut(col, " "); !c.hasColumn("plugin_package", name) {
			if err = c.exec("ALTER TABLE plugin_package ADD COLUMN " + col); err != nil {
				return
			}
		}
	}
	c.try("ALTER TABLE plugin_package ADD COLUMN market_id TEXT NOT NULL DEFAULT ''") // 20261206-01
	if err = c.each(
		`CREATE TABLE IF NOT EXISTS plugin_market (id TEXT NOT NULL PRIMARY KEY, index_url TEXT NOT NULL UNIQUE,
			pubkey_b64 TEXT, created_at INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE IF NOT EXISTS plugin_trusted_author (fingerprint TEXT NOT NULL PRIMARY KEY,
			alias TEXT NOT NULL DEFAULT '', pubkey_b64 TEXT NOT NULL, added_at INTEGER NOT NULL DEFAULT 0)`,
		// 20261206-02
		`CREATE TABLE IF NOT EXISTS plugin_index_cache (url TEXT NOT NULL PRIMARY KEY, body BLOB NOT NULL,
			etag TEXT NOT NULL DEFAULT '', last_modified TEXT NOT NULL DEFAULT '', fetched_at INTEGER NOT NULL DEFAULT 0)`,
	); err != nil {
		return
	}
	c.try("ALTER TABLE plugin_package ADD COLUMN auto_update INTEGER NOT NULL DEFAULT 0") // 20261206-03
	// 20261212-01
	if n, e := c.execN("INSERT OR IGNORE INTO setting (scope, key, value) VALUES ('plugin', 'auto_update_default_on', 'true')"); e == nil && n > 0 {
		c.try("UPDATE plugin_package SET auto_update = 1 WHERE install_source IN ('builtin', 'official_catalog', 'market')")
	}
	// 20261206-04 (removes what 20260927-01 and 20260928-01 used to create)
	for _, t := range []string{"mitm_log", "oauth_usage_sample", "cc_oauth_profile", "mitm_ca", "mitm_whitelist"} {
		if err = c.exec("DROP TABLE IF EXISTS " + t); err != nil {
			return
		}
	}
	// 20261102-02
	if err = c.exec(`CREATE TABLE IF NOT EXISTS session_name_cache (client TEXT NOT NULL, session_id TEXT NOT NULL,
		value TEXT NOT NULL DEFAULT '{}', updated_at INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (client, session_id))`); err != nil {
		return
	}
	if err = d.repairMain(c); err != nil {
		return
	}
	for _, r := range c.rows(`SELECT id FROM platform WHERE platform_type LIKE '"cpa-%'`) {
		moved.cpaPids = append(moved.cpaPids, integer(r[0]))
		c.try("DELETE FROM stats_agg_hourly WHERE platform_id = ?", r[0])
	}
	moved.notifications = c.rows("SELECT notif_type, title, body, created_at FROM notification") // 20260727-20
	for _, t := range []string{"platform", `"group"`, "group_platform"} {
		if cols, rows, e := c.query("SELECT * FROM " + t); e == nil {
			moved.tables = append(moved.tables, tableRows{t, cols, rows})
		}
	}
	c.try("DROP TABLE IF EXISTS notification")
	return
}

// repairMain: the data steps of aidog.db that run on every start.
func (d *DB) repairMain(c *mconn) error {
	if err := seedBuiltinRules(c, nil); err != nil { // 20260727-07
		return err
	}
	if err := c.exec("DELETE FROM setting WHERE scope IN ('mitm', 'cc_proxy_auth')"); err != nil { // 20261206-04
		return err
	}
	if err := c.exec("DELETE FROM session_name_cache WHERE updated_at < ?", time.Now().Unix()-30*24*3600); err != nil {
		return err
	}
	// Delisted platforms: built-in mirror rows only.
	for _, code := range delistedPlatformCodes {
		c.try("DELETE FROM platform_preset WHERE code = ? AND source = 'bundled'", code)
		c.try("DELETE FROM model_entry WHERE platform_code = ? AND source = 'bundled'", code)
	}
	d.encryptColumns(c, "mcp_server", "env_json", "headers_json")
	return nil
}

// encryptColumns (re)writes plaintext secrets as enc1:; a failed row stays plaintext and is
// retried on the next start.
func (d *DB) encryptColumns(c *mconn, table string, cols ...string) {
	var where []string
	for _, col := range cols {
		cond := col + " NOT LIKE '" + encPrefix + "%'"
		if table == "platform" {
			cond = col + " != '' AND " + cond
		}
		where = append(where, cond)
	}
	for _, r := range c.rows("SELECT id, " + strings.Join(cols, ", ") + " FROM " + table + " WHERE " + strings.Join(where, " OR ")) {
		var set []string
		var args []any
		var err error
		for i, col := range cols {
			var enc string
			if enc, err = d.EncryptField(text(r[i+1])); err != nil {
				break
			}
			set = append(set, col+" = ?")
			args = append(args, enc)
		}
		if err == nil {
			err = c.exec("UPDATE "+table+" SET "+strings.Join(set, ", ")+" WHERE id = ?", append(args, r[0])...)
		}
		if err != nil {
			slog.Warn("encrypt migration failed, plaintext kept for next start", "table", table, "id", r[0], "error", err)
		}
	}
}

// backfillStats fills an empty stats_agg_hourly from a proxy_log still living in aidog.db.
func backfillStats(c *mconn) error {
	if c.has("SELECT 1 FROM stats_agg_hourly LIMIT 1") {
		return nil
	}
	opt := func(col string) string {
		if c.hasColumn("proxy_log", col) {
			return col
		}
		return "''"
	}
	pid := "platform_id"
	if c.tableExists("group") {
		pid = `CASE WHEN platform_id != 0 THEN platform_id ELSE COALESCE((SELECT CAST(g.auto_from_platform AS INTEGER) FROM "group" g
			WHERE g.group_key = proxy_log.group_key AND g.auto_from_platform != '' AND g.deleted_at = 0), 0) END`
	}
	return c.exec(fmt.Sprintf(`INSERT INTO stats_agg_hourly (time_hour, model, group_key, platform_id, client, req_model, request_class, %s)
		SELECT strftime('%%Y-%%m-%%d %%H:00:00', created_at / 1000, 'unixepoch', 'localtime'),
			CASE WHEN actual_model != '' THEN actual_model ELSE model END, group_key, %s, %s, model, %s,
			COUNT(*), SUM(status_code BETWEEN 200 AND 299), SUM(status_code NOT BETWEEN 200 AND 299),
			SUM(COALESCE(input_tokens, 0)), SUM(COALESCE(output_tokens, 0)), SUM(COALESCE(cache_tokens, 0)),
			TOTAL(est_cost), SUM(COALESCE(duration_ms, 0)), ?1, ?1, 0
		FROM proxy_log WHERE deleted_at = 0 AND request_url NOT LIKE '%%count_tokens%%'
		GROUP BY 1, 2, 3, 4, 5, 6, 7`, statsAggMetrics, pid, opt("client"), opt("request_class")), time.Now().UnixMilli())
}

// moveStats copies stats left in log.db into an empty main table.
func moveStats(c, logc *mconn) error {
	if c.has("SELECT 1 FROM stats_agg_hourly LIMIT 1") ||
		!logc.has("SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'stats_agg_hourly'") {
		return nil
	}
	cols := "time_hour, model, group_key, platform_id, " + statsAggMetrics
	_, rows, err := logc.query("SELECT " + cols + " FROM stats_agg_hourly")
	if err != nil {
		return err
	}
	return c.tx(func() error {
		for _, r := range rows {
			if err := c.exec("INSERT OR IGNORE INTO stats_agg_hourly ("+cols+") VALUES (?"+strings.Repeat(",?", len(r)-1)+")", r...); err != nil {
				return err
			}
		}
		return nil
	})
}

// rebuildStatsAgg recreates the table when column is missing, keeping the old columns.
func rebuildStatsAgg(c *mconn, column, extra string) error {
	if c.hasColumn("stats_agg_hourly", column) {
		return nil
	}
	cols := "time_hour, model, group_key, platform_id, " + extra + statsAggMetrics
	return c.tx(func() error {
		return c.each(
			`ALTER TABLE stats_agg_hourly RENAME TO stats_agg_hourly_old;
			DROP INDEX IF EXISTS idx_stats_agg_time; DROP INDEX IF EXISTS idx_stats_agg_platform;`,
			statsAggSQL,
			"INSERT INTO stats_agg_hourly ("+cols+") SELECT "+cols+" FROM stats_agg_hourly_old; DROP TABLE stats_agg_hourly_old;",
		)
	})
}

// translateMiddlewareRules: 20260824-02, the eight legacy rule types become the unified model.
func translateMiddlewareRules(c *mconn) error {
	if err := c.exec(`ALTER TABLE middleware_rule ADD COLUMN conditions TEXT NOT NULL DEFAULT '';
		ALTER TABLE middleware_rule ADD COLUMN actions TEXT NOT NULL DEFAULT '[]';
		ALTER TABLE middleware_rule ADD COLUMN applies_to TEXT NOT NULL DEFAULT '{}';
		ALTER TABLE middleware_rule ADD COLUMN failed INTEGER NOT NULL DEFAULT 0;`); err != nil {
		return err
	}
	// Already added by 20261111-01 above; adding it again would abort the start.
	c.ensureColumn("middleware_rule", "user_modified", "INTEGER NOT NULL DEFAULT 0")
	_, rows, err := c.query("SELECT id, rule_type, scope, scope_ref, match_type, pattern, action, config FROM middleware_rule")
	if err != nil {
		return err
	}
	for _, r := range rows {
		id, ruleType, scope, ref := r[0], text(r[1]), text(r[2]), text(r[3])
		matchType, pattern, action := text(r[4]), text(r[5]), text(r[6])
		target := ""
		switch ruleType {
		case "request_filter", "sensitive_word", "redaction", "content_filter", "dynamic_injection":
			target = "request_body"
		case "response_override", "rectifier", "error_rule":
			target = "response_body"
		}
		if target == "" {
			if err := c.exec("UPDATE middleware_rule SET failed = 1 WHERE id = ?", id); err != nil {
				return err
			}
			continue
		}
		applies := obj{}
		if ref != "" && scope == "group" {
			applies["groups"] = []string{ref}
		} else if pid, err := strconv.ParseInt(ref, 10, 64); err == nil && scope == "platform" {
			applies["platforms"] = []int64{pid}
		}
		leaf := func(target, matchType, pattern string) obj {
			return obj{"kind": "leaf", "target": target, "field": "", "match_type": matchType, "pattern": pattern}
		}
		var cond obj
		switch {
		case pattern == "" && (ruleType == "content_filter" || ruleType == "redaction"):
			cond = obj{"kind": "any", "children": []obj{
				leaf("request_body", "regex", builtinSecretPattern), leaf("request_body", "regex", builtinEmailPattern)}}
		case pattern == "" && ruleType == "error_rule":
			cond = leaf("status", "regex", "[0-9]+")
		default:
			cond = obj{"kind": "all", "children": []obj{leaf(target, matchType, pattern)}}
		}
		cfg, _ := parseObject(text(r[7]))
		get := func(k string, def any) any {
			if v, ok := cfg[k]; ok {
				return v
			}
			return def
		}
		params := obj{}
		switch action {
		case "mask", "override":
			params = obj{"replacement": get("replacement", "****"), "fields": get("fields", []any{})}
		case "inject":
			params = obj{"inject_mode": get("inject_mode", ""), "target": get("target", ""), "value": get("value", "")}
		case "classify":
			params = obj{"category": get("category", ""), "retryable": get("retryable", true),
				"override_status": get("override_status", nil), "override_body": get("override_body", nil)}
		}
		if err := c.exec("UPDATE middleware_rule SET conditions = ?, actions = ?, applies_to = ? WHERE id = ?",
			toJSON(cond), toJSON([]obj{{"kind": action, "params": params}}), toJSON(applies), id); err != nil {
			return err
		}
	}
	if err := c.exec("DROP INDEX IF EXISTS idx_mw_rule_lookup"); err != nil {
		return err
	}
	for _, col := range []string{"rule_type", "scope", "scope_ref", "match_type", "pattern", "action", "config"} {
		if err := c.exec("ALTER TABLE middleware_rule DROP COLUMN " + col); err != nil {
			return err
		}
	}
	if err := c.exec("CREATE INDEX idx_mw_rule_lookup ON middleware_rule(enabled, priority)"); err != nil {
		return err
	}
	return seedBuiltinRules(c, nil)
}
