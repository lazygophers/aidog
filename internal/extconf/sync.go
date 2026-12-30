package extconf

// Group settings sync and the commands around it.

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	me "github.com/lazygophers/aidog/internal/db/ent/maindb/modelentry"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/router"
)

// Concurrent syncs are serialised: they write the same files without half states.
var syncMu sync.Mutex

// ossPreset is the bundled default configuration without its display name.
func ossPreset() any {
	v, err := Parse(platform.OSSSettings())
	if o := obj(v); err == nil && o != nil {
		o.Del(presetNameKey)
		return o
	}
	return NewObject()
}

// baseConfig is setting global/claude_code, the bundled preset when empty.
func baseConfig(d *db.DB) any {
	if v, ok := setting(d, "global", "claude_code"); ok {
		if o := obj(v); o != nil && o.Len() > 0 {
			return o
		}
	}
	return ossPreset()
}

// TrySync syncs with the stored proxy port and only logs a failure.
func TrySync(d *db.DB) {
	port, err := proxyPort(d)
	if err == nil {
		_, err = Sync(d, port)
	}
	if err != nil {
		slog.Warn("sync group settings failed", "error", err)
	}
}

// SyncStored is Sync with the stored proxy port.
func SyncStored(d *db.DB) ([]string, error) {
	port, err := proxyPort(d)
	if err != nil {
		return nil, err
	}
	return Sync(d, port)
}

func warn(what string, err error) {
	if err != nil {
		slog.Warn(what, "error", err)
	}
}

func platformModels(m platform.Member) []router.Models {
	var def router.Models
	b, err := json.Marshal(m.Platform.Models)
	if err == nil {
		err = json.Unmarshal(b, &def)
	}
	warn("platform models", err)
	return router.ModelConfigs(def, m.Platform.Extra)
}

// chain appends the unseen non-empty names of lists to out.
func chain(out []string, lists ...[]string) []string {
	for _, l := range lists {
		for _, m := range l {
			if m != "" && !slices.Contains(out, m) {
				out = append(out, m)
			}
		}
	}
	return out
}

// maxContextWindow is the widest window the group can route a main conversation to.
func maxContextWindow(d *db.DB, mappings []platform.ModelMapping, configs []router.Models) (best int64, found bool) {
	var models []string
	for _, m := range mappings {
		t := strings.TrimSpace(m.TargetModel)
		if t == "" {
			t = strings.TrimSpace(m.SourceModel)
		}
		models = chain(models, []string{t})
	}
	for _, c := range configs {
		models = chain(models, c.Default, c.Sonnet, c.Opus, c.Fable)
	}
	for _, model := range models {
		row, err := d.Main.Reader.ModelEntry.Query().Where(me.ModelID(model), me.DeletedAt(0)).
			Order(me.ByOfficial(sql.OrderDesc()), me.ByPlatformCode()).Select(me.FieldMaxInputTokens, me.FieldContextWindow).First(db.Bg)
		if err != nil {
			continue
		}
		window := cmp.Or(row.MaxInputTokens, row.ContextWindow)
		if window == nil {
			continue
		}
		if !found || *window > best {
			best, found = *window, true
		}
	}
	return best, found
}

// defaultModelIDs are the official registry models pi gets for a group without any.
func defaultModelIDs(d *db.DB) []string {
	var out []string
	for _, code := range []string{"anthropic", "openai", "typesafe"} {
		ids, err := d.Main.Reader.ModelEntry.Query().Where(me.DeletedAt(0), me.PlatformCode(code)).
			Order(me.ByPlatformCode(), me.ByModelID()).Select(me.FieldModelID).Strings(db.Bg)
		if err != nil {
			continue
		}
		for _, id := range ids {
			out = chain(out, []string{id})
		}
	}
	return out
}

