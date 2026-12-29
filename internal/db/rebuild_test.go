package db

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func backupOf(t *testing.T, dir string) string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(dir, rebuildBackupPrefix+"*"))
	must(t, err)
	if len(m) != 1 {
		t.Fatalf("backups = %v", m)
	}
	return m[0]
}

func noRebuildLeftovers(t *testing.T, dir string) {
	t.Helper()
	for _, pat := range []string{"*" + rebuildSuffix + "*", rebuildJournal + "*"} {
		if m, _ := filepath.Glob(filepath.Join(dir, pat)); len(m) != 0 {
			t.Errorf("leftovers: %v", m)
		}
	}
}

func TestRebuildKeepsOldFilesAndCounters(t *testing.T) {
	dir := sampleDir(t, "default")
	d := openAll(t, dir)
	// The highest id was deleted: it must not be handed out again.
	_, err := d.Platform.Write.Exec("INSERT INTO platform (id, name) VALUES (900, 'gone'); DELETE FROM platform WHERE id = 900")
	must(t, err)
	// Values SQLite accepts although the column type says otherwise survive as they are.
	_, err = d.Log.Write.Exec("INSERT INTO proxy_log (id, request_body, group_key) VALUES ('blob', x'28b52ffd00', x'00ff'); ANALYZE proxy_log")
	must(t, err)
	must(t, d.Migrate())
	noRebuildLeftovers(t, dir)
	r, err := d.Platform.Write.Exec("INSERT INTO platform (name) VALUES ('next')")
	must(t, err)
	if id, _ := r.LastInsertId(); id != 901 {
		t.Errorf("next platform id = %d, want 901", id)
	}
	if got := query(t, d.Log.Write, "SELECT hex(request_body), typeof(request_body), typeof(group_key) FROM proxy_log WHERE id = 'blob'")[0]; got != "28B52FFD00 blob blob" {
		t.Errorf("stored types: %s", got)
	}
	if query(t, d.Log.Write, "SELECT count(*) FROM sqlite_stat1 WHERE tbl = 'proxy_log'")[0] == "0" {
		t.Error("the statistics of proxy_log are gone")
	}
	b := backupOf(t, dir)
	for _, f := range sampleFiles {
		q, err := openChecked(filepath.Join(b, f), d.key)
		if err != nil {
			t.Fatalf("backup %s: %v", f, err)
		}
		if v, _ := userVersion(q); v != 0 {
			t.Errorf("backup %s has version %d", f, v)
		}
		q.Close()
	}
	// The next start changes no table at all.
	schema := func() (out []string) {
		for _, c := range d.writers() {
			out = append(out, query(t, c, "PRAGMA schema_version")...)
		}
		return out
	}
	before := schema()
	must(t, d.Migrate())
	if after := schema(); !slices.Equal(before, after) {
		t.Errorf("second start changed tables: %v -> %v", before, after)
	}
	backupOf(t, dir) // still one
}

// A table the schemas no longer have may still have statistics, as log.db's hourly sums did.
func TestRebuildSkipsStatisticsOfLeftoverTables(t *testing.T) {
	dir := sampleDir(t, "default")
	d := openAll(t, dir)
	_, err := d.Log.Write.Exec("CREATE TABLE leftover (a INTEGER); CREATE INDEX leftover_a ON leftover (a); INSERT INTO leftover VALUES (1); ANALYZE leftover")
	must(t, err)
	must(t, d.Migrate())
	if got := query(t, d.Log.Write, "SELECT count(*) FROM sqlite_master WHERE name = 'leftover'")[0]; got != "0" {
		t.Error("the leftover table was copied")
	}
	old, err := openChecked(filepath.Join(backupOf(t, dir), "log.db"), d.key)
	must(t, err)
	defer old.Close()
	if got := query(t, old, "SELECT count(*) FROM leftover")[0]; got != "1" {
		t.Errorf("leftover rows in the backup = %s", got)
	}
}

func TestRebuildFailureLeavesFilesAlone(t *testing.T) {
	dir := sampleDir(t, "default")
	d := openAll(t, dir)
	_, err := d.Main.Write.Exec("ALTER TABLE quota_snapshot DROP COLUMN est_balance_remaining")
	must(t, err)
	if err := d.Migrate(); err == nil || !strings.Contains(err.Error(), "quota_snapshot.est_balance_remaining") {
		t.Fatalf("Migrate = %v", err)
	}
	must(t, d.Close())
	noRebuildLeftovers(t, dir)
	d = openAll(t, dir)
	if got := query(t, d.Platform.Write, "SELECT count(*) FROM platform")[0]; got != "3" {
		t.Errorf("platforms = %s", got)
	}
	_, err = d.Main.Write.Exec("ALTER TABLE quota_snapshot ADD COLUMN est_balance_remaining REAL NOT NULL DEFAULT 0")
	must(t, err)
	must(t, d.Migrate())
}

