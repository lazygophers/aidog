package rest

// The queries are compared with the hand-written SQL they replaced.

import (
	"maps"
	"slices"
	"testing"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/modelentry"
)

func parityDB(t *testing.T) *db.DB {
	t.Helper()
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
	return d
}

func parityExec(t *testing.T, h db.Handle, q string, args ...any) {
	t.Helper()
	if _, err := h.Write.Exec(q, args...); err != nil {
		t.Fatal(err, q)
	}
}

// sqlColumn is the first column of every row.
func sqlColumn(t *testing.T, h db.Handle, q string, args ...any) []string {
	t.Helper()
	rows, err := h.Read.Query(q, args...)
	if err != nil {
		t.Fatal(err, q)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func TestModelQueriesMatchSQL(t *testing.T) {
	d := parityDB(t)
	m := d.Main.Handle
	parityExec(t, m, "DELETE FROM model_entry")
	parityExec(t, m, "DELETE FROM platform_preset")
	parityExec(t, m, "DELETE FROM plugin_entry")
	parityExec(t, m, "DELETE FROM plugin_package")
	parityExec(t, m, `INSERT INTO model_entry (platform_code, model_id, official, price_data, deleted_at) VALUES
		('zz','m',0,'{}',0), ('bb','m',1,'{}',0), ('aa','m',0,'{}',0), ('cc','m',1,'{}',0), ('aa','a',0,'{}',0), ('dd','m',1,'{}',9)`)
	parityExec(t, m, "INSERT INTO plugin_package (id, enabled) VALUES ('on',1), ('off',0), ('off2',0)")
	parityExec(t, m, `INSERT INTO plugin_entry (package_id, entry_id, kind, code) VALUES ('on','1','platform','aa'), ('off','2','platform','bb'),
		('off','3','middleware','cc'), ('off','4','platform',''), ('off2','5','platform','bb'), ('gone','6','platform','zz')`)
	parityExec(t, m, "INSERT INTO platform_preset (code, preset_data, updated_at, deleted_at) VALUES ('bb','{}',1,0), ('cc','{\"c\":1}',2,0), ('aa','{}',3,0), ('dd','{}',4,9)")

	const live = "SELECT platform_code || '/' || model_id FROM model_entry WHERE deleted_at = 0"
	pairs := func(es []ModelEntry, err error) []string {
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, e := range es {
			out = append(out, e.PlatformCode+"/"+e.ModelID)
		}
		return out
	}
	code := "aa"
	for name, c := range map[string][2][]string{
		"all":      {sqlColumn(t, m, live+" ORDER BY platform_code, model_id"), pairs(ModelEntries(d, nil))},
		"platform": {sqlColumn(t, m, live+" AND platform_code = 'aa' ORDER BY platform_code, model_id"), pairs(ModelEntries(d, &code))},
		"official": {sqlColumn(t, m, live+" AND model_id = 'm' ORDER BY official DESC, platform_code LIMIT 1"),
			pairs(entries(liveEntries(d).Where(modelentry.ModelID("m")).Order(modelentry.ByOfficial(sql.OrderDesc()), modelentry.ByPlatformCode()).Limit(1)))},
	} {
		if !slices.Equal(c[0], c[1]) || len(c[0]) == 0 {
			t.Error(name, c[0], c[1])
		}
	}
	got, err := priceEntry(d, "nothing", "m")
	if err != nil || got == nil || got.PlatformCode != "bb" {
		t.Error("price entry falls back to the first official one", got, err)
	}

	disabled, err := disabledCodes(d)
	if err != nil {
		t.Fatal(err)
	}
	want := sqlColumn(t, m, `SELECT DISTINCT e.code FROM plugin_entry e JOIN plugin_package p ON p.id = e.package_id
		WHERE e.kind = 'platform' AND e.code != '' AND p.enabled = 0 ORDER BY 1`)
	if have := slices.Sorted(maps.Keys(disabled)); !slices.Equal(want, have) || len(want) == 0 {
		t.Error("disabled", want, have)
	}
	rows, err := presets(d, map[string]bool{"cc": true})
	if err != nil {
		t.Fatal(err)
	}
	have := []string{}
	for _, p := range rows {
		have = append(have, p.Code)
	}
	want = sqlColumn(t, m, "SELECT code FROM platform_preset WHERE deleted_at = 0 AND code != 'cc' ORDER BY code")
	if !slices.Equal(want, have) {
		t.Error("presets", want, have)
	}

	parityExec(t, m, "INSERT INTO setting (scope, key, value, deleted_at) VALUES ('s','b','1',0), ('s','a','1',0), ('s','c','1',5), ('t','z','1',0)")
	keys, err := SettingsList(d, "s")
	if err != nil || !slices.Equal(keys, sqlColumn(t, m, "SELECT key FROM setting WHERE scope = 's' AND deleted_at = 0 ORDER BY key")) {
		t.Error("keys", keys, err)
	}
	if keys, err := SettingsList(d, "none"); err != nil || keys == nil || len(keys) != 0 {
		t.Error("no keys", keys, err)
	}
}
