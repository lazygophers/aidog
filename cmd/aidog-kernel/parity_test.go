package main

// The upsert is compared with the hand-written SQL it replaced.

import (
	"os"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
)

func TestProxySettingsUpsertMatchesSQL(t *testing.T) {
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
	// A soft-deleted row is revived and keeps its creation time.
	if _, err := d.Main.Write.Exec("DELETE FROM setting WHERE scope = 'proxy'; INSERT INTO setting (scope, key, value, created_at, updated_at, deleted_at) VALUES ('proxy','settings','{}',3,3,4)"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(home+"/proxy_settings.json", []byte(`{"port":19999}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, err := loadProxySettings(d, home); err != nil || s.Port != 19999 {
		t.Fatal(s, err)
	}
	var value string
	var created, updated, deleted int64
	if err := d.Main.Read.QueryRow("SELECT value, created_at, updated_at, deleted_at FROM setting WHERE scope = 'proxy' AND key = 'settings'").Scan(&value, &created, &updated, &deleted); err != nil {
		t.Fatal(err)
	}
	if value != `{"port":19999,"autostart":true,"silent_launch":false,"bind_lan":false}` || created != 3 || updated <= 3 || deleted != 0 {
		t.Error(value, created, updated, deleted)
	}
	if s, err := loadProxySettings(d, home); err != nil || s.Port != 19999 {
		t.Error("read back", s, err)
	}
}
