package db

// Schema creation and migrations, mirroring Rust aidog_db/src/schema.rs::init_tables_raw and
// redaction.rs::init. As in Rust every migration runs on every start; only the data-changing
// ones are gated by a migration_done row. Errors Rust swallows (duplicate column) are swallowed.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ErrNeedsFrozenRust: the data was written by a Rust version older than the frozen one.
var ErrNeedsFrozenRust = errors.New("数据来自更早的版本，请先安装 AiDog v0.1.22（或更新的 Rust 版）并启动一次，再升级本版本。下载地址: https://github.com/lazygophers/aidog/releases")

const (
	backupDirName = "backup-before-go"
	goMarker      = "go-first-start"
)

// frozenRecords are the migration_done rows every database started by frozen v0.1.22 holds.
var frozenRecords = map[string][]string{
	"aidog.db":    {"20261114-01"},
	"log.db":      {"20261109-01-purge", "20260727-14-analyze", "20260824-01-done-backfill", "20261207-01-purge-cc", "20261114-01-move"},
	"platform.db": {"20261116-01-clear-group-env-vars", "20261110-11", "20261110-12", "20261114-01"},
}

// Migrate creates and upgrades the schema of the five databases. It refuses data older than
// the frozen Rust version, and backs up before the first Go start touches existing data.
func (d *DB) Migrate() error {
	var conns []*mconn
	defer func() {
		for _, c := range conns {
			c.c.Close()
		}
	}()
	for _, p := range []*sql.DB{d.Main.Write, d.Log.Write, d.Platform.Write, d.ClientUsage.Write, d.Redaction} {
		c, err := p.Conn(context.Background())
		if err != nil {
			return err
		}
		conns = append(conns, &mconn{c})
	}
	main, logc, plat, client, redact := conns[0], conns[1], conns[2], conns[3], conns[4]

	if !main.has("SELECT 1 FROM sqlite_master WHERE name = 'migration_done'") || !main.done(goMarker) {
		if err := d.firstStart(main, logc, plat, client); err != nil {
			return err
		}
	}

	moved, err := d.migrateMain(main, logc)
	if err != nil {
		return fmt.Errorf("aidog.db: %w", err)
	}
	if err := migrateLog(logc, moved.cpaPids, moved.notifications); err != nil {
		return fmt.Errorf("log.db: %w", err)
	}
	if err := d.migratePlatform(plat, moved.tables); err != nil {
		return fmt.Errorf("platform.db: %w", err)
	}
	// 20261114-01 spans two databases: platform rows first, then the main setting.
	if legacy, ok := readProxyClientLegacy(main); ok {
		migrateProxyClientPlatform(plat, legacy)
		migrateProxyClientMain(main)
	}
	// Drop the tables that moved to platform.db only after the copy succeeded.
	for _, t := range []string{"platform", `"group"`, "group_platform", "cli_proxy_provider"} {
		main.try("DROP TABLE IF EXISTS " + t)
	}
	if err := migrateClientUsage(client); err != nil {
		return fmt.Errorf("client_usage.db: %w", err)
	}
	if err := redact.exec(redactionSchema); err != nil {
		return fmt.Errorf("redaction.db: %w", err)
	}
	return nil
}

const redactionSchema = `CREATE TABLE IF NOT EXISTS redaction_mapping (
	id INTEGER PRIMARY KEY AUTOINCREMENT, digest BLOB NOT NULL UNIQUE,
	original TEXT NOT NULL, placeholder TEXT NOT NULL UNIQUE,
	last_used_at INTEGER NOT NULL, expires_at INTEGER NOT NULL);
	CREATE INDEX IF NOT EXISTS redaction_expiry ON redaction_mapping(expires_at);
	CREATE TABLE IF NOT EXISTS redaction_fixed (
	id INTEGER PRIMARY KEY AUTOINCREMENT, request_id TEXT NOT NULL,
	rule_id INTEGER NOT NULL, rule_name TEXT NOT NULL, created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL, UNIQUE(request_id, rule_id));
	CREATE INDEX IF NOT EXISTS redaction_fixed_expiry ON redaction_fixed(expires_at);
	CREATE TABLE IF NOT EXISTS middleware_hit_stat (
	rule_id INTEGER NOT NULL, month TEXT NOT NULL, rule_name TEXT NOT NULL,
	hits INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(rule_id, month));`

