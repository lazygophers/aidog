package db

import "time"

// InsertSettingIfAbsent writes setting scope/key only when no row exists, so a value the user
// already has (or deleted) is never overwritten. The caller drops the settings cache.
func InsertSettingIfAbsent(d *DB, scope, key, value string) error {
	now := time.Now().UnixMilli()
	_, err := d.Main.Write.Exec(`INSERT INTO setting (scope, key, value, created_at, updated_at) VALUES (?1, ?2, ?3, ?4, ?4)
		ON CONFLICT(scope, key) DO NOTHING`, scope, key, value, now)
	return err
}
