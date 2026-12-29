package db

import "github.com/lazygophers/aidog/internal/db/ent/maindb/setting"

// InsertSettingIfAbsent writes setting scope/key only when no row exists, so a value the user
// already has (or deleted) is never overwritten. The caller drops the settings cache.
func InsertSettingIfAbsent(d *DB, scope, key, value string) error {
	_, err := Inserted(newSetting(d.Main.Writer.Setting, scope, key, value).
		OnConflictColumns(setting.FieldScope, setting.FieldKey).DoNothing().Exec(Bg))
	return err
}
