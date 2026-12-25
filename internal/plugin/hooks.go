package plugin

// The WASM middleware hooks of the request path (Rust middleware_hooks.rs). The loaded set is
// process-wide and replaced whole after every plugin change.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Phases a hook can bind to.
const (
	InboundGroup    = "inbound_group"
	InboundPlatform = "inbound_platform"
	Outbound        = "outbound"
	PhaseClassify   = "classify"
)

const (
	maxHookIO        = 1 << 20
	maxHooksPerPhase = 8
	phaseTimeout     = 30 * time.Millisecond
)

type loadedHook struct {
	pkg, phase, binding string
	runtime             *wasmRuntime
}

var loadedHooks atomic.Pointer[[]loadedHook]

func (m *Manager) reloadHooks() error {
	packages, err := listPackages(m.d)
	if err != nil {
		return err
	}
	slices.SortFunc(packages, func(a, b PackageRow) int { return strings.Compare(a.ID, b.ID) })
	var hooks []loadedHook
	for _, p := range packages {
		if !p.Enabled {
			continue
		}
		man, err := ParseManifest([]byte(p.ManifestJSON))
		if err != nil {
			continue
		}
		for i := range man.Entries {
			e := &man.Entries[i]
			declared, err := e.hooks()
			if err != nil || e.Wasm == nil {
				continue
			}
			rt, err := loadHookModule(m.root, p.ID, p.Version, e.Wasm, e.bindings())
			if err != nil {
				slog.Warn("middleware WASM module unavailable", "package", p.ID, "error", err)
				continue
			}
			for _, h := range declared {
				hooks = append(hooks, loadedHook{p.ID, h.Phase, h.Binding, rt})
			}
		}
	}
	loadedHooks.Store(&hooks)
	return nil
}

// LoadHooks loads the hooks of the installed packages at startup.
func (m *Manager) LoadHooks() error {
	switchLock.Lock()
	defer switchLock.Unlock()
	return m.reloadHooks()
}

func loadHookModule(root, id, version string, w *Wasm, bindings []string) (*wasmRuntime, error) {
	dir, err := findVersion(root, id, version)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, w.Path)
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("WASM module must be a regular file")
	}
	data, err := readCapped(path, moduleMax)
	if err != nil {
		return nil, err
	}
	if len(data) > moduleMax || sha256Hex(data) != w.SHA256 {
		return nil, errors.New("invalid WASM size or digest")
	}
	rt, err := newRuntime(data, bindings)
	if err != nil {
		return nil, err
	}
	rt.timeout = hookCallTimeout
	return rt, rt.validateABI(bindings)
}

func hooksOf(phase string) (out []loadedHook) {
	if all := loadedHooks.Load(); all != nil {
		for _, h := range *all {
			if h.phase == phase {
				out = append(out, h)
			}
		}
	}
	return out
}

// HasPhase reports whether any loaded hook binds to phase.
func HasPhase(phase string) bool { return len(hooksOf(phase)) > 0 }

type verdict struct {
	Action      string  `json:"action"`
	Pointer     *string `json:"pointer"`
	Replacement *string `json:"replacement"`
	Retryable   *bool   `json:"retryable"`
}

// parseVerdict reads a verdict as Rust's serde does (internally tagged, deny_unknown_fields):
// keys are exact, "action" appears once, rewrite and classify take their own fields and nothing
// else, and continue and block ignore whatever else they carry.
func parseVerdict(b []byte) (v verdict, ok bool) {
	if !utf8.Valid(b) || !json.Valid(b) {
		return v, false
	}
	d := json.NewDecoder(bytes.NewReader(b))
	if t, _ := d.Token(); t != json.Delim('{') {
		return sequenceVerdict(b)
	}
	fields, repeated := map[string]json.RawMessage{}, map[string]bool{}
	for d.More() {
		key, err := d.Token()
		var value json.RawMessage
		if err != nil || d.Decode(&value) != nil {
			return v, false
		}
		name := key.(string)
		repeated[name] = fields[name] != nil
		fields[name] = value
	}
	read := func(name string, into any) bool {
		raw := fields[name]
		return raw != nil && !repeated[name] && string(raw) != "null" && json.Unmarshal(raw, into) == nil
	}
	if !read("action", &v.Action) {
		return v, false
	}
	switch v.Action {
	case "continue", "block":
		return v, true
	case "rewrite":
		return v, len(fields) == 3 && read("pointer", &v.Pointer) && read("replacement", &v.Replacement)
	case "classify":
		return v, len(fields) == 2 && read("retryable", &v.Retryable)
	}
	return v, false
}

// sequenceVerdict is the positional form serde also reads: the tag, then the fields in order.
func sequenceVerdict(b []byte) (v verdict, ok bool) {
	var items []json.RawMessage
	if json.Unmarshal(b, &items) != nil || len(items) == 0 || json.Unmarshal(items[0], &v.Action) != nil {
		return v, false
	}
	read := func(i int, into any) bool {
		return string(items[i]) != "null" && json.Unmarshal(items[i], into) == nil
	}
	switch v.Action {
	case "continue", "block":
		return v, len(items) == 1
	case "rewrite":
		return v, len(items) == 3 && read(1, &v.Pointer) && read(2, &v.Replacement)
	case "classify":
		return v, len(items) == 2 && read(1, &v.Retryable)
	}
	return v, false
}