// firstStart runs until the first-start marker exists: version check, backup, marker.
func (d *DB) firstStart(main, logc, plat, client *mconn) error {
	const anyTable = "SELECT 1 FROM sqlite_master WHERE type = 'table' AND name NOT IN ('migration_done', 'sqlite_sequence')"
	if main.has(anyTable) || logc.has(anyTable) || plat.has(anyTable) || client.has(anyTable) {
		for _, f := range []struct {
			name string
			c    *mconn
		}{{"aidog.db", main}, {"log.db", logc}, {"platform.db", plat}} {
			for _, id := range frozenRecords[f.name] {
				// A corrupt proxy_client setting is why frozen Rust never records 20261114-01.
				if !f.c.done(id) && !(id == "20261114-01" && corruptProxyClient(main)) {
					return fmt.Errorf("%w（%s 缺少记录 %s）", ErrNeedsFrozenRust, f.name, id)
				}
			}
		}
		dir := filepath.Join(d.dir, backupDirName)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		for _, name := range []string{"aidog.db", "platform.db", "client_usage.db"} {
			if err := backupDB(filepath.Join(d.dir, name), filepath.Join(dir, name), d.key); err != nil {
				return fmt.Errorf("backup %s: %w", name, err)
			}
		}
	}
	if err := main.exec("CREATE TABLE IF NOT EXISTS migration_done (id TEXT PRIMARY KEY)"); err != nil {
		return err
	}
	return main.exec("INSERT OR IGNORE INTO migration_done (id) VALUES (?)", goMarker)
}

func corruptProxyClient(main *mconn) bool {
	rows := main.rows(proxyClientSQL)
	if len(rows) == 0 {
		return false
	}
	_, ok := parseJSON(text(rows[0][0]))
	return !ok
}

