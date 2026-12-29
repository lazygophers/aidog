package db

// Moving files written before the ent schemas into files created from them. All five new files
// are built and compared with the old ones, row by row, before the first one is replaced. The
// old files are kept in rebuildBackupPrefix<time>/ and never removed by the program.
//
// An interrupted build starts over; an interrupted replacement is finished by finishSwap,
// because the journal is only written once every new file has been verified.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	rebuildSuffix       = ".ent-new"
	rebuildJournal      = "ent-rebuild.json"
	rebuildBackupPrefix = "backup-before-ent-"
)

type swapJournal struct {
	Backup string   `json:"backup"`
	Files  []string `json:"files"`
}

// droppedColumns are left behind on purpose: the legacy migrations add platform.auto_group again
// after they removed it.
var droppedColumns = map[string][]string{"platform": {"auto_group"}}

// rebuild needs the legacy files at their last shape. It closes and reopens d.
func (d *DB) rebuild() error {
	if err := d.replaceFiles(); err != nil {
		return err
	}
	return d.open() // takes the lock itself
}

func (d *DB) replaceFiles() error {
	unlock, err := lockMigration(filepath.Dir(d.cfg))
	if err != nil {
		return err
	}
	defer unlock()
	started := time.Now()
	for i, c := range d.writers() {
		f := schemaFiles[i]
		var busy, logged, done int
		if err := c.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logged, &done); err != nil {
			return err
		}
		if err := d.buildFile(f, c); err != nil {
			return errors.Join(fmt.Errorf("%s 换成新结构失败，原文件没有改动: %w", f.name, err), removeBuilds(d.dir))
		}
	}
	if err := d.Close(); err != nil {
		return err
	}
	j := swapJournal{Backup: rebuildBackupPrefix + started.Format("20060102-150405")}
	for _, f := range schemaFiles {
		j.Files = append(j.Files, f.name)
	}
	if err := writeSwapJournal(d.dir, j); err != nil {
		return err
	}
	if err := finishSwap(d.dir); err != nil {
		return err
	}
	slog.Info("databases rebuilt from the ent schemas", "backup", filepath.Join(d.dir, j.Backup), "took", time.Since(started))
	return nil
}

// buildFile writes the verified copy of one file next to it.
func (d *DB) buildFile(f schemaFile, old *sql.DB) error {
	src := filepath.Join(d.dir, f.name)
	dst := src + rebuildSuffix
	if err := removeIfExists(dst, dst+"-wal", dst+"-shm", dst+"-journal"); err != nil {
		return err
	}
	page, hmacOff, err := probeCipher(src, d.key)
	if err != nil {
		return err
	}
	keyed, err := keyPragmaSQL(d.key, page, hmacOff)
	if err != nil {
		return err
	}
	vacuum := "PRAGMA auto_vacuum = INCREMENTAL;"
	if f.name == "redaction.db" { // never had it; openSQL opens this file without it too
		vacuum = ""
	}
	c := oneConn(dst, keyed+vacuum+" PRAGMA foreign_keys=ON; PRAGMA synchronous=FULL;")
	defer c.Close()
	if err := f.createSchema(c); err != nil {
		return err
	}
	if err := copyTables(f, old, c); err != nil {
		return err
	}
	if err := analyzeLike(old, c); err != nil {
		return err
	}
	if err := integrityCheck(c); err != nil {
		return err
	}
	for _, t := range f.tables {
		if err := sameTable(old, c, t.Name); err != nil {
			return err
		}
	}
	if _, err := c.Exec(fmt.Sprintf("PRAGMA user_version = %d", schemaVersion)); err != nil {
		return err
	}
	return c.Close()
}