func TestSameTableFindsDifferences(t *testing.T) {
	for name, change := range map[string]string{
		"value": "UPDATE t SET b = 'y' WHERE a = 2", "type": "UPDATE t SET b = x'78' WHERE a = 2",
		"missing": "DELETE FROM t WHERE a = 2", "extra": "INSERT INTO t VALUES (3, 'x')",
	} {
		dir := t.TempDir()
		a, b := oneConn(filepath.Join(dir, "a"), ""), oneConn(filepath.Join(dir, "b"), "")
		defer a.Close()
		defer b.Close()
		for _, c := range []string{"CREATE TABLE t (a INTEGER, b TEXT); INSERT INTO t VALUES (1, 'x'), (2, 'x')"} {
			_, err := a.Exec(c)
			must(t, err)
			_, err = b.Exec(c)
			must(t, err)
		}
		must(t, sameTable(a, b, "t"))
		_, err := b.Exec(change)
		must(t, err)
		if sameTable(a, b, "t") == nil {
			t.Errorf("%s: difference not found", name)
		}
	}
}

// Every step of the replacement can be the last one before a power cut.
func TestInterruptedSwapIsFinished(t *testing.T) {
	dir := sampleDir(t, "default")
	d := migrated(t, dir)
	must(t, d.Close())
	backup := backupOf(t, dir)
	mv := func(from, to string) { t.Helper(); must(t, os.Rename(from, to)) }
	for moved := 0; moved <= 2*len(sampleFiles); moved++ {
		// Back to the moment after the journal, then the first moved renames.
		for _, f := range sampleFiles {
			mv(filepath.Join(dir, f), filepath.Join(dir, f+rebuildSuffix))
			mv(filepath.Join(backup, f), filepath.Join(dir, f))
		}
		b, err := json.Marshal(swapJournal{filepath.Base(backup), sampleFiles})
		must(t, err)
		must(t, os.WriteFile(filepath.Join(dir, rebuildJournal), b, 0o600))
		for i := range moved {
			f := sampleFiles[i/2]
			if i%2 == 0 {
				mv(filepath.Join(dir, f), filepath.Join(backup, f))
			} else {
				mv(filepath.Join(dir, f+rebuildSuffix), filepath.Join(dir, f))
			}
		}
		d = openAll(t, dir)
		noRebuildLeftovers(t, dir)
		for i, c := range d.writers() {
			if v, _ := userVersion(c); v != schemaVersion {
				t.Fatalf("after %d renames %s is still old", moved, schemaFiles[i].name)
			}
		}
		if got := query(t, d.Platform.Write, "SELECT count(*) FROM platform")[0]; got != "3" {
			t.Fatalf("platforms = %s", got)
		}
		must(t, d.Close())
	}
}

func TestUnfinishedBuildStartsOver(t *testing.T) {
	dir := sampleDir(t, "default")
	must(t, os.WriteFile(filepath.Join(dir, "aidog.db"+rebuildSuffix), []byte("half"), 0o600))
	must(t, os.WriteFile(filepath.Join(dir, "log.db"+rebuildSuffix+"-journal"), []byte("half"), 0o600))
	migrated(t, dir)
	noRebuildLeftovers(t, dir)
}

func TestSchemaDriftIsAnError(t *testing.T) {
	d := migrated(t, env(t))
	// A missing column or index comes back by itself.
	_, err := d.Log.Write.Exec("DROP INDEX idx_tool_log_created; ALTER TABLE tool_log DROP COLUMN engines")
	must(t, err)
	must(t, d.Migrate())
	if got := query(t, d.Log.Write, "SELECT count(*) FROM pragma_table_info('tool_log') WHERE name = 'engines'")[0]; got != "1" {
		t.Error("column not added")
	}
	// A column of another type is never changed silently.
	_, err = d.Log.Write.Exec("DROP INDEX idx_tool_log_created; ALTER TABLE tool_log DROP COLUMN created_at; ALTER TABLE tool_log ADD COLUMN created_at TEXT")
	must(t, err)
	if err := d.Migrate(); err == nil || !strings.Contains(err.Error(), "tool_log") {
		t.Errorf("Migrate = %v", err)
	}
}

func TestMixedFilesAreRefused(t *testing.T) {
	dir := sampleDir(t, "default")
	d := migrated(t, dir)
	must(t, d.Close())
	old, err := os.ReadFile(filepath.Join(backupOf(t, dir), "platform.db"))
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, "platform.db"), old, 0o600))
	d = openAll(t, dir)
	if err := d.Migrate(); err == nil || !strings.Contains(err.Error(), "platform.db") {
		t.Errorf("Migrate = %v", err)
	}
}

// SQLite takes the index created last when two look equally good, so another order means other,
// possibly far slower, query plans.
func TestRebuildKeepsIndexOrder(t *testing.T) {
	dir := sampleDir(t, "default")
	d := migrated(t, dir)
	b := backupOf(t, dir)
	const q = "SELECT tbl_name || '.' || name FROM sqlite_master WHERE type = 'index' AND sql NOT NULL ORDER BY tbl_name, rowid"
	for i, c := range d.writers() {
		old, err := openChecked(filepath.Join(b, schemaFiles[i].name), d.key)
		must(t, err)
		want := query(t, old, q)
		old.Close()
		got := slices.DeleteFunc(query(t, c, q), func(n string) bool { return !slices.Contains(want, n) })
		if !slices.Equal(got, want) {
			t.Errorf("%s: indexes %v, want %v", schemaFiles[i].name, got, want)
		}
	}
}
