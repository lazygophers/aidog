package db

// platform.db.

import (
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"
)

const groupBase = `routing_mode TEXT NOT NULL DEFAULT '', auto_from_platform TEXT NOT NULL DEFAULT '',
	source_protocol TEXT NOT NULL DEFAULT 'anthropic', model_mappings TEXT NOT NULL DEFAULT '[]',
	request_timeout_secs INTEGER NOT NULL DEFAULT 0, connect_timeout_secs INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0, deleted_at INTEGER NOT NULL DEFAULT 0,
	sort_order INTEGER NOT NULL DEFAULT 0, max_retries INTEGER NOT NULL DEFAULT 10,`

var builtinSlots = []string{"default", "opus", "sonnet", "haiku", "gpt", "jev", "embedding", "rerank"}

type obj = map[string]any

var errBadProxySetting = errors.New("proxy_client setting is not valid JSON")

func (d *DB) migratePlatform(c *mconn, moved []tableRows) error {
	// 20260727-00 baseline
	if err := c.exec(`CREATE TABLE IF NOT EXISTS platform (
		id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', platform_type TEXT NOT NULL DEFAULT '',
		base_url TEXT NOT NULL DEFAULT '', api_key TEXT NOT NULL DEFAULT '', extra TEXT NOT NULL DEFAULT '',
		models TEXT NOT NULL DEFAULT '{}', available_models TEXT NOT NULL DEFAULT '[]', endpoints TEXT NOT NULL DEFAULT '[]',
		enabled INTEGER NOT NULL DEFAULT 1, est_balance_remaining REAL NOT NULL DEFAULT 0, est_coding_plan TEXT NOT NULL DEFAULT '',
		rate_limit TEXT NOT NULL DEFAULT '', last_real_query_at INTEGER NOT NULL DEFAULT 0, estimate_count INTEGER NOT NULL DEFAULT 0,
		show_in_tray INTEGER NOT NULL DEFAULT 0, tray_display TEXT NOT NULL DEFAULT 'balance', created_at INTEGER NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL DEFAULT 0, deleted_at INTEGER NOT NULL DEFAULT 0, sort_order INTEGER NOT NULL DEFAULT 0,
		manual_budgets TEXT NOT NULL DEFAULT '[]', status TEXT NOT NULL DEFAULT 'enabled',
		auto_disabled_until INTEGER NOT NULL DEFAULT 0, auto_disable_strikes INTEGER NOT NULL DEFAULT 0,
		breaker_failure_threshold INTEGER NOT NULL DEFAULT 0, breaker_open_secs INTEGER NOT NULL DEFAULT 0,
		breaker_half_open_max INTEGER NOT NULL DEFAULT 0, auto_group INTEGER NOT NULL DEFAULT 1,
		expires_at INTEGER NOT NULL DEFAULT 0, last_error TEXT NOT NULL DEFAULT '', last_error_at INTEGER NOT NULL DEFAULT 0,
		quota_script TEXT NOT NULL DEFAULT '', quota_source TEXT NOT NULL DEFAULT '');
	CREATE TABLE IF NOT EXISTS "group" (
		id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', group_key TEXT NOT NULL DEFAULT '',
		` + groupBase + `
		is_default INTEGER NOT NULL DEFAULT 0, env_vars TEXT NOT NULL DEFAULT '[]', extra TEXT NOT NULL DEFAULT '',
		UNIQUE(name), UNIQUE(group_key));
	CREATE TABLE IF NOT EXISTS group_platform (
		id INTEGER PRIMARY KEY AUTOINCREMENT, group_id INTEGER NOT NULL DEFAULT 0, platform_id INTEGER NOT NULL DEFAULT 0,
		priority INTEGER NOT NULL DEFAULT 0, weight INTEGER NOT NULL DEFAULT 1, level_priority INTEGER NOT NULL DEFAULT 5,
		created_at INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0, deleted_at INTEGER NOT NULL DEFAULT 0,
		UNIQUE(group_id, platform_id));`); err != nil {
		return err
	}

	if err := migrateConfigTables(c); err != nil {
		return err
	}
	c.try("DROP TABLE IF EXISTS cli_proxy_provider")
	// 20260928-01
	if err := c.exec(`CREATE TABLE IF NOT EXISTS platform_health_state (
		platform_id INTEGER PRIMARY KEY, breaker_state TEXT NOT NULL DEFAULT 'closed',
		breaker_until_ms INTEGER NOT NULL DEFAULT 0, quota_cooldown_until_ms INTEGER NOT NULL DEFAULT 0,
		auth_cooldown_until_ms INTEGER NOT NULL DEFAULT 0, balance_cooldown_until_ms INTEGER NOT NULL DEFAULT 0,
		last_connect_fail_ms INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0)`); err != nil {
		return err
	}
	for _, col := range []string{
		"balance_cooldown_until_ms",             // 20261004-01
		"breaker_fails", "breaker_last_fail_ms", // 20261110-14
		"quota_verdict_until_ms", // 20261105-02
	} {
		c.try("ALTER TABLE platform_health_state ADD COLUMN " + col + " INTEGER NOT NULL DEFAULT 0")
	}
	// 20261116-01
	if err := c.exec(`CREATE TABLE IF NOT EXISTS quota_window_usage (
		platform_id INTEGER NOT NULL, window_key TEXT NOT NULL, window_start_at INTEGER NOT NULL DEFAULT 0,
		consumed REAL NOT NULL DEFAULT 0, PRIMARY KEY (platform_id, window_key))`); err != nil {
		return err
	}

	// Rows moved out of aidog.db, ids kept; a replay skips rows already copied.
	for _, t := range moved {
		for i := len(t.cols) - 1; i >= 0; i-- { // auto_group, already dropped here
			if !c.hasColumn(t.table, t.cols[i]) {
				t.cols = slices.Delete(t.cols, i, i+1)
				for j := range t.rows {
					t.rows[j] = slices.Delete(t.rows[j], i, i+1)
				}
			}
		}
		q := "INSERT OR IGNORE INTO " + t.table + " (" + strings.Join(t.cols, ", ") + ") VALUES (?" + strings.Repeat(",?", len(t.cols)-1) + ")"
		for _, r := range t.rows {
			if err := c.exec(q, r...); err != nil {
				return err
			}
		}
	}
	if err := d.repairPlatform(c); err != nil {
		return err
	}
	if err := backfillDedicatedModels(c); err != nil { // 20261110-11
		return err
	}
	return c.runOnce("20261110-12", func() error { return c.exec(`UPDATE "group" SET max_retries = 10`) })
}

