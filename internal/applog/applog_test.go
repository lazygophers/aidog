package applog

import (
	"bytes"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestLogFileNameLineAndRotation(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 3, 4, 5, 6, 7, 8e6, time.UTC)
	var console bytes.Buffer
	h, done := newHandler(dir, Settings{true, "info", 2}, &console, func() time.Time { return now })
	log := slog.New(h)
	log.Debug("hidden")
	log.Warn("disk full", "path", "/x")
	log.Info("from the page", "target", "frontend")
	for range 2 {
		now = now.Add(time.Hour)
		log.Info("later")
	}
	if err := done(); err != nil {
		t.Fatal(err)
	}
	// Two hours of retention keep two files.
	want := []string{"aidog.2026-03-04-06.log", "aidog.2026-03-04-07.log"}
	if got := names(t, filepath.Join(dir, "logs")); !slices.Equal(got, want) {
		t.Fatalf("files %v, want %v", got, want)
	}
	lines := strings.Split(console.String(), "\n")
	for i, want := range []string{
		`^\x1b\[90m2026-03-0\d \d\d:\d\d:07\.008\x1b\[0m \x1b\[33mWARN \x1b\[0m \x1b\[35m\S*applog_test\.go:\d+ \S*applog\.TestLogFileNameLineAndRotation\x1b\[0m disk full path=/x \x1b\[36m[0-9a-z]{6}\x1b\[0m$`,
		` frontend\x1b\[0m from the page \x1b`,
	} {
		if !regexp.MustCompile(want).MatchString(lines[i]) {
			t.Errorf("line %d: %q does not match %s", i, lines[i], want)
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, "logs", want[1]))
	if !regexp.MustCompile(`^2026-03-0\d \d\d:06:07\.008 INFO  \S+:\d+ \S+ later [0-9a-z]{6}\n$`).Match(b) {
		t.Errorf("file line: %q", b)
	}
}

func TestFileDisabledWritesNoFile(t *testing.T) {
	dir := t.TempDir()
	var console bytes.Buffer
	h, done := newHandler(dir, Settings{false, "error", 24}, &console, time.Now)
	slog.New(h).Warn("no")
	slog.New(h).Error("yes")
	done()
	if _, err := os.Stat(filepath.Join(dir, "logs")); err == nil {
		t.Error("log directory created")
	}
	if s := console.String(); strings.Contains(s, " no ") || !strings.Contains(s, " yes ") {
		t.Errorf("console %q", s)
	}
}

func TestCleanupKeepsCrashRecordAndNewLogs(t *testing.T) {
	logs := filepath.Join(t.TempDir(), "logs")
	os.MkdirAll(logs, 0o755)
	old := time.Now().Add(-25 * time.Hour)
	for _, n := range []string{"old.log", "new.log", "crash.txt"} {
		os.WriteFile(filepath.Join(logs, n), nil, 0o644)
		if n != "new.log" {
			os.Chtimes(filepath.Join(logs, n), old, old)
		}
	}
	Cleanup(filepath.Dir(logs), 0)
	if len(names(t, logs)) != 3 {
		t.Error("0 keeps everything")
	}
	Cleanup(filepath.Dir(logs), 24)
	if got := names(t, logs); !slices.Equal(got, []string{"crash.txt", "new.log"}) {
		t.Errorf("left %v", got)
	}
}

func TestPanicsAreRecordedInCrashTxt(t *testing.T) {
	if mode := os.Getenv("APPLOG_PANIC"); mode != "" {
		logs := os.Getenv("APPLOG_DIR")
		if _, err := CrashOutput(logs); err != nil {
			os.Exit(3)
		}
		if mode == "guarded" {
			func() {
				defer Recover(logs)
				panic("boom guarded")
			}()
		}
		done := make(chan bool)
		go func() { panic("boom loose") }()
		<-done
	}
	for mode, want := range map[string]string{
		"guarded": `^=== panic \(unix \d+\) ===\nthread: \S.*\nlocation: \S+applog_test\.go:\d+\nmessage: boom guarded\nbacktrace:\n(.|\n)+\n\n$`,
		"loose":   `^panic: boom loose\n\ngoroutine `,
	} {
		logs := filepath.Join(t.TempDir(), "logs")
		cmd := exec.Command(os.Args[0], "-test.run=^TestPanicsAreRecordedInCrashTxt$")
		cmd.Env = append(os.Environ(), "APPLOG_PANIC="+mode, "APPLOG_DIR="+logs)
		if err := cmd.Run(); err == nil {
			t.Fatal(mode, ": the process must still die")
		}
		b, _ := os.ReadFile(filepath.Join(logs, "crash.txt"))
		if !regexp.MustCompile(want).Match(b) {
			t.Errorf("%s: crash.txt = %q", mode, b)
		}
		if mode == "guarded" && strings.Count(string(b), "boom guarded") != 1 {
			t.Errorf("recorded twice: %q", b)
		}
	}
}

func TestNormalExitLeavesNoEmptyCrashTxt(t *testing.T) {
	logs := filepath.Join(t.TempDir(), "logs")
	done, err := CrashOutput(logs)
	if err != nil {
		t.Fatal(err)
	}
	done()
	if got := names(t, logs); len(got) != 0 {
		t.Errorf("left %v", got)
	}
}
