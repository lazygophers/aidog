package db

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// env isolates HOME and TMPDIR so no test can see the real key file or keychain.
func env(t *testing.T) (dir string) {
	t.Helper()
	home, tmp := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp) // os.TempDir on Windows
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", "")
	os.Unsetenv("AIDOG_DB_MASTER_KEY_FILE")
	old := keychainGet
	keychainGet = func() (string, bool, error) { return "", false, nil } // no entry: new install
	t.Cleanup(func() { keychainGet = old })
	dir = filepath.Join(home, ".aidog")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func openAll(t *testing.T, dir string) *DB {
	t.Helper()
	d, err := OpenAll(dir)
	if err != nil {
		t.Fatalf("OpenAll: %v", err)
	}
	if d == nil {
		t.Fatal("OpenAll returned nil")
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func writers(d *DB) map[string][2]Querier {
	return map[string][2]Querier{
		"aidog.db":        {d.Main.Write, d.Main.Read},
		"platform.db":     {d.Platform.Write, d.Platform.Read},
		"log.db":          {d.Log.Write, d.Log.Read},
		"client_usage.db": {d.ClientUsage.Write, d.ClientUsage.Read},
		"redaction.db":    {d.Redaction, d.Redaction},
	}
}

func TestFrozenReadWrite(t *testing.T) {
	for _, variant := range []string{"default", "page4096-hmac"} {
		t.Run(variant, func(t *testing.T) {
			dir := env(t)
			src := filepath.Join("..", "..", "testdata", "frozen-v0.1.22", variant)
			for from, to := range map[string]string{"master-key.bin": "master.key", "db-cipher.json": "db-cipher.json",
				"aidog.db": "aidog.db", "platform.db": "platform.db", "log.db": "log.db",
				"client_usage.db": "client_usage.db", "redaction.db": "redaction.db"} {
				b, err := os.ReadFile(filepath.Join(src, from))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, to), b, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			keychainGet = func() (string, bool, error) { t.Error("keychain touched"); return "", false, nil }
			d := openAll(t, dir)

			// enc1 values written by 0.1.22.
			var id int64
			var stored string
			must(t, d.Platform.Read.QueryRow("SELECT id, api_key FROM platform ORDER BY id LIMIT 1").Scan(&id, &stored))
			plain, err := d.DecryptField(stored)
			if err != nil || !strings.HasPrefix(plain, "sk-fixture-fake") {
				t.Fatalf("decrypt api_key = %q, %v", plain, err)
			}
			// GCM is deterministic for a given nonce: same bytes as 0.1.22 proves the Go format.
			raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, "enc1:"))
			block, _ := aes.NewCipher(d.key)
			gcm, _ := cipher.NewGCM(block)
			if got := encryptWithNonce(gcm, raw[:12], plain); got != stored {
				t.Errorf("re-encrypt differs from the 0.1.22 ciphertext: %s != %s", got, stored)
			}
			var envJSON string
			must(t, d.Main.Read.QueryRow("SELECT env_json FROM mcp_server WHERE env_json LIKE 'enc1:%' LIMIT 1").Scan(&envJSON))
			if p, err := d.DecryptField(envJSON); err != nil || !strings.Contains(p, "fake-token-123") {
				t.Errorf("decrypt env_json = %q, %v", p, err)
			}

			// zstd value written by 0.1.22.
			var body any
			must(t, d.Log.Read.QueryRow("SELECT request_body FROM proxy_log WHERE typeof(request_body)='blob' LIMIT 1").Scan(&body))
			text, err := DecodeLarge(body)
			if err != nil || len(text) < 4096 || !strings.HasPrefix(text, "{") {
				t.Fatalf("decode zstd body: len=%d err=%v", len(text), err)
			}

			// write through the writers, reopen, read back.
			enc, err := d.EncryptField("sk-go-written")
			must(t, err)
			_, err = d.Platform.Write.Exec("UPDATE platform SET api_key=? WHERE id=?", enc, id)
			must(t, err)
			_, err = d.Log.Write.Exec("UPDATE proxy_log SET request_body=?", CompressCol("request_body", text))
			must(t, err)
			for name, h := range writers(d) {
				if _, err := h[0].Exec("CREATE TABLE zz_go(x TEXT); INSERT INTO zz_go VALUES('go')"); err != nil {
					t.Fatalf("%s write: %v", name, err)
				}
			}
			must(t, d.Close())
			d = openAll(t, dir)
			for name, h := range writers(d) {
				var x string
				if err := h[1].QueryRow("SELECT x FROM zz_go").Scan(&x); err != nil || x != "go" {
					t.Errorf("%s read back = %q, %v", name, x, err)
				}
				if err := h[1].QueryRow("PRAGMA integrity_check").Scan(&x); err != nil || x != "ok" {
					t.Errorf("%s integrity = %q, %v", name, x, err)
				}
			}
			must(t, d.Platform.Read.QueryRow("SELECT api_key FROM platform WHERE id=?", id).Scan(&stored))
			if p, err := d.DecryptField(stored); err != nil || p != "sk-go-written" {
				t.Errorf("go enc1 read back = %q, %v", p, err)
			}
			var kind string
			must(t, d.Log.Read.QueryRow("SELECT typeof(request_body), request_body FROM proxy_log LIMIT 1").Scan(&kind, &body))
			if got, err := DecodeLarge(body); kind != "blob" || err != nil || got != text {
				t.Errorf("go zstd read back kind=%s err=%v", kind, err)
			}
		})
	}
}

