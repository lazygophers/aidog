package db

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Samples written by the frozen v0.1.22 kernel (testdata/frozen-v0.1.22/README.md).
// redaction.db is always SQLCipher defaults (page 4096, HMAC on): 0.1.22 opens it with PRAGMA key only.
type dbHandle struct{ *sql.DB }

var frozenDBs = []string{"aidog.db", "platform.db", "log.db", "client_usage.db", "redaction.db"}

func frozenOpenAll(t *testing.T, variant string) map[string]*dbHandle {
	t.Helper()
	src := filepath.Join("..", "..", "testdata", "frozen-v0.1.22", variant)
	tmp := t.TempDir() // work on a copy: opening in WAL mode writes -wal/-shm next to the file
	var cfg struct {
		PageSize int  `json:"page_size"`
		HmacOff  bool `json:"hmac_off"`
	}
	raw, err := os.ReadFile(filepath.Join(src, "db-cipher.json"))
	if err != nil {
		t.Fatalf("read db-cipher.json: %v", err)
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	key, err := os.ReadFile(filepath.Join(src, "master-key.bin"))
	if err != nil {
		t.Fatalf("read master-key.bin: %v", err)
	}
	out := map[string]*dbHandle{}
	for _, f := range frozenDBs {
		b, err := os.ReadFile(filepath.Join(src, f))
		if err != nil {
			t.Fatalf("read sample %s: %v", f, err)
		}
		p := filepath.Join(tmp, f)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		page, hmacOff := cfg.PageSize, cfg.HmacOff
		if f == "redaction.db" {
			page, hmacOff = 4096, false
		}
		d, err := Open(p, key, page, hmacOff)
		if err != nil {
			t.Fatalf("%s/%s: %v", variant, f, err)
		}
		t.Cleanup(func() { d.Close() })
		out[f] = &dbHandle{d}
	}
	return out
}

func TestFrozenSamplesIntegrity(t *testing.T) {
	for _, variant := range []string{"default", "page4096-hmac"} {
		t.Run(variant, func(t *testing.T) {
			for name, h := range frozenOpenAll(t, variant) {
				var r string
				if err := h.QueryRow("PRAGMA integrity_check").Scan(&r); err != nil || r != "ok" {
					t.Errorf("%s integrity_check = %q, %v", name, r, err)
				}
			}
		})
	}
}

// The samples must hold the seeded data and at least one zstd-compressed proxy_log body.
func TestFrozenSamplesContent(t *testing.T) {
	for _, variant := range []string{"default", "page4096-hmac"} {
		t.Run(variant, func(t *testing.T) {
			h := frozenOpenAll(t, variant)
			count := func(db, q string) int {
				var n int
				if err := h[db].QueryRow(q).Scan(&n); err != nil {
					t.Fatalf("%s %q: %v", db, q, err)
				}
				return n
			}
			if n := count("platform.db", "SELECT count(*) FROM platform"); n != 3 {
				t.Errorf("platform rows = %d, want 3", n)
			}
			if n := count("platform.db", "SELECT count(*) FROM \"group\""); n < 3 {
				t.Errorf("group rows = %d, want >= 3", n)
			}
			if n := count("log.db", "SELECT count(*) FROM proxy_log"); n < 10 {
				t.Errorf("proxy_log rows = %d, want >= 10", n)
			}
			// zstd frame magic 28 B5 2F FD in any large body column
			if n := count("log.db", "SELECT count(*) FROM proxy_log WHERE hex(substr(CAST(request_body AS BLOB),1,4)) = '28B52FFD'"); n < 1 {
				t.Errorf("no zstd-compressed request_body in proxy_log")
			}
		})
	}
}
