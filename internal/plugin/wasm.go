package plugin

// The WASM runtime of plugin modules (Rust runtime.rs, on wazero). Modules get no imports and at
// most one memory. Per the 2026-12-22 decision there is no run time or memory limit; the input and
// output size ceilings of the callers stay.

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"runtime"
	"slices"
	"sync"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// Rust AdaptError; Error() is its Debug form, which reaches logs and command errors.
var errResourceLimit = errors.New("ResourceLimit")

type adaptError struct{ kind, text string }

func (e *adaptError) Error() string { return e.kind + "(" + quote(e.text) + ")" }

func invalidModule(format string, a ...any) error {
	return &adaptError{"InvalidModule", fmt.Sprintf(format, a...)}
}
func trap(err error) error { return &adaptError{"Trap", err.Error()} }

// callAdmission serialises module calls, as Rust does.
var callAdmission sync.Mutex

type wasmRuntime struct {
	rt     wazero.Runtime
	module wazero.CompiledModule
}

// hasImports scans the module's sections for a non-empty import section.
func hasImports(module []byte) bool {
	for p := 8; p < len(module); {
		id := module[p]
		size, n := binary.Uvarint(module[p+1:])
		if n <= 0 {
			return false
		}
		body := p + 1 + n
		if id == 2 {
			count, m := binary.Uvarint(module[min(body, len(module)):])
			return m > 0 && count > 0
		}
		if size > uint64(len(module)) {
			return false
		}
		p = body + int(size)
	}
	return false
}

func newRuntime(module []byte, exports []string) (*wasmRuntime, error) {
	ctx := context.Background()
	rt := wazero.NewRuntime(ctx)
	w := &wasmRuntime{rt: rt}
	fail := func(err error) (*wasmRuntime, error) {
		w.close()
		return nil, err
	}
	compiled, err := rt.CompileModule(ctx, module)
	if err != nil {
		return fail(invalidModule("%s", err))
	}
	w.module = compiled
	if hasImports(module) {
		return fail(invalidModule("imports are not supported"))
	}
	for _, name := range exports {
		if compiled.ExportedFunctions()[name] == nil {
			return fail(invalidModule("missing function export %s", name))
		}
	}
	runtime.SetFinalizer(w, (*wasmRuntime).close)
	return w, nil
}

func (w *wasmRuntime) close() { _ = w.rt.Close(context.Background()) }

func (w *wasmRuntime) validateABI(bindings []string) error {
	if w.module.ExportedMemories()["memory"] == nil {
		return invalidModule("missing memory export")
	}
	check := func(name string, params int, result api.ValueType) error {
		f := w.module.ExportedFunctions()[name]
		if f == nil {
			return invalidModule("missing function export %s", name)
		}
		args, results := f.ParamTypes(), f.ResultTypes()
		if len(args) != params || slices.ContainsFunc(args, func(t api.ValueType) bool { return t != api.ValueTypeI32 }) ||
			len(results) != 1 || results[0] != result {
			return invalidModule("invalid ABI signature for %s", name)
		}
		return nil
	}
	if err := check("alloc", 1, api.ValueTypeI32); err != nil {
		return err
	}
	for _, b := range bindings {
		if err := check(b, 2, api.ValueTypeI64); err != nil {
			return err
		}
	}
	return nil
}

// invoke runs one export over input in a fresh instance.
func (w *wasmRuntime) invoke(entry string, input []byte, maxIO int) ([]byte, error) {
	if len(input) > maxIO || len(input) > math.MaxInt32 {
		return nil, errResourceLimit
	}
	callAdmission.Lock()
	defer callAdmission.Unlock()
	ctx := context.Background()
	mod, err := w.rt.InstantiateModule(ctx, w.module, wazero.NewModuleConfig().WithName("").WithStartFunctions())
	if err != nil {
		return nil, trap(err)
	}
	defer mod.Close(ctx)
	memory, alloc, binding := mod.ExportedMemory("memory"), mod.ExportedFunction("alloc"), mod.ExportedFunction(entry)
	if memory == nil || alloc == nil || binding == nil {
		return nil, trap(errors.New("missing export"))
	}
	res, err := alloc.Call(ctx, uint64(len(input)))
	if err != nil {
		return nil, trap(err)
	}
	ptr := uint32(res[0])
	if !memory.Write(ptr, input) {
		return nil, trap(errors.New("out of bounds memory access"))
	}
	res, err = binding.Call(ctx, uint64(ptr), uint64(len(input)))
	if err != nil {
		return nil, trap(err)
	}
	outPtr, outLen := uint32(res[0]>>32), uint32(res[0])
	if int64(outLen) > int64(maxIO) {
		return nil, errResourceLimit
	}
	out, ok := memory.Read(outPtr, outLen)
	if !ok {
		return nil, trap(errors.New("out of bounds memory access"))
	}
	return slices.Clone(out), nil
}
