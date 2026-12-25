package plugin

// The packages compiled into the program and installed at startup (Rust builtin.rs, missing.rs,
// aidog_core/build.rs::BUILTIN_IDS). builtin/ is a copy of plugins/ (go:embed cannot reach it);
// TestEmbeddedMatchesPlugins fails when it goes stale.

import (
	"embed"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"

	"github.com/lazygophers/aidog/internal/db"
)

//go:embed builtin
var builtinFS embed.FS

var builtinIDs = strings.Fields("zhipu anthropic openai google deepseek moonshot minimax magpie passthrough newapi " +
	"mw-contact-pii mw-content-filter mw-date-rewrite mw-error-classify mw-id-cn mw-phone mw-secrets")

func builtinPackage(id string) (data []byte, sig string) {
	data, _ = builtinFS.ReadFile("builtin/" + id + "/" + packageFile)
	s, _ := builtinFS.ReadFile("builtin/" + id + "/" + sigFile)
	return data, string(s)
}

func isBuiltinID(id string) bool { return slices.Contains(builtinIDs, id) }

// builtinCodes are the platform codes of the built-in packages.
var builtinCodes = sync.OnceValue(func() map[string]bool {
	codes := map[string]bool{}
	for _, id := range builtinIDs {
		data, _ := builtinPackage(id)
		v, _ := decodeJSON(data)
		top, _ := v.(map[string]any)
		entries, _ := top["entries"].([]any)
		for _, e := range entries {
			m, _ := e.(map[string]any)
			if c, ok := m["code"].(string); ok {
				codes[c] = true
			}
		}
	}
	return codes
})

// installBuiltin installs a package that is absent or older than the compiled one.
func (m *Manager) installBuiltin(data []byte, sig string, key PublicKey) (*Report, error) {
	if err := verifySignature(data, sig, key); err != nil {
		return nil, fmt.Errorf("builtin package signature: %w", err)
	}
	man, err := parseUTF8(data)
	if err != nil {
		return nil, err
	}
	switchLock.Lock()
	defer switchLock.Unlock()
	row, err := getPackage(m.d, man.ID)
	if err != nil {
		return nil, err
	}
	if row != nil {
		if installed, err := ParseVersion(row.Version); err == nil && man.Version.Compare(installed) <= 0 {
			return nil, nil
		}
	}
	return m.install(request{data: data, sig: &sig, key: key, source: "builtin"})
}

func (m *Manager) installBuiltinByID(id string) error {
	data, sig := builtinPackage(id)
	if sig == "" {
		return fmt.Errorf("builtin package %s: signature missing", id)
	}
	key, err := OfficialPublicKey()
	if err != nil {
		return err
	}
	_, err = m.installBuiltin(data, sig, key)
	return err
}

// InstallBuiltinMiddleware installs the rule packages and finishes the move of the built-in rules
// into them. It runs before the gateway serves.
func (m *Manager) InstallBuiltinMiddleware() error {
	for _, id := range builtinIDs {
		if strings.HasPrefix(id, "mw-") {
			if err := m.installBuiltinByID(id); err != nil {
				return err
			}
		}
	}
	if err := m.d.RefreshPluginKeyPrefixes(presetKeyPrefixes(m.d)); err != nil {
		return err
	}
	err := m.d.FinishBuiltinMiddlewareMigration()
	m.invalidate()
	return err
}

// InstallBuiltin installs every built-in package and reseeds the host's rules.
func (m *Manager) InstallBuiltin() (first error) {
	for _, id := range builtinIDs {
		if err := m.installBuiltinByID(id); err != nil {
			slog.Error("install built-in plugin failed", "package", id, "error", err)
			first = errors.Join(first, err)
		}
	}
	if err := m.d.ReseedBuiltinRules(presetKeyPrefixes(m.d)); err != nil {
		slog.Warn("builtin plugins: reseed builtin middleware rules failed", "error", err)
	}
	m.invalidate()
	return first
}

// PresetKeyPrefixes are the key prefixes of the platform presets in effect.
func PresetKeyPrefixes(d *db.DB) []string { return presetKeyPrefixes(d) }

// MissingPlatform is a platform code in use whose package is not installed.
type MissingPlatform struct {
	Code      string `json:"code"`
	PackageID string `json:"package_id"`
}

func codeMap(index []byte) (out [][]string) {
	v, _ := decodeJSON(index)
	items, _ := v.([]any)
	for _, item := range items {
		m, _ := item.(map[string]any)
		id, ok := m["id"].(string)
		codes, has := m["codes"].([]any)
		if !ok || !has {
			continue
		}
		row := []string{id}
		for _, c := range codes {
			if s, ok := c.(string); ok {
				row = append(row, s)
			}
		}
		out = append(out, row)
	}
	return out
}

// MissingPlatforms lists platforms in use that need a package from the market.
func (m *Manager) MissingPlatforms() ([]MissingPlatform, error) {
	inUse, err := codesInUse(m.d)
	if err != nil {
		return nil, err
	}
	entries, err := listEntries(m.d)
	if err != nil {
		return nil, err
	}
	installed := platformCodes(entries)
	index, err := builtinFS.ReadFile("builtin/index.json")
	if err != nil {
		return nil, err
	}
	catalog := codeMap(index)
	out := []MissingPlatform{}
	for _, code := range inUse {
		if slices.Contains(installed, code) || slices.ContainsFunc(out, func(x MissingPlatform) bool { return x.Code == code }) {
			continue
		}
		if i := slices.IndexFunc(catalog, func(row []string) bool { return slices.Contains(row[1:], code) }); i >= 0 {
			out = append(out, MissingPlatform{code, catalog[i][0]})
		}
	}
	slices.SortFunc(out, func(a, b MissingPlatform) int { return strings.Compare(a.Code, b.Code) })
	return out, nil
}
