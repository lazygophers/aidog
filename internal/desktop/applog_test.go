package desktop

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/rest"
)

// log_settings.json of old versions moves into the database once.
func TestOldLogSettingsFileMovesIntoTheDatabase(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir) // os.UserHomeDir on Windows
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", filepath.Join(dir, "key"))
	d, err := db.OpenAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "log_settings.json")
	os.WriteFile(file, []byte(`{"file_enabled":false,"level":"debug","retention_hours":3}`), 0o644)
	migrateLogSettings(d, dir)
	if got := rest.AppLog(d); got != (rest.AppLogSettings{FileEnabled: false, Level: "debug", RetentionHours: 3}) {
		t.Errorf("settings %+v", got)
	}
	// A stored setting wins; a broken or later file is only removed.
	os.WriteFile(file, []byte(`{"level":"error"}`), 0o644)
	migrateLogSettings(d, dir)
	if got := rest.AppLog(d); got.Level != "debug" {
		t.Errorf("overwritten: %+v", got)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("file left")
	}
}
