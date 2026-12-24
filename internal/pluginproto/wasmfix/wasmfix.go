// Package wasmfix hand assembles the minimal platform plugin used by the protocol conversion tests.
package wasmfix

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// Function is one export: "echo" returns its input, "const" returns Data, "sse" picks Frames by the
// digit of the upstream event name. A trap's text is the runtime's own, so failures answer non-JSON.
type Function struct {
	Name, Kind, Data string
	Frames           map[byte]string
}

func uleb(v uint64) []byte { return binary.AppendUvarint(nil, v) }

func sleb(v int64) []byte {
	var out []byte
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if v == 0 && b&0x40 == 0 || v == -1 && b&0x40 != 0 {
			return append(out, b)
		}
		out = append(out, b|0x80)
	}
}

func vec(items ...[]byte) []byte {
	out := uleb(uint64(len(items)))
	for _, i := range items {
		out = append(out, i...)
	}
	return out
}

func sized(b []byte) []byte { return append(uleb(uint64(len(b))), b...) }

func export(name string, kind byte, index int) []byte {
	return append(append(sized([]byte(name)), kind), uleb(uint64(index))...)
}

// Module builds a module with memory, alloc and the functions.
func Module(functions []Function) []byte {
	const input = 4 << 16
	var data []byte // placed at address 0
	store := func(s string) uint64 {
		at := len(data)
		data = append(data, s...)
		return uint64(at)<<32 | uint64(len(s))
	}
	types := [][]byte{{0x60, 1, 0x7f, 1, 0x7f}, {0x60, 2, 0x7f, 0x7f, 1, 0x7e}}
	funcs := [][]byte{{0}}
	exports := [][]byte{append(sized([]byte("memory")), 2, 0), export("alloc", 0, 0)}
	body := func(code ...byte) []byte { return sized(append(append([]byte{0}, code...), 0x0b)) }
	bodies := [][]byte{body(append([]byte{0x41}, sleb(input)...)...)}
	for i, f := range functions {
		var code []byte
		switch f.Kind {
		case "echo":
			code = []byte{0x20, 0, 0xad, 0x42, 32, 0x86, 0x20, 1, 0xad, 0x84}
		case "const":
			code = append([]byte{0x42}, sleb(int64(store(f.Data)))...)
		case "sse":
			empty := store("[]")
			values := map[byte]uint64{}
			for k := range 128 {
				if s, ok := f.Frames[byte('0'+k)]; ok {
					values[byte(k)] = store(s)
				}
			}
			for len(data)%8 != 0 {
				data = append(data, 0)
			}
			table := len(data)
			for k := range 128 {
				v, ok := values[byte(k)]
				if !ok {
					v = empty
				}
				data = binary.LittleEndian.AppendUint64(data, v)
			}
			// input is {"event":"N",...}: byte 10 is N.
			code = []byte{0x20, 0, 0x2d, 0, 10, 0x41, '0', 0x6b, 0x41, 3, 0x74, 0x29, 3}
			code = append(code, uleb(uint64(table))...)
		}
		funcs = append(funcs, []byte{1})
		exports = append(exports, export(f.Name, 0, i+1))
		bodies = append(bodies, body(code...))
	}
	module := []byte{0, 'a', 's', 'm', 1, 0, 0, 0}
	section := func(id byte, content []byte) { module = append(append(module, id), sized(content)...) }
	section(1, vec(types...))
	section(3, vec(funcs...))
	section(5, []byte{1, 0, 8})
	section(7, vec(exports...))
	section(10, vec(bodies...))
	section(11, vec(append([]byte{0, 0x41, 0, 0x0b}, sized(data)...)))
	return module
}

// Entry is one platform of the fixture package.
type Entry struct {
	Code      string
	Protocols []string // of the preset's default endpoints
	BaseURL   string
	// Policy is extra_fields; Broken is the operation that answers non-JSON.
	Policy, Broken string
	// PerRequest prices the model by the call instead of by tokens.
	PerRequest bool
}

