//go:build !darwin

package main

import (
	_ "embed"

	"github.com/egoist/mygo"

	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/rest4"
)

//go:embed tray-32.png
var trayIcon []byte

var tray *mygo.Tray

// installTray is the notification area icon (Windows has no title text): left click toggles the
// popover, the menu is that of tray_render.rs build_tray_menu.
func installTray(s *shell) {
	t, err := mygo.NewTray(mygo.TrayOptions{})
	if err == nil {
		err = t.SetIcon(trayIcon, false)
	}
	if err != nil {
		s.warn("tray icon", err)
		return
	}
	t.SetToolTip("AiDog — AI API Gateway")
	t.OnClick(func() {
		b := t.Bounds()
		s.togglePopover(float64(b.X), float64(b.Y), float64(b.Width), float64(b.Height))
	})
	tray = t
}

func renderTray(s *shell, state rest4.MenuBarState) {
	if tray == nil {
		return
	}
	toggle := "Start Proxy"
	if state.ProxyRunning {
		toggle = "Stop Proxy"
	}
	items := []*mygo.MenuItem{{Label: state.StatusText, Disabled: true}}
	if state.QuotaText != nil {
		items = append(items, &mygo.MenuItem{Label: *state.QuotaText, Disabled: true})
	}
	items = append(items,
		&mygo.MenuItem{Type: mygo.MenuItemSeparator},
		&mygo.MenuItem{Label: toggle, Click: func(*mygo.MenuItem, *mygo.Window) { applog.GoKeep(s.toggleProxy) }},
		&mygo.MenuItem{Type: mygo.MenuItemSeparator},
		&mygo.MenuItem{Label: "Show Window", Click: func(*mygo.MenuItem, *mygo.Window) { applog.GoKeep(s.showMain) }},
		&mygo.MenuItem{Label: "Quit", Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }})
	tray.SetMenu(mygo.NewMenu(items))
}