// migrateConfigTables brings platform, "group" and group_platform to their last columns, in
// whichever file they are.
func migrateConfigTables(c *mconn) error {
	c.try("ALTER TABLE platform ADD COLUMN auto_group INTEGER NOT NULL DEFAULT 1") // 20260727-02
	// 20260727-03 (drop group.path), 20260727-04 (split group_key from name)
	if c.hasColumn("group", "path") || !c.hasColumn("group", "group_key") {
		if err := c.tx(func() error { return rebuildGroups(c) }); err != nil {
			return err
		}
	}
	// 20260727-06
	if c.hasColumn("platform", "breaker_failure_threshold") {
		_, rows, err := c.query("SELECT id, extra, breaker_failure_threshold, breaker_half_open_max FROM platform")
		if err != nil {
			return err
		}
		for _, r := range rows {
			threshold, halfOpen := max(integer(r[2]), 0), max(integer(r[3]), 0)
			if integer(r[2]) == 0 && integer(r[3]) == 0 {
				continue
			}
			root, ok := parseObject(strings.TrimSpace(text(r[1])))
			if !ok {
				root = obj{}
			}
			if threshold == 0 && halfOpen == 0 {
				delete(root, "breaker")
			} else {
				root["breaker"] = obj{"failure_threshold": uint32(threshold), "half_open_max": uint32(halfOpen)}
			}
			if err := c.exec("UPDATE platform SET extra = ? WHERE id = ?", toJSON(root), r[0]); err != nil {
				return err
			}
		}
		for _, col := range []string{"breaker_failure_threshold", "breaker_open_secs", "breaker_half_open_max", "auto_group"} {
			c.try("ALTER TABLE platform DROP COLUMN " + col)
		}
	}
	c.try(`ALTER TABLE "group" ADD COLUMN is_default INTEGER NOT NULL DEFAULT 0`)            // 20260727-07
	c.ensureColumn(`"group"`, "purpose", "TEXT NOT NULL DEFAULT ''")                         // 20261209-01
	c.try("ALTER TABLE group_platform ADD COLUMN level_priority INTEGER NOT NULL DEFAULT 5") // 20260727-08
	c.try("ALTER TABLE platform ADD COLUMN expires_at INTEGER NOT NULL DEFAULT 0")           // 20260727-09
	c.try("ALTER TABLE platform ADD COLUMN last_error TEXT NOT NULL DEFAULT ''")             // 20260727-10
	c.try("ALTER TABLE platform ADD COLUMN last_error_at INTEGER NOT NULL DEFAULT 0")
	c.try(`ALTER TABLE "group" ADD COLUMN env_vars TEXT NOT NULL DEFAULT '[]'`) // 20260727-11
	if err := c.runOnce("20261116-01-clear-group-env-vars", func() error {
		return c.exec(`UPDATE "group" SET env_vars = '[]' WHERE env_vars != '[]'`)
	}); err != nil {
		return err
	}
	c.try(`ALTER TABLE "group" ADD COLUMN extra TEXT NOT NULL DEFAULT ''`)         // 20260727-13
	c.try("ALTER TABLE platform ADD COLUMN quota_script TEXT NOT NULL DEFAULT ''") // 20260901-01
	c.try("ALTER TABLE platform ADD COLUMN rate_limit TEXT NOT NULL DEFAULT ''")   // 20260916-01
	c.try("ALTER TABLE platform ADD COLUMN quota_source TEXT NOT NULL DEFAULT ''") // 20260926-01
	return nil
}

