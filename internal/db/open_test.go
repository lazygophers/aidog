package db

import (
	"bytes"
	"path/filepath"
	"testing"
)

func testKey(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

func TestOpenRoundTrip(t *testing.T) {
	for _, page := range []int{4096, 16384} {
		for _, hmacOff := range []bool{false, true} {
			path := filepath.Join(t.TempDir(), "rt.db")
			d, err := Open(path, testKey(1), page, hmacOff)
			if err != nil {
				t.Fatalf("page=%d hmacOff=%v open: %v", page, hmacOff, err)
			}
			if _, err := d.Exec("create table t(x); insert into t values('hello')"); err != nil {
				t.Fatal(err)
			}
			if err := d.Close(); err != nil {
				t.Fatal(err)
			}
			d, err = Open(path, testKey(1), page, hmacOff)
			if err != nil {
				t.Fatalf("page=%d hmacOff=%v reopen: %v", page, hmacOff, err)
			}
			var v string
			if err := d.QueryRow("select x from t").Scan(&v); err != nil || v != "hello" {
				t.Fatalf("page=%d hmacOff=%v read: %q %v", page, hmacOff, v, err)
			}
			d.Close()
		}
	}
}

func TestOpenWrongKeyFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wk.db")
	d, err := Open(path, testKey(1), 4096, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec("create table t(x)"); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if d2, err := Open(path, testKey(2), 4096, false); err == nil {
		d2.Close()
		t.Fatal("wrong key opened successfully")
	}
}

func TestOpenRejectsBadKeyLen(t *testing.T) {
	if d, err := Open(filepath.Join(t.TempDir(), "x.db"), []byte("short"), 4096, false); err == nil {
		d.Close()
		t.Fatal("short key accepted")
	}
}
