package main

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// The keys of the frozen release's latest.json (v0.1.22), with the kernel keys spelled "macos" as
// the kernel asks for them and windows-x86_64 on the NSIS installer.
var want = map[string]string{
	"darwin-aarch64":        "AiDog_aarch64.app.tar.gz",
	"darwin-aarch64-app":    "AiDog_aarch64.app.tar.gz",
	"darwin-x86_64":         "AiDog_x64.app.tar.gz",
	"darwin-x86_64-app":     "AiDog_x64.app.tar.gz",
	"windows-x86_64":        "AiDog_1.2.3_x64-setup.exe",
	"windows-x86_64-nsis":   "AiDog_1.2.3_x64-setup.exe",
	"windows-x86_64-msi":    "AiDog_1.2.3_x64_en-US.msi",
	"macos-aarch64-kernel":  "aidog-kernel-aarch64-apple-darwin",
	"macos-x86_64-kernel":   "aidog-kernel-x86_64-apple-darwin",
	"linux-x86_64-kernel":   "aidog-kernel-x86_64-unknown-linux-gnu",
	"windows-x86_64-kernel": "aidog-kernel-x86_64-pc-windows-msvc.exe",
}

func releaseDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range want {
		for file, body := range map[string]string{name: "bin", name + ".sig": "sig of " + name + "\n"} {
			if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return dir
}

func TestManifest(t *testing.T) {
	text, err := manifest(releaseDir(t), "1.2.3", "o/r", "notes", time.Date(2026, 1, 2, 3, 4, 5, 6e6, time.UTC), false)
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Version, Notes string
		PubDate        string `json:"pub_date"`
		Platforms      map[string]struct{ URL, Signature string }
	}
	if err := json.Unmarshal(text, &m); err != nil {
		t.Fatal(err)
	}
	if m.Version != "1.2.3" || m.Notes != "notes" || m.PubDate != "2026-01-02T03:04:05.006Z" {
		t.Errorf("%q %q %q", m.Version, m.Notes, m.PubDate)
	}
	if got, keys := slices.Sorted(maps.Keys(m.Platforms)), slices.Sorted(maps.Keys(want)); !slices.Equal(got, keys) {
		t.Errorf("keys %v", got)
	}
	for key, name := range want {
		p := m.Platforms[key]
		if p.URL != "https://github.com/o/r/releases/download/v1.2.3/"+name || p.Signature != "sig of "+name {
			t.Errorf("%s: %+v", key, p)
		}
	}
}

// A release may not be published with a platform missing; a local build of one platform may.
func TestMissingAsset(t *testing.T) {
	dir := releaseDir(t)
	if err := os.Remove(filepath.Join(dir, "AiDog_x64.app.tar.gz.sig")); err != nil {
		t.Fatal(err)
	}
	if _, err := manifest(dir, "1.2.3", "o/r", "", time.Now(), false); err == nil {
		t.Error("incomplete release accepted")
	}
	text, err := manifest(dir, "1.2.3", "o/r", "", time.Now(), true)
	if err != nil {
		t.Fatal(err)
	}
	var m struct{ Platforms map[string]any }
	if json.Unmarshal(text, &m) != nil || len(m.Platforms) != len(want)-2 {
		t.Errorf("%s", text)
	}
}