// rebuildGroups makes name and group_key the unique columns. Before 0.1.2 only path was unique, so
// a deleted group can share its name with a later one: the first live group keeps the name.
func rebuildGroups(c *mconn) error {
	_, rows, err := c.query(`SELECT id, name FROM "group" ORDER BY deleted_at != 0, id`)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, r := range rows {
		name := text(r[1])
		for seen[name] {
			name = text(r[1]) + "-" + randomHex(4)
		}
		seen[name] = true
		if name != text(r[1]) {
			if err := c.exec(`UPDATE "group" SET name = ? WHERE id = ?`, name, r[0]); err != nil {
				return err
			}
		}
	}
	key := "name"
	if c.hasColumn("group", "group_key") {
		key = "group_key"
	}
	const kept = "routing_mode, auto_from_platform, source_protocol, model_mappings, request_timeout_secs, " +
		"connect_timeout_secs, created_at, updated_at, deleted_at, sort_order, max_retries"
	return c.exec(`CREATE TABLE "group_new" (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '',
		group_key TEXT NOT NULL DEFAULT '', ` + groupBase + ` UNIQUE(name), UNIQUE(group_key));
		INSERT INTO "group_new" (id, name, group_key, ` + kept + ") SELECT id, name, " + key + ", " + kept + ` FROM "group";
		DROP TABLE "group"; ALTER TABLE "group_new" RENAME TO "group";`)
}

