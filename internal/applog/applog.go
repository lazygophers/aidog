// Package applog is the log file and crash record of the desktop and the headless kernel, as
// aidog_db/src/logging.rs writes them.
package applog

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Settings is setting app/logging.
type Settings struct {
	FileEnabled    bool
	Level          string
	RetentionHours uint32
}

// CrashFile is not a *.log, so retention never removes it.
const CrashFile = "crash.txt"

// Init makes slog (and so the log package) write to the console and, when enabled, to <dir>/logs,
// after dropping expired files. The returned function closes the file.
func Init(dir string, s Settings) func() error {
	h, done := newHandler(dir, s, os.Stdout, time.Now)
	slog.SetDefault(slog.New(h))
	Cleanup(dir, s.RetentionHours)
	slog.Info("logging initialized", "file", s.FileEnabled, "retention_hours", s.RetentionHours)
	return done
}

type sink struct {
	mu      sync.Mutex
	console io.Writer
	now     func() time.Time
	dir     string // empty without a log file
	keep    int
	file    *os.File
	name    string
}

type handler struct {
	*sink
	toConsole, toFile filter
	attrs             []slog.Attr
	group             string
}

func newHandler(dir string, s Settings, console io.Writer, now func() time.Time) (slog.Handler, func() error) {
	k := &sink{console: console, now: now, keep: int(s.RetentionHours)}
	if k.keep == 0 {
		k.keep = 72
	}
	if s.FileEnabled {
		k.dir = filepath.Join(dir, "logs")
		if err := os.MkdirAll(k.dir, 0o755); err != nil {
			fmt.Fprintln(console, "failed to create log dir; console only:", err)
			k.dir = ""
		}
	}
	toConsole, toFile := filters(s.Level)
	return &handler{sink: k, toConsole: toConsole, toFile: toFile}, func() error {
		k.mu.Lock()
		defer k.mu.Unlock()
		if k.file == nil {
			return nil
		}
		err := k.file.Close()
		k.file, k.name, k.dir = nil, "", ""
		return err
	}
}

func (h *handler) Enabled(_ context.Context, l slog.Level) bool {
	return l >= min(h.toConsole.lowest(), h.toFile.lowest())
}

func (h *handler) WithAttrs(a []slog.Attr) slog.Handler {
	c := *h
	c.attrs = slices.Clone(h.attrs)
	for _, v := range a {
		v.Key = h.group + v.Key
		c.attrs = append(c.attrs, v)
	}
	return &c
}

func (h *handler) WithGroup(name string) slog.Handler {
	c := *h
	if name != "" {
		c.group += name + "."
	}
	return &c
}

