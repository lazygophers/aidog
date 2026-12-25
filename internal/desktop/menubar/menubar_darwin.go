package menubar

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa
#include "menubar.h"
*/
import "C"

import (
	_ "embed"
	"encoding/json"
	"unsafe"

	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/rest4"
)

//go:embed tray-template.tiff
var icon []byte

var actions Actions

// Install creates the status item. Call it, and Render, on the main thread.
func Install(a Actions) {
	actions = a
	C.aidogMenuBarInstall(unsafe.Pointer(&icon[0]), C.int(len(icon)))
}

func measure(text string, size float64) float64 {
	c := C.CString(text)
	defer C.free(unsafe.Pointer(c))
	return float64(C.aidogMeasure(c, C.double(size)))
}

// Render draws one state.
func Render(s rest4.MenuBarState) {
	title, err := json.Marshal(Plan(s.Layout, measure))
	if err != nil {
		return
	}
	quota := ""
	if s.QuotaText != nil {
		quota = *s.QuotaText
	}
	args := []*C.char{C.CString(string(title)), C.CString(fallbackTitle(s.Layout, s.Separator)), C.CString(s.StatusText), C.CString(quota)}
	defer func() {
		for _, a := range args {
			C.free(unsafe.Pointer(a))
		}
	}()
	running := C.int(0)
	if s.ProxyRunning {
		running = 1
	}
	C.aidogMenuBarRender(args[0], args[1], args[2], args[3], running)
}

//export goMenuBarClick
func goMenuBarClick(x, y, w, h C.double) {
	if actions.Click != nil {
		applog.GoKeep(func() { actions.Click(float64(x), float64(y), float64(w), float64(h)) })
	}
}

//export goMenuBarMenu
func goMenuBarMenu(tag C.int) {
	f := map[C.int]func(){1: actions.ToggleProxy, 2: actions.Show, 3: actions.Quit}[tag]
	if f != nil {
		applog.GoKeep(f)
	}
}
