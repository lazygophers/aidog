package main

import (
	_ "embed"

	"github.com/egoist/mygo"

	"github.com/lazygophers/aidog/internal/desktop/menubar"
	"github.com/lazygophers/aidog/internal/rest4"
)

// The Dock icon set while running (dock_icon.rs; the light and dark images are the same file).
//
//go:embed dock.png
var dockIcon []byte

// installTray is the macOS status item with its title columns. Call on the main thread.
func installTray(s *shell) {
	menubar.Install(menubar.Actions{Click: s.togglePopover, ToggleProxy: s.toggleProxy, Show: s.showMain, Quit: mygo.App.Quit})
	if err := mygo.App.Dock.SetIcon(dockIcon); err != nil {
		s.warn("dock icon", err)
	}
}

func renderTray(_ *shell, state rest4.MenuBarState) {
	mygo.RunOnMain(func() { menubar.Render(state) })
}