// Sync writes settings.<group>.json and the codex and pi configuration of every group, plus the
// global files of the default group, and returns the files it changed.
func Sync(d *db.DB, port int) ([]string, error) {
	syncMu.Lock()
	defer syncMu.Unlock()
	groups, err := platform.ListGroups(d)
	if err != nil {
		return nil, err
	}
	aidog, err := dataDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(aidog, 0o777); err != nil {
		return nil, fmt.Errorf("create .aidog dir: %w", err)
	}
	base := baseConfig(d)
	enabled := hooksEnabled(base)
	scripts, scriptsErr := generateHookScripts(scriptInvoker(d))
	warn("generate hook scripts", scriptsErr)
	var events []string
	if enabled {
		events = enabledHookEvents(d)
	}
	fields, err := statuslineFields(d, base)
	warn("generate statusline scripts", err)

	details, err := platform.Details(d)
	if err != nil {
		return nil, err
	}
	written := []string{}
	keys := map[string]bool{}
	var defaultConfig, defaultClaudeJSON any
	var defaultKey *string
	for _, g := range groups {
		keys[g.GroupKey] = true
	}
	configsOf := func(det platform.Detail) []router.Models {
		var out []router.Models
		for _, m := range det.Platforms {
			out = append(out, platformModels(m)...)
		}
		return out
	}
	for _, g := range groups {
		config := clone(base)
		if o := obj(config); o != nil {
			if !o.Has("env") {
				o.Set("env", NewObject())
			}
			if env := obj(o.Get("env")); env != nil {
				env.Set("ANTHROPIC_BASE_URL", "http://127.0.0.1:"+strconv.Itoa(port)+"/proxy")
				env.Set("ANTHROPIC_AUTH_TOKEN", g.GroupKey)
				stripLocalHTTPSProxy(env, port)
				var configs []router.Models
				if i := slices.IndexFunc(details, func(x platform.Detail) bool { return x.Group.GroupKey == g.GroupKey }); i >= 0 {
					configs = configsOf(details[i])
				}
				if window, ok := maxContextWindow(d, g.ModelMappings, configs); ok {
					env.Set("CLAUDE_CODE_AUTO_COMPACT_WINDOW", strconv.FormatInt(min(max(window, 100_000), 1_000_000), 10))
				}
				env.Set("CLAUDE_CODE_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT", "1")
				var header *string
				if headerSafe(g.GroupKey) {
					header = &g.GroupKey
				}
				env.Set("ANTHROPIC_CUSTOM_HEADERS", mergeCustomHeaders(str(env.Get("ANTHROPIC_CUSTOM_HEADERS")), header))
			}
		}
		if scriptsErr == nil && enabled {
			config = injectClaudeHooks(config, scripts, events)
		}
		var section any
		if o := obj(config); o != nil {
			for _, f := range fields {
				if f.value == nil {
					o.Del(f.name)
				} else {
					o.Set(f.name, clone(f.value))
				}
			}
			for _, k := range []string{"_aidog_statusline", "_aidog_subagent_statusline", markerHooks, presetNameKey} {
				o.Del(k)
			}
			section, _ = o.Del(claudeJSONKey)
		}
		path := filepath.Join(aidog, "settings."+g.GroupKey+".json")
		if content := Pretty(config); readOr(path) != content {
			if err := writeFile(path, content); err != nil {
				return nil, fmt.Errorf("write config for %s: %w", g.GroupKey, err)
			}
			written = append(written, path)
		}
		if g.IsDefault {
			defaultConfig, defaultClaudeJSON = clone(config), section
			if defaultKey == nil {
				defaultKey = &g.GroupKey
			}
		}
		if p, err := writeGroupProfile(g.GroupKey, port); err != nil {
			warn("codex profile sync failed", err)
		} else if p != "" {
			written = append(written, p)
		}
	}

	if defaultKey != nil {
		warn("default group: ~/.claude/settings.json", writeDefaultSettings(d, defaultConfig))
		if defaultClaudeJSON != nil {
			h, err := home()
			if err == nil {
				err = mergeClaudeJSON(filepath.Join(h, ".claude.json"), defaultClaudeJSON)
			}
			warn("default group: ~/.claude.json", err)
		}
		warn("default group: codex config.toml", writeDefaultProfile(port))
	} else {
		warn("no default group: codex default profile", removeDefaultProfile())
	}

	if config, err := CodexConfigRead(); err != nil {
		warn("codex notify sync read failed", err)
	} else {
		if scriptsErr == nil && enabled {
			injectCodexNotify(config, scripts.complete)
		} else {
			removeCodexNotify(config)
		}
		warn("codex notify sync write failed", CodexConfigWrite(config))
	}

	if entries, err := os.ReadDir(aidog); err == nil {
		for _, e := range entries {
			key, ok := strings.CutPrefix(e.Name(), "settings.")
			if ok {
				key, ok = strings.CutSuffix(key, ".json")
			}
			if ok && !keys[key] {
				_ = os.Remove(filepath.Join(aidog, e.Name()))
			}
		}
	}
	cleanupGroupProfiles(keys)

	fallback := defaultModelIDs(d)
	var pi []piGroup
	for _, det := range details {
		var names []string
		for _, m := range det.Group.ModelMappings {
			names = chain(names, []string{strings.TrimSpace(m.SourceModel)})
		}
		for _, c := range configsOf(det) {
			names = chain(names, c.Default, c.Sonnet, c.Opus, c.Fable, c.Haiku, c.GPT, c.Jev)
		}
		if len(names) == 0 {
			names = fallback
		}
		pi = append(pi, piGroup{det.Group.GroupKey, det.Group.Extra, names})
	}
	paths, err := syncPi(pi, port, piSettings{defaultKey, proxyURL(base)})
	warn("pi config sync failed", err)
	return append(written, paths...), nil
}

