package applog

import (
	"bytes"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// ids returns the trailing trace id of every file-less console line, ANSI removed.
func ids(console string) (out []string) {
	plain := regexp.MustCompile("\x1b\\[[0-9]*m").ReplaceAllString(console, "")
	for _, l := range strings.Split(strings.TrimSpace(plain), "\n") {
		f := strings.Fields(l)
		out = append(out, f[len(f)-1])
	}
	return out
}

func TestBoundLinesShareAnID(t *testing.T) {
	var console bytes.Buffer
	h, _ := newHandler("", Settings{false, "info", 1}, &console, time.Now)
	log := slog.New(h)
	restore := Bind("0123456789abcdef0123456789abcdef")
	log.Info("a")
	log.Info("b", "trace_id", "other")
	var wg sync.WaitGroup
	wg.Add(1)
	Go(func() { defer wg.Done(); log.Info("child") })
	wg.Wait()
	restore()
	wg.Add(1)
	Go(func() { defer wg.Done(); log.Info("root"); log.Info("root") })
	wg.Wait()
	log.Info("unbound")
	log.Info("unbound")
	got := ids(console.String())
	if got[0] != "0123456789abcdef0123456789abcdef" || got[1] != got[0] || strings.Contains(console.String(), "trace_id=") {
		t.Errorf("bound lines: %v\n%s", got, console.String())
	}
	if !regexp.MustCompile(`^0123456789abcdef0123456789abcdef\.[0-9a-z]{6}$`).MatchString(got[2]) {
		t.Errorf("child id %q", got[2])
	}
	if len(got[3]) != 6 || got[3] != got[4] {
		t.Errorf("a background task has one root id: %v", got)
	}
	if got[5] == got[6] {
		t.Errorf("unbound lines must not share: %v", got)
	}
}

func TestLogFilterDirectives(t *testing.T) {
	emit := func(env string) string {
		t.Setenv("RUST_LOG", env)
		var console bytes.Buffer
		h, _ := newHandler("", Settings{false, "info", 1}, &console, time.Now)
		log := slog.New(h)
		log.Debug("d-front", "target", "frontend")
		log.Debug("d-proxy", "target", "proxy.(*call).fail")
		log.Info("i-proxy", "target", "proxy.(*call).fail")
		log.Warn("w-db", "target", "db.Open")
		var got []string
		for _, m := range regexp.MustCompile(`[diw]-(front|proxy|db)`).FindAllString(console.String(), -1) {
			got = append(got, m)
		}
		return strings.Join(got, " ")
	}
	for env, want := range map[string]string{
		"warn":                       "w-db",
		"warn,frontend=debug":        "d-front w-db",
		"debug,proxy=off":            "d-front w-db",
		"error,proxy=info,db=WARN":   "i-proxy w-db",
		"frontend":                   "d-front",
		"proxy=debug":                "d-proxy i-proxy",
		"":                           "",
		"info,frontend=nonsense":     "i-proxy w-db",
		"off,proxy.(*call)[s]=trace": "d-proxy i-proxy",
	} {
		if got := emit(env); got != want {
			t.Errorf("RUST_LOG=%q: %q, want %q", env, got, want)
		}
	}
}

func TestDevBuildConsoleShowsDebug(t *testing.T) {
	Dev = true
	defer func() { Dev = false }()
	dir := t.TempDir()
	var console bytes.Buffer
	h, done := newHandler(dir, Settings{true, "info", 1}, &console, time.Now)
	slog.New(h).Debug("dbg")
	slog.New(h).Info("inf")
	done()
	logs, _ := filepath.Glob(filepath.Join(dir, "logs", "*.log"))
	b, _ := os.ReadFile(logs[0])
	if !strings.Contains(console.String(), "dbg") || strings.Contains(string(b), "dbg") || !strings.Contains(string(b), "inf") {
		t.Errorf("console %q file %q", console.String(), b)
	}
}

func TestSpawnedPanicsMatchFrozenFormat(t *testing.T) {
	if mode := os.Getenv("APPLOG_SPAWN"); mode != "" {
		done, _ := CrashOutput(os.Getenv("APPLOG_DIR"))
		defer done()
		switch mode {
		case "go":
			Go(func() { panic("boom spawned") })
		case "task":
			go func() {
				defer Task()()
				panic("boom spawned")
			}()
		}
		time.Sleep(10 * time.Second)
		os.Exit(0)
	}
	for _, mode := range []string{"go", "task"} {
		logs := filepath.Join(t.TempDir(), "logs")
		cmd := exec.Command(os.Args[0], "-test.run=^TestSpawnedPanicsMatchFrozenFormat$")
		cmd.Env = append(os.Environ(), "APPLOG_SPAWN="+mode, "APPLOG_DIR="+logs)
		if err := cmd.Run(); err == nil {
			t.Fatal(mode, ": the process must still die")
		}
		b, _ := os.ReadFile(filepath.Join(logs, CrashFile))
		want := `^=== panic \(unix \d+\) ===\nthread: goroutine \d+\nlocation: \S+trace_test\.go:\d+\nmessage: boom spawned\nbacktrace:\n(.|\n)+\n\n$`
		if !regexp.MustCompile(want).Match(b) || strings.Count(string(b), "boom spawned") != 1 {
			t.Errorf("%s: crash.txt = %q", mode, b)
		}
	}
}
