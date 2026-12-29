package router

import (
	"database/sql"
	"slices"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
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

// A value stays as first read until its own invalidation, then the new one is read.
func TestReadsAreCachedUntilInvalidated(t *testing.T) {
	d := cacheDB(t)
	setting := func() string {
		var v string
		Setting(d, "app", "locale", &v)
		return v
	}
	platforms := func() (out string) {
		ps, err := GroupPlatforms(d, 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range ps {
			out += p.Name
		}
		return out
	}
	disabled := func() bool {
		m, err := disabledCodes(d)
		if err != nil {
			t.Fatal(err)
		}
		return m["openai"]
	}
	sqlExec(t, d.Main.Write, "DELETE FROM platform_preset")
	sqlExec(t, d.Main.Write, "DELETE FROM model_entry")
	sqlExec(t, d.Main.Write, "INSERT INTO setting (scope, key, value) VALUES ('app', 'locale', '\"a\"')")
	sqlExec(t, d.Platform.Write, "INSERT INTO platform (id, name, platform_type) VALUES (1, 'old', 'openai')")
	sqlExec(t, d.Platform.Write, "INSERT INTO group_platform (group_id, platform_id, priority) VALUES (1, 1, 1)")
	sqlExec(t, d.Main.Write, `INSERT INTO platform_preset (code, preset_data) VALUES ('openai', '{"rate_limit_error_codes":{"1":"old"}}')`)
	meaning := func() string { return CodeMeaning(d, "openai", `{"code":1}`) }
	protocolsOf := func() []string { return SupportedProtocols(d, "openai", "m") }

	read := func() []any { return []any{setting(), platforms(), disabled(), meaning(), len(protocolsOf())} }
	check := func(step string, want ...any) {
		t.Helper()
		if got := read(); !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", step, got, want)
		}
	}
	check("first read", "a", "old", false, "old", 0)

	sqlExec(t, d.Main.Write, "UPDATE setting SET value = '\"b\"' WHERE scope = 'app' AND key = 'locale'")
	sqlExec(t, d.Platform.Write, "UPDATE platform SET name = 'new' WHERE id = 1")
	sqlExec(t, d.Main.Write, "INSERT INTO plugin_package (id, enabled) VALUES ('pkg', 0)")
	sqlExec(t, d.Main.Write, "INSERT INTO plugin_entry (package_id, entry_id, kind, code) VALUES ('pkg', 'e', 'platform', 'openai')")
	sqlExec(t, d.Main.Write, `UPDATE platform_preset SET preset_data = '{"rate_limit_error_codes":{"1":"new"}}' WHERE code = 'openai'`)
	sqlExec(t, d.Main.Write, `INSERT INTO model_entry (platform_code, model_id, price_data) VALUES ('openai', 'm', '{"supported_protocols":["anthropic"]}')`)
	check("not invalidated", "a", "old", false, "old", 0)

	InvalidateSettings(d)
	InvalidatePlatforms(d)
	InvalidateDisabledCodes(d)
	InvalidatePresets(d)
	check("invalidated", "b", "new", true, "new", 1)
}
