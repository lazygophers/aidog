package db

import "time"

// SetSetting upserts the JSON text of setting scope/key, as Rust set_setting. The caller drops
// the settings cache (router.InvalidateSettings).
func SetSetting(d *DB, scope, key, value string) error {
	now := time.Now().UnixMilli()
	_, err := d.Main.Write.Exec(`INSERT INTO setting (scope, key, value, created_at, updated_at) VALUES (?1, ?2, ?3, ?4, ?4)
		ON CONFLICT(scope, key) DO UPDATE SET value = ?3, updated_at = ?4, deleted_at = 0`, scope, key, value, now)
	return err
}