// Separate temp files: a query routed to the wrong database fails with "no such table".
func TestRouting(t *testing.T) {
	d := openAll(t, env(t))
	all := writers(d)
	for name, h := range all {
		table := "only_" + strings.TrimSuffix(name, ".db")
		_, err := h[0].Exec("CREATE TABLE " + table + "(x)")
		must(t, err)
		for other, o := range all {
			var n int
			err := o[1].QueryRow("SELECT count(*) FROM " + table).Scan(&n)
			if other == name && err != nil {
				t.Errorf("%s own table: %v", name, err)
			}
			if other != name && (err == nil || !strings.Contains(err.Error(), "no such table")) {
				t.Errorf("%s sees table of %s: %v", other, name, err)
			}
		}
	}
	if _, err := d.Main.Read.Exec("CREATE TABLE ro(x)"); err == nil {
		t.Error("read handle accepted a write")
	}
	// New databases get the default config written next to them.
	b, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".aidog", "db-cipher.json"))
	if err != nil || string(b) != "{\n  \"page_size\": 16384,\n  \"hmac_off\": true\n}" {
		t.Errorf("db-cipher.json = %q, %v", b, err)
	}
}

func TestCipherConfig(t *testing.T) {
	// Bad config: existing files open with detected params, config is left alone.
	dir := env(t)
	d := openAll(t, dir)
	_, err := d.Main.Write.Exec("CREATE TABLE a(x)")
	must(t, err)
	must(t, d.Close())
	cfg := filepath.Join(dir, "db-cipher.json")
	for _, bad := range []string{"{", `{"page_size":8192,"hmac_off":true}`, `{"page_size":4096}`} {
		must(t, os.WriteFile(cfg, []byte(bad), 0o600))
		d = openAll(t, dir)
		var n int
		must(t, d.Main.Read.QueryRow("SELECT count(*) FROM a").Scan(&n))
		must(t, d.Close())
		if b, _ := os.ReadFile(cfg); string(b) != bad {
			t.Errorf("config %q rewritten to %q", bad, b)
		}
	}
}

