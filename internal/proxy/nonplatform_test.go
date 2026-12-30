package proxy

import (
	"net/http"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
)

// Without the "other requests use proxy" setting a webhook goes direct, whatever HTTP_PROXY says.
func TestNonPlatformClientDirectWithoutProxySetting(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	tr, ok := NonPlatformClient(d).Transport.(*http.Transport)
	if !ok || tr.Proxy != nil {
		t.Fatalf("transport %T reads a proxy", NonPlatformClient(d).Transport)
	}
}
