// Package db opens SQLCipher database files (PRAGMA order mirrors Rust aidog_db/src/sqlcipher.rs::key_pragma_sql).
package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"fmt"
	"io"

	sqlite3 "github.com/mattn/go-sqlite3"
)

type connector struct {
	drv  *sqlite3.SQLiteDriver
	path string
}

func (c connector) Connect(context.Context) (driver.Conn, error) { return c.drv.Open(c.path) }
func (c connector) Driver() driver.Driver                        { return c.drv }

func keyOnly(key []byte) string {
	return fmt.Sprintf("PRAGMA key = \"x'%s'\";", hex.EncodeToString(key))
}

// keyPragmaSQL: PRAGMA key first, then page size, then optional HMAC off (same order as Rust).
func keyPragmaSQL(key []byte, pageSize int, hmacOff bool) (string, error) {
	if len(key) != 32 {
		return "", fmt.Errorf("db key must be 32 bytes, got %d", len(key))
	}
	s := keyOnly(key) + fmt.Sprintf(" PRAGMA cipher_page_size = %d;", pageSize)
	if hmacOff {
		s += " PRAGMA cipher_use_hmac = OFF;"
	}
	return s, nil
}

// Open opens (or creates) an encrypted file database. The key pragmas run in the
// driver ConnectHook, i.e. on every pooled connection before any read.
func Open(path string, key []byte, pageSize int, hmacOff bool) (*sql.DB, error) {
	pragmas, err := keyPragmaSQL(key, pageSize, hmacOff)
	if err != nil {
		return nil, err
	}
	return openSQL(path, pragmas)
}

// openSQL runs pragmas on every new connection; onEmpty runs too while the file has no table.
func openSQL(path, pragmas string, onEmpty ...string) (*sql.DB, error) {
	drv := &sqlite3.SQLiteDriver{ConnectHook: func(c *sqlite3.SQLiteConn) error {
		if _, err := c.Exec(pragmas, nil); err != nil {
			return err
		}
		for _, q := range onEmpty {
			rows, err := c.Query("SELECT 1 FROM sqlite_master WHERE type = 'table' LIMIT 1", nil)
			if err != nil {
				return err
			}
			empty := rows.Next(make([]driver.Value, 1)) == io.EOF
			rows.Close()
			if empty {
				if _, err := c.Exec(q, nil); err != nil {
					return err
				}
			}
		}
		return nil
	}}
	d := sql.OpenDB(connector{drv: drv, path: path})
	// A wrong key only surfaces on the first page read; fail here instead of later.
	var n int
	if err := d.QueryRow("SELECT count(*) FROM sqlite_master").Scan(&n); err != nil {
		d.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return d, nil
}
