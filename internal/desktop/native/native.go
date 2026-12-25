// Package native is what MyGo does not give the shell on macOS and Windows.
package native

import (
	"encoding/json"
	"reflect"
)

// Drag is one tauri://drag-enter, drag-over, drag-drop or drag-leave of a window.
type Drag struct {
	Kind  string // "enter", "over", "drop" or "leave"
	Paths []string
	X, Y  float64 // physical pixels from the top left
}

// ControllerOf reads the ICoreWebView2Controller of a *mygo.Window on Windows, 0 when there is
// none. MyGo keeps it unexported (Window.native.controller), so it is read by reflection.
func ControllerOf(window any) uintptr {
	v := reflect.ValueOf(window)
	for _, name := range []string{"native", "controller"} {
		for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
			v = v.Elem()
		}
		if v.Kind() != reflect.Struct {
			return 0
		}
		v = v.FieldByName(name)
	}
	if v.Kind() != reflect.Uintptr {
		return 0
	}
	return uintptr(v.Uint())
}

// Event is the Tauri event name and payload of d.
func (d Drag) Event() (string, string) {
	var p map[string]any
	if d.Kind != "leave" {
		p = map[string]any{"position": map[string]float64{"x": d.X, "y": d.Y}}
		if d.Kind == "enter" || d.Kind == "drop" {
			p["paths"] = d.Paths
		}
	}
	b, _ := json.Marshal(p)
	return "tauri://drag-" + d.Kind, string(b)
}
