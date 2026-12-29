package main

import (
	"os"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
)

func TestOldProxySettingsFileIsMovedIntoTheDatabase(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	dir := home + "/.aidog"
	d, err := db.OpenAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/proxy_settings.json", []byte(`{"port":19999,"autostart":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		s, err := loadProxySettings(d, dir)
		if err != nil || s.Port != 19999 || s.Autostart {
			t.Fatalf("settings %+v, %v", s, err)
		}
	}
	if _, err := os.Stat(dir + "/proxy_settings.json"); !os.IsNotExist(err) {
		t.Errorf("old file kept: %v", err)
	}
}
