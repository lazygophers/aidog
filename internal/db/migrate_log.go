package db

import "strings"

// log.db.

func migrateLog(c *mconn, cpaPids []int64, notifications [][]any) error {
	// 20260727-01 proxy_log, 20260727-02 model indexes
	if err := c.exec(`CREATE TABLE IF NOT EXISTS proxy_log (
		id TEXT PRIMARY KEY, group_name TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '', actual_model TEXT NOT NULL DEFAULT '',
		source_protocol TEXT NOT NULL DEFAULT '', target_protocol TEXT NOT NULL DEFAULT '', platform_id INTEGER NOT NULL DEFAULT 0,
		request_headers TEXT NOT NULL DEFAULT '{}', request_body TEXT NOT NULL DEFAULT '',
		upstream_request_headers TEXT NOT NULL DEFAULT '', upstream_request_body TEXT NOT NULL DEFAULT '',
		response_body TEXT NOT NULL DEFAULT '', request_url TEXT NOT NULL DEFAULT '', upstream_request_url TEXT NOT NULL DEFAULT '',
		upstream_response_headers TEXT NOT NULL DEFAULT '', upstream_status_code INTEGER NOT NULL DEFAULT 0,
		user_response_headers TEXT NOT NULL DEFAULT '', user_response_body TEXT NOT NULL DEFAULT '',
		status_code INTEGER NOT NULL DEFAULT 0, duration_ms INTEGER NOT NULL DEFAULT 0, input_tokens INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0, cache_tokens INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL DEFAULT 0, deleted_at INTEGER NOT NULL DEFAULT 0);
	CREATE INDEX IF NOT EXISTS idx_proxy_log_model ON proxy_log(model) WHERE deleted_at = 0;
	CREATE INDEX IF NOT EXISTS idx_proxy_log_actual_model ON proxy_log(actual_model) WHERE deleted_at = 0;`); err != nil {
		return err
	}
	// 20260727-03 .. 20260727-06
	for _, col := range []string{
		"est_cost REAL NOT NULL DEFAULT 0",
		"is_stream INTEGER NOT NULL DEFAULT 0",
		"attempts TEXT NOT NULL DEFAULT '[]'",
		"retry_count INTEGER NOT NULL DEFAULT 0",
		"blocked_by TEXT NOT NULL DEFAULT ''",
		"blocked_reason TEXT NOT NULL DEFAULT ''",
	} {
		c.try("ALTER TABLE proxy_log ADD COLUMN " + col)
	}
	// 20260727-07
	c.try(`CREATE INDEX IF NOT EXISTS idx_proxy_log_stats ON proxy_log(created_at, est_cost, input_tokens, output_tokens, cache_tokens, status_code) WHERE deleted_at = 0`)
	if err := c.each(
		// 20261026-01
		`CREATE TABLE IF NOT EXISTS notification_delivery (
			id INTEGER PRIMARY KEY AUTOINCREMENT, action_key TEXT NOT NULL, channel TEXT NOT NULL, status TEXT NOT NULL,
			error TEXT NOT NULL DEFAULT '', duration_ms INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL);
		CREATE INDEX IF NOT EXISTS idx_notif_delivery_action ON notification_delivery(action_key, created_at DESC);`,
		// 20260727-08
		`CREATE TABLE IF NOT EXISTS notification (
			id INTEGER PRIMARY KEY AUTOINCREMENT, notif_type TEXT NOT NULL, title TEXT NOT NULL DEFAULT '',
			body TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL)`,
	); err != nil {
		return err
	}
	// 20260727-09
	c.try("DROP INDEX IF EXISTS idx_notif_read")
	c.try("ALTER TABLE notification DROP COLUMN read")
	// 20261026-02
	for _, col := range []string{"source TEXT NOT NULL DEFAULT 'hook'", "severity TEXT NOT NULL DEFAULT 'info'",
		"vars_json TEXT NOT NULL DEFAULT '{}'", "action_key TEXT NOT NULL DEFAULT ''",
		"read_at INTEGER", // 20261122-02
	} {
		c.try("ALTER TABLE notification ADD COLUMN " + col)
	}
	if err := c.each(
		// 20261105-01
		`CREATE TABLE IF NOT EXISTS api_call_log (
			id INTEGER PRIMARY KEY AUTOINCREMENT, created_at INTEGER NOT NULL DEFAULT 0, command TEXT NOT NULL DEFAULT '',
			status_code INTEGER NOT NULL DEFAULT 0, success INTEGER NOT NULL DEFAULT 0, duration_ms INTEGER NOT NULL DEFAULT 0,
			user_agent TEXT NOT NULL DEFAULT '', source TEXT NOT NULL DEFAULT 'third_party');
		CREATE INDEX IF NOT EXISTS idx_api_call_log_created ON api_call_log(created_at);`,
		// 20261110-10
		`CREATE TABLE IF NOT EXISTS tool_log (
			id INTEGER PRIMARY KEY AUTOINCREMENT, created_at INTEGER NOT NULL DEFAULT 0, tool TEXT NOT NULL DEFAULT '',
			trigger TEXT NOT NULL DEFAULT '', group_name TEXT NOT NULL DEFAULT '', platform TEXT NOT NULL DEFAULT '',
			query TEXT NOT NULL DEFAULT '', result_count INTEGER NOT NULL DEFAULT 0, engines TEXT NOT NULL DEFAULT '[]',
			duration_ms INTEGER NOT NULL DEFAULT 0, success INTEGER NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '',
			result TEXT NOT NULL DEFAULT '');
		CREATE INDEX IF NOT EXISTS idx_tool_log_created ON tool_log(created_at);`,
	); err != nil {
		return err
	}

	// 20260727-10
	if !c.hasColumn("proxy_log", "group_key") {
		c.try("ALTER TABLE proxy_log RENAME COLUMN group_name TO group_key")
	}
	// 20260727-12 (20260727-11 indexes are no longer created)
	c.try(`CREATE INDEX IF NOT EXISTS idx_proxy_log_group_key_stats ON proxy_log(group_key, est_cost, input_tokens, output_tokens, cache_tokens, status_code) WHERE deleted_at = 0`)
	// 20260727-13
	c.try("ALTER TABLE proxy_log DROP COLUMN is_final")
	// 20260727-14
	c.try("DROP INDEX IF EXISTS idx_proxy_log_group")
	c.try("DROP INDEX IF EXISTS idx_proxy_log_platform")
	c.try("CREATE INDEX IF NOT EXISTS idx_proxy_log_status_created ON proxy_log(status_code, created_at) WHERE deleted_at = 0")
	c.try("CREATE INDEX IF NOT EXISTS idx_proxy_log_platform_created ON proxy_log(platform_id, created_at) WHERE deleted_at = 0")
	c.try("CREATE INDEX IF NOT EXISTS idx_proxy_log_group_created ON proxy_log(group_key, created_at) WHERE deleted_at = 0")
	c.try("DROP INDEX IF EXISTS idx_proxy_log_status")
	c.try("DROP INDEX IF EXISTS idx_proxy_log_platform_id")
	c.try("DROP INDEX IF EXISTS idx_proxy_log_group_key")
	if err := c.runOnce("20260727-14-analyze", func() error { return c.exec("ANALYZE proxy_log") }); err != nil {
		return err
	}
	// 20260727-15
	c.try("DROP INDEX IF EXISTS idx_stats_agg_model")
	c.try("DROP INDEX IF EXISTS idx_stats_agg_group")
	c.try("DROP INDEX IF EXISTS idx_proxy_log_created")
	// 20260727-16 CPA data; 20260727-17 is void (column added, later removed by 20260910-02)
	for _, pid := range cpaPids {
		c.try("DELETE FROM proxy_log WHERE platform_id = ?", pid)
		c.try("DELETE FROM stats_agg_hourly WHERE platform_id = ?", pid)
	}
	// 20260824-01
	c.ensureColumn("proxy_log", "done", "INTEGER NOT NULL DEFAULT 0")
	if err := c.runOnce("20260824-01-done-backfill", func() error {
		return c.each("UPDATE proxy_log SET done = 1 WHERE status_code != 0 AND response_body != '[stream]' AND done = 0",
			"UPDATE proxy_log SET done = 1, response_body = '' WHERE response_body = '[stream]'")
	}); err != nil {
		return err
	}
	// 20260827-01
	c.ensureColumn("proxy_log", "field_trace", "TEXT NOT NULL DEFAULT ''")
	// 20260727-19
	c.try("CREATE INDEX IF NOT EXISTS idx_notification_created ON notification(created_at)")
	// 20260727-20 rows moved out of aidog.db
	for _, r := range notifications {
		c.try("INSERT INTO notification (notif_type, title, body, created_at) VALUES (?, ?, ?, ?)", r...)
	}
	// 20260910-02
	c.try("ALTER TABLE proxy_log DROP COLUMN cli_proxy_provider_id")
	const num, str = "INTEGER NOT NULL DEFAULT 0", "TEXT NOT NULL DEFAULT ''"
	c.ensureColumn("proxy_log", "cache_write_tokens", num)    // 20260928-03
	c.ensureColumn("proxy_log", "cache_write_1h_tokens", num) // 20261028-01
	// 20261001-01
	c.try("CREATE INDEX IF NOT EXISTS idx_proxy_log_source_protocol_created ON proxy_log(source_protocol, created_at) WHERE deleted_at = 0")
	c.try("CREATE INDEX IF NOT EXISTS idx_proxy_log_platform_protocol_created ON proxy_log(platform_id, source_protocol, created_at) WHERE deleted_at = 0")
	c.try("CREATE INDEX IF NOT EXISTS idx_proxy_log_blocked_reason_created ON proxy_log(blocked_reason, created_at)")
	c.ensureColumn("proxy_log", "body_omitted", num) // 20261001-02
	c.ensureColumn("proxy_log", "routing", str)      // 20261024-01
	c.ensureColumn("proxy_log", "client", str)       // 20261030-01
	c.ensureColumn("proxy_log", "user_agent", str)   // 20261030-03
	c.ensureColumn("proxy_log", "session_key", str)  // 20261107-01
	c.try("CREATE INDEX IF NOT EXISTS idx_proxy_log_session_created ON proxy_log(session_key, created_at) WHERE deleted_at = 0")
	// 20261109-01
	if err := c.runOnce("20261109-01-purge", func() error {
		return c.exec("DELETE FROM proxy_log WHERE source_protocol = 'http-connect' AND platform_id = 0")
	}); err != nil {
		return err
	}
	// 20261207-01
	if err := c.runOnce("20261207-01-purge-cc", func() error {
		return c.exec("DELETE FROM proxy_log WHERE source_protocol IN ('claude_code', 'http-connect') OR target_protocol = 'claude_code'")
	}); err != nil {
		return err
	}
	c.ensureColumn("proxy_log", "up_bytes", num) // 20261109-02
	c.ensureColumn("proxy_log", "down_bytes", num)
	c.ensureColumn("proxy_log", "request_class", str) // 20261110-01
	c.ensureColumn("proxy_log", "agent_type", str)
	// 20261110-03
	for _, col := range []string{"prompt_id", "session_id", "agent_id", "parent_agent_id", "compaction", "context_compacted", "prev_tool_durations"} {
		c.ensureColumn("proxy_log", col, str)
	}
	c.ensureColumn("proxy_log", "fee_state", str) // 20261124-01
	c.try("CREATE INDEX IF NOT EXISTS idx_proxy_log_prompt_id ON proxy_log(prompt_id) WHERE deleted_at = 0")
	c.try("CREATE INDEX IF NOT EXISTS idx_proxy_log_session_id ON proxy_log(session_id) WHERE deleted_at = 0")
	return migrateRequestLog(c)
}

