package plugin

// Protocol conversion by an installed platform plugin (Rust InstalledAdapter, PinnedPluginEntry,
// adapt_installed). The gateway's forward path is the caller.

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/lazygophers/aidog/internal/jsonerr"
)

// ioCeiling bounds a conversion's input and output (the former guest memory size).
const ioCeiling = 16 << 20

var errEntryMissing = errors.New("插件条目缺失")

// PinnedEntry is the active plugin entry of a platform code, its version files kept until Release.
type PinnedEntry struct {
	m        *Manager
	Manifest *Manifest
	Entry    *Entry
	Release  func()
}

// Pin reads the active entry of code; nil when no enabled plugin provides it.
func (m *Manager) Pin(code string) (*PinnedEntry, error) {
	switchLock.Lock()
	defer switchLock.Unlock()
	var entryID, manifest string
	err := m.d.Main.Read.QueryRow("SELECT e.entry_id, p.manifest_json FROM plugin_entry e JOIN plugin_package p ON p.id = e.package_id WHERE e.kind = 'platform' AND e.status = 'active' AND p.enabled = 1 AND e.code = ?", code).Scan(&entryID, &manifest)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	man, err := ParseManifest([]byte(manifest))
	if err != nil {
		return nil, err
	}
	for i := range man.Entries {
		if e := &man.Entries[i]; e.ID == entryID && e.Code == code && e.Kind == "platform" {
			return &PinnedEntry{m, man, e, pinVersion(man.ID, man.Version.String())}, nil
		}
	}
	return nil, errEntryMissing
}

// Supports reports whether the contract declares the operation as supported.
func (p *PinnedEntry) Supports(endpoint, operation, clientFormat string) bool {
	return ensureSupported(p.Entry.Contract, endpoint, operation, clientFormat) == nil
}

// Adapter runs the conversion operations of one entry.
type Adapter struct {
	PackageID string
	contract  []Contract
	runtime   *wasmRuntime
}

// Load compiles the entry's module; nil when the entry has none.
func (p *PinnedEntry) Load() (*Adapter, error) {
	w := p.Entry.Wasm
	if w == nil {
		return nil, nil
	}
	module, err := readCapped(filepath.Join(p.m.root, "platform", p.Manifest.ID, p.Manifest.Version.String(), w.Path), moduleMax)
	if err != nil {
		return nil, err
	}
	if len(module) > moduleMax {
		return nil, errResourceLimit
	}
	if sha256Hex(module) != w.SHA256 {
		return nil, errors.New("WASM SHA-256 不匹配")
	}
	var bindings []string
	for _, c := range p.Entry.Contract {
		if c.Binding != nil {
			bindings = append(bindings, *c.Binding)
		}
	}
	rt, err := newRuntime(module, bindings)
	if err != nil {
		return nil, err
	}
	return &Adapter{p.Manifest.ID, p.Entry.Contract, rt}, nil
}

// ForChat picks the default endpoint of the wire protocol that converts both ways and loads the
// adapter; nil when the entry has no module.
func (p *PinnedEntry) ForChat(wire, clientFormat, responseOperation string) (*Adapter, string, error) {
	if p.Entry.Wasm == nil {
		return nil, "", nil
	}
	branches, _ := p.Entry.Preset["endpoints"].(map[string]any)
	list, ok := branches["default"].([]any)
	if !ok {
		return nil, "", errors.New("插件端点缺失")
	}
	for i, ep := range list {
		m, _ := ep.(map[string]any)
		name := fmt.Sprintf("default/%d", i)
		if m["protocol"] == wire && ensureSupported(p.Entry.Contract, name, "convert_request", clientFormat) == nil &&
			ensureSupported(p.Entry.Contract, name, responseOperation, clientFormat) == nil {
			a, err := p.Load()
			return a, name, err
		}
	}
	return nil, "", fmt.Errorf("插件端点不支持双向转换: %s, %s", wire, clientFormat)
}

// ClientFormat is the client format a wire protocol speaks.
func ClientFormat(wire string) string {
	switch wire {
	case "anthropic":
		return "claude_code"
	case "openai", "openai_responses", "openai_completions":
		return "codex_tui"
	}
	return "default"
}

// ExtraFieldsPolicy is what to do with request fields the plugin does not convert.
func (a *Adapter) ExtraFieldsPolicy(endpoint, clientFormat string) string {
	if c := findContract(a.contract, endpoint, "convert_request", clientFormat); c != nil && c.ExtraFields != nil {
		return *c.ExtraFields
	}
	return "passthrough"
}

// Adapt runs one declared operation over a JSON value.
func (a *Adapter) Adapt(endpoint, operation, clientFormat string, input any) (any, error) {
	if err := ensureSupported(a.contract, endpoint, operation, clientFormat); err != nil {
		return nil, &adaptError{"Unsupported", err.Error()}
	}
	c := findContract(a.contract, endpoint, operation, clientFormat)
	if c.Binding == nil {
		return nil, invalidModule("missing binding")
	}
	out, err := a.runtime.invoke(*c.Binding, encodeJSON(input), ioCeiling)
	if err != nil {
		return nil, err
	}
	v, ok := decodeJSON(out)
	if !ok {
		return nil, &adaptError{"Trap", "invalid adapter JSON: " + jsonerr.Serde(out)}
	}
	return v, nil
}

// AdaptInstalled runs an operation of the plugin serving code; ok is false when none does.
func (m *Manager) AdaptInstalled(code, endpoint, operation, clientFormat string, input any) (out any, ok bool, err error) {
	p, err := m.Pin(code)
	if err != nil || p == nil {
		return nil, false, err
	}
	defer p.Release()
	if p.Entry.Wasm == nil {
		return nil, false, nil
	}
	if err := ensureSupported(p.Entry.Contract, endpoint, operation, clientFormat); err != nil {
		return nil, false, &adaptError{"Unsupported", err.Error()}
	}
	a, err := p.Load()
	if err != nil {
		return nil, false, err
	}
	out, err = a.Adapt(endpoint, operation, clientFormat, input)
	return out, err == nil, err
}