// repairPlatform: the data steps of platform.db that run on every start; an imported backup can
// bring rows of any older shape.
func (d *DB) repairPlatform(c *mconn) error {
	// 20260727-01
	rewriteEndpoints(c, "kimi", func(eps []endpoint) (changed bool) {
		for i, ep := range eps {
			if ep.Protocol == "openai" && ep.CodingPlan && ep.ClientType == "codex_tui" {
				eps[i].ClientType, changed = "claude_code", true
			}
		}
		return
	})
	// 20260727-05
	rewriteEndpoints(c, "glm", func(eps []endpoint) (changed bool) {
		if !slices.ContainsFunc(eps, func(e endpoint) bool { return e.CodingPlan && e.Protocol == "openai" }) {
			return false
		}
		for i, ep := range eps {
			if ep.Protocol == "anthropic" && !ep.CodingPlan {
				eps[i].CodingPlan, changed = true, true
			}
		}
		return
	})
	reextractLastError(c) // 20260727-12
	// 20260727-15 old CPA platforms; 20260727-14 and 20260727-16 are void
	c.try(`DELETE FROM group_platform WHERE platform_id IN (SELECT id FROM platform WHERE platform_type LIKE '"cpa-%')`)
	c.try(`DELETE FROM platform WHERE platform_type LIKE '"cpa-%'`)

	rewriteExtra(c, "peak_hours", stripW2PeakCopies)                                                                // 20260729-01
	rewriteExtra(c, `"time_models"`, func(root obj) bool { return renameKey(root, "time_models", "time_windows") }) // 20260829-01
	rewriteExtra(c, `"peak_hours"`, func(root obj) bool { return renameKey(root, "peak_hours", "peak") })           // 20260829-02
	listifyModels(c)                                                                                                // 20261102-01
	rewriteExtra(c, `"time_windows"`, addSlotSwitches)                                                              // 20261110-13
	rewriteExtra(c, "rate_limits", rateLimitsToRules)                                                               // 20261110-14
	// 20260910-01
	c.try(`DELETE FROM group_platform WHERE platform_id IN (SELECT id FROM platform WHERE platform_type IN ('"cli-proxy"', 'cli-proxy'))`)
	c.try(`DELETE FROM platform WHERE platform_type IN ('"cli-proxy"', 'cli-proxy')`)
	// 20260926-01
	c.try(`UPDATE platform SET quota_source = 'auto'
		WHERE quota_script != '' OR extra LIKE '%"quota_custom_script"%' OR extra LIKE '%"quota_script_id"%'`)
	c.try("UPDATE platform SET quota_source = 'manual' WHERE quota_source = '' AND manual_budgets NOT IN ('', '[]')")
	c.try("UPDATE platform SET manual_budgets = '[]' WHERE quota_source = 'auto' AND manual_budgets NOT IN ('', '[]')")
	if err := dedupeNames(c); err != nil { // 20260928-02
		return err
	}
	c.try(`UPDATE "group" SET routing_mode = 'load_balance' WHERE routing_mode = 'least_latency'`) // 20260928-04
	cleanupDelistedPlatforms(c)
	// 20261207-02
	c.try(`DELETE FROM group_platform WHERE platform_id IN (SELECT id FROM platform WHERE platform_type IN ('claude_code', '"claude_code"'))`)
	c.try(`DELETE FROM platform WHERE platform_type IN ('claude_code', '"claude_code"')`)
	d.encryptColumns(c, "platform", "api_key")
	return nil
}

// cleanupDelistedPlatforms soft-deletes delisted platforms the user never configured (20260826-01).
func cleanupDelistedPlatforms(c *mconn) {
	for _, code := range delistedPlatformCodes {
		for _, r := range c.rows("SELECT id FROM platform WHERE deleted_at = 0 AND TRIM(api_key) = '' AND platform_type IN (?, ?)", code, `"`+code+`"`) {
			if n, err := c.execN("UPDATE platform SET deleted_at = ? WHERE id = ? AND deleted_at = 0", time.Now().UnixMilli(), r[0]); err == nil && n > 0 {
				c.try("DELETE FROM group_platform WHERE platform_id = ?", r[0])
			}
		}
	}
}

type endpoint struct {
	Protocol   string `json:"protocol"`
	BaseURL    string `json:"base_url"`
	ClientType string `json:"client_type"`
	CodingPlan bool   `json:"coding_plan"`
}

// parseEndpoints returns nil for anything that is not a well-formed endpoint list.
func parseEndpoints(s string) []endpoint {
	v, _ := parseJSON(s)
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	eps := make([]endpoint, 0, len(list))
	for _, e := range list {
		m, _ := e.(obj)
		protocol, ok1 := m["protocol"].(string)
		base, ok2 := m["base_url"].(string)
		coding, ok3 := m["coding_plan"].(bool)
		if _, has := m["coding_plan"]; !ok1 || !ok2 || has && !ok3 {
			return nil
		}
		client, _ := m["client_type"].(string)
		if strings.TrimSpace(client) == "" {
			client = "default"
		}
		eps = append(eps, endpoint{protocol, base, client, coding})
	}
	return eps
}