// rewriteText replaces the string at a JSON pointer whose last step is content or text.
func rewriteText(body any, pointer, replacement string) bool {
	if last := pointer[strings.LastIndex(pointer, "/")+1:]; last != "content" && last != "text" || !strings.HasPrefix(pointer, "/") {
		return false
	}
	steps := strings.Split(pointer[1:], "/")
	for i, step := range steps {
		step = strings.ReplaceAll(strings.ReplaceAll(step, "~1", "/"), "~0", "~")
		last := i == len(steps)-1
		switch node := body.(type) {
		case map[string]any:
			next, ok := node[step]
			if !ok {
				return false
			}
			if last {
				if _, ok := next.(string); ok {
					node[step] = replacement
					return true
				}
				return false
			}
			body = next
		case []any:
			n, err := strconv.Atoi(step)
			if err != nil || step[0] == '+' || step[0] == '-' || n >= len(node) || last || len(step) > 1 && step[0] == '0' {
				return false
			}
			body = node[n]
		default:
			return false
		}
	}
	return false
}

// applyHooks runs the phase's hooks; it returns the verdict that ends the phase (block or
// classify), or nil. raw is the body as received, nil when only the parsed value exists.
func applyHooks(hooks []loadedHook, phase, model string, status *int, body any, raw []byte, changed *bool) *verdict {
	if !json.Valid(raw) {
		raw = nil
	}
	var input []byte
	ctx, cancel := context.WithTimeout(context.Background(), phaseTimeout)
	defer cancel()
	for _, h := range hooks[:min(len(hooks), maxHooksPerPhase)] {
		if input == nil {
			b := raw
			if b == nil {
				b = encodeJSON(body)
			}
			head := encodeJSON(struct {
				Phase  string `json:"phase"`
				Model  string `json:"model"`
				Status *int   `json:"status"`
			}{phase, model, status})
			input = slices.Concat(head[:len(head)-1], []byte(`,"body":`), bytes.TrimSpace(b), []byte("}"))
			if len(input) > maxHookIO {
				slog.Warn("middleware WASM input exceeds limit", "package", h.pkg)
				return nil
			}
		}
		out, err := h.runtime.invokeBy(ctx, h.binding, input, maxHookIO)
		if errors.Is(err, errAdmission) {
			slog.Warn("middleware WASM admission timed out", "package", h.pkg, "phase", phase)
			return nil
		}
		if ctx.Err() != nil {
			slog.Warn("middleware WASM phase timed out", "package", h.pkg)
			return nil
		}
		v, ok := verdict{}, false
		if err == nil {
			v, ok = parseVerdict(out)
		}
		inbound := phase == InboundGroup || phase == InboundPlatform
		switch {
		case ok && v.Action == "continue":
		case ok && v.Action == "rewrite" && phase != PhaseClassify:
			if rewriteText(body, *v.Pointer, *v.Replacement) {
				*changed, input, raw = true, nil, nil
			}
		case ok && v.Action == "block" && inbound, ok && v.Action == "classify" && phase == PhaseClassify:
			return &v
		default:
			slog.Warn("invalid middleware WASM verdict", "package", h.pkg, "error", err)
		}
	}
	return nil
}

func apply(phase, model string, status *int, body any, raw []byte, changed *bool) *verdict {
	hooks := hooksOf(phase)
	if len(hooks) == 0 {
		return nil
	}
	if len(raw) > maxHookIO {
		slog.Warn("middleware WASM input exceeds limit", "phase", phase)
		return nil
	}
	return applyHooks(hooks, phase, model, status, body, raw, changed)
}

// ApplyRequest runs an inbound phase over a parsed request, rewriting it in place.
func ApplyRequest(phase, model string, body any, raw []byte) (blocked, changed bool) {
	v := apply(phase, model, nil, body, raw, &changed)
	return v != nil && v.Action == "block", changed
}

// ApplyRequestBytes is ApplyRequest over the raw request of a passthrough.
func ApplyRequestBytes(phase, model string, raw []byte) (out []byte, blocked bool) {
	if !HasPhase(phase) {
		return raw, false
	}
	if len(raw) > maxHookIO {
		slog.Warn("middleware WASM request exceeds limit", "phase", phase)
		return raw, false
	}
	body, ok := decodeJSON(raw)
	if !ok {
		return raw, false
	}
	blocked, changed := ApplyRequest(phase, model, body, raw)
	if changed && !blocked {
		return encodeJSON(body), false
	}
	return raw, blocked
}

// RewriteResponse runs the outbound phase; ok is true when the body changed.
func RewriteResponse(model string, body []byte) (out string, ok bool) {
	if len(body) > maxHookIO || !HasPhase(Outbound) {
		return "", false
	}
	v, valid := decodeJSON(body)
	if !valid {
		return "", false
	}
	changed := false
	apply(Outbound, model, nil, v, body, &changed)
	if !changed {
		return "", false
	}
	return string(encodeJSON(v)), true
}

// ClassifyError asks the hooks whether an upstream error is retryable.
func ClassifyError(model string, status int, body string) (retryable, ok bool) {
	if len(body) > maxHookIO || !HasPhase(PhaseClassify) {
		return false, false
	}
	v, valid := decodeJSON([]byte(body))
	if !valid {
		v = body
	}
	changed := false
	if r := apply(PhaseClassify, model, &status, v, []byte(body), &changed); r != nil {
		return *r.Retryable, true
	}
	return false, false
}
