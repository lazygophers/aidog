//go:build !darwin

package menubar

import "github.com/lazygophers/aidog/internal/rest4"

// shortcut: no status item outside macOS; Windows uses MyGo's tray (ticket 40).
func Install(Actions)           {}
func Render(rest4.MenuBarState) {}