func TestRefusesPlaintextAndJournal(t *testing.T) {
	for name, content := range map[string]string{
		"aidog.db":                           "SQLite format 3\x00 plaintext",
		"log.db.aidog-cipher-migration.json": "{}",
	} {
		dir := env(t)
		must(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
		d, err := OpenAll(dir)
		if err == nil {
			t.Errorf("%s: OpenAll succeeded", name)
			if d != nil {
				d.Close()
			}
		}
		if b, _ := os.ReadFile(filepath.Join(dir, name)); string(b) != content {
			t.Errorf("%s was modified", name)
		}
	}
}

func TestMasterKeyOrder(t *testing.T) {
	dir := env(t)
	fill := func(b byte) []byte { return []byte(strings.Repeat(string(rune(b)), 32)) }
	check := func(step string, want []byte) {
		t.Helper()
		got, err := resolveMasterKey()
		if err != nil || string(got) != string(want) {
			t.Fatalf("%s: key=%x err=%v", step, got, err)
		}
	}
	home := filepath.Join(dir, "master.key")

	// keychain read error: no new key.
	keychainGet = func() (string, bool, error) { return "", false, os.ErrPermission }
	if _, err := resolveMasterKey(); err == nil {
		t.Fatal("keychain error must not generate a key")
	}
	if _, err := os.Stat(home); err == nil {
		t.Fatal("key file created despite keychain error")
	}
	// keychain entry: exported to the file.
	keychainGet = func() (string, bool, error) { return base64.StdEncoding.EncodeToString(fill('k')), true, nil }
	check("keychain", fill('k'))
	if b, _ := os.ReadFile(home); string(b) != string(fill('k')) {
		t.Fatal("keychain key not installed")
	}
	// file beats keychain.
	keychainGet = func() (string, bool, error) { t.Fatal("keychain touched"); return "", false, nil }
	must(t, os.WriteFile(home, fill('f'), 0o600))
	check("home file", fill('f'))
	// temp test key beats home file (debug-build shortcut, go test only).
	must(t, os.WriteFile(filepath.Join(os.TempDir(), "aidog-db-test-master.key"), fill('t'), 0o600))
	check("tmp file", fill('t'))
	// env beats everything and creates a missing file 0600.
	p := filepath.Join(t.TempDir(), "k")
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", p)
	made, err := resolveMasterKey()
	must(t, err)
	if st, err := os.Stat(p); err != nil || st.Size() != 32 || runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 || len(made) != 32 {
		t.Fatalf("env key file: %v %v", st, err)
	}
	must(t, os.WriteFile(p, []byte("short"), 0o600))
	if _, err := resolveMasterKey(); err == nil {
		t.Fatal("short key accepted")
	}
}

func TestNewInstallGeneratesKeyFile(t *testing.T) {
	dir := env(t)
	keychainGet = func() (string, bool, error) { return "", false, nil }
	k, err := resolveMasterKey()
	must(t, err)
	if b, _ := os.ReadFile(filepath.Join(dir, "master.key")); len(k) != 32 || string(b) != string(k) {
		t.Fatalf("key not persisted: %d", len(b))
	}
}

func TestFieldAndColumnRules(t *testing.T) {
	d := &DB{key: []byte(strings.Repeat("a", 32))}
	for _, s := range []string{"", "enc1:xyz"} {
		if got, err := d.EncryptField(s); err != nil || got != s {
			t.Errorf("EncryptField(%q) = %q, %v", s, got, err)
		}
	}
	if got, err := d.DecryptField("plain"); err != nil || got != "plain" {
		t.Errorf("plaintext compat = %q, %v", got, err)
	}
	for _, s := range []string{"enc1:!!", "enc1:AAAA", "enc1:" + strings.Repeat("A", 44)} {
		if _, err := d.DecryptField(s); err == nil {
			t.Errorf("DecryptField(%q) accepted", s)
		}
	}
	long := strings.Repeat("abc", 4096)
	for _, c := range []struct {
		col, v string
		blob   bool
	}{{"request_body", long, true}, {"request_body", long[:4095], false}, {"model", long, false}, {"field_trace", long, false}} {
		if _, ok := CompressCol(c.col, c.v).([]byte); ok != c.blob {
			t.Errorf("CompressCol(%s, %d) blob = %v", c.col, len(c.v), ok)
		}
	}
	if s, err := DecodeLarge(nil); err != nil || s != "" {
		t.Errorf("null = %q, %v", s, err)
	}
	for _, v := range []any{[]byte("not zstd"), []byte{0x28, 0xB5, 0x2F, 0xFD, 1}, int64(1)} {
		if _, err := DecodeLarge(v); err == nil {
			t.Errorf("DecodeLarge(%v) accepted", v)
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