func rewriteEndpoints(c *mconn, platformType string, change func([]endpoint) bool) {
	for _, r := range c.rows("SELECT id, endpoints FROM platform WHERE platform_type = ?", platformType) {
		if eps := parseEndpoints(text(r[1])); change(eps) {
			c.try("UPDATE platform SET endpoints = ? WHERE id = ?", toJSON(eps), r[0])
		}
	}
}

// rewriteExtra applies change to every platform.extra object containing contains, in one transaction.
func rewriteExtra(c *mconn, contains string, change func(obj) bool) {
	err := c.tx(func() error {
		for _, r := range c.rows("SELECT id, extra FROM platform") {
			if !strings.Contains(text(r[1]), contains) {
				continue
			}
			root, ok := parseObject(text(r[1]))
			if !ok || !change(root) {
				continue
			}
			if err := c.exec("UPDATE platform SET extra = ? WHERE id = ?", toJSON(root), r[0]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		slog.Warn("platform.extra migration failed, retrying next start", "key", contains, "error", err)
	}
}

// intIs: the value is an integer literal equal to want (serde_json as_i64).
func intIs(v any, want int64) bool {
	n, ok := v.(json.Number)
	i, err := n.Int64()
	return ok && err == nil && i == want
}

func stripW2PeakCopies(root obj) bool {
	list, ok := root["peak_hours"].([]any)
	if !ok {
		return false
	}
	kept := slices.DeleteFunc(slices.Clone(list), func(w any) bool {
		m, _ := w.(obj)
		n, _ := m["multiplier"].(json.Number)
		mult, err := n.Float64()
		return intIs(m["start_at"], 1790784000) && err == nil && mult == 2 && intIs(m["start_hour"], 0) && intIs(m["end_hour"], 24)
	})
	switch {
	case len(kept) == len(list):
		return false
	case len(kept) == 0:
		delete(root, "peak_hours")
	default:
		root["peak_hours"] = kept
	}
	return true
}

// renameKey moves old to new; an existing new key wins.
func renameKey(root obj, old, new string) bool {
	v, ok := root[old]
	if !ok {
		return false
	}
	delete(root, old)
	if _, has := root[new]; !has {
		root[new] = v
	}
	return true
}

func listifyObj(v any) (changed bool) {
	m, ok := v.(obj)
	if !ok {
		return false
	}
	for _, key := range builtinSlots {
		switch s := m[key].(type) {
		case string:
			if s = strings.TrimSpace(s); s == "" {
				delete(m, key)
			} else {
				m[key] = []any{s}
			}
			changed = true
		case nil:
			if _, has := m[key]; has {
				delete(m, key)
				changed = true
			}
		}
	}
	return changed
}

func timeRules(root obj) []any {
	rules, _ := root["time_windows"].([]any)
	return rules
}

func listifyModels(c *mconn) {
	err := c.tx(func() error {
		for _, r := range c.rows("SELECT id, models, extra FROM platform") {
			models, extra := text(r[1]), text(r[2])
			changed := false
			if v, ok := parseJSON(models); ok && listifyObj(v) {
				models, changed = toJSON(v), true
			}
			if root, ok := parseObject(extra); ok && strings.Contains(extra, `"time_windows"`) {
				dirty := false
				for _, rule := range timeRules(root) {
					m, _ := rule.(obj)
					dirty = listifyObj(m["models"]) || dirty
				}
				if dirty {
					extra, changed = toJSON(root), true
				}
			}
			if changed {
				c.try("UPDATE platform SET models = ?, extra = ? WHERE id = ?", models, extra, r[0])
			}
		}
		return nil
	})
	if err != nil {
		slog.Warn("migration 20261102-01 failed", "error", err)
	}
}

// backfillDedicatedModels gives existing time rules the platform's embedding / rerank models, once.
func backfillDedicatedModels(c *mconn) error {
	return c.runOnce("20261110-11", func() error {
		for _, r := range c.rows("SELECT id, models, extra FROM platform") {
			defaults, ok1 := parseJSON(text(r[1]))
			root, ok2 := parseObject(text(r[2]))
			if !ok1 || !ok2 || !strings.Contains(text(r[2]), `"time_windows"`) {
				continue
			}
			def, _ := defaults.(obj)
			changed := false
			for _, rule := range timeRules(root) {
				m, _ := rule.(obj)
				models, ok := m["models"].(obj)
				if !ok {
					continue
				}
				for _, key := range []string{"embedding", "rerank"} {
					missing := false
					switch v := models[key].(type) {
					case nil:
						missing = true
					case []any:
						missing = len(v) == 0
					case string:
						missing = strings.TrimSpace(v) == ""
					}
					if d, _ := def[key].([]any); missing && len(d) > 0 {
						models[key], changed = d, true
					}
				}
			}
			if changed {
				if err := c.exec("UPDATE platform SET extra = ? WHERE id = ?", toJSON(root), r[0]); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// addSlotSwitches copies the platform-level built-in slot switches into time rules lacking them.
func addSlotSwitches(root obj) (changed bool) {
	switches := []any{}
	for _, key := range []string{"disabled_slots", "soft_disabled_slots"} {
		list, _ := root[key].([]any)
		for _, v := range list {
			if s, ok := v.(string); ok && slices.Contains(builtinSlots, s) && !slices.Contains(switches, v) {
				switches = append(switches, s)
			}
		}
	}
	for _, rule := range timeRules(root) {
		if m, ok := rule.(obj); ok {
			if _, has := m["disabled_slots"]; !has {
				m["disabled_slots"], changed = switches, true
			}
		}
	}
	return changed
}

// positive is the limit value under k, or 0.
func positive(m obj, k string) int64 {
	n, ok := m[k].(json.Number)
	if !ok {
		return 0
	}
	i, err := n.Int64()
	if err != nil {
		f, _ := n.Float64()
		i = int64(f)
	}
	return max(i, 0)
}

// rateLimitsToRules turns rate_limits.windows / .models into rate_limits.rules.
func rateLimitsToRules(root obj) bool {
	rl, ok := root["rate_limits"].(obj)
	if !ok {
		return false
	}
	oldModels, hasModels := rl["models"]
	oldWindows, hasWindows := rl["windows"]
	if !hasModels && !hasWindows {
		return false
	}
	delete(rl, "models")
	delete(rl, "windows")
	base := maps.Clone(rl)
	limits := []string{"concurrency", "rpm", "tpm"}
	rules := []any{}
	windows, _ := oldWindows.([]any)
	for _, w := range windows {
		o, ok := w.(obj)
		if !ok {
			continue
		}
		o = maps.Clone(o)
		_, start := o["start_hour"].(json.Number)
		_, end := o["end_hour"].(json.Number)
		if !start || !end {
			continue
		}
		delete(o, "multiplier")
		list, _ := o["models"].([]any)
		delete(o, "models")
		models := slices.DeleteFunc(slices.Clone(list), func(m any) bool {
			s, ok := m.(string)
			return !ok || strings.TrimSpace(s) == ""
		})
		if len(models) == 0 {
			for _, k := range limits {
				if positive(o, k) == 0 && positive(base, k) > 0 {
					o[k] = positive(base, k)
				}
			}
		} else {
			slog.Warn("migration 20261110-14: window model filter became a model + time rule matched on the upstream name; check the names", "models", models)
			o["models"] = models
		}
		rules = append(rules, o)
	}
	byModel, _ := oldModels.(obj)
	for _, model := range slices.Sorted(maps.Keys(byModel)) {
		lim, _ := byModel[model].(obj)
		o := obj{"models": []any{model}}
		for _, k := range limits {
			if n := positive(lim, k); n > 0 {
				o[k] = n
			}
		}
		if len(o) > 1 {
			rules = append(rules, o)
		}
	}
	existing, _ := rl["rules"].([]any)
	rl["rules"] = append(rules, existing...)
	return true
}

func reextractLastError(c *mconn) {
	for _, r := range c.rows("SELECT id, last_error FROM platform WHERE last_error != ''") {
		prefix, body, ok := strings.Cut(text(r[1]), ": ")
		if !ok {
			continue
		}
		root, _ := parseObject(body)
		inner, _ := root["error"].(obj)
		msg, ok := inner["message"].(string)
		if !ok {
			msg, _ = root["message"].(string)
		}
		if msg = strings.TrimSpace(msg); msg == "" {
			continue
		}
		if v := prefix + ": " + msg; v != text(r[1]) {
			c.try("UPDATE platform SET last_error = ? WHERE id = ?", v, r[0])
		}
	}
}

// dedupeNames keeps the lowest id's name and gives later duplicates a random suffix.
func dedupeNames(c *mconn) error {
	_, names, err := c.query("SELECT name FROM platform WHERE deleted_at = 0 GROUP BY name HAVING COUNT(*) > 1")
	if err != nil {
		return err
	}
	for _, n := range names {
		name := text(n[0])
		_, ids, err := c.query("SELECT id FROM platform WHERE deleted_at = 0 AND name = ? ORDER BY id", name)
		if err != nil {
			return err
		}
		for _, r := range ids[min(1, len(ids)):] {
			taken := func(s string) bool {
				return c.has("SELECT 1 FROM platform WHERE deleted_at = 0 AND name = ? AND id != ?", s, r[0])
			}
			next := name
			for i := 0; i < 8 && taken(next); i++ {
				next = name + "-" + randomHex(4)
			}
			c.try("UPDATE platform SET name = ?, updated_at = ? WHERE id = ?", next, time.Now().UnixMilli(), r[0])
		}
	}
	return nil
}

// readProxyClientLegacy (20261114-01): the old global proxy switch, nil when there is none or
// the migration already ran. ok false = unreadable, retry next start.
func readProxyClientLegacy(c *mconn) (legacy *bool, ok bool) {
	if c.exec("CREATE TABLE IF NOT EXISTS migration_done (id TEXT PRIMARY KEY)") != nil {
		return nil, false
	}
	if c.done("20261114-01") {
		return nil, true
	}
	_, rows, err := c.query(proxyClientSQL)
	if err != nil {
		return nil, false
	}
	if len(rows) == 0 {
		return nil, true
	}
	v, valid := parseJSON(text(rows[0][0]))
	if !valid {
		return nil, false
	}
	m, _ := v.(obj)
	if b, isBool := m["enabled"].(bool); isBool {
		return &b, true
	}
	return nil, true
}

const proxyClientSQL = "SELECT value FROM setting WHERE scope='proxy' AND key='proxy_client' AND deleted_at = 0"

func migrateProxyClientPlatform(c *mconn, legacy *bool) error {
	return c.runOnce("20261114-01", func() error {
		if legacy == nil {
			return nil
		}
		_, rows, err := c.query("SELECT id, extra FROM platform")
		if err != nil {
			return err
		}
		for _, r := range rows {
			root, ok := parseObject(text(r[1]))
			if !ok {
				continue
			}
			if v, has := root["proxy_enabled"]; has && (v == false || *legacy) {
				continue
			}
			root["proxy_enabled"] = *legacy
			if err := c.exec("UPDATE platform SET extra = ? WHERE id = ?", toJSON(root), r[0]); err != nil {
				return err
			}
		}
		return nil
	})
}

func migrateProxyClientMain(c *mconn) error {
	return c.runOnce("20261114-01", func() error {
		_, rows, err := c.query(proxyClientSQL)
		if err != nil || len(rows) == 0 {
			return err
		}
		v, ok := parseJSON(text(rows[0][0]))
		if !ok {
			return errBadProxySetting
		}
		m, _ := v.(obj)
		enabled, isBool := m["enabled"].(bool)
		if !isBool {
			return nil
		}
		host, _ := m["host"].(string)
		if !enabled && strings.TrimSpace(host) == "127.0.0.1" {
			host = ""
		}
		delete(m, "enabled")
		m["others_enabled"], m["host"] = enabled, host
		return c.exec("UPDATE setting SET value = ? WHERE scope='proxy' AND key='proxy_client' AND deleted_at = 0", toJSON(m))
	})
}