// backupDB writes a consistent copy with the same key and cipher parameters; an existing
// backup is kept. (VACUUM INTO does not produce a readable SQLCipher file.)
func backupDB(src, dst string, key []byte) error {
	if _, err := os.Stat(dst); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp := dst + ".tmp"
	if err := removeIfExists(tmp, tmp+"-wal", tmp+"-shm"); err != nil {
		return err
	}
	page, hmacOff, err := probeCipher(src, key)
	if err != nil {
		return err
	}
	conn, err := openWith(src, key, cipherConfig{page, hmacOff})
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := exportDB(conn, tmp, key, cipherConfig{page, hmacOff}); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

// MigrateAutoVacuum mirrors Rust maintenance.rs::migrate_auto_vacuum (run once, after start).
func (d *DB) MigrateAutoVacuum() (bool, error) {
	var v string
	err := d.Main.Read.QueryRow("SELECT value FROM setting WHERE scope = 'db' AND key = 'compact_migrated_v1' AND deleted_at = 0").Scan(&v)
	if err == nil && v == "true" {
		return false, nil
	}
	migrated := false
	for _, h := range []*sql.DB{d.Main.Write, d.Platform.Write, d.Log.Write} {
		var mode int
		if err := h.QueryRow("PRAGMA auto_vacuum").Scan(&mode); err != nil {
			return migrated, err
		}
		if mode == 2 {
			continue
		}
		_, _ = h.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
		if _, err := h.Exec("PRAGMA auto_vacuum = INCREMENTAL; VACUUM;"); err != nil {
			return migrated, err
		}
		_, _ = h.Exec("ANALYZE")
		migrated = true
	}
	_, err = d.Main.Write.Exec(`INSERT INTO setting (scope, key, value, created_at, updated_at) VALUES ('db', 'compact_migrated_v1', 'true', ?1, ?1)
		ON CONFLICT(scope, key) DO UPDATE SET value = 'true', updated_at = ?1, deleted_at = 0`, time.Now().UnixMilli())
	return migrated, err
}

// mconn is one pinned connection, so BEGIN ... COMMIT stay on it.
type mconn struct{ c *sql.Conn }

func (m *mconn) execN(q string, args ...any) (int64, error) {
	r, err := m.c.ExecContext(context.Background(), q, args...)
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

func (m *mconn) exec(q string, args ...any) error {
	_, err := m.execN(q, args...)
	return err
}

// try ignores the error, like Rust's `let _ = conn.execute(..)`.
func (m *mconn) try(q string, args ...any) { _ = m.exec(q, args...) }

func (m *mconn) each(qs ...string) error {
	for _, q := range qs {
		if err := m.exec(q); err != nil {
			return err
		}
	}
	return nil
}

// query returns all rows at once, so the caller can write while iterating.
func (m *mconn) query(q string, args ...any) (cols []string, out [][]any, err error) {
	rows, err := m.c.QueryContext(context.Background(), q, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	if cols, err = rows.Columns(); err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		v := make([]any, len(cols))
		p := make([]any, len(cols))
		for i := range v {
			p[i] = &v[i]
		}
		if err := rows.Scan(p...); err != nil {
			return cols, out, err
		}
		out = append(out, v)
	}
	return cols, out, rows.Err()
}

// rows is query with errors treated as "no rows", like Rust's unwrap_or_default.
func (m *mconn) rows(q string, args ...any) [][]any {
	_, out, _ := m.query(q, args...)
	return out
}

func (m *mconn) has(q string, args ...any) bool { return len(m.rows(q, args...)) > 0 }

func (m *mconn) done(id string) bool { return m.has("SELECT 1 FROM migration_done WHERE id = ?", id) }

func (m *mconn) hasColumn(table, column string) bool {
	return slices.ContainsFunc(m.rows("SELECT name FROM pragma_table_info(?)", strings.Trim(table, `"`)), func(r []any) bool { return text(r[0]) == column })
}

func (m *mconn) tableExists(table string) bool {
	return m.has("SELECT 1 FROM pragma_table_info(?)", strings.Trim(table, `"`))
}

func (m *mconn) ensureColumn(table, column, def string) {
	if m.hasColumn(table, column) {
		return
	}
	if err := m.exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, column, def)); err != nil {
		slog.Warn("migration: add column failed", "table", table, "column", column, "error", err)
	}
}

func (m *mconn) tx(f func() error) error {
	if err := m.exec("BEGIN IMMEDIATE"); err != nil {
		return err
	}
	err := f()
	if err == nil {
		err = m.exec("COMMIT")
	}
	if err != nil {
		m.try("ROLLBACK")
	}
	return err
}

// runOnce writes the marker only after f succeeded; a failure retries on the next start.
func (m *mconn) runOnce(id string, f func() error) {
	if m.exec("CREATE TABLE IF NOT EXISTS migration_done (id TEXT PRIMARY KEY)") != nil || m.done(id) {
		return
	}
	if err := f(); err != nil {
		slog.Warn("one-time migration failed, retrying next start", "id", id, "error", err)
		return
	}
	m.try("INSERT OR IGNORE INTO migration_done (id) VALUES (?)", id)
}

// runOnceTx is runOnce with the check, f and the marker in one transaction.
func (m *mconn) runOnceTx(id string, f func() error) {
	if m.exec("CREATE TABLE IF NOT EXISTS migration_done (id TEXT PRIMARY KEY)") != nil {
		return
	}
	err := m.tx(func() error {
		if m.done(id) {
			return nil
		}
		if err := f(); err != nil {
			return err
		}
		return m.exec("INSERT INTO migration_done (id) VALUES (?)", id)
	})
	if err != nil {
		slog.Warn("one-time migration failed, retrying next start", "id", id, "error", err)
	}
}

func text(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case []byte:
		return string(s)
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}

func integer(v any) int64 {
	n, _ := v.(int64)
	return n
}

// parseJSON keeps numbers as written; ok is false unless s is exactly one JSON value.
func parseJSON(s string) (any, bool) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	return v, true
}

func parseObject(s string) (map[string]any, bool) {
	v, _ := parseJSON(s)
	o, ok := v.(map[string]any)
	return o, ok
}

func toJSON(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		slog.Warn("migration: encode JSON failed", "error", err)
		return "null"
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
