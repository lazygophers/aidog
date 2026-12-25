package plugin

// Plugin hook scripts (Rust runner.rs, on goja). A script body sees `input` and `host.call(name,
// ...)` and returns an object. The caller stops a script through the context.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dop251/goja"
)

const (
	hostCallTimeout = time.Second
	scriptBudget    = time.Second
)

const overBudget = "budget"

// ScriptError is a failed hook script; Code is host_denied, host_timeout, invalid_output,
// script_runtime, budget_exhausted or wall_clock_timeout.
type ScriptError struct{ Code, Message string }

func (e *ScriptError) Error() string { return e.Code + ": " + e.Message }

// HostFunc is one function a script may call.
type HostFunc func(ctx context.Context, args []any) (any, error)

// RunScript runs script with input and the whitelisted host functions.
func RunScript(ctx context.Context, input any, script string, host map[string]HostFunc) (map[string]any, error) {
	vm := goja.New()
	var failed *ScriptError // the first host failure, kept even if the script catches it
	left, since := scriptBudget, time.Now()
	budget := time.AfterFunc(left, func() { vm.Interrupt(overBudget) })
	defer budget.Stop()
	pause := func() (resume func()) {
		if !budget.Stop() {
			return func() {}
		}
		left -= time.Since(since)
		return func() {
			since = time.Now()
			budget.Reset(left)
		}
	}
	deny := func(code, format string, a ...any) {
		e := &ScriptError{code, fmt.Sprintf(format, a...)}
		if failed == nil {
			failed = e
		}
		panic(vm.NewGoError(errors.New(e.Error())))
	}
	call := func(c goja.FunctionCall) goja.Value {
		name, ok := c.Argument(0).Export().(string)
		if !ok {
			panic(vm.NewTypeError("host.call(name, ...) needs a string name"))
		}
		var args []any
		for _, a := range c.Arguments[1:] {
			args = append(args, a.Export())
		}
		f := host[name]
		if f == nil {
			deny("host_denied", "host call \"%s\" is not whitelisted", name)
		}
		paused := pause() // host time is not the script's
		started := time.Now()
		out, err := f(ctx, args)
		paused()
		if time.Since(started) > hostCallTimeout {
			deny("host_timeout", "host call \"%s\" exceeded %v", name, hostCallTimeout)
		}
		if err != nil {
			deny("script_runtime", "host call \"%s\" failed: %v", name, err)
		}
		return vm.ToValue(out)
	}
	if err := errors.Join(vm.Set("input", input), vm.Set("host", map[string]any{"call": call})); err != nil {
		return nil, &ScriptError{"script_runtime", err.Error()}
	}
	stop := context.AfterFunc(ctx, func() { vm.Interrupt("cancelled") })
	defer stop()
	value, err := vm.RunString("(function() {\n" + script + "\n})()")
	if err != nil {
		var interrupted *goja.InterruptedError
		switch {
		case errors.As(err, &interrupted) && interrupted.Value() == overBudget:
			return nil, &ScriptError{"budget_exhausted", "script ran out of budget"}
		case errors.As(err, &interrupted):
			return nil, &ScriptError{"wall_clock_timeout", "script cancelled"}
		case failed != nil && strings.Contains(err.Error(), failed.Message):
			return nil, failed
		}
		return nil, &ScriptError{"script_runtime", err.Error()}
	}
	// Through JSON, so only JSON values come out (functions and undefined are dropped).
	stringify, _ := goja.AssertFunction(vm.Get("JSON").ToObject(vm).Get("stringify"))
	text, err := stringify(goja.Undefined(), value)
	if err != nil {
		return nil, &ScriptError{"invalid_output", "result not JSON-serializable: " + err.Error()}
	}
	out, _ := decodeJSON([]byte(text.String()))
	obj, ok := out.(map[string]any)
	if !ok {
		return nil, &ScriptError{"invalid_output", "script must return an object, got: " + string(encodeJSON(out))}
	}
	return obj, nil
}
