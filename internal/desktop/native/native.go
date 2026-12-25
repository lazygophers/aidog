// Package native is what MyGo does not give the shell on macOS.
package native

import "encoding/json"

// Drag is one tauri://drag-enter, drag-over or drag-leave of a window.
type Drag struct {
	Kind  string // "enter", "over" or "leave"
	Paths []string
	X, Y  float64 // physical pixels from the top left
}

// Event is the Tauri event name and payload of d.
func (d Drag) Event() (string, string) {
	var p map[string]any
	if d.Kind != "leave" {
		p = map[string]any{"position": map[string]float64{"x": d.X, "y": d.Y}}
		if d.Kind == "enter" {
			p["paths"] = d.Paths
		}
	}
	b, _ := json.Marshal(p)
	return "tauri://drag-" + d.Kind, string(b)
}
