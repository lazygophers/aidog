package main

import (
	"testing"
)

// The main window opens as the frozen v0.1.22 app's did; AIDOG_SAMPLE_SMOKE=1 checks the real window.
func TestMainWindowMatchesFrozenApp(t *testing.T) {
	got := mainOptions()
	if got.Title != "AiDog" || got.Width != 1026 || got.Height != 759 || !got.Maximized || got.FullScreen {
		t.Errorf("main window %q %dx%d maximized=%v fullscreen=%v", got.Title, got.Width, got.Height, got.Maximized, got.FullScreen)
	}
}
