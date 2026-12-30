package db

// Plaintext import, cipher parameter change and recovery of an interrupted rewrite,
// with the same lock file, journal and backup names as 0.1.22.

import (
	"bytes"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	sqlite3 "github.com/mattn/go-sqlite3"
)

const (
	lockName      = "db-cipher-migration.lock"
	journalSuffix = ".aidog-cipher-migration.json"
	backupInfix   = ".aidog-cipher-backup-"
)

func newDriver() *sqlite3.SQLiteDriver { return &sqlite3.SQLiteDriver{} }

func lockMigration(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, lockName), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, fmt.Errorf("lock DB migration: %w", err)
	}
	return func() { f.Close() }, nil
}

// oneConn opens path on a single connection, so ATTACH and PRAGMAs stay on it.
func oneConn(path, pragmas string) *sql.DB {
	drv := newDriver()
	if pragmas != "" {
		drv.ConnectHook = func(c *sqlite3.SQLiteConn) error {
			_, err := c.Exec(pragmas, nil)
			return err
		}
	}
	d := sql.OpenDB(connector{drv: drv, path: path})
	d.SetMaxOpenConns(1)
	return d
}

func openWith(path string, key []byte, c cipherConfig) (*sql.DB, error) {
	p, err := keyPragmaSQL(key, c.PageSize, c.HmacOff)
	if err != nil {
		return nil, err
	}
	return oneConn(path, p), nil
}

func integrityCheck(d *sql.DB) error {
	var r string
	if err := d.QueryRow("PRAGMA integrity_check").Scan(&r); err != nil {
		return fmt.Errorf("database integrity_check failed: %w", err)
	}
	if r != "ok" {
		return fmt.Errorf("database integrity_check = %s", r)
	}
	return nil
}

