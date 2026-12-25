package plugin

// The run limits of hook modules and scripts, the numbers of Rust (middleware_hooks.rs,
// runtime.rs, runner.rs).

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// bodyModule is an ABI 1 module with a one page memory whose run function has the given code.
func bodyModule(code ...byte) []byte {
	run := append(append([]byte{0}, code...), 0x0b)
	bodies := append([]byte{2, 4, 0, 0x41, 0, 0x0b, byte(len(run))}, run...)
	m := []byte{0, 'a', 's', 'm', 1, 0, 0, 0,
		1, 12, 2, 0x60, 1, 0x7f, 1, 0x7f, 0x60, 2, 0x7f, 0x7f, 1, 0x7e,
		3, 3, 2, 0, 1,
		5, 3, 1, 0, 1,
		7, 24, 3, 6, 'm', 'e', 'm', 'o', 'r', 'y', 2, 0, 5, 'a', 'l', 'l', 'o', 'c', 0, 0, 3, 'r', 'u', 'n', 0, 1,
		10, byte(len(bodies))}
	return append(m, bodies...)
}

// loop br 0 end unreachable
var spin = []byte{0x03, 0x40, 0x0c, 0x00, 0x0b, 0x00}

func mustRuntime(t *testing.T, code ...byte) *wasmRuntime {
	t.Helper()
	rt, err := newRuntime(bodyModule(code...), []string{"run"})
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

// finishes fails the test when f does not return; the old code never did.
func finishes(t *testing.T, f func()) time.Duration {
	t.Helper()
	started, done := time.Now(), make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still running after 5s")
	}
	return time.Since(started)
}

func TestModuleMemoryLimit(t *testing.T) {
	// i32.const n, memory.grow, drop, i64.const 0: 255 more pages make 16 MiB, 256 pass it.
	within := mustRuntime(t, 0x41, 0xff, 0x01, 0x40, 0x00, 0x1a, 0x42, 0x00)
	if _, err := within.invoke("run", []byte("{}"), maxHookIO); err != nil {
		t.Errorf("16 MiB = %v", err)
	}
	beyond := mustRuntime(t, 0x41, 0x80, 0x02, 0x40, 0x00, 0x1a, 0x42, 0x00)
	if _, err := beyond.invoke("run", []byte("{}"), maxHookIO); !errors.Is(err, errResourceLimit) {
		t.Errorf("past 16 MiB = %v", err)
	}
}

func TestLoopingModuleTimesOut(t *testing.T) {
	rt := mustRuntime(t, spin...)
	var err error
	took := finishes(t, func() { _, err = rt.invoke("run", []byte("{}"), maxHookIO) })
	if err == nil || err.Error() != "Timeout" || took < time.Second {
		t.Errorf("after %v: %v", took, err)
	}
}

func TestLoopingHookDoesNotBlockRequests(t *testing.T) {
	var log bytes.Buffer
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	rt := mustRuntime(t, spin...)
	rt.timeout = hookCallTimeout
	hook := loadedHook{"p", InboundGroup, "run", rt}
	hooks := []loadedHook{hook, hook, hook, hook, hook, hook, hook, hook}
	for range 2 {
		var v *verdict
		changed := false
		took := finishes(t, func() { v = applyHooks(hooks, InboundGroup, "m", nil, map[string]any{}, nil, &changed) })
		if v != nil || changed || took > time.Second {
			t.Fatalf("after %v: %v %v", took, v, changed)
		}
	}
	if !strings.Contains(log.String(), "phase timed out") {
		t.Errorf("log = %s", log.String())
	}
}

func TestScriptBudget(t *testing.T) {
	var err error
	finishes(t, func() { _, err = RunScript(context.Background(), nil, "for(;;){}", nil) })
	var se *ScriptError
	if !errors.As(err, &se) || se.Code != "budget_exhausted" {
		t.Errorf("err = %v", err)
	}
	// Time inside host calls is not the script's.
	host := map[string]HostFunc{"wait": func(context.Context, []any) (any, error) {
		time.Sleep(700 * time.Millisecond)
		return nil, nil
	}}
	if _, err := RunScript(context.Background(), nil, "host.call('wait'); host.call('wait'); return {}", host); err != nil {
		t.Errorf("host time counted: %v", err)
	}
}
