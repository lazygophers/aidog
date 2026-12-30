//go:build wasip1 || wasm_unknown

// ABI 1 plugin that checks identifier numbers. Build: see ../../README.md.
package main

import (
	"unsafe"

	aidogsdk "github.com/lazygophers/aidog/sdk/go"
)

var (
	input   [128]byte
	yesText = [4]byte{'t', 'r', 'u', 'e'}
	noText  = [5]byte{'f', 'a', 'l', 's', 'e'}
)

// TinyGo's wasm-unknown target runs nothing on instantiation and the host calls no start
// function, so alloc (always the host's first call) initialises the runtime.
//
//go:linkname initRuntime _initialize
func initRuntime()

//export alloc
func alloc(length int32) int32 {
	initRuntime()
	return buffer(length)
}

func buffer(length int32) int32 {
	if length < 0 || int(length) > len(input) {
		return 0
	}
	return int32(uintptr(unsafe.Pointer(&input)))
}

func check(name string, pointer, length int32) int64 {
	out := noText[:]
	if p := buffer(length); p != 0 && p == pointer && aidogsdk.Validate(name, string(input[:length])) {
		out = yesText[:]
	}
	return int64(uintptr(unsafe.Pointer(unsafe.SliceData(out))))<<32 | int64(len(out))
}

//go:wasmexport check_luhn
func checkLuhn(pointer, length int32) int64 { return check("luhn", pointer, length) }

//go:wasmexport check_iban
func checkIBAN(pointer, length int32) int64 { return check("iban", pointer, length) }

//go:wasmexport check_cn_id
func checkCNID(pointer, length int32) int64 { return check("cn_id", pointer, length) }

func main() {}