// openChecked opens a plaintext or encrypted database whatever its parameters.
func openChecked(path string, key []byte) (*sql.DB, error) {
	var d *sql.DB
	if isPlaintext(path) {
		d = oneConn(path, "")
	} else {
		page, hmacOff, err := probeCipher(path, key)
		if err != nil {
			return nil, err
		}
		if d, err = openWith(path, key, cipherConfig{page, hmacOff}); err != nil {
			return nil, err
		}
	}
	if err := integrityCheck(d); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// readRows runs f over every row.
func readRows(d *sql.DB, q string, f func([]any) error) error {
	rows, err := d.Query(q)
	if err != nil {
		return err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	for rows.Next() {
		v := make([]any, len(cols))
		p := make([]any, len(cols))
		for i := range v {
			p[i] = &v[i]
		}
		if err := rows.Scan(p...); err != nil {
			return err
		}
		if err := f(v); err != nil {
			return err
		}
	}
	return rows.Err()
}

func sameValue(a, b any) bool {
	switch x := a.(type) {
	case []byte:
		y, ok := b.([]byte)
		return ok && bytes.Equal(x, y)
	case float64:
		y, ok := b.(float64)
		return ok && math.Float64bits(x) == math.Float64bits(y)
	}
	return a == b
}

// orderBy picks a column list that walks the table in a stable order, rowid first. SQLite's own
// tables are compared by content: a dropped table leaves gaps in their rowids that a copy closes.
func orderBy(d *sql.DB, table string) (sel, order string, err error) {
	if strings.HasPrefix(table, "sqlite_") {
		cols, err := names(d, columnsSQL, table)
		return "*", strings.Join(cols, ", "), err
	}
	var withoutRowid bool
	if err = d.QueryRow("SELECT wr FROM pragma_table_list WHERE schema = 'main' AND name = ?", table).Scan(&withoutRowid); err != nil {
		return
	}
	if !withoutRowid {
		for _, alias := range []string{"rowid", "_rowid_", "oid"} {
			var n int
			if err = d.QueryRow("SELECT count(*) FROM pragma_table_info(?) WHERE lower(name) = ?", table, alias).Scan(&n); err != nil {
				return
			}
			if n == 0 {
				return alias + ", *", alias, nil
			}
		}
		return "", "", fmt.Errorf("cannot access implicit rowid for table %s", table)
	}
	var pk []string
	err = readRows(d, "SELECT name FROM pragma_table_info('"+strings.ReplaceAll(table, "'", "''")+"') WHERE pk > 0 ORDER BY pk", func(r []any) error {
		pk = append(pk, quoteIdent(text(r[0])))
		return nil
	})
	if err == nil && len(pk) == 0 {
		err = fmt.Errorf("WITHOUT ROWID table %s has no primary key", table)
	}
	return "*", strings.Join(pk, ", "), err
}

// verifyCopy compares schema and every row of two open databases.
func verifyCopy(a, b *sql.DB) error {
	var tables []string
	schema := func(d *sql.DB, collect bool) (out []string, err error) {
		err = readRows(d, "SELECT type, name, tbl_name, sql FROM sqlite_master ORDER BY type, name", func(r []any) error {
			if collect && text(r[0]) == "table" {
				tables = append(tables, text(r[1]))
			}
			out = append(out, fmt.Sprintf("%q %q %q %q", text(r[0]), text(r[1]), text(r[2]), text(r[3])))
			return nil
		})
		return
	}
	sa, err := schema(a, true)
	if err != nil {
		return err
	}
	sb, err := schema(b, false)
	if err != nil {
		return err
	}
	if !slices.Equal(sa, sb) {
		return errors.New("migration schema differs from source database")
	}
	for _, t := range tables {
		sel, order, err := orderBy(a, t)
		if err != nil {
			return err
		}
		if err := sameRows(a, b, "SELECT "+sel+" FROM "+quoteIdent(t)+" ORDER BY "+order, t); err != nil {
			return err
		}
	}
	return nil
}

// sameRows runs q on both databases and compares the results row by row.
func sameRows(a, b *sql.DB, q, table string) error {
	other, err := b.Query(q)
	if err != nil {
		return err
	}
	cols, err := other.Columns()
	if err == nil {
		err = readRows(a, q, func(x []any) error {
			y := make([]any, len(cols))
			p := make([]any, len(cols))
			for i := range y {
				p[i] = &y[i]
			}
			if !other.Next() {
				return fmt.Errorf("migration row count differs in table %s", table)
			}
			if err := other.Scan(p...); err != nil {
				return err
			}
			if !slices.EqualFunc(x, y, sameValue) {
				return fmt.Errorf("migration data differs in table %s", table)
			}
			return nil
		})
	}
	if err == nil && other.Next() {
		err = fmt.Errorf("migration row count differs in table %s", table)
	}
	return errors.Join(err, other.Err(), other.Close())
}

func verifySame(a, b string, key []byte) error {
	x, err := openChecked(a, key)
	if err != nil {
		return err
	}
	defer x.Close()
	y, err := openChecked(b, key)
	if err != nil {
		return err
	}
	defer y.Close()
	return verifyCopy(x, y)
}

func removeIfExists(paths ...string) error {
	for _, p := range paths {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

func removeSidecars(path string) error {
	if err := removeIfExists(path+"-wal", path+"-shm"); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

func copyFile(src, dst string, flags int) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|flags, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Sync(), out.Close(), syncDir(filepath.Dir(dst)))
}

type journal struct {
	BackupFile *string `json:"backup_file"`
	Verified   *bool   `json:"verified"`
}

func writeJournal(path, backup string, verified bool) error {
	name := filepath.Base(backup)
	b, err := json.Marshal(journal{&name, &verified})
	if err != nil {
		return err
	}
	tmp := path + journalSuffix + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp, path+journalSuffix); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

func removeJournal(path string) error {
	removed := false
	for _, p := range []string{path + journalSuffix, strings.TrimSuffix(path+journalSuffix, ".json") + ".json.tmp"} {
		err := os.Remove(p)
		if err == nil {
			removed = true
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if removed {
		return syncDir(filepath.Dir(path))
	}
	return nil
}

// backupsOf lists this database's rewrite backups.
func backupsOf(path string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Dir(path))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if ts, ok := strings.CutPrefix(e.Name(), filepath.Base(path)+backupInfix); ok {
			if _, err := strconv.ParseUint(ts, 10, 64); err == nil {
				out = append(out, filepath.Join(filepath.Dir(path), e.Name()))
			}
		}
	}
	return out, nil
}

func restoreBackup(path, backup string, key []byte) error {
	d, err := openChecked(backup, key)
	if err != nil {
		return err
	}
	d.Close()
	if err := removeSidecars(path); err != nil {
		return err
	}
	if err := copyFile(backup, path, os.O_TRUNC); err != nil {
		return err
	}
	if err := removeSidecars(path); err != nil {
		return err
	}
	return verifySame(backup, path, key)
}

func removeBackups(path string, backups ...string) error {
	if err := removeIfExists(backups...); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

// recoverDatabase finishes or undoes a rewrite that was interrupted.
func recoverDatabase(path string, key []byte) error {
	b, err := os.ReadFile(path + journalSuffix)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read migration journal: %w", err)
	}
	backups, listErr := backupsOf(path)
	if listErr != nil {
		return listErr
	}
	if err == nil {
		var j journal
		if err := json.Unmarshal(b, &j); err != nil || j.BackupFile == nil || j.Verified == nil {
			return fmt.Errorf("invalid migration journal %s%s: %v", path, journalSuffix, err)
		}
		backup := filepath.Join(filepath.Dir(path), *j.BackupFile)
		if !slices.Contains(backups, backup) {
			// Any journal whose backup is not on disk is rejected.
			return fmt.Errorf("migration journal %s%s names an invalid backup; preserving database", path, journalSuffix)
		}
		d, err := openChecked(backup, key)
		if err != nil {
			return fmt.Errorf("migration journal backup %s is not valid; preserving active database: %w", backup, err)
		}
		d.Close()
		if verifySame(backup, path, key) != nil {
			if err := restoreBackup(path, backup, key); err != nil {
				return err
			}
		}
		if err := removeBackups(path, backup); err != nil {
			return err
		}
		return removeJournal(path)
	}
	if len(backups) == 0 {
		return removeJournal(path)
	}
	d, err := openChecked(path, key)
	if err != nil {
		return fmt.Errorf("database %s is unreadable and orphaned migration backups have no journal; preserving both for manual recovery: %w", path, err)
	}
	d.Close()
	for _, backup := range backups {
		if err := verifySame(backup, path, key); err != nil {
			return fmt.Errorf("database %s differs from orphaned backup %s; preserving both files: %w", path, backup, err)
		}
	}
	if err := removeBackups(path, backups...); err != nil {
		return err
	}
	return removeJournal(path)
}

// exportDB copies the database open on conn into dst with the parameters to.
func exportDB(conn *sql.DB, dst string, key []byte, to cipherConfig) error {
	target := fmt.Sprintf("PRAGMA cipher_mig.cipher_page_size = %d;", to.PageSize)
	if to.HmacOff {
		target += " PRAGMA cipher_mig.cipher_use_hmac = OFF;"
	}
	// sqlcipher_export leaves out user_version, which marks the schema (see schema.go).
	var version int
	if err := conn.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	_, err := conn.Exec(fmt.Sprintf("ATTACH DATABASE '%s' AS cipher_mig KEY \"x'%s'\"; %s SELECT sqlcipher_export('cipher_mig'); PRAGMA cipher_mig.user_version = %d; DETACH DATABASE cipher_mig;",
		strings.ReplaceAll(dst, "'", "''"), hex.EncodeToString(key), target, version))
	return err
}

// rewrite re-exports path (opened through conn, parameters from) with the parameters to.
// The original is backed up and journaled until the replacement is verified.
func rewrite(conn *sql.DB, path, dst string, key []byte, from *cipherConfig, to cipherConfig) error {
	dir := filepath.Dir(path)
	if err := syncDir(dir); err != nil {
		return err
	}
	if err := removeIfExists(dst, dst+"-wal", dst+"-shm"); err != nil {
		return err
	}
	var mode string
	var busy, logged, done int64
	if _, err := conn.Exec("PRAGMA busy_timeout=5000"); err != nil {
		return err
	}
	if err := conn.QueryRow("PRAGMA locking_mode=EXCLUSIVE").Scan(&mode); err != nil || mode != "exclusive" {
		return fmt.Errorf("could not lock database exclusively: %s %v", mode, err)
	}
	if err := conn.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logged, &done); err != nil {
		return err
	}
	if busy != 0 || logged >= 0 && done != logged {
		return fmt.Errorf("incomplete WAL checkpoint: busy=%d, log=%d, checkpointed=%d", busy, logged, done)
	}
	backup := path + backupInfix + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := copyFile(path, backup, os.O_EXCL); err != nil {
		return fmt.Errorf("backup failed: %w", err)
	}
	backupConn := oneConn(backup, "") // plaintext source
	if from != nil {
		var err error
		if backupConn, err = openWith(backup, key, *from); err != nil {
			return err
		}
	}
	defer backupConn.Close()
	if err := integrityCheck(backupConn); err != nil {
		return err
	}
	if err := verifyCopy(conn, backupConn); err != nil {
		return err
	}
	if err := writeJournal(path, backup, false); err != nil {
		return err
	}
	if err := exportDB(conn, dst, key, to); err != nil {
		return errors.Join(fmt.Errorf("sqlcipher_export failed (backup kept: %s): %w", backup, err), removeIfExists(dst, dst+"-wal", dst+"-shm"))
	}
	f, err := os.OpenFile(dst, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err := errors.Join(f.Sync(), f.Close(), syncDir(dir)); err != nil {
		return err
	}
	copied, err := openWith(dst, key, to)
	if err != nil {
		return err
	}
	err = errors.Join(integrityCheck(copied), verifyCopy(conn, copied))
	copied.Close()
	if err != nil {
		return errors.Join(err, removeIfExists(dst, dst+"-wal", dst+"-shm"))
	}
	if runtime.GOOS == "windows" {
		conn.Close() // Windows neither removes nor replaces an open file; elsewhere the lock is held across the swap
	}
	if err := removeSidecars(path); err != nil {
		return err
	}
	if err := os.Rename(dst, path); err != nil {
		return fmt.Errorf("replace failed (backup kept: %s): %w", backup, err)
	}
	if err := syncDir(dir); err != nil {
		return err
	}
	conn.Close()
	active, err := openWith(path, key, to)
	if err != nil {
		return err
	}
	err = errors.Join(integrityCheck(active), verifyCopy(backupConn, active))
	active.Close()
	backupConn.Close() // drops its -wal / -shm before the backup is removed
	if err != nil {
		return fmt.Errorf("replacement verification failed: %w; restore result: %v", err, restoreBackup(path, backup, key))
	}
	if err := writeJournal(path, backup, true); err != nil {
		return err
	}
	if err := os.Remove(backup); err != nil {
		return err
	}
	if err := syncDir(dir); err != nil {
		return err
	}
	return removeJournal(path)
}
