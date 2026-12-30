package db

// client_usage.db.
func migrateClientUsage(c *mconn) error {
	// 20261119-01
	if err := c.exec(`CREATE TABLE IF NOT EXISTS client_call (
		id INTEGER PRIMARY KEY AUTOINCREMENT, client_code TEXT NOT NULL DEFAULT '', session_id TEXT NOT NULL DEFAULT '',
		is_sidechain INTEGER NOT NULL DEFAULT 0, call_time_ms INTEGER NOT NULL DEFAULT 0, model TEXT NOT NULL DEFAULT '',
		input_tokens INTEGER NOT NULL DEFAULT 0, output_tokens INTEGER NOT NULL DEFAULT 0, cache_read_tokens INTEGER NOT NULL DEFAULT 0,
		cache_write_tokens INTEGER NOT NULL DEFAULT 0, reasoning_tokens INTEGER NOT NULL DEFAULT 0, cost REAL,
		source_file_id TEXT NOT NULL DEFAULT '', file_pos INTEGER NOT NULL DEFAULT 0, UNIQUE(source_file_id, file_pos));
	CREATE TABLE IF NOT EXISTS client_file_progress (
		id INTEGER PRIMARY KEY AUTOINCREMENT, client_code TEXT NOT NULL, path TEXT NOT NULL, file_size INTEGER NOT NULL DEFAULT 0,
		mtime_ms INTEGER NOT NULL DEFAULT 0, read_offset INTEGER NOT NULL DEFAULT 0, parse_errors INTEGER NOT NULL DEFAULT 0,
		last_msg_id TEXT NOT NULL DEFAULT '', UNIQUE(client_code, path));
	CREATE TABLE IF NOT EXISTS client_session (
		id INTEGER PRIMARY KEY AUTOINCREMENT, client_code TEXT NOT NULL, session_id TEXT NOT NULL, title TEXT NOT NULL DEFAULT '',
		workdir TEXT NOT NULL DEFAULT '', first_call_ms INTEGER NOT NULL DEFAULT 0, last_call_ms INTEGER NOT NULL DEFAULT 0,
		UNIQUE(client_code, session_id));`); err != nil {
		return err
	}
	// 20261120-01
	c.try("ALTER TABLE client_file_progress ADD COLUMN last_msg_id TEXT NOT NULL DEFAULT ''")
	// 20261229-01: the only session of a file, so the session state does not search client_call.
	if !c.hasColumn("client_file_progress", "session_id") {
		if err := c.tx(func() error {
			return c.each("ALTER TABLE client_file_progress ADD COLUMN session_id TEXT NOT NULL DEFAULT ''",
				`UPDATE client_file_progress SET session_id = COALESCE((SELECT CASE WHEN MIN(session_id) = MAX(session_id) AND MIN(session_id) <> ''
				THEN MIN(session_id) ELSE '*' END FROM client_call WHERE source_file_id = path HAVING COUNT(*) > 0), '')`)
		}); err != nil {
			return err
		}
	}
	return c.each(
		"CREATE INDEX IF NOT EXISTS idx_client_file_session ON client_file_progress(client_code, session_id, mtime_ms)",
		// Holds every column the session list sums, so it never reads the table rows.
		`CREATE INDEX IF NOT EXISTS idx_client_call_usage ON client_call(client_code, session_id, call_time_ms, cost, input_tokens,
			output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens, is_sidechain)`,
		"DROP INDEX IF EXISTS idx_client_call_session",
		// 20261121-01
		`CREATE TABLE IF NOT EXISTS client_session_hidden (client_code TEXT NOT NULL, session_id TEXT NOT NULL,
			hidden_at INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (client_code, session_id))`,
		// 20261122-01
		`CREATE TABLE IF NOT EXISTS client_import_state (client_code TEXT NOT NULL PRIMARY KEY,
			finished_at_ms INTEGER NOT NULL DEFAULT 0, calls_imported INTEGER NOT NULL DEFAULT 0)`,
	)
}
