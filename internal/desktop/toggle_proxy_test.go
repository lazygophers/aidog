package desktop

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/rest"
	"github.com/lazygophers/aidog/internal/rest2"
)

func TestToggleProxySyncsGroupSettings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	key := "g"
	if _, err := platform.CreateGroupChecked(d, platform.CreateGroup{Name: key, GroupKey: &key, RoutingMode: "failover", MaxRetries: 3}); err != nil {
		t.Fatal(err)
	}
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := free.Addr().(*net.TCPAddr).Port
	_ = free.Close()
	// Never the default 9890: that is the user's own instance.
	if err := rest.EditProxy(d, func(s *rest.ProxySettings) { s.Port = uint16(port) }); err != nil {
		t.Fatal(err)
	}
	rest2.Gateway = rest2.NewListener(&http.Server{Handler: http.NotFoundHandler()})
	t.Cleanup(func() { rest2.Gateway.Stop(); rest2.Gateway = nil })
	(&Backend{db: d, port: uint16(port)}).ToggleProxy()
	if !rest2.Gateway.Running() {
		t.Fatal("proxy not started")
	}
	b, err := os.ReadFile(filepath.Join(home, ".aidog", "settings."+key+".json"))
	if err != nil {
		t.Fatalf("group settings not written: %v", err)
	}
	if want := "127.0.0.1:" + strconv.Itoa(port); !strings.Contains(string(b), want) {
		t.Fatalf("group settings miss %s", want)
	}
}
