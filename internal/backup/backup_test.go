package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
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

func TestSettingsDefaultsAndMigration(t *testing.T) {
	d, _ := testDB(t)
	if s := Load(d); !s.Enabled || s.IntervalHours != 24 || s.RetentionDays != 7 || s.DefaultsVersion != 1 {
		t.Fatalf("fresh: %+v", s)
	}
	// Rows from before the version field had the old default enabled=false.
	if err := db.SetSetting(d, "backup", "settings", `{"enabled":false,"interval_hours":0,"retention_days":500}`); err != nil {
		t.Fatal(err)
	}
	router.InvalidateSettings(d)
	if s := Load(d); !s.Enabled || s.IntervalHours != 0 || s.sanitized().IntervalHours != 24 || s.sanitized().RetentionDays != 7 {
		t.Fatalf("old: %+v", s)
	}
}

func TestNextWake(t *testing.T) {
	s := Settings{Enabled: true, IntervalHours: 2}
	for _, c := range []struct {
		last  int64
		first bool
		want  time.Duration
	}{{0, true, time.Minute}, {0, false, 0}, {1_000_000, true, 2*time.Hour - 500*time.Second}, {-7, false, 0}} {
		s.LastBackupAt = c.last
		if got := nextWake(s, 1_500_000, c.first); got != c.want {
			t.Error(c, got)
		}
	}
	s.Enabled = false
	if got := nextWake(s, 0, true); got != 0 {
		t.Error("off", got)
	}
}

func TestCanonicalIsSerdeForm(t *testing.T) {
	got, err := canonical([]byte(`{"z":1.50,"a":[1E2,-0,0.000001,1e16,18446744073709551615,"<\u2028\b\u0001\/"]}`))
	want := "{\"z\":1.5,\"a\":[100.0,-0.0,1e-6,1e16,18446744073709551615,\"<\u2028\\b\\u0001/\"]}"
	if err != nil || string(got) != want {
		t.Fatal(string(got), err)
	}
}

func TestRunBackupWritesVerifiableContainer(t *testing.T) {
	d, home := testDB(t)
	put(t, filepath.Join(home, ".codex", "config.toml"), "model = 1\n")
	put(t, filepath.Join(home, ".claude", "settings.json"), "{}")
	put(t, filepath.Join(home, ".aidog", "settings.gk.json"), "{\"g\":1}")
	put(t, filepath.Join(home, ".agents", ".skill-lock.json"), `{"version":3,"skills":{"demo":{}}}`)
	put(t, filepath.Join(home, ".claude", "skills", "demo", "SKILL.md"), "x")
	key, err := d.EncryptField("sk-secret")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Platform.Write.Exec(`INSERT INTO platform (id, name, platform_type, base_url, api_key, extra, created_at, updated_at)
		VALUES (1, 'p1', 'openai', 'http://x', ?, '{"_ui_collapsed":true,"a":1}', 1, 1)`, key); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO "group" (id, name, group_key, routing_mode, created_at, updated_at) VALUES (1, 'g', 'gk', 'failover', 1, 1)`,
		`INSERT INTO group_platform (group_id, platform_id, created_at, updated_at) VALUES (1, 1, 1, 1)`,
	} {
		if _, err := d.Platform.Write.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.SetSetting(d, "global", "workbench_enabled", "true"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetSetting(d, "ui", "aidog.lastNav", "logs"); err != nil {
		t.Fatal(err)
	}
	r := RunNow(d)
	if !r.OK || r.Path == nil || r.Error != nil {
		t.Fatalf("%+v %v", r, r.Error)
	}
	file, err := os.ReadFile(*r.Path)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := decrypt(file)
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		Manifest struct {
			Scopes   []string
			Checksum string
		}
		Platform       []map[string]any
		GroupPlatform  [][]string `json:"group_platform"`
		Setting        [][]string
		CodexGlobal    string                        `json:"codex_global"`
		ClaudeSettings []struct{ Name, Text string } `json:"claude_code_group_settings"`
		Skills         []struct {
			Name   string
			Agents []struct {
				Display string
				Enabled bool
			}
		}
	}
	if err := json.Unmarshal(plain, &p); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(strings.Replace(string(plain), p.Manifest.Checksum, "", 1)))
	if hex.EncodeToString(sum[:]) != p.Manifest.Checksum || len(p.Manifest.Scopes) != 7 {
		t.Fatal("manifest", p.Manifest)
	}
	if p.Platform[0]["api_key"] != "sk-secret" || p.Platform[0]["extra"].(map[string]any)["_ui_collapsed"] != nil ||
		p.GroupPlatform[0][0] != "g" || p.CodexGlobal != "model = 1\n" || p.ClaudeSettings[0].Name != "gk" ||
		p.Skills[0].Name != "demo" || p.Skills[0].Agents[0].Display != "Claude Code" || !p.Skills[0].Agents[0].Enabled || p.Skills[0].Agents[1].Enabled {
		t.Fatal(string(plain))
	}
	for _, s := range p.Setting {
		if s[1] == "workbench_enabled" || s[0] == "ui" {
			t.Fatal("internal setting exported", s)
		}
	}
	if s := Load(d); s.LastBackupAt == 0 || s.LastBackupError != "" {
		t.Fatalf("%+v", s)
	}
}

func TestFailedBackupRecordsTheError(t *testing.T) {
	d, home := testDB(t)
	put(t, filepath.Join(home, ".aidog", "backups"), "a file where the directory goes")
	r := RunNow(d)
	if r.OK || r.Error == nil || !strings.HasPrefix(*r.Error, "create backup dir: ") {
		t.Fatalf("%+v", r)
	}
	if s := Load(d); s.LastBackupError != *r.Error || s.LastBackupAt != 0 {
		t.Fatalf("%+v", s)
	}
}

func TestCleanupRemovesOnlyExpiredContainers(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-10 * 24 * time.Hour)
	for _, n := range []string{"old.aidogx", "new.aidogx", "old.txt"} {
		put(t, filepath.Join(dir, n), "x")
		if strings.HasPrefix(n, "old") {
			if err := os.Chtimes(filepath.Join(dir, n), old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	if n := cleanup(dir, 7); n != 1 {
		t.Fatal(n)
	}
	left, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(left) != 2 {
		t.Fatal(left)
	}
}
