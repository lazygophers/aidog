package db

// The built-in middleware rules once they come from the mw-* plugin packages (Rust
// schema.rs::{finish_builtin_middleware_migration, refresh_plugin_middleware_key_prefixes,
// reseed_builtin_middleware_rules}).

import "context"

// writeTx runs fn on one writer connection inside a transaction.
func (d *DB) writeTx(fn func(*mconn) error) error {
	conn, err := d.Main.Write.Conn(context.Background())
	if err != nil {
		return err
	}
	defer conn.Close()
	m := &mconn{conn}
	if err := m.exec("BEGIN IMMEDIATE"); err != nil {
		return err
	}
	if err := fn(m); err != nil {
		m.try("ROLLBACK")
		return err
	}
	return m.exec("COMMIT")
}

// FinishBuiltinMiddlewareMigration ends the host's own seeding once the rule packages are installed
// and retires the rows that are now market packages.
func (d *DB) FinishBuiltinMiddlewareMigration() error {
	specs, err := builtinRuleSpecs(nil)
	if err != nil {
		return err
	}
	return d.writeTx(func(m *mconn) error {
		const unowned = " AND NOT EXISTS (SELECT 1 FROM plugin_middleware_rule WHERE middleware_rule_id = middleware_rule.id)"
		for _, s := range specs {
			if s.Priority != 32 && s.Priority != 33 && s.Priority != 35 {
				continue
			}
			if err := m.exec("UPDATE middleware_rule SET is_builtin = 0, user_modified = 0 WHERE name = ?1 AND is_builtin = 1 AND user_modified = 1"+unowned, s.Name); err != nil {
				return err
			}
			if err := m.exec("DELETE FROM middleware_rule WHERE name = ?1 AND is_builtin = 1 AND user_modified = 0"+unowned, s.Name); err != nil {
				return err
			}
		}
		return m.exec(`INSERT INTO setting (scope, key, value) VALUES ('middleware', 'builtin_packages_migrated', 'true')
			ON CONFLICT(scope, key) DO UPDATE SET value = excluded.value, deleted_at = 0`)
	})
}

// RefreshPluginKeyPrefixes rewrites the cloud secret rule of mw-secrets for the installed presets.
func (d *DB) RefreshPluginKeyPrefixes(keyPrefixes []string) error {
	conditions := toJSON(map[string]any{"kind": "any", "children": []any{map[string]any{
		"kind": "leaf", "target": "request_body", "field": "", "match_type": "regex",
		"pattern": cloudSecretPattern(keyPrefixes), "validator": ""}}})
	_, err := d.Main.Write.Exec(`UPDATE middleware_rule SET conditions = ?1 WHERE conditions != ?1 AND name = ?2
		AND id IN (SELECT middleware_rule_id FROM plugin_middleware_rule WHERE package_id = 'mw-secrets' AND rule_key = 'rule-30')`,
		conditions, cloudSecretRuleName)
	return err
}

// ReseedBuiltinRules seeds the host-managed rules again with the key prefixes of the presets.
func (d *DB) ReseedBuiltinRules(keyPrefixes []string) error {
	return d.writeTx(func(m *mconn) error { return seedBuiltinRules(m, keyPrefixes) })
}
