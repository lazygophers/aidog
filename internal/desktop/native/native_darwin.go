package native

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa
#include <stdlib.h>
#include "native.h"
*/
import "C"

import (
	"encoding/json"
	"syscall"
	"unsafe"
)

var dragged func(Drag)

//export aidogDragged
func aidogDragged(kind C.int, paths *C.char, x, y C.double) {
	d := Drag{Kind: []string{"enter", "over", "leave"}[kind], X: float64(x), Y: float64(y)}
	if err := json.Unmarshal([]byte(C.GoString(paths)), &d.Paths); err == nil && dragged != nil {
		dragged(d)
	}
}

// HideOnDeactivate sets NSWindow.hidesOnDeactivate. Call it on the main thread.
func HideOnDeactivate(window uintptr) { C.aidogHideOnDeactivate(C.uintptr_t(window)) }

// HookFileDrag reports files dragged over web views of an Objective-C class. It hooks once; call it
// on the main thread after the class is registered.
func HookFileDrag(class string, fn func(Drag)) bool {
	c := C.CString(class)
	defer C.free(unsafe.Pointer(c))
	dragged = fn
	return C.aidogHookFileDrag(c) != 0
}

// Swap exchanges two paths in one step; only some file systems can.
func Swap(a, b string) error {
	x, y := C.CString(a), C.CString(b)
	defer C.free(unsafe.Pointer(x))
	defer C.free(unsafe.Pointer(y))
	if errno := C.aidogSwap(x, y); errno != 0 {
		return syscall.Errno(errno)
	}
	return nil
}
