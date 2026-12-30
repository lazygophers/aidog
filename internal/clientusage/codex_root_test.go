package clientusage

import (
	"os"
	"path/filepath"
	"testing"
)

// Without CODEX_HOME the Codex sessions are under ~/.codex, where Codex writes them.
func TestCodexSessionRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("CODEX_HOME", "")
	os.Unsetenv("CODEX_HOME")
	if got, _ := adapters["codex"].root(); got != filepath.Join(home, ".codex", "sessions") {
		t.Errorf("default root = %s", got)
	}
	t.Setenv("CODEX_HOME", filepath.Join(home, "elsewhere"))
	if got, _ := adapters["codex"].root(); got != filepath.Join(home, "elsewhere", "sessions") {
		t.Errorf("CODEX_HOME root = %s", got)
	}
}
