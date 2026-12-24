package plugin

import (
	"bytes"
	"strconv"
	"testing"
)

// The verdicts the frozen Rust kernel honours and ignores (serde's internally tagged enum:
// tools/parity/blackbox/wasmhooks plays the same ones against both kernels).
func TestVerdictParsingMatchesRust(t *testing.T) {
	for in, want := range map[string]bool{
		`{"action":"continue"}`: true,
		`{"action":"block"}`:    true,
		// The unit actions ignore whatever else they carry.
		`{"action":"block","reason":"x"}`:                                    true,
		`{"action":"block","pointer":"/a","replacement":1,"retryable":true}`: true,
		`{"action":"continue","x":1,"x":2}`:                                  true,
		`{"action":"continue","action":"block"}`:                             false,
		`{"Action":"block"}`:                                                 false,
		`{"action":"Block"}`:                                                 false,
		`{"action":"block"} x`:                                               false,
		// serde also reads the tag and the fields positionally.
		`["block"]`:                  true,
		`["rewrite","/content","m"]`: true,
		`["classify",false]`:         true,
		`["block",1]`:                false,
		`["rewrite","/content"]`:     false,
		`["classify",null]`:          false,
		`[]`:                         false,
		`{"action":"rewrite","pointer":"/content","replacement":""}`:                    true,
		`{"action":"rewrite","pointer":"/content","replacement":"m","retryable":null}`:  false,
		`{"action":"rewrite","pointer":"/content","replacement":"m","replacement":"n"}`: false,
		`{"action":"rewrite","pointer":"/content","replacement":null}`:                  false,
		`{"action":"rewrite","Pointer":"/content","replacement":"m"}`:                   false,
		`{"action":"classify","retryable":false}`:                                       true,
		`{"action":"classify","retryable":false,"x":1}`:                                 false,
		`{"action":"classify","retryable":null}`:                                        false,
		`{"action":"classify","retryable":"false"}`:                                     false,
	} {
		if _, ok := parseVerdict([]byte(in)); ok != want {
			t.Errorf("%s: accepted=%v, want %v", in, ok, want)
		}
	}
}

// A pointer index is digits only, as serde_json's pointer_mut reads it.
func TestRewritePointerIndex(t *testing.T) {
	for index, want := range map[string]bool{"0": true, "+0": false, "-0": false, "00": false, "1": false, "x": false} {
		body := map[string]any{"messages": []any{map[string]any{"content": "a"}}}
		if got := rewriteText(body, "/messages/"+index+"/content", "b"); got != want {
			t.Error(strconv.Quote(index), got)
		}
	}
}

// Cost of one hook call by body size; the module returns its input.
func BenchmarkHookCall(b *testing.B) {
	// echoModule with 17 pages of memory instead of one.
	module := bytes.Replace(echoModule, []byte{5, 3, 1, 0, 1}, []byte{5, 3, 1, 0, 17}, 1)
	rt, err := newRuntime(module, []string{"run"})
	if err != nil {
		b.Fatal(err)
	}
	for _, size := range []int{1 << 10, 64 << 10, 1 << 20} {
		b.Run(strconv.Itoa(size>>10)+"KiB", func(b *testing.B) {
			input := make([]byte, size)
			for i := range input {
				input[i] = 'a'
			}
			b.SetBytes(int64(size))
			b.ReportAllocs()
			for range b.N {
				if _, err := rt.invoke("run", input, maxHookIO); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
