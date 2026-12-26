package mgmt

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/rest2"
)

func TestStartProxySyncsRequestedPort(t *testing.T) {
	d, _, _ := fixture(t)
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
	rest2.Gateway = rest2.NewListener(&http.Server{Handler: http.NotFoundHandler()})
	t.Cleanup(func() { rest2.Gateway.Stop(); rest2.Gateway = nil })
	if err := startProxy(d, uint16(port)); err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	b, err := os.ReadFile(filepath.Join(home, ".aidog", "settings."+key+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "127.0.0.1:" + strconv.Itoa(port); !strings.Contains(string(b), want) {
		t.Fatalf("group settings miss %s:\n%s", want, b)
	}
}
