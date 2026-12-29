package platform_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/mgmt"
	"github.com/lazygophers/aidog/internal/platform"
)

// A masked api_key sent back by the UI keeps the stored key.
func TestUpdateRestoresMaskedKey(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	p, err := platform.Create(d, platform.CreatePlatform{Name: "a", PlatformType: platform.TypeIn{Type: "openrouter"}, APIKey: "sk-secret"})
	if err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(mgmt.New(d))
	defer front.Close()
	resp, err := http.Post(front.URL+"/api/rpc/platform_update", "application/json", strings.NewReader(`{"input":{"id":1,"api_key":"***","name":"b"}}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	got, err := platform.Get(d, p.ID)
	if err != nil || resp.StatusCode != 200 || got.Name != "b" || got.APIKey != "sk-secret" {
		t.Fatalf("status %d key %q name %q: %v", resp.StatusCode, got.APIKey, got.Name, err)
	}
}
