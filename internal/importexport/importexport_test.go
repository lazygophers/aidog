package importexport

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lazygophers/aidog/internal/backup"
	"github.com/lazygophers/aidog/internal/db"
)

func testDB(t *testing.T) (*db.DB, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	d, err := db.OpenAll(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	return d, home
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func text(t *testing.T, h *sql.DB, query string, args ...any) string {
	t.Helper()
	var s sql.NullString
	if err := h.QueryRow(query, args...).Scan(&s); err != nil && err != sql.ErrNoRows {
		t.Fatal(query, err)
	}
	return s.String
}

func mustExec(t *testing.T, h *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := h.Exec(query, args...); err != nil {
		t.Fatal(query, err)
	}
}

func asJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

var allScopes = []string{scopePlatform, scopeGroup, scopeGroupPlatform, scopeSetting, scopeCodex, scopeClaudeCode, scopeMCP, scopeMiddleware, scopeModelPrice}

// source fills a database with one row of every exported kind.
func source(t *testing.T) (*db.DB, string) {
	t.Helper()
	d, home := testDB(t)
	if _, err := ImportPlatforms(d, "seed", []any{map[string]any{
		"name": "p1", "platform_type": "openai", "base_url": "http://127.0.0.1:1/v1", "api_key": "sk-fake",
		"models": map[string]any{"default": "m1"}, "extra": map[string]any{"a": "b"},
	}}, nil, "g1"); err != nil {
		t.Fatal(err)
	}
	mustExec(t, d.Main.Write, "INSERT INTO setting (scope, key, value, created_at, updated_at) VALUES ('x', 'y', '{\"k\":1}', 1, 1), ('global', 'workbench_enabled', 'true', 1, 1)")
	mustExec(t, d.Main.Write, "INSERT INTO mcp_server (name, transport, command, args_json, env_json, url, headers_json, enabled_agents, created_at, updated_at) VALUES ('s', 'stdio', 'run', '[]', '{\"K\":\"v\"}', '', '{}', '', 1, 1)")
	mustExec(t, d.Main.Write, "INSERT INTO middleware_rule (name, description, conditions, actions, applies_to, priority, enabled, is_builtin, failed, created_at, updated_at) VALUES ('mine', '', '{\"kind\":\"leaf\",\"target\":\"request_body\",\"match_type\":\"exact\",\"pattern\":\"z\"}', '[]', '{}', 3, 1, 0, 0, 1, 1)")
	mustExec(t, d.Main.Write, "INSERT INTO model_entry (platform_code, model_id, canonical_model, price_data, created_at, updated_at) VALUES ('openai', 'm-x', 'M-X', '{}', 1, 1)")
	put(t, filepath.Join(home, ".codex", "config.toml"), "model = \"a\"\n")
	put(t, filepath.Join(home, ".claude", "settings.json"), "{\"new\":1}")
	gk := text(t, d.Platform.Read, `SELECT group_key FROM "group" WHERE name = 'g1'`)
	put(t, filepath.Join(home, ".aidog", "settings."+gk+".json"), "{\"g\":1}")
	return d, gk
}

func TestExportImportRoundTrip(t *testing.T) {
	src, gk := source(t)
	path := filepath.Join(t.TempDir(), "x.aidogx")
	if err := ExportToFile(src, allScopes, path, nil); err != nil {
		t.Fatal(err)
	}
	dst, home := testDB(t)
	// $CODEX_HOME is not created: the import fails without it.
	put(t, filepath.Join(home, ".codex", "config.toml"), "old")
	put(t, filepath.Join(home, ".claude", "settings.json"), "{\"old\":1}")
	preview, err := PreviewFile(dst, path)
	if err != nil {
		t.Fatal(err)
	}
	if got := preview.Counts; got["platform"] != 1 || got["group"] != 1 || got["mcp"] != 1 || got["claude_code"] != 2 {
		t.Fatal("counts", got)
	}
	if got := asJSON(preview.Conflicts); !strings.Contains(got, "claude_code_global") {
		t.Fatal("conflicts", got)
	}
	report, err := ImportFile(dst, path, nil, nil)
	if err != nil || len(report.Errors) != 0 {
		t.Fatal(err, report.Errors)
	}
	for _, c := range []struct {
		h     *sql.DB
		query string
		want  string
	}{
		{dst.Platform.Read, "SELECT api_key || ' ' || models || ' ' || platform_type FROM platform WHERE name = 'p1'", "sk-fake {\"default\":[\"m1\"]} \"openai\""},
		{dst.Platform.Read, `SELECT group_key FROM "group" WHERE name = 'g1'`, gk},
		{dst.Platform.Read, "SELECT COUNT(*) FROM group_platform", "1"},
		{dst.Main.Read, "SELECT value FROM setting WHERE scope = 'x'", "{\"k\":1}"},
		{dst.Main.Read, "SELECT COUNT(*) FROM setting WHERE key = 'workbench_enabled'", "0"},
		{dst.Main.Read, "SELECT command FROM mcp_server WHERE name = 's'", "run"},
		{dst.Main.Read, "SELECT priority FROM middleware_rule WHERE name = 'mine'", "3"},
		{dst.Main.Read, "SELECT canonical_model FROM model_entry WHERE model_id = 'm-x'", "m-x"},
	} {
		if got := text(t, c.h, c.query); got != c.want {
			t.Errorf("%s: got %q want %q", c.query, got, c.want)
		}
	}
	env, err := dst.DecryptField(text(t, dst.Main.Read, "SELECT env_json FROM mcp_server"))
	if err != nil || env != "{\"K\":\"v\"}" {
		t.Error("env", env, err)
	}
	for file, want := range map[string]string{
		".claude/settings.json": "{\"new\":1}", ".claude/settings.json.aidogbak": "{\"old\":1}",
		".codex/config.toml": "model = \"a\"\n", ".aidog/settings." + gk + ".json": "{\"g\":1}",
	} {
		if got, _ := os.ReadFile(filepath.Join(home, file)); string(got) != want {
			t.Errorf("%s: %q", file, got)
		}
	}
}

func TestDecisionsSelectionAndRefusals(t *testing.T) {
	d, gk := source(t)
	path := filepath.Join(t.TempDir(), "x.aidogx")
	if err := ExportToFile(d, allScopes, path, nil); err != nil {
		t.Fatal(err)
	}
	report, err := ImportFile(d, path, []Decision{
		{Scope: scopeGroup, Key: gk, Kind: "rename", NewKey: "renamed"},
		{Scope: scopeSetting, Key: "x:y", Kind: "skip"},
	}, Selection{{scopeGroup, gk}: true, {scopeSetting, "x:y"}: true, {scopePlatform, "idx:0"}: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := asJSON(report); got != `{"applied":{"group":1,"platform":1},"skipped":{"setting":1},"errors":[]}` {
		t.Fatal(got)
	}
	if got := text(t, d.Platform.Read, `SELECT name FROM "group" WHERE group_key = ?`, gk); got != "renamed" {
		t.Error("group", got)
	}
	// A taken platform name gets a suffix.
	if got := text(t, d.Platform.Read, "SELECT COUNT(*) FROM platform WHERE name LIKE 'p1-________'"); got != "1" {
		t.Error("suffix", got)
	}
	// export_to_file honours the selection.
	if err := ExportToFile(d, allScopes, path, Selection{{scopeSetting, "x:y"}: true}); err != nil {
		t.Fatal(err)
	}
	preview, err := PreviewFile(d, path)
	if err != nil || asJSON(preview.Counts) != `{"setting":1}` {
		t.Fatal(asJSON(preview.Counts), err)
	}
}

func TestOldAndForeignRows(t *testing.T) {
	d, _ := testDB(t)
	doc := payload{
		Manifest: Manifest{FormatVersion: 1, Scopes: []string{}},
		Platform: []json.RawMessage{[]byte(`{"name":"old","platform_type":"openai","extra":"{\"z\":1}","breaker_failure_threshold":4}`)},
		Setting:  [][3]string{{"mitm", "ca", "1"}, {"cc_proxy_auth", "k", "1"}},
		Middleware: []json.RawMessage{[]byte(`{"id":1,"name":"plug","conditions":{"kind":"leaf","target":"model","match_type":"exact","pattern":"a"},"is_plugin":true}`),
			[]byte(`{"id":2,"name":"bad"}`)},
		MCP:           []json.RawMessage{[]byte(`{"id":1}`)},
		GroupPlatform: [][2]string{{"nope", "old"}},
	}
	plain, err := doc.sealed()
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := backup.Encrypt(plain)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "old.aidogx")
	put(t, path, string(sealed))
	report, err := ImportFile(d, path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"link nope↔old: relink: missing group/platform: nope / old", "mcp parse: missing field `name`",
		"middleware「plug」: plugin middleware rules cannot be imported", "middleware parse: missing field `conditions`"}
	if asJSON(report.Errors) != asJSON(want) {
		t.Fatal(asJSON(report.Errors))
	}
	if got := text(t, d.Platform.Read, "SELECT extra || '|' || models || endpoints FROM platform"); got != `{"z":1,"breaker":{"failure_threshold":4,"half_open_max":0}}|{}[]` {
		t.Error(got)
	}
	if got := text(t, d.Main.Read, "SELECT COUNT(*) FROM setting WHERE scope IN ('mitm', 'cc_proxy_auth')"); got != "0" {
		t.Error("mitm", got)
	}
	// Tampering with the plaintext breaks the checksum.
	bad := strings.Replace(string(plain), `"name":"old"`, `"name":"new"`, 1)
	sealed, _ = backup.Encrypt([]byte(bad))
	put(t, path, string(sealed))
	if _, err := PreviewFile(d, path); err == nil || !strings.HasPrefix(err.Error(), "checksum mismatch: stored ") {
		t.Fatal(err)
	}
	if _, err := PreviewFile(d, path+".none"); err == nil || !strings.HasPrefix(err.Error(), "read import file: ") || !strings.HasSuffix(err.Error(), " (os error 2)") {
		t.Fatal(err)
	}
}

func TestImportPlatformsGroupsTheNewRows(t *testing.T) {
	d, _ := testDB(t)
	row := map[string]any{"name": "a", "platform_type": "openai"}
	for range 2 {
		if _, err := ImportPlatforms(d, "sub2api-import", []any{row}, nil, "sub2api"); err != nil {
			t.Fatal(err)
		}
	}
	got := text(t, d.Platform.Read, `SELECT COUNT(*) || ' ' || COUNT(DISTINCT group_id) FROM group_platform`)
	key := text(t, d.Platform.Read, `SELECT group_key FROM "group" WHERE name = 'sub2api'`)
	if got != "2 1" || len(key) != 35 || !strings.HasPrefix(key, "gk_") {
		t.Fatal(got, key)
	}
}

func TestCcswitch(t *testing.T) {
	_, home := testDB(t)
	dir := filepath.Join(home, ".cc-switch")
	if det, err := Detect(nil); err != nil || asJSON(det) != `{"found":false,"path":`+asJSON(dir)+`,"sourceType":"none","providerCount":0}` {
		t.Fatal(asJSON(det), err)
	}
	if _, err := Read(nil); err == nil || err.Error() != "cc-switch 配置未检测到（探测路径："+dir+"）" {
		t.Fatal(err)
	}
	put(t, filepath.Join(dir, "config.json"), `{"claudeConfig":{"providers":[{"name":"c","settingsConfig":{"env":{"ANTHROPIC_BASE_URL":"u","ANTHROPIC_AUTH_TOKEN":"","ANTHROPIC_API_KEY":"k"}}}]},"codexConfig":{"providers":[{"id":"x","websiteUrl":"w"}]}}`)
	if det, err := Detect(nil); err != nil || det.SourceType != "json" || det.ProviderCount != 2 {
		t.Fatal(asJSON(det), err)
	}
	file := filepath.Join(dir, "config.json")
	got, err := Read(&file)
	want := `{"sourceType":"json","path":` + asJSON(file) + `,"providers":[{"id":"json-claude-0","appType":"claude","name":"c","settingsConfig":{"env":{"ANTHROPIC_BASE_URL":"u","ANTHROPIC_AUTH_TOKEN":"","ANTHROPIC_API_KEY":"k"}},"websiteUrl":null,"detectedBaseUrl":"u","detectedApiKey":"k","codexConfigParsed":null},{"id":"x","appType":"codex","name":"unnamed","settingsConfig":null,"websiteUrl":"w","detectedBaseUrl":null,"detectedApiKey":null,"codexConfigParsed":null}]}`
	if err != nil || asJSON(got) != want {
		t.Fatal(asJSON(got), err)
	}

	h, err := sql.Open("sqlite3", filepath.Join(dir, "cc-switch.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	mustExec(t, h, "CREATE TABLE providers (id TEXT, app_type TEXT, name TEXT, settings_config TEXT, website_url TEXT, sort_index INTEGER)")
	config := "model = 'm' # c\nmodel_provider = \"p\"\n[model_providers.other]\nbase_url = \"no\"\n[model_providers.p]\nbase_url = \"http://h/#v1\"\nwire_api = responses # c\nname = \"P\"\n"
	mustExec(t, h, "INSERT INTO providers VALUES ('1', 'codex', 'n', ?, NULL, 1), ('2', 'gemini', 'g', '{}', NULL, 1), ('3', 'claude', 'bad', 'not json', 'w', 2)",
		asJSON(map[string]any{"auth": map[string]any{"OPENAI_API_KEY": "sk"}, "config": config}))
	if det, err := Detect(nil); err != nil || det.SourceType != "sqlite" || det.ProviderCount != 2 {
		t.Fatal(asJSON(det), err)
	}
	got, err = Read(&dir)
	if err != nil || len(got.Providers) != 2 || got.Providers[0].ID != "3" || string(got.Providers[0].Settings) != "null" {
		t.Fatal(asJSON(got), err)
	}
	p := got.Providers[1]
	if asJSON(p.CodexSettings) != `{"model":"m","modelProvider":"p","baseUrl":"http://h/#v1","wireApi":"responses","providerName":"P"}` || *p.APIKey != "sk" || *p.BaseURL != "http://h/#v1" || p.Website != nil {
		t.Fatal(asJSON(p))
	}
}

func TestSkillsImportOnlyAdds(t *testing.T) {
	var calls []string
	old := npx
	npx = func(dir string, args ...string) (string, error) {
		calls = append(calls, dir+" "+strings.Join(args, " "))
		return "boom\n", nil
	}
	defer func() { npx = old }()
	report := Report{Applied: map[string]int{}, Errors: []string{}}
	importSkills([]skillEntry{{Name: "n", Source: "src", Scope: skillScope{Kind: "global"},
		Agents: []agentState{{"Claude Code", true}, {"Codex", false}, {"Nope", true}}}}, &report)
	if asJSON(calls) != `[" --yes skills add src -s n -a claude-code -g -y"]` {
		t.Fatal(asJSON(calls))
	}
	if asJSON(report.Errors) != `["skill「n」unknown agent「Nope」"]` || report.Applied["skills"] != 1 {
		t.Fatal(asJSON(report))
	}
}
