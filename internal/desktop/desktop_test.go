package desktop

import (
	"path/filepath"
	"testing"
)

func env(m map[string]string) (func(string) (string, bool), func(string, string), func(string)) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok },
		func(k, v string) { m[k] = v },
		func(k string) { delete(m, k) }
}

func TestPrepareIsolatesRealHome(t *testing.T) {
	m := map[string]string{"HOME": "/Users/someone", "CLAUDE_CONFIG_DIR": "/x", "CODEX_HOME": "/y"}
	get, set, unset := env(m)
	tmp := t.TempDir()
	port, err := prepare(get, set, unset, "/Users/someone", func() (string, error) { return tmp, nil })
	if err != nil || port != 19750 {
		t.Fatal(port, err)
	}
	if m["HOME"] != tmp || m["AIDOG_DB_MASTER_KEY_FILE"] != filepath.Join(tmp, ".aidog", "master.key") {
		t.Fatal(m)
	}
	if _, ok := m["CLAUDE_CONFIG_DIR"]; ok {
		t.Fatal(m)
	}
	if _, ok := m["CODEX_HOME"]; ok {
		t.Fatal(m)
	}
}

func TestPrepareRefusesUserPortAndHonoursReal(t *testing.T) {
	get, set, unset := env(map[string]string{"HOME": "/h", "AIDOG_SAMPLE_PORT": "9890"})
	if _, err := prepare(get, set, unset, "/h", nil); err == nil {
		t.Fatal("9890 accepted")
	}
	m := map[string]string{"HOME": "/h", "AIDOG_SAMPLE_REAL": "1", "AIDOG_SAMPLE_PORT": "19751"}
	get, set, unset = env(m)
	port, err := prepare(get, set, unset, "/h", nil)
	if err != nil || port != 19751 || m["HOME"] != "/h" || m["AIDOG_DB_MASTER_KEY_FILE"] != "" {
		t.Fatal(port, err, m)
	}
}
