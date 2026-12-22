package db

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

// Handle is one database file: a single writer connection and a read-only pool.
type Handle struct{ Write, Read *sql.DB }

// Querier is the part of *sql.DB every handle offers.
type Querier interface {
	Exec(string, ...any) (sql.Result, error)
	QueryRow(string, ...any) *sql.Row
}

// DB is the five database files. Pick the field by table (.claude/rules/db-pool-routing.md):
// platform / group -> Platform; proxy_log -> Log; client_call / client_file_progress /
// client_session -> ClientUsage; redaction tables -> Redaction; everything else -> Main.
type DB struct {
	Main, Platform, Log, ClientUsage Handle
	Redaction                        *sql.DB // one connection for reads and writes, as in Rust
	key                              []byte
}

const (
	readPoolSize    = 8
	connPragmas     = " PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000;"
	writerPragmas   = connPragmas + " PRAGMA synchronous=NORMAL; PRAGMA journal_size_limit=67108864;"
	redactionPragma = " PRAGMA journal_mode=WAL; PRAGMA busy_timeout=5000;"
)

// OpenAll opens (or creates) the five databases in dir. It does not create the schema
// and does not rewrite existing files: plaintext databases and interrupted cipher
// migrations are refused, other cipher parameters are opened as found.
func OpenAll(dir string) (*DB, error) {
	cfgPath, err := cipherConfigPath()
	if err != nil {
		return nil, err
	}
	// The key file and db-cipher.json live here; neither writer creates the directory.
	for _, p := range []string{filepath.Dir(cfgPath), dir} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			return nil, err
		}
	}
	key, err := resolveMasterKey()
	if err != nil {
		return nil, err
	}
	d := &DB{key: key}
	// Order matters: new sidecars may copy the parameters of an existing aidog.db.
	for _, f := range []struct {
		name string
		h    *Handle
	}{{"aidog.db", &d.Main}, {"log.db", &d.Log}, {"platform.db", &d.Platform}, {"client_usage.db", &d.ClientUsage}} {
		if err := openHandle(f.h, filepath.Join(dir, f.name), cfgPath, key); err != nil {
			d.Close()
			return nil, err
		}
	}
	// redaction.db: PRAGMA key only, SQLCipher default parameters, db-cipher.json ignored.
	d.Redaction, err = openSQL(filepath.Join(dir, "redaction.db"), keyOnly(key)+redactionPragma)
	if err != nil {
		d.Close()
		return nil, err
	}
	d.Redaction.SetMaxOpenConns(1)
	return d, nil
}

func openHandle(h *Handle, path, cfgPath string, key []byte) error {
	page, hmacOff, err := cipherParams(path, cfgPath, key)
	if err != nil {
		return err
	}
	keyed, err := keyPragmaSQL(key, page, hmacOff)
	if err != nil {
		return err
	}
	// auto_vacuum can only be chosen before the first table exists.
	if h.Write, err = openSQL(path, keyed+writerPragmas, "PRAGMA auto_vacuum = INCREMENTAL;"); err != nil {
		return err
	}
	h.Write.SetMaxOpenConns(1)
	if h.Read, err = openSQL(path, keyed+connPragmas+readCachePragma()+" PRAGMA query_only=ON;"); err != nil {
		return err
	}
	h.Read.SetMaxOpenConns(readPoolSize)
	h.Read.SetMaxIdleConns(readPoolSize)
	return nil
}

// readCachePragma: AIDOG_SQLITE_READ_CACHE_KB tunes the read connections, default 64 KiB.
func readCachePragma() string {
	kb, err := strconv.ParseInt(os.Getenv("AIDOG_SQLITE_READ_CACHE_KB"), 10, 64)
	if err != nil {
		kb = 64
	}
	return fmt.Sprintf(" PRAGMA cache_size=-%d;", kb)
}

// Close closes every handle; calling it twice is safe.
func (d *DB) Close() error {
	var errs []error
	for _, c := range []*sql.DB{d.Main.Read, d.Main.Write, d.Log.Read, d.Log.Write, d.Platform.Read,
		d.Platform.Write, d.ClientUsage.Read, d.ClientUsage.Write, d.Redaction} {
		if c != nil {
			errs = append(errs, c.Close())
		}
	}
	return errors.Join(errs...)
}