const (
	Model = "plug-model"

	claudeAnswer = `{"id":"msg_p","type":"message","role":"assistant","model":"up","content":[{"type":"text","text":"from plugin"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":2}}`
	codexAnswer  = `{"id":"chatcmpl-p","object":"chat.completion","model":"up","choices":[{"index":0,"message":{"role":"assistant","content":"from plugin"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":2}}`
	otherAnswer  = `{"candidates":[{"content":{"role":"model","parts":[{"text":"from plugin"}]},"finishReason":"STOP"}]}`
)

// Frames are the stream events of the upstream event names 1 to 3.
var Frames = map[byte]string{
	'1': `[{"type":"start","id":"plug-1","model":"up"},{"type":"delta","text":"hel"}]`,
	'2': `[{"type":"delta","text":"lo"},{"type":"tool_delta","index":0,"id":"t1","name":"f","input":"{}"}]`,
	'3': `[{"type":"usage","usage":{"prompt_tokens":5,"completion_tokens":6}},{"type":"stop","finish_reason":"end_turn"}]`,
	'4': `{}`,
}

// Package is the package.json and module.wasm of a plugin providing the entries.
func Package(entries []Entry) (manifest, module []byte) {
	var functions []Function
	var list []map[string]any
	contracts := make([][]map[string]any, len(entries))
	exports := make([][]string, len(entries))
	for n, e := range entries {
		for i, protocol := range e.Protocols {
			for _, op := range []string{"convert_request", "convert_response", "parse_sse", "extract_usage", "classify_upstream_error"} {
				for _, format := range []string{"claude_code", "codex_tui", "default"} {
					c := map[string]any{"endpoint": "default/" + string(rune('0'+i)), "operation": op, "client_format": format, "state": "unsupported"}
					raw := strings.HasSuffix(protocol, "_native")
					if raw || op == "convert_request" || op == "convert_response" || op == "parse_sse" {
						name := strings.Join([]string{"f", string(rune('a' + n)), string(rune('0' + i)), op, format}, "_")
						f := Function{Name: name, Kind: "echo"}
						switch op {
						case "convert_response":
							f.Kind, f.Data = "const", map[string]string{"claude_code": claudeAnswer, "codex_tui": codexAnswer, "default": otherAnswer}[format]
						case "parse_sse":
							f.Kind, f.Frames = "sse", Frames
						}
						if e.Broken == op {
							f.Kind, f.Data = "const", "nope"
						}
						functions = append(functions, f)
						exports[n] = append(exports[n], name)
						c["state"], c["binding"] = "supported", name
						if raw {
							c["upstream_format"] = protocol
						}
						if e.Policy != "" && op == "convert_request" {
							c["extra_fields"] = e.Policy
						}
					}
					contracts[n] = append(contracts[n], c)
				}
			}
		}
	}
	module = Module(functions)
	sum := sha256.Sum256(module)
	for n, e := range entries {
		var endpoints []map[string]any
		for _, p := range e.Protocols {
			endpoints = append(endpoints, map[string]any{"protocol": p, "base_url": e.BaseURL})
		}
		price := map[string]any{"input": 0.000001, "output": 0.000002}
		if e.PerRequest {
			price = map[string]any{"input": 0, "unit": "request", "unit_price": 0.01}
		}
		list = append(list, map[string]any{"id": "e" + string(rune('a'+n)), "kind": "platform", "version": "1.0.0", "code": e.Code,
			"preset":   map[string]any{"name": map[string]any{"zh-Hans": "p"}, "endpoints": map[string]any{"default": endpoints}},
			"models":   []any{map[string]any{"model_id": Model, "price": price}},
			"contract": contracts[n], "exports": exports[n],
			"wasm":     map[string]any{"path": "module.wasm", "interface_version": "1", "sha256": hex.EncodeToString(sum[:])}})
	}
	manifest, _ = json.Marshal(map[string]any{"id": "acme", "name": "Acme", "version": "1.0.0", "author": "acme", "description": "protocol conversion fixture",
		"engines": map[string]any{"aidog": ">=0.1.0"}, "permissions": []any{}, "entries": list})
	return manifest, module
}
