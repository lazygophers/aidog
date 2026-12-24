// Package fsevents is a minimal FSEvents binding: one recursive, per-file stream per root,
// with the flags of the Rust notify backend (FileEvents | NoDefer, latency 0, since now).
// It holds no file descriptor per watched file.
package fsevents

/*
#cgo LDFLAGS: -framework CoreServices
#include <stdint.h>
#include <stdlib.h>

void *aidogFSStart(const char *root, uintptr_t handle);
void aidogFSStop(void *watch);
*/
import "C"

import (
	"errors"
	"os"
	"runtime/cgo"
	"unsafe"
)

// Watch calls fn with every path changed at or below root until stop is called.
// fn runs on a system thread, one call at a time; stop must not be called from it.
// The watch is by path: it survives root being removed and created again.
func Watch(root string, fn func(path string)) (stop func(), err error) {
	if _, err := os.Stat(root); err != nil {
		return nil, err
	}
	h := cgo.NewHandle(fn)
	cRoot := C.CString(root)
	defer C.free(unsafe.Pointer(cRoot))
	w := C.aidogFSStart(cRoot, C.uintptr_t(h))
	if w == nil {
		h.Delete()
		return nil, errors.New("unable to start FSEvents stream: " + root)
	}
	return func() {
		C.aidogFSStop(w) // returns after the last callback
		h.Delete()
	}, nil
}

//export aidogFSEvent
func aidogFSEvent(handle C.uintptr_t, path *C.char) {
	cgo.Handle(handle).Value().(func(string))(C.GoString(path))
}
