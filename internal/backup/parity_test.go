package backup

// The reads are compared with the hand-written SQL they replaced.

import (
	"slices"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
)

func TestCollectMatchesSQL(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("CODEX_HOME", home+"/.codex")
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	exec := func(h db.Handle, q string) {
		t.Helper()
		if _, err := h.Write.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	exec(d.Main.Handle, `INSERT INTO setting (scope, key, value, deleted_at) VALUES ('z','b','2',0), ('a','z','3',0), ('a','a','1',0), ('a','gone','1',5), ('ui','x','1',0), ('global','workbench_enabled','false',0)`)
	exec(d.Platform.Handle, `INSERT INTO platform (id, name, deleted_at) VALUES (1,'pb',0), (2,'pa',7)`)
	exec(d.Platform.Handle, `INSERT INTO "group" (id, name, group_key, deleted_at) VALUES (1,'g2','k2',0), (2,'g1','k1',9)`)
	exec(d.Platform.Handle, `INSERT INTO group_platform (group_id, platform_id, deleted_at) VALUES (1,1,0), (1,2,0), (2,1,0), (2,2,4), (9,1,0)`)
	p, err := collect(d)
	if err != nil {
		t.Fatal(err)
	}
	query := func(h db.Handle, q string) (out [][]string) {
		t.Helper()
		rows, err := h.Read.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			v := make([]string, 3)
			if err := rows.Scan(&v[0], &v[1], &v[2]); err != nil {
				t.Fatal(err)
			}
			out = append(out, v)
		}
		return out
	}
	settings := [][]string{}
	for _, s := range p.Setting {
		settings = append(settings, s[:])
	}
	want := query(d.Main.Handle, "SELECT scope, key, value FROM setting WHERE deleted_at = 0 AND scope != 'ui' AND key != 'workbench_enabled' AND key != 'auto_update_default_on' ORDER BY scope, key")
	if !slices.EqualFunc(want, settings, slices.Equal[[]string]) {
		t.Error("settings", want, settings)
	}
	links := [][]string{}
	for _, l := range p.GroupPlatform {
		links = append(links, []string{l[0], l[1], ""})
	}
	want = query(d.Platform.Handle, `SELECT g.name, p.name, '' FROM group_platform l JOIN "group" g ON g.id = l.group_id JOIN platform p ON p.id = l.platform_id WHERE l.deleted_at = 0 ORDER BY 1, 2`)
	if !slices.EqualFunc(want, links, slices.Equal[[]string]) {
		t.Error("links", want, links)
	}
}
