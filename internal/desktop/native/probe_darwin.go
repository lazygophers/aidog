package native

/*
#include <stdlib.h>
#include "native.h"
*/
import "C"

import "unsafe"

// Probes of the tests (cgo cannot live in a test file).

func newProbe(class string) uintptr {
	c := C.CString(class)
	defer C.free(unsafe.Pointer(c))
	return uintptr(C.aidogNewProbe(c))
}

func probeHides(p uintptr) bool { return C.aidogProbeHides(C.uintptr_t(p)) != 0 }

func probeDrag(p uintptr, path string) {
	c := C.CString(path)
	defer C.free(unsafe.Pointer(c))
	C.aidogProbeDrag(C.uintptr_t(p), c)
}

func probeLastAnswer(p uintptr) int { return int(C.aidogProbeLastAnswer(C.uintptr_t(p))) }
