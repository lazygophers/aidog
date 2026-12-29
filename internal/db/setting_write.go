package db

import (
	"time"

	"github.com/lazygophers/aidog/internal/db/ent/maindb"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/setting"
)

// SetSetting upserts the JSON text of setting scope/key. The caller drops
// the settings cache (router.InvalidateSettings).
func SetSetting(d *DB, scope, key, value string) error {
	return setSetting(d.Main.Writer.Setting, scope, key, value)
}

func setSetting(c *maindb.SettingClient, scope, key, value string) error {
	return newSetting(c, scope, key, value).OnConflictColumns(setting.FieldScope, setting.FieldKey).
		Update(func(u *maindb.SettingUpsert) { u.UpdateValue().UpdateUpdatedAt().SetDeletedAt(0) }).Exec(Bg)
}

func newSetting(c *maindb.SettingClient, scope, key, value string) *maindb.SettingCreate {
	now := time.Now().UnixMilli()
	return c.Create().SetScope(scope).SetKey(key).SetValue(value).SetCreatedAt(now).SetUpdatedAt(now)
}
