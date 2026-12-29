package middleware

import (
	"database/sql"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

func cacheDB(t *testing.T) *db.DB {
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

func sqlExec(t *testing.T, h *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := h.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}

func TestRulesAndSwitchAreCachedUntilInvalidated(t *testing.T) {
	d := cacheDB(t)
	sqlExec(t, d.Main.Write, "DELETE FROM middleware_rule")
	sqlExec(t, d.Main.Write, "DELETE FROM setting WHERE scope = 'middleware'")
	check := func(step string, enabled bool, rules int) {
		t.Helper()
		if e := Load(d); e.Enabled != enabled || len(e.rules) != rules {
			t.Errorf("%s: enabled=%v rules=%d, want %v %d", step, e.Enabled, len(e.rules), enabled, rules)
		}
	}
	check("empty", true, 0)
	sqlExec(t, d.Main.Write, `INSERT INTO middleware_rule (name, conditions, actions, enabled, created_at, updated_at)
		VALUES ('r', '{"kind":"leaf","target":"model","match_type":"exact","pattern":"m"}', '[]', 1, 0, 0)`)
	check("rule written, not invalidated", true, 0)
	InvalidateRules(d)
	check("rules invalidated", true, 1)

	sqlExec(t, d.Main.Write, `INSERT INTO setting (scope, key, value) VALUES ('middleware', 'settings', '{"enabled":false}')`)
	check("switch written, not invalidated", true, 1)
	router.InvalidateSettings(d)
	check("switch invalidated", false, 0)
}