func names(d *sql.DB, q string, args ...any) (out []string, err error) {
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

const columnsSQL = "SELECT name FROM pragma_table_info(?) ORDER BY cid"

// copyTables fills the empty tables of c.
func copyTables(f schemaFile, old, c *sql.DB) error {
	tables, err := names(old, "SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'")
	if err != nil {
		return err
	}
	for _, t := range tables {
		if !slices.ContainsFunc(f.tables, func(d *entTable) bool { return d.Name == t }) {
			slog.Warn("rebuild: unknown table stays in the backup only", "file", f.name, "table", t)
		}
	}
	inserts := map[string][2]string{}
	for _, t := range f.tables {
		if !slices.Contains(tables, t.Name) {
			if t.Name == "migration_done" {
				continue // written on demand by the legacy migrations
			}
			return fmt.Errorf("table %s is missing", t.Name)
		}
		have, err := names(old, columnsSQL, t.Name)
		if err != nil {
			return err
		}
		cols, err := names(c, columnsSQL, t.Name)
		if err != nil {
			return err
		}
		for _, col := range have {
			if !slices.Contains(cols, col) && !slices.Contains(droppedColumns[t.Name], col) {
				slog.Warn("rebuild: unknown column stays in the backup only", "file", f.name, "table", t.Name, "column", col)
			}
		}
		// Only the id that replaces a multi-column key may be new.
		cols = slices.DeleteFunc(cols, func(col string) bool { return col == "id" && !slices.Contains(have, col) })
		for i, col := range cols {
			if !slices.Contains(have, col) {
				return fmt.Errorf("column %s.%s is missing", t.Name, col)
			}
			cols[i] = quoteIdent(col)
		}
		list, name := strings.Join(cols, ", "), quoteIdent(t.Name)
		inserts[t.Name] = [2]string{"SELECT " + list + " FROM " + name + " ORDER BY rowid",
			"INSERT INTO " + name + " (" + list + ") VALUES (?" + strings.Repeat(",?", len(cols)-1) + ")"}
	}
	tx, err := c.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, t := range f.tables {
		q, ok := inserts[t.Name]
		if !ok {
			continue
		}
		stmt, err := tx.Prepare(q[1])
		if err != nil {
			return err
		}
		err = readRows(old, q[0], func(r []any) error {
			_, err := stmt.Exec(r...)
			return err
		})
		if err = errors.Join(err, stmt.Close()); err != nil {
			return fmt.Errorf("copy %s: %w", t.Name, err)
		}
	}
	// Ids are never handed out twice, so the counters come along.
	err = readRows(old, "SELECT name, seq FROM sqlite_sequence", func(r []any) error {
		if _, ok := inserts[text(r[0])]; !ok {
			return nil
		}
		if _, err := tx.Exec("DELETE FROM sqlite_sequence WHERE name = ?", r[0]); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO sqlite_sequence (name, seq) VALUES (?, ?)", r...)
		return err
	})
	if err != nil {
		return fmt.Errorf("copy sqlite_sequence: %w", err)
	}
	return tx.Commit()
}

// analyzeLike measures the tables the old file had statistics of; without them SQLite picks other
// indexes than before.
func analyzeLike(old, c *sql.DB) error {
	measured, err := names(old, "SELECT name FROM sqlite_master WHERE name = 'sqlite_stat1'")
	if err != nil || len(measured) == 0 {
		return err
	}
	tables, err := names(old, "SELECT DISTINCT tbl FROM sqlite_stat1 WHERE tbl IN (SELECT name FROM sqlite_master)")
	if err != nil {
		return err
	}
	built, err := names(c, "SELECT name FROM sqlite_master WHERE type = 'table'")
	if err != nil {
		return err
	}
	for _, t := range tables {
		if !slices.Contains(built, t) {
			continue // copyTables left it in the backup
		}
		if _, err := c.Exec("ANALYZE " + quoteIdent(t)); err != nil {
			return fmt.Errorf("analyze %s: %w", t, err)
		}
	}
	return nil
}

// sameTable compares every row of a table, value types included.
func sameTable(old, built *sql.DB, table string) error {
	have, err := names(old, columnsSQL, table)
	if err != nil || len(have) == 0 {
		return err
	}
	cols, err := names(built, columnsSQL, table)
	if err != nil {
		return err
	}
	cols = slices.DeleteFunc(cols, func(c string) bool { return !slices.Contains(have, c) })
	for i, c := range cols {
		cols[i] = quoteIdent(c)
	}
	// Rows were copied in rowid order; without an integer key both sides number them alike.
	q := "SELECT " + strings.Join(cols, ", ") + " FROM " + quoteIdent(table) + " ORDER BY rowid"
	return sameRows(old, built, q, table)
}

func writeSwapJournal(dir string, j swapJournal) error {
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, rebuildJournal+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, rebuildJournal)); err != nil {
		return err
	}
	return syncDir(dir)
}

func removeBuilds(dir string) error {
	var errs []error
	for _, f := range schemaFiles {
		p := filepath.Join(dir, f.name+rebuildSuffix)
		errs = append(errs, removeIfExists(p, p+"-wal", p+"-shm", p+"-journal"))
	}
	return errors.Join(errs...)
}

// finishSwap puts verified new files in place; without a journal it drops unfinished ones.
func finishSwap(dir string) error {
	b, err := os.ReadFile(filepath.Join(dir, rebuildJournal))
	if errors.Is(err, fs.ErrNotExist) {
		return removeBuilds(dir)
	}
	if err != nil {
		return err
	}
	var j swapJournal
	if err := json.Unmarshal(b, &j); err != nil || filepath.Base(j.Backup) != j.Backup || !strings.HasPrefix(j.Backup, rebuildBackupPrefix) {
		return fmt.Errorf("invalid rebuild journal %s: %v", filepath.Join(dir, rebuildJournal), err)
	}
	backup := filepath.Join(dir, j.Backup)
	if err := os.MkdirAll(backup, 0o700); err != nil {
		return err
	}
	for _, name := range j.Files {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path + rebuildSuffix); errors.Is(err, fs.ErrNotExist) {
			continue // already in place
		} else if err != nil {
			return err
		}
		// The sidecars go first: left next to the new file they would be applied to it.
		for _, ext := range []string{"-wal", "-shm", ""} {
			if err := os.Rename(path+ext, filepath.Join(backup, name+ext)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		if err := errors.Join(syncDir(backup), syncDir(dir)); err != nil {
			return err
		}
		if err := os.Rename(path+rebuildSuffix, path); err != nil {
			return err
		}
	}
	if err := syncDir(dir); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, rebuildJournal)); err != nil {
		return err
	}
	return syncDir(dir)
}
