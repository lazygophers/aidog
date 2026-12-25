package applog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestKeepRecordsAndGoesOn(t *testing.T) {
	logs := t.TempDir()
	done, err := CrashOutput(logs)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	for _, msg := range []string{"boom one", "boom two"} {
		ran := make(chan struct{})
		GoKeep(func() {
			defer close(ran)
			panic(msg)
		})
		<-ran
		func() {
			defer Keep()
			panic(msg + " inline")
		}()
	}
	// GoKeep records after close(ran): wait for the last record.
	var s string
	for range 200 {
		b, _ := os.ReadFile(filepath.Join(logs, CrashFile))
		if s = string(b); strings.Count(s, "=== panic (unix ") == 4 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if n := strings.Count(s, "=== panic (unix "); n != 4 || !strings.Contains(s, "message: boom two inline") || !strings.Contains(s, "keep_test.go:") {
		t.Fatalf("%d records:\n%s", n, s)
	}
}
