package mgmt

import (
	"os"
	"strings"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
)

func TestDesktopInvoke(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME")) // os.UserHomeDir on Windows
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", t.TempDir()+"/master.key")
	d, err := db.OpenAll(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	s := New(d)
	// A token locks the HTTP interface, not the window: IPC has no credential to send.
	ok, body := s.Invoke("kernel_settings_set", []byte(`{"settings":{"api_enabled":true,"auth_token":"tok-123"}}`))
	if !ok {
		t.Fatalf("set: %s", body)
	}
	ok, body = s.Invoke("kernel_settings_get", []byte(`{}`))
	if !ok || !strings.Contains(string(body), "tok-123") {
		t.Fatalf("get: %v %s (IPC must not mask secrets, as Tauri)", ok, body)
	}
	if ok, body = s.Invoke("no_such_command", []byte(`{}`)); ok || !strings.Contains(string(body), "no_such_command") {
		t.Fatalf("unknown: %v %s", ok, body)
	}
	if ok, body = s.Invoke("export_to_file", []byte(`{}`)); ok || len(body) == 0 {
		t.Fatalf("unwired secret command: %v %s", ok, body)
	}
}
