package db

// The built-in middleware rules once they come from the mw-* plugin packages.

import (
	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db/ent/maindb"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/middlewarerule"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/pluginmiddlewarerule"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/setting"
)

// mainTx runs fn in one write transaction of aidog.db.
func (d *DB) mainTx(fn func(*maindb.Tx) error) error {
	tx, err := d.Main.Writer.Tx(Bg)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// FinishBuiltinMiddlewareMigration ends the host's own seeding once the rule packages are installed
// and retires the rows that are now market packages.
func (d *DB) FinishBuiltinMiddlewareMigration() error {
	specs, err := builtinRuleSpecs(nil)
	if err != nil {
		return err
	}
	unowned := func(s *sql.Selector) {
		owner := sql.Table(pluginmiddlewarerule.Table)
		s.Where(sql.NotExists(sql.Select(owner.C(pluginmiddlewarerule.FieldID)).From(owner).
			Where(sql.ColumnsEQ(owner.C(pluginmiddlewarerule.FieldMiddlewareRuleID), s.C(middlewarerule.FieldID)))))
	}
	return d.mainTx(func(tx *maindb.Tx) error {
		for _, s := range specs {
			if s.Priority != 32 && s.Priority != 33 && s.Priority != 35 {
				continue
			}
			if err := tx.MiddlewareRule.Update().Where(middlewarerule.Name(s.Name), middlewarerule.IsBuiltin(true), middlewarerule.UserModified(true), unowned).
				SetIsBuiltin(false).SetUserModified(false).Exec(Bg); err != nil {
				return err
			}
			if _, err := tx.MiddlewareRule.Delete().Where(middlewarerule.Name(s.Name), middlewarerule.IsBuiltin(true), middlewarerule.UserModified(false), unowned).
				Exec(Bg); err != nil {
				return err
			}
		}
		return tx.Setting.Create().SetScope("middleware").SetKey("builtin_packages_migrated").SetValue("true").
			OnConflictColumns(setting.FieldScope, setting.FieldKey).
			Update(func(u *maindb.SettingUpsert) { u.UpdateValue().SetDeletedAt(0) }).Exec(Bg)
	})
}

// RefreshPluginKeyPrefixes rewrites the cloud secret rule of mw-secrets for the installed presets.
func (d *DB) RefreshPluginKeyPrefixes(keyPrefixes []string) error {
	conditions := toJSON(map[string]any{"kind": "any", "children": []any{map[string]any{
		"kind": "leaf", "target": "request_body", "field": "", "match_type": "regex",
		"pattern": cloudSecretPattern(keyPrefixes), "validator": ""}}})
	return d.Main.Writer.MiddlewareRule.Update().Where(middlewarerule.ConditionsNEQ(conditions), middlewarerule.Name(cloudSecretRuleName), func(s *sql.Selector) {
		owner := sql.Table(pluginmiddlewarerule.Table)
		s.Where(sql.In(s.C(middlewarerule.FieldID), sql.Select(owner.C(pluginmiddlewarerule.FieldMiddlewareRuleID)).From(owner).Where(sql.And(
			sql.EQ(owner.C(pluginmiddlewarerule.FieldPackageID), "mw-secrets"), sql.EQ(owner.C(pluginmiddlewarerule.FieldRuleKey), "rule-30")))))
	}).SetConditions(conditions).Exec(Bg)
}

// ReseedBuiltinRules seeds the host-managed rules again with the key prefixes of the presets.
func (d *DB) ReseedBuiltinRules(keyPrefixes []string) error {
	return d.mainTx(func(tx *maindb.Tx) error { return seedBuiltinRules(tx, keyPrefixes) })
}