// migrateRequestLog: 20261114-01 (log.db part), request records move out of proxy_log.
func migrateRequestLog(c *mconn) error {
	if err := c.exec(`CREATE TABLE IF NOT EXISTS request_log (
		id TEXT PRIMARY KEY, kind TEXT NOT NULL DEFAULT '', group_key TEXT NOT NULL DEFAULT '', platform_id INTEGER NOT NULL DEFAULT 0,
		target_protocol TEXT NOT NULL DEFAULT '', status_code INTEGER NOT NULL DEFAULT 0, upstream_status_code INTEGER NOT NULL DEFAULT 0,
		duration_ms INTEGER NOT NULL DEFAULT 0, user_agent TEXT NOT NULL DEFAULT '', request_url TEXT NOT NULL DEFAULT '',
		request_headers TEXT NOT NULL DEFAULT '', request_body TEXT NOT NULL DEFAULT '', user_response_headers TEXT NOT NULL DEFAULT '',
		user_response_body TEXT NOT NULL DEFAULT '', upstream_request_url TEXT NOT NULL DEFAULT '',
		upstream_request_headers TEXT NOT NULL DEFAULT '', upstream_request_body TEXT NOT NULL DEFAULT '',
		upstream_response_headers TEXT NOT NULL DEFAULT '', response_body TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL DEFAULT 0);
	CREATE INDEX IF NOT EXISTS idx_request_log_created ON request_log(created_at);
	CREATE INDEX IF NOT EXISTS idx_request_log_platform_kind ON request_log(platform_id, kind, created_at);`); err != nil {
		return err
	}
	const cols = "group_key, platform_id, target_protocol, status_code, upstream_status_code, duration_ms, user_agent, request_url, " +
		"request_headers, request_body, user_response_headers, user_response_body, upstream_request_url, upstream_request_headers, " +
		"upstream_request_body, upstream_response_headers, response_body"
	for _, col := range strings.Split("id, source_protocol, created_at, "+cols, ", ") {
		if !c.hasColumn("proxy_log", col) {
			return nil
		}
	}
	const id, where = "20261114-01-move", "source_protocol IN ('test', 'quota', 'fetch-models')"
	if err := c.exec("CREATE TABLE IF NOT EXISTS migration_done (id TEXT PRIMARY KEY)"); err != nil {
		return err
	}
	if c.done(id) {
		return nil
	}
	return c.tx(func() error {
		return c.each(
			"INSERT OR IGNORE INTO request_log (id, kind, "+cols+", created_at) SELECT id, source_protocol, "+cols+", created_at FROM proxy_log WHERE "+where,
			"DELETE FROM proxy_log WHERE "+where,
			"INSERT OR IGNORE INTO migration_done (id) VALUES ('"+id+"')",
		)
	})
}
