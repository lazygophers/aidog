package rest4

// The aggregation is compared with the hand-written SQL it replaced.

import (
	"testing"

	"github.com/lazygophers/aidog/internal/db"
)

func parityDB(t *testing.T) *db.DB {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	return d
}

func parityExec(t *testing.T, h db.Handle, q string, args ...any) {
	t.Helper()
	if _, err := h.Write.Exec(q, args...); err != nil {
		t.Fatal(err, q)
	}
}

// sqlColumn is the first column of every row.
func TestMainSourceFileMatchesSQL(t *testing.T) {
	d := parityDB(t)
	parityExec(t, d.ClientUsage.Handle, `INSERT INTO client_call (client_code, session_id, source_file_id, call_time_ms, is_sidechain, file_pos) VALUES
		('codex','s','b',5,0,0), ('codex','s','a',5,0,1), ('codex','s','z',1,1,2), ('codex','s','c',9,0,3), ('codex','other','o',1,0,4), ('codex','t','y',7,0,5), ('codex','t','x',2,0,6), ('codex','t','y',1,0,7)`)
	for _, sid := range []string{"s", "t"} {
		var want string
		if err := d.ClientUsage.Read.QueryRow("SELECT source_file_id FROM client_call WHERE client_code = ? AND session_id = ? AND is_sidechain = 0 GROUP BY source_file_id ORDER BY MIN(call_time_ms), source_file_id LIMIT 1", "codex", sid).Scan(&want); err != nil {
			t.Fatal(err)
		}
		if got, err := mainSourceFile(d, "codex", sid); err != nil || got != want {
			t.Error(sid, want, got, err)
		}
	}
	if _, err := mainSourceFile(d, "codex", "none"); err == nil || err.Error() != "source file not found" {
		t.Error("missing", err)
	}
}
