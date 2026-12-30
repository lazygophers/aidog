package clientusage_test

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/clientusage"
)

func openFDs(t *testing.T) int {
	t.Helper()
	f, err := os.Open("/dev/fd")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	names, err := f.Readdirnames(-1)
	if err != nil {
		t.Fatal(err)
	}
	return len(names)
}

// The watcher must not hold a descriptor per file, and a removed root must be seen again.
func TestWatcherDescriptorsAndEvents(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no /dev/fd")
	}
	e := setup(t)
	for i := range 3000 {
		e.write(fmt.Sprintf(".claude/projects/p/f%04d.jsonl", i))
	}
	before := openFDs(t)
	e.enable("claude_code") // saving consent already starts the watcher
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clientusage.Start(ctx, e.d)
	time.Sleep(1500 * time.Millisecond)

	line := func(id string) string { return assistant(id, "s", "m", "2026-11-19T08:00:00Z", 1, 1) }
	p := e.write(".claude/projects/p/new.jsonl", line("m1"))
	eventually(t, "created file", func() bool { return e.calls("") == 1 })
	delta := openFDs(t) - before
	t.Logf("descriptors: before=%d delta=%d with 3000 files watched", before, delta)
	if delta >= 50 {
		t.Errorf("watching opened %d descriptors", delta)
	}

	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(line("m2") + "\n")
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "appended line", func() bool { return e.calls("") == 2 })
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	eventually(t, "deleted file", func() bool { return e.calls("") == 0 })

	// Root removed and created again: a file written at once is still imported.
	if err := os.RemoveAll(e.home + "/.claude/projects"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1200 * time.Millisecond)
	e.write(".claude/projects/r/again.jsonl", line("m3"))
	if runtime.GOOS != "darwin" {
		time.Sleep(time.Second)
		e.write(".claude/projects/r/again.jsonl", line("m3"))
	}
	eventually(t, "file below a recreated root", func() bool { return e.calls("") == 1 })
}
