package plugin

// The sample plugins of sdk/ (one per language) through the ABI 1 load and call path, on the
// cases shared with the unit tests of the four libraries. A sample that is not built is
// skipped; sdk/README.md has the build commands.

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"testing"
	"time"

	"github.com/tetratelabs/wazero"
)

func TestSDKExamples(t *testing.T) {
	data, err := os.ReadFile("../../sdk/testcases.json")
	must(t, err)
	var cases struct {
		Validate []struct {
			Name, Input string
			Valid       bool
		}
	}
	must(t, json.Unmarshal(data, &cases))
	bindings := []string{"check_luhn", "check_iban", "check_cn_id"}
	for _, language := range []string{"rust", "go", "ts", "python"} {
		t.Run(language, func(t *testing.T) {
			module, err := os.ReadFile("../../sdk/examples/validator_" + language + ".wasm")
			if errors.Is(err, fs.ErrNotExist) {
				t.Skip("sample not built: see sdk/README.md")
			}
			must(t, err)
			rt, err := newRuntime(module, bindings)
			must(t, err)
			defer rt.close()
			must(t, rt.validateABI(bindings))
			rt.timeout = hookCallTimeout

			var calls int
			var total, slowest time.Duration
			var memory uint32
			for _, c := range cases.Validate {
				entry := "check_" + c.Name
				if c.Name != "luhn" && c.Name != "iban" && c.Name != "cn_id" {
					continue
				}
				// The limit is wall clock, so a busy machine can stop a call that takes well
				// under 1 ms. A sample that is really too slow times out all three times.
				var out []byte
				var elapsed time.Duration
				for attempt := 1; ; attempt++ {
					start := time.Now()
					out, err = rt.invoke(entry, []byte(c.Input), 1<<10)
					elapsed = time.Since(start)
					if !errors.Is(err, errTimeout) || attempt == 3 {
						break
					}
					t.Logf("%s(%q): timeout after %v, retrying", entry, c.Input, elapsed)
				}
				calls, total, slowest = calls+1, total+elapsed, max(slowest, elapsed)
				if err != nil {
					t.Errorf("%s(%q): %v after %v", entry, c.Input, err, elapsed)
					continue
				}
				if want := map[bool]string{true: "true", false: "false"}[c.Valid]; string(out) != want {
					t.Errorf("%s(%q) = %q, want %q", entry, c.Input, out, want)
				}
				memory = max(memory, memoryAfter(t, rt, entry, c.Input))
			}
			if calls == 0 {
				t.Fatal("no validator case")
			}
			if memory > memoryMax {
				t.Errorf("memory %d > %d", memory, memoryMax)
			}
			t.Logf("%d bytes, %d calls, mean %v, slowest %v, memory %d KiB",
				len(module), calls, total/time.Duration(calls), slowest, memory>>10)
		})
	}
}

// memoryAfter repeats a call on an instance it keeps, to read the size of its memory, which
// invoke does not report.
func memoryAfter(t *testing.T, w *wasmRuntime, entry, input string) uint32 {
	t.Helper()
	ctx := context.Background()
	mod, err := w.rt.InstantiateModule(ctx, w.module, wazero.NewModuleConfig().WithName("").WithStartFunctions())
	must(t, err)
	defer mod.Close(ctx)
	res, err := mod.ExportedFunction("alloc").Call(ctx, uint64(len(input)))
	must(t, err)
	ptr := res[0]
	mod.Memory().Write(uint32(ptr), []byte(input))
	_, err = mod.ExportedFunction(entry).Call(ctx, ptr, uint64(len(input)))
	must(t, err)
	return mod.Memory().Size()
}
