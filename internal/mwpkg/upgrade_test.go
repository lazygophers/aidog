package mwpkg

// Upgrading a database whose rules the host seeded itself, one old data shape at a time, and a
// failed package install that is retried.

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/plugin"
)

func oldDB(t *testing.T) *db.DB {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	must(t, err)
	t.Cleanup(func() { d.Close() })
	must(t, d.Migrate())
	return d
}

func exec(t *testing.T, d *db.DB, q string, args ...any) {
	t.Helper()
	_, err := d.Main.Write.Exec(q, args...)
	must(t, err)
}

func named(t *testing.T, d *db.DB, name string) []Rule {
	t.Helper()
	all, err := List(d)
	must(t, err)
	return slices.DeleteFunc(all, func(r Rule) bool { return r.Name != name })
}

func TestUpgradeOldRules(t *testing.T) {
	d := oldDB(t)
	const phone, cnid, date, email = "内置·手机号脱敏", "内置·中国身份证号脱敏", "内置·日期格式改写防检测", "内置·邮箱脱敏"
	exec(t, d, "UPDATE middleware_rule SET enabled = 0 WHERE name IN (?, ?)", phone, date)
	exec(t, d, "UPDATE middleware_rule SET enabled = 1 WHERE name = ?", cnid)
	exec(t, d, "UPDATE middleware_rule SET user_modified = 1, description = 'edited' WHERE name = ?", email)
	// Rules of the user's own that carry the names of the retired ones.
	for _, name := range []string{"内置·信用卡号脱敏", "内置·IBAN 脱敏", "内置·美国社保号脱敏"} {
		create(t, d, "")
		exec(t, d, "UPDATE middleware_rule SET name = ? WHERE name = 'mine'", name)
	}
	ids := map[string]int64{}
	for _, name := range []string{phone, cnid, date, email} {
		ids[name] = named(t, d, name)[0].ID
	}
	m := plugin.New(d)
	var before []Rule
	for boot := range 2 {
		must(t, m.InstallBuiltinMiddleware())
		for name, enabled := range map[string]bool{phone: false, cnid: true} {
			got := named(t, d, name)
			if len(got) != 1 || got[0].ID != ids[name] || got[0].Enabled != enabled || !got[0].IsPlugin {
				t.Errorf("boot %d %s: %+v", boot, name, got)
			}
		}
		// The date rewrite is now a package rule too; the row and its switch carry over.
		if got := named(t, d, date); len(got) != 1 || got[0].ID != ids[date] || got[0].Enabled || !got[0].IsPlugin {
			t.Errorf("boot %d date rule: %+v", boot, got)
		}
		mail := named(t, d, email)
		if len(mail) != 2 || mail[0].ID != ids[email] || mail[0].Description != "edited" || mail[0].IsBuiltin || !mail[0].Enabled ||
			!mail[1].IsPlugin || mail[1].Enabled {
			t.Errorf("boot %d edited rule: %+v", boot, mail)
		}
		for _, name := range []string{"内置·信用卡号脱敏", "内置·IBAN 脱敏", "内置·美国社保号脱敏"} {
			if got := named(t, d, name); len(got) != 1 || got[0].IsBuiltin || got[0].IsPlugin {
				t.Errorf("boot %d user rule %s: %+v", boot, name, got)
			}
		}
		all, err := List(d)
		must(t, err)
		if boot == 1 && text(all) != text(before) {
			t.Error("the second start changed the rules")
		}
		before = all
	}
}

func TestFailedInstallIsRetried(t *testing.T) {
	d := oldDB(t)
	// A file where the last package wants its directory.
	blocked := filepath.Join(os.Getenv("HOME"), ".aidog", "plugins", "middleware", "mw-secrets")
	must(t, os.MkdirAll(filepath.Dir(blocked), 0o755))
	must(t, os.WriteFile(blocked, nil, 0o644))
	m := plugin.New(d)
	if err := m.InstallBuiltinMiddleware(); err == nil {
		t.Fatal("a failed install must be reported")
	}
	var marker int
	must(t, d.Main.Read.QueryRow("SELECT COUNT(*) FROM setting WHERE scope = 'middleware' AND key = 'builtin_packages_migrated'").Scan(&marker))
	if marker != 0 || len(named(t, d, "内置·IBAN 脱敏")) != 1 || len(named(t, d, "内置·密钥脱敏")) != 1 {
		t.Errorf("a failed start must keep the old rules (marker %d)", marker)
	}
	must(t, os.Remove(blocked))
	must(t, m.InstallBuiltinMiddleware())
	if got := named(t, d, "内置·密钥脱敏"); len(got) != 1 || !got[0].IsPlugin || !got[0].Enabled {
		t.Errorf("after retry %+v", got)
	}
	if len(named(t, d, "内置·IBAN 脱敏")) != 0 {
		t.Error("the retired rule is left")
	}
}

// An edited date rewrite stays as the user's own rule, switched as it was; the package rule comes
// in switched off, and the host no longer seeds one of its own.
func TestUpgradeEditedDateRewrite(t *testing.T) {
	d := oldDB(t)
	const date = "内置·日期格式改写防检测"
	// A database 0.1.22 already moved to packages still seeds this rule itself.
	exec(t, d, "INSERT INTO setting (scope, key, value) VALUES ('middleware', 'builtin_packages_migrated', 'true')")
	exec(t, d, "UPDATE middleware_rule SET user_modified = 1, description = 'edited' WHERE name = ?", date)
	id := named(t, d, date)[0].ID
	m := plugin.New(d)
	for boot := range 2 {
		must(t, d.Migrate())
		must(t, m.InstallBuiltinMiddleware())
		must(t, d.ReseedBuiltinRules(nil))
		got := named(t, d, date)
		if len(got) != 2 || got[0].ID != id || got[0].Description != "edited" || got[0].IsBuiltin || !got[0].Enabled ||
			!got[1].IsPlugin || got[1].Enabled {
			t.Errorf("boot %d: %+v", boot, got)
		}
	}
}
