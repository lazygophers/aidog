package clientusage

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb"
)

// open5 opens the databases under a temporary HOME with one client switched on.
func open5(t *testing.T, code string) (*db.DB, string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", filepath.Join(home, ".aidog", "master.key"))
	d, err := db.OpenAll(filepath.Join(home, ".aidog"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	allow(t, d, code)
	root, _ := adapters[code].root()
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	return d, root
}

func allow(t *testing.T, d *db.DB, codes ...string) {
	t.Helper()
	on := map[string]bool{}
	for _, c := range codes {
		on[c] = true
	}
	if err := saveSetting(d, "client_usage_consent", Consent{Asked: true, Enabled: on}); err != nil {
		t.Fatal(err)
	}
}

func put(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func claudeLine(id string) string {
	return fmt.Sprintf(`{"type":"assistant","sessionId":"s","timestamp":"2026-11-19T08:00:00Z","message":{"id":"%s","model":"m","usage":{"input_tokens":1,"output_tokens":1}}}`, id)
}

func stored(t *testing.T, d *db.DB) []*usagedb.ClientCall {
	t.Helper()
	rows, err := d.ClientUsage.Reader.ClientCall.Query().All(db.Bg)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func imported(t *testing.T, d *db.DB, code string) {
	t.Helper()
	if err := runImport(d, []string{code}, false); err != nil {
		t.Fatal(err)
	}
}

// whileWaiting runs f up to the scanning lock, changes the world, then lets f go on.
func whileWaiting(f, change func()) {
	scanning.Lock()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	time.Sleep(300 * time.Millisecond)
	change()
	scanning.Unlock()
	<-done
}

func TestSwitchedOffWhileQueued(t *testing.T) {
	for _, c := range []struct {
		name string
		run  func(t *testing.T, d *db.DB, root, path string)
	}{
		{"import", func(t *testing.T, d *db.DB, _, _ string) { imported(t, d, "claude_code") }},
		{"watcher", func(_ *testing.T, d *db.DB, dir, path string) {
			pending.Lock()
			pending.at[path] = 0
			pending.Unlock()
			processDue(d, []root{{"claude_code", dir}})
		}},
		{"align", func(_ *testing.T, d *db.DB, _, _ string) { AlignOnce(d) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, dir := open5(t, "claude_code")
			path := filepath.Join(dir, "a.jsonl")
			put(t, path, claudeLine("m1"))
			imported(t, d, "claude_code")
			put(t, path, claudeLine("m1"), claudeLine("m2"))
			whileWaiting(func() { c.run(t, d, dir, path) }, func() { allow(t, d) })
			if n := len(stored(t, d)); n != 1 {
				t.Errorf("%d calls, want 1: the file was read after the switch went off", n)
			}
		})
	}
}

// A file that is back before its deletion is handled keeps its statistics.
func TestRecreatedWhileDeleteQueued(t *testing.T) {
	d, dir := open5(t, "claude_code")
	path := filepath.Join(dir, "a.jsonl")
	put(t, path, claudeLine("m1"))
	imported(t, d, "claude_code")
	os.Remove(path)
	whileWaiting(func() {
		pending.Lock()
		pending.at[path] = 0
		pending.Unlock()
		processDue(d, []root{{"claude_code", dir}})
	}, func() { put(t, path, claudeLine("m1"), claudeLine("m2")) })
	if n := len(stored(t, d)); n != 2 {
		t.Errorf("%d calls, want 2", n)
	}
	os.Remove(path)
	if n := AlignOnce(d); n != 1 || len(stored(t, d)) != 0 {
		t.Errorf("deleted file: %d changes, %d calls left", n, len(stored(t, d)))
	}
}

// A file that exists but cannot be accessed keeps its statistics.
func TestInaccessibleFileKeepsStatistics(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs file permissions")
	}
	d, root := open5(t, "claude_code")
	dir := filepath.Join(root, "p")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "a.jsonl")
	put(t, path, claudeLine("m1"), claudeLine("m2"))
	imported(t, d, "claude_code")
	os.Chmod(dir, 0) // stat fails
	AlignOnce(d)
	os.Chmod(dir, 0o755)
	if n := len(stored(t, d)); n != 2 {
		t.Errorf("no directory access: %d calls, want 2", n)
	}
	put(t, path, claudeLine("m3")) // shorter: read again from the start
	os.Chmod(path, 0)              // stat works, open fails
	AlignOnce(d)
	os.Chmod(path, 0o644)
	if n := len(stored(t, d)); n != 2 {
		t.Errorf("unreadable rewritten file: %d calls, want 2", n)
	}
	AlignOnce(d)
	if n := len(stored(t, d)); n != 1 {
		t.Errorf("readable again: %d calls, want 1", n)
	}
}

func TestCodexModelAcrossScans(t *testing.T) {
	turn := func(model string) string { return `{"type":"turn_context","payload":{"model":"` + model + `"}}` }
	count := func(in int) string {
		return fmt.Sprintf(`{"timestamp":"2026-11-19T08:00:00Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":%d,"cached_input_tokens":2,"output_tokens":3,"reasoning_output_tokens":1}}}}`, in)
	}
	d, root := open5(t, "codex")
	if _, err := d.Main.Write.Exec(`INSERT INTO model_entry (platform_code, model_id, price_data) VALUES ('openai', 'new', '{"price":{"input":0.001,"output":0.002}}')`); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "a.jsonl")
	// The last turn_context is further back than one read of the search.
	lines := []string{turn("old"), count(1), turn("new"), `{"type":"other","payload":"turn_context ` + strings.Repeat("x", 200<<10) + `"}`}
	put(t, path, lines...)
	imported(t, d, "codex")
	put(t, path, append(lines, count(2))...)
	imported(t, d, "codex")
	rows := stored(t, d)
	if len(rows) != 2 || rows[0].Model != "old" || rows[1].Model != "new" || rows[1].Cost == nil {
		t.Errorf("calls = %v", rows)
	}
}