// Handle writes "time LEVEL file:line target message k=v id", coloured on the console only.
func (h *handler) Handle(_ context.Context, r slog.Record) error {
	file, line, target := "?", 0, "?"
	if r.PC != 0 {
		f, _ := runtime.CallersFrames([]uintptr{r.PC}).Next()
		file, line = source(f.File), f.Line
		target = f.Function[strings.LastIndexByte(f.Function, '/')+1:]
	}
	var extra strings.Builder
	add := func(a slog.Attr) bool {
		switch a.Key {
		case "target":
			target = a.Value.String()
		case "trace_id": // the last field of the line already is the id
		default:
			fmt.Fprintf(&extra, "%s=%s ", a.Key, a.Value)
		}
		return true
	}
	for _, a := range h.attrs {
		add(a)
	}
	r.Attrs(func(a slog.Attr) bool {
		a.Key = h.group + a.Key
		return add(a)
	})
	toConsole, toFile := h.toConsole.enabled(target, r.Level), h.toFile.enabled(target, r.Level)
	if !toConsole && !toFile {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	stamp := now.Local().Format("2006-01-02 15:04:05.000")
	level, color := "ERROR", 31
	switch {
	case r.Level < slog.LevelDebug:
		level, color = "TRACE", 90
	case r.Level < slog.LevelInfo:
		level, color = "DEBUG", 34
	case r.Level < slog.LevelWarn:
		level, color = "INFO", 32
	case r.Level < slog.LevelError:
		level, color = "WARN", 33
	}
	loc := fmt.Sprintf("%s:%d %s", file, line, target)
	msg, id := r.Message+" "+extra.String(), currentID()
	var err error
	if toConsole {
		_, err = fmt.Fprintf(h.console, "\x1b[90m%s\x1b[0m \x1b[%dm%-5s\x1b[0m \x1b[35m%s\x1b[0m %s\x1b[36m%s\x1b[0m\n", stamp, color, level, loc, msg, id)
	}
	if h.dir == "" || !toFile {
		return err
	}
	f, err := h.hourly(now)
	if err == nil {
		_, err = fmt.Fprintf(f, "%s %-5s %s %s%s\n", stamp, level, loc, msg, id)
	}
	return err
}

// hourly is the file of now, named and pruned as tracing-appender does (UTC hours, keep newest).
func (k *sink) hourly(now time.Time) (*os.File, error) {
	name := "aidog." + now.UTC().Format("2006-01-02-15") + ".log"
	if name == k.name {
		return k.file, nil
	}
	old, _ := filepath.Glob(filepath.Join(k.dir, "aidog.*.log"))
	old = slices.DeleteFunc(old, func(p string) bool { return filepath.Base(p) == name })
	slices.Sort(old)
	for ; len(old) > k.keep-1; old = old[1:] {
		if err := os.Remove(old[0]); err != nil && !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintln(k.console, "remove old log:", err)
		}
	}
	f, err := os.OpenFile(filepath.Join(k.dir, name), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	if k.file != nil {
		k.file.Close()
	}
	k.file, k.name = f, name
	return f, nil
}

func source(path string) string {
	for _, root := range []string{"/internal/", "/cmd/"} {
		if i := strings.LastIndex(path, root); i >= 0 {
			return path[i+1:]
		}
	}
	return path
}

func traceID() string {
	const chars = "0123456789abcdefghijklmnopqrstuvwxyz"
	b := make([]byte, 6)
	for i := range b {
		b[i] = chars[rand.IntN(len(chars))]
	}
	return string(b)
}

// Cleanup removes *.log files older than the retention; 0 keeps all.
func Cleanup(dir string, hours uint32) {
	if hours == 0 {
		return
	}
	cutoff := time.Now().Add(-time.Duration(hours) * time.Hour)
	logs, _ := filepath.Glob(filepath.Join(dir, "logs", "*.log"))
	for _, p := range logs {
		if i, err := os.Stat(p); err == nil && i.ModTime().Before(cutoff) {
			os.Remove(p)
		}
	}
}

func crashFile(logs string) (*os.File, error) {
	if err := os.MkdirAll(logs, 0o755); err != nil {
		return nil, err
	}
	return os.OpenFile(filepath.Join(logs, CrashFile), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
}

// CrashOutput makes the runtime append the traceback of a panic nothing recovered, or of a fatal
// error, to <logs>/crash.txt. This covers goroutines without a Recover. The file must exist before the
// crash, so call done at a normal exit: it removes the file when nothing was written.
func CrashOutput(logs string) (done func(), err error) {
	f, err := crashFile(logs)
	if err != nil {
		return func() {}, err
	}
	defer f.Close() // the runtime keeps its own descriptor
	crashDir.Store(logs)
	return func() {
		debug.SetCrashOutput(nil, debug.CrashOptions{})
		path := filepath.Join(logs, CrashFile)
		if i, err := os.Stat(path); err == nil && i.Size() == 0 {
			os.Remove(path)
		}
	}, debug.SetCrashOutput(f, debug.CrashOptions{})
}

// crashDir is the directory CrashOutput was given, for Recover("") and Task.
var crashDir atomic.Value

// Recover is deferred at the top of a goroutine: it records the panic in the Rust format and lets
// it go on, so that the process still dies. An empty logs is the directory of CrashOutput.
func Recover(logs string) {
	if p := recover(); p != nil {
		record(logs, p)
	}
}

// Task is `defer applog.Task()()` at the top of a background goroutine: one trace id for its lines
// and the crash record of Recover.
func Task() func() {
	restore := Bind("")
	return func() {
		defer restore()
		if p := recover(); p != nil {
			record("", p)
		}
	}
}

// Go runs f on a goroutine under a child of the caller's trace id (Rust spawn_traced), or a new
// one, and records its panic.
func Go(f func()) {
	id := traceID()
	if parent, ok := traces.Load(goroutine()); ok {
		id = parent.(string) + "." + id
	}
	go func() {
		defer Recover("")
		defer Bind(id)()
		f()
	}()
}

// Report writes the crash record of a recovered panic. Call it from the deferred function that
// recovered; the process goes on.
func Report(p any) { write("", p) }

// Keep is `defer applog.Keep()` on a one-off background task: it records a panic and swallows it.
func Keep() {
	if p := recover(); p != nil {
		write("", p)
		slog.Error("background task panicked", "panic", p)
	}
}

// GoKeep is Go for a one-off task: its panic is recorded and the process goes on.
func GoKeep(f func()) { Go(func() { defer Keep(); f() }) }

// record writes the crash record and panics again with p.
func record(logs string, p any) {
	if write(logs, p) {
		debug.SetCrashOutput(nil, debug.CrashOptions{}) // recorded; not a second time
	}
	panic(p)
}

// write appends the record of p, in the Rust format; false when there is nowhere to write it.
func write(logs string, p any) bool {
	if logs == "" {
		logs, _ = crashDir.Load().(string)
	}
	location, panicking := "<unknown>", false
	pcs := make([]uintptr, 32)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(1, pcs)])
	for {
		f, more := frames.Next()
		if strings.HasPrefix(f.Function, "runtime.") {
			panicking = true
		} else if panicking {
			location = fmt.Sprintf("%s:%d", source(f.File), f.Line)
			break
		}
		if !more {
			break
		}
	}
	stack := debug.Stack()
	name, _, _ := strings.Cut(string(stack), " [")
	if logs == "" {
		return false
	}
	f, err := crashFile(logs)
	if err != nil {
		return false
	}
	defer f.Close()
	fmt.Fprintf(f, "=== panic (unix %d) ===\nthread: %s\nlocation: %s\nmessage: %v\nbacktrace:\n%s\n\n",
		time.Now().Unix(), name, location, p, stack)
	f.Sync()
	return true
}
