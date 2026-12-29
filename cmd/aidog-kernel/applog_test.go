package main

import (
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/db"
)

func TestKernelWritesTheApplicationLog(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("RUST_LOG", "info")
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	old := slog.Default()
	defer slog.SetDefault(old)
	dir := home + "/.aidog"
	d, err := db.OpenAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	// An old settings file is moved into the database before it is applied.
	if err := os.WriteFile(dir+"/log_settings.json", []byte(`{"file_enabled":true,"level":"info","retention_hours":5}`), 0o600); err != nil {
		t.Fatal(err)
	}
	done := initLogging(d, dir)
	slog.Info("kernel line")
	done()
	logs, _ := filepath.Glob(filepath.Join(dir, "logs", "aidog.*.log"))
	if len(logs) != 1 {
		t.Fatalf("log files %v", logs)
	}
	b, _ := os.ReadFile(logs[0])
	if !strings.Contains(string(b), "retention_hours=5") || !strings.Contains(string(b), "kernel line") {
		t.Errorf("log %q", b)
	}
	if _, err := os.Stat(dir + "/log_settings.json"); !os.IsNotExist(err) {
		t.Errorf("old file kept: %v", err)
	}
}

func TestKernelPanicIsWrittenToCrashTxt(t *testing.T) {
	if home := os.Getenv("KERNEL_PANIC_HOME"); home != "" {
		defer installCrash(home)()
		applog.Go(func() { panic("boom kernel") })
		time.Sleep(10 * time.Second)
		os.Exit(0)
	}
	home := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestKernelPanicIsWrittenToCrashTxt$")
	cmd.Env = append(os.Environ(), "KERNEL_PANIC_HOME="+home)
	if err := cmd.Run(); err == nil {
		t.Fatal("the process must die")
	}
	b, _ := os.ReadFile(filepath.Join(home, ".aidog", "logs", "crash.txt"))
	if !strings.HasPrefix(string(b), "=== panic (unix ") || !strings.Contains(string(b), "message: boom kernel\n") {
		t.Errorf("crash.txt = %q", b)
	}
}
