//go:build darwin

package native

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestDragEventsMatchTauri(t *testing.T) {
	for d, want := range map[*Drag][2]string{
		{Kind: "enter", Paths: []string{"/a.aidogx"}, X: 2, Y: 3}: {"tauri://drag-enter", `{"paths":["/a.aidogx"],"position":{"x":2,"y":3}}`},
		{Kind: "over", X: 2, Y: 3}:                                {"tauri://drag-over", `{"position":{"x":2,"y":3}}`},
		{Kind: "leave"}:                                           {"tauri://drag-leave", "null"},
	} {
		if name, payload := d.Event(); name != want[0] || payload != want[1] {
			t.Errorf("%s %s, want %v", name, payload, want)
		}
	}
}

func TestPopoverHidesOnDeactivate(t *testing.T) {
	w := newProbe("AiDogHideProbe")
	HideOnDeactivate(w)
	if !probeHides(w) {
		t.Error("hidesOnDeactivate not set")
	}
}

func TestFileDragHooks(t *testing.T) {
	view := newProbe("AiDogDragProbe")
	var got []Drag
	if !HookFileDrag("AiDogDragProbe", func(d Drag) { got = append(got, d) }) {
		t.Fatal("not hooked")
	}
	file := filepath.Join(t.TempDir(), "b.aidogx")
	os.WriteFile(file, nil, 0o644)
	probeDrag(view, file)
	var kinds []string
	for _, d := range got {
		kinds = append(kinds, d.Kind)
	}
	if !slices.Equal(kinds, []string{"enter", "over", "leave"}) {
		t.Fatalf("kinds %v", kinds)
	}
	if len(got[0].Paths) != 1 || filepath.Base(got[0].Paths[0]) != "b.aidogx" {
		t.Errorf("paths %v", got[0].Paths)
	}
	// The web view's own answers are kept: the probe answers "copy".
	if probeLastAnswer(view) != 1 {
		t.Error("original draggingEntered: not called")
	}
}

func TestSwap(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	os.WriteFile(a, []byte("a"), 0o644)
	os.WriteFile(b, []byte("b"), 0o644)
	if err := Swap(a, b); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(a); string(got) != "b" {
		t.Errorf("a holds %q", got)
	}
}
