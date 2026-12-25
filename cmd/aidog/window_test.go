package main

import (
	"encoding/json"
	"os"
	"testing"
)

// The main window opens as the frozen Rust app's does; AIDOG_SAMPLE_SMOKE=1 checks the real window.
func TestMainWindowMatchesTauriConf(t *testing.T) {
	b, err := os.ReadFile("../../src-tauri/tauri.conf.json")
	if err != nil {
		t.Fatal(err)
	}
	var conf struct {
		App struct {
			Windows []struct {
				Title         string
				Width, Height int
				Maximized     bool
			}
		}
	}
	if err := json.Unmarshal(b, &conf); err != nil {
		t.Fatal(err)
	}
	want, got := conf.App.Windows[0], mainOptions()
	if got.Title != want.Title || got.Width != want.Width || got.Height != want.Height || got.Maximized != want.Maximized || got.FullScreen {
		t.Errorf("main window %q %dx%d maximized=%v fullscreen=%v, want %+v", got.Title, got.Width, got.Height, got.Maximized, got.FullScreen, want)
	}
}