var errHookClient = errors.New("unknown hook client")

func checkClient(client string) error {
	if client != "claude_code" && client != "codex" {
		return fmt.Errorf("%w: %s", errHookClient, client)
	}
	return nil
}

// stored is setting global/claude_code when it is an object.
func stored(d *db.DB) *Object {
	v, _ := setting(d, "global", "claude_code")
	return obj(v)
}

func saveAndSync(d *db.DB, config any) error {
	if err := setSetting(d, "global", "claude_code", config); err != nil {
		return err
	}
	_, err := SyncStored(d)
	return err
}

// InjectHooks turns the notification hooks on for Claude Code (every group) or Codex.
func InjectHooks(d *db.DB, client string) error {
	if err := checkClient(client); err != nil {
		return err
	}
	scripts, err := generateHookScripts(scriptInvoker(d))
	if err != nil {
		return err
	}
	if client == "codex" {
		config, err := CodexConfigRead()
		if err != nil {
			return err
		}
		injectCodexNotify(config, scripts.complete)
		return CodexConfigWrite(config)
	}
	config := stored(d)
	if config == nil {
		config = obj(ossPreset())
	}
	return saveAndSync(d, injectClaudeHooks(config, scripts, enabledHookEvents(d)))
}

// RemoveHooks takes the notification hooks back.
func RemoveHooks(d *db.DB, client string) error {
	if err := checkClient(client); err != nil {
		return err
	}
	if client == "codex" {
		config, err := CodexConfigRead()
		if err != nil {
			return err
		}
		removeCodexNotify(config)
		return CodexConfigWrite(config)
	}
	config := stored(d)
	if config == nil {
		_, err := SyncStored(d)
		return err
	}
	removeClaudeHooks(config)
	return saveAndSync(d, config)
}

// DefaultHooksEnabled is the switch that injects the hooks into every group.
func DefaultHooksEnabled(d *db.DB) bool { return hooksEnabled(baseConfig(d)) }

// SetDefaultHooksEnabled stores the switch and syncs.
func SetDefaultHooksEnabled(d *db.DB, enabled bool) error {
	config := obj(baseConfig(d))
	config.Set(markerHooks, NewObject("enabled", enabled))
	return saveAndSync(d, config)
}

// NotifyHooksFragment is the hooks object the editor merges into its draft.
func NotifyHooksFragment(d *db.DB) (any, error) {
	scripts, err := generateHookScripts(scriptInvoker(d))
	if err != nil {
		return nil, err
	}
	config := injectClaudeHooks(NewObject(), scripts, enabledHookEvents(d))
	if h := config.Get("hooks"); h != nil {
		return h, nil
	}
	return NewObject(), nil
}

// OSSPreset is the configuration used while none is stored.
func OSSPreset() any { return ossPreset() }
