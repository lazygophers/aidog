package native

import (
	"reflect"
	"testing"

	"github.com/egoist/mygo"
)

// Tauri sends the paths again with the drop.
func TestDropEventMatchesTauri(t *testing.T) {
	name, payload := Drag{Kind: "drop", Paths: []string{"/a.aidogx"}, X: 2, Y: 3}.Event()
	if name != "tauri://drag-drop" || payload != `{"paths":["/a.aidogx"],"position":{"x":2,"y":3}}` {
		t.Errorf("%s %s", name, payload)
	}
}

type fakeNative interface{ isNative() }
type fakeBackend struct{ controller uintptr }

func (*fakeBackend) isNative() {}

type fakeWindow struct{ native fakeNative }

func TestControllerOf(t *testing.T) {
	if got := ControllerOf(&fakeWindow{&fakeBackend{42}}); got != 42 {
		t.Errorf("controller %d", got)
	}
	for _, w := range []any{nil, &fakeWindow{}, (*fakeWindow)(nil), &struct{ native int }{}, 3} {
		if got := ControllerOf(w); got != 0 {
			t.Errorf("%#v: %d", w, got)
		}
	}
	// ControllerOf walks this unexported field of MyGo.
	if _, ok := reflect.TypeOf(mygo.Window{}).FieldByName("native"); !ok {
		t.Error("mygo.Window has no field native")
	}
}
