package aitools

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/appctx"
)

type chanCtx chan string

func (c chanCtx) Emit(name string, _ any)  { c <- name }
func (chanCtx) ShowPopup(_, _ string) bool { return false }

func TestPluginWatcherEmits(t *testing.T) {
	h, _ := sandbox(t)
	claude := filepath.Join(h, ".claude")
	must(t, os.MkdirAll(filepath.Join(claude, "plugins"), 0o755))
	events := make(chanCtx, 64)
	appctx.Install(events) // only test in this package that installs one
	must(t, ensurePluginWatcher(""))
	for _, f := range []string{"settings.json", "plugins/installed_plugins.json"} {
		for len(events) > 0 {
			<-events
		}
		must(t, os.WriteFile(filepath.Join(claude, f), []byte("{}"), 0o644))
		select {
		case e := <-events:
			if e != "plugins-updated" {
				t.Fatal(e)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no event for " + f)
		}
	}
}
