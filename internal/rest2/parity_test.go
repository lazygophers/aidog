package rest2

// The queries are compared with the hand-written SQL they replaced.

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
func sqlColumn(t *testing.T, h db.Handle, q string, args ...any) []string {
	t.Helper()
	rows, err := h.Read.Query(q, args...)
	if err != nil {
		t.Fatal(err, q)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func TestLogLookupsMatchSQL(t *testing.T) {
	d := parityDB(t)
	l := d.Log.Handle
	parityExec(t, l, `INSERT INTO proxy_log (id, session_id, group_key, platform_id, created_at, deleted_at) VALUES
		('a','s','old',1,1,0), ('b','s','new',2,5,0), ('c','s','',0,9,0), ('d','s','deleted',3,10,7), ('e','other','x',0,11,0)`)
	want := sqlColumn(t, l, "SELECT group_key FROM proxy_log WHERE deleted_at = 0 AND session_id = 's' AND group_key != '' ORDER BY created_at DESC LIMIT 1")
	got, err := SessionGroupKey(d, "s")
	if err != nil || got != want[0] || got != "new" {
		t.Error("group key", want, got, err)
	}
	if got, err := SessionGroupKey(d, "none"); got != "" || err != nil {
		t.Error("no group", got, err)
	}
	parityExec(t, d.Platform.Handle, "INSERT INTO platform (id, name, platform_type) VALUES (1,'one','\"openai\"'), (2,'two','\"openai\"')")
	// The newest row with a platform, past newer rows without one and deleted rows.
	peak, err := TrayPeak(d)
	if err != nil || peak == nil || peak.PlatformName != "two" {
		t.Error("tray peak", peak, err)
	}
}
