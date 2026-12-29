package autostart

import (
	"os"
	"path/filepath"
	"testing"
)

// The exact bytes auto-launch 0.6.0 writes for tauri-plugin-autostart (app name "AiDog", no args, no bundle ids).
const want = "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n" +
	"<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n" +
	"<plist version=\"1.0\">\n  <dict>\n  <key>Label</key>\n  <string>AiDog</string>\n  <key>AssociatedBundleIdentifiers</key>\n  <array></array>\n  " +
	"<key>ProgramArguments</key>\n  <array><string>/Applications/AiDog.app/Contents/MacOS/aidog</string></array>\n  <key>RunAtLoad</key>\n  <true/>\n  </dict>\n</plist>"

func TestLaunchAgentMatchesTauri(t *testing.T) {
	home := t.TempDir()
	file := filepath.Join(home, "Library", "LaunchAgents", "AiDog.plist")
	if Enabled(home) {
		t.Fatal("enabled before Enable")
	}
	if err := Enable(home, "/Applications/AiDog.app/Contents/MacOS/aidog"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(file)
	if err != nil || string(got) != want {
		t.Fatalf("%v\n%q", err, got)
	}
	if !Enabled(home) {
		t.Fatal("not enabled after Enable")
	}
	if err := Disable(home); err != nil || Enabled(home) {
		t.Fatal(err)
	}
	if err := Disable(home); err != nil {
		t.Fatal("second Disable:", err)
	}
}
