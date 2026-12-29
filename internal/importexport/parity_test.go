package importexport

// The writes and reads are compared with the hand-written SQL they replaced: the same calls go into
// two databases, one through the new code and one through the old statements.

import (
	"fmt"
	"slices"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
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

func dump(t *testing.T, h db.Handle, q string) []string {
	t.Helper()
	rows, err := h.Read.Query(q)
	if err != nil {
		t.Fatal(err, q)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	out := []string{}
	for rows.Next() {
		v := make([]any, len(cols))
		p := make([]any, len(cols))
		for i := range v {
			p[i] = &v[i]
		}
		if err := rows.Scan(p...); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%q", fmt.Sprintf("%T %v", v, v)))
	}
	return out
}

func run(t *testing.T, h db.Handle, q string, args ...any) {
	t.Helper()
	if _, err := h.Write.Exec(q, args...); err != nil {
		t.Fatal(err, q)
	}
}

func TestUpsertsMatchSQL(t *testing.T) {
	a := parityDB(t)
	b := parityDB(t)
	for _, d := range []*db.DB{a, b} {
		run(t, d.Main.Handle, "INSERT INTO setting (scope, key, value, created_at, updated_at, deleted_at) VALUES ('s','old','1',1,1,9)")
		run(t, d.Main.Handle, "INSERT INTO model_entry (platform_code, model_id, family, source, created_at, updated_at, deleted_at, max_input_tokens) VALUES ('p','bundled','f','bundled',1,1,9,5), ('p','plugin','f','sideload',1,1,9,5)")
		run(t, d.Main.Handle, "INSERT INTO mcp_server (name, command, description, created_at, updated_at) VALUES ('old','c','keep',1,1)")
		run(t, d.Main.Handle, "INSERT INTO middleware_rule (id, name, description, created_at, updated_at) VALUES (9001,'mine','d',1,1), (9002,'plugged','d',1,1)")
		run(t, d.Main.Handle, "INSERT INTO plugin_middleware_rule (package_id, entry_id, rule_key, middleware_rule_id) VALUES ('x','y','z',9002)")
	}
	// The new code.
	seven := int64(7)
	for _, k := range []string{"old", "new"} {
		if err := upsertSetting(a, "s", k, "v"); err != nil {
			t.Fatal(err)
		}
	}
	entries := []ModelEntry{}
	for _, id := range []string{"bundled", "plugin", "new"} {
		entries = append(entries, ModelEntry{PlatformCode: "p", ModelID: id, CanonicalModel: "C", Family: "F", Official: true, PriceData: "{}",
			Capabilities: []string{"x"}, ContextWindow: &seven, DisplayName: "n"})
	}
	for _, e := range entries {
		if err := upsertModel(a, e); err != nil {
			t.Fatal(err)
		}
	}
	servers := []McpServerRow{{Name: "old", Transport: "http", Command: "c2", ArgsJSON: "[1]", URL: "u", CreatedAt: 5, UpdatedAt: 6, Description: "new", EnvJSON: "", HeadersJSON: ""},
		{Name: "new", Transport: "stdio", CreatedAt: 5, UpdatedAt: 6, Description: "new"}}
	for _, r := range servers {
		if err := upsertMCP(a, r); err != nil {
			t.Fatal(err)
		}
	}
	cols := []any{"desc", "cond", "[]", "{}", int64(3), true, false}
	for _, name := range []string{"mine", "plugged", "fresh"} {
		if err := upsertRule(a, name, cols, true); err != nil {
			t.Fatal(err)
		}
	}
	// The old statements.
	for _, k := range []string{"old", "new"} {
		run(t, b.Main.Handle, `INSERT INTO setting (scope, key, value, created_at, updated_at) VALUES (?1, ?2, ?3, ?4, ?4)
			ON CONFLICT(scope, key) DO UPDATE SET value = ?3, updated_at = ?4, deleted_at = 0`, "s", k, "v", now())
	}
	for _, e := range entries {
		run(t, b.Main.Handle, `INSERT INTO model_entry (platform_code, model_id, canonical_model, family, version, predecessor,
			capabilities, builtin_tools_excluded, max_input_tokens, max_output_tokens, context_window, official, price_data,
			created_at, updated_at, deleted_at, display_name)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?14, 0, ?15)
			ON CONFLICT(platform_code, model_id) DO UPDATE SET canonical_model = ?3, family = ?4, version = ?5, predecessor = ?6,
			capabilities = ?7, builtin_tools_excluded = ?8, max_input_tokens = ?9, max_output_tokens = ?10, context_window = ?11,
			official = ?12, price_data = ?13, updated_at = ?14, display_name = ?15, deleted_at = 0
			WHERE EXISTS(SELECT 1 FROM model_entry t WHERE t.platform_code = excluded.platform_code
			AND t.model_id = excluded.model_id AND t.source = 'bundled')`,
			e.PlatformCode, e.ModelID, e.CanonicalModel, e.Family, e.Version, e.Predecessor, `["x"]`, "null",
			e.MaxInputTokens, e.MaxOutputTokens, e.ContextWindow, e.Official, e.PriceData, now(), e.DisplayName)
	}
	for _, r := range servers {
		env, _ := b.EncryptField(r.EnvJSON)
		headers, _ := b.EncryptField(r.HeadersJSON)
		run(t, b.Main.Handle, `INSERT INTO mcp_server
			(name, transport, command, args_json, env_json, url, headers_json, enabled_agents, created_at, updated_at, description)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11)
			ON CONFLICT(name) DO UPDATE SET transport=excluded.transport, command=excluded.command, args_json=excluded.args_json,
			env_json=excluded.env_json, url=excluded.url, headers_json=excluded.headers_json,
			enabled_agents=excluded.enabled_agents, updated_at=excluded.updated_at`,
			r.Name, r.Transport, r.Command, r.ArgsJSON, env, r.URL, headers, r.EnabledAgents, r.CreatedAt, r.UpdatedAt, r.Description)
	}
	run(t, b.Main.Handle, "UPDATE middleware_rule SET description = 'desc', conditions = 'cond', actions = '[]', applies_to = '{}', priority = 3, enabled = 1, is_builtin = 0, failed = 1, updated_at = ? WHERE id = 9001", now())
	for _, name := range []string{"plugged", "fresh"} {
		run(t, b.Main.Handle, `INSERT INTO middleware_rule (name, description, conditions, actions, applies_to, priority, enabled, is_builtin, failed, created_at, updated_at)
			VALUES (?1, 'desc', 'cond', '[]', '{}', 3, 1, 0, 1, ?2, ?2)`, name, now())
	}
	// Clock columns: only whether they were stamped.
	const at = "CASE WHEN updated_at > 100 THEN 'now' ELSE updated_at END, "
	const born = "CASE WHEN created_at > 100 THEN 'now' ELSE created_at END"
	for _, q := range []string{
		"SELECT scope, key, value, deleted_at, " + at + born + " FROM setting WHERE scope = 's' ORDER BY key",
		"SELECT platform_code, model_id, canonical_model, family, version, predecessor, capabilities, builtin_tools_excluded, max_input_tokens, max_output_tokens, context_window, official, price_data, deleted_at, display_name, source, " + at + born + " FROM model_entry ORDER BY model_id",
		"SELECT name, transport, command, args_json, env_json = '', url, enabled_agents, description, created_at, updated_at FROM mcp_server ORDER BY name",
		"SELECT name, description, conditions, actions, applies_to, priority, enabled, is_builtin, failed, user_modified, " + at + born + " FROM middleware_rule ORDER BY id",
	} {
		if old, got := dump(t, b.Main.Handle, q), dump(t, a.Main.Handle, q); !slices.Equal(old, got) || len(old) == 0 {
			t.Errorf("%.60s:\n old %v\n new %v", q, old, got)
		}
	}

	models, err := modelRows(a)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, m := range models {
		got = append(got, fmt.Sprint(m.PlatformCode, "|", m.ModelID, "|", m.CanonicalModel))
	}
	want := []string{}
	rows, err := a.Main.Read.Query("SELECT platform_code || '|' || model_id || '|' || lower(canonical_model) FROM model_entry WHERE deleted_at = 0 ORDER BY platform_code, model_id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		want = append(want, s)
	}
	if !slices.Equal(want, got) {
		t.Error("models", want, got)
	}
	mcp, err := mcpRows(a)
	if err != nil || len(mcp) != 2 || mcp[0].Name != "new" || mcp[1].Description != "keep" {
		t.Error("mcp", mcp, err)
	}
}

func TestGroupAttachMatchesSQL(t *testing.T) {
	d := parityDB(t)
	run(t, d.Platform.Handle, "INSERT INTO platform (id, name, deleted_at) VALUES (1,'a',0), (2,'b',0), (3,'c',8)")
	run(t, d.Platform.Handle, `INSERT INTO "group" (id, name, group_key) VALUES (1,'g','k')`)
	run(t, d.Platform.Handle, "INSERT INTO group_platform (group_id, platform_id, deleted_at, created_at, weight) VALUES (1,2,5,3,9)")
	before, err := ids(d.Platform.Writer.Platform)
	if err != nil || len(before) != 2 {
		t.Fatal(before, err)
	}
	delete(before, 2)
	for _, name := range []string{"g", "fresh"} {
		if err := ensureGroup(d, name, before); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"g|2|0|0|1|9|5|3", "fresh|2|0|0|1|1|5|now"}
	got := []string{}
	rows, err := d.Platform.Read.Query(`SELECT g.name || '|' || l.platform_id || '|' || l.deleted_at || '|' || l.priority || '|' || (l.updated_at > 100) || '|' || l.weight || '|' || l.level_priority || '|' ||
		CASE WHEN l.created_at > 100 THEN 'now' ELSE l.created_at END FROM group_platform l JOIN "group" g ON g.id = l.group_id ORDER BY l.id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	if !slices.Equal(want, got) {
		t.Error(want, got)
	}
	var mode, key string
	if err := d.Platform.Read.QueryRow(`SELECT routing_mode, group_key FROM "group" WHERE name = 'fresh'`).Scan(&mode, &key); err != nil || mode != `"load_balance"` || len(key) != 35 {
		t.Error("group", mode, key, err)
	}
}

func TestInsertPlatformRenamesAndKeepsFields(t *testing.T) {
	d := parityDB(t)
	row := obj([]byte(`{"name":"p","platform_type":"openai","base_url":"u","api_key":"k","enabled":true,"status":"disabled","sort_order":4,"tray_display":"x","manual_budgets":"[1]","quota_source":"manual","estimate_count":2,"est_balance_remaining":1.5}`))
	for range 2 {
		if err := insertPlatform(d, "p", row); err != nil {
			t.Fatal(err)
		}
	}
	got := dump(t, d.Platform.Handle, "SELECT platform_type, base_url, api_key, enabled, status, sort_order, tray_display, manual_budgets, quota_source, estimate_count, est_balance_remaining, deleted_at, available_models, endpoints FROM platform ORDER BY id")
	if len(got) != 2 || got[0] != got[1] {
		t.Error("rows differ", got)
	}
	var same int
	err := d.Platform.Read.QueryRow(`SELECT COUNT(*) FROM platform WHERE platform_type = '"openai"' AND base_url = 'u' AND api_key = 'k' AND enabled = 1 AND status = 'disabled' AND sort_order = 4
		AND tray_display = 'x' AND manual_budgets = '[1]' AND quota_source = 'manual' AND estimate_count = 2 AND est_balance_remaining = 1.5 AND available_models = '[]' AND endpoints = '[]'
		AND (name = 'p' OR (name LIKE 'p-________'))`).Scan(&same)
	if err != nil || same != 2 {
		t.Error("stored", same, err, got)
	}
}
