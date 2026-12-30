package aitools

// Claude Code's own plugins (claude plugin ...) and the watcher that reports their changes.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/applog"
)

func claudeDir() (string, error) {
	if v := os.Getenv("CLAUDE_CONFIG_DIR"); trimSpace(v) != "" {
		return v, nil
	}
	return homeFile(".claude")
}

type nativePlugin struct {
	id, installPath, scope, version string
	project                         *string
	enabled, canOperate             bool
}

func normalized(p string) string {
	if c, err := canonicalize(p); err == nil {
		return c
	}
	return filepath.Clean(p)
}

func parseNative(out, current string) ([]nativePlugin, error) {
	i := strings.Index(out, "[")
	if i < 0 {
		return nil, errors.New("claude plugin list: no JSON array in output")
	}
	var rows []any
	if err := json.Unmarshal([]byte(out[i:]), &rows); err != nil {
		return nil, fmt.Errorf("claude plugin list: invalid JSON: %w", err)
	}
	var found []nativePlugin
	for _, r := range rows {
		row, _ := r.(map[string]any)
		id, ok1 := row["id"].(string)
		scope, ok2 := row["scope"].(string)
		if !ok1 || !ok2 {
			continue
		}
		if scope != "user" && scope != "project" && scope != "local" {
			return nil, errors.New("claude plugin list: unsupported scope " + scope)
		}
		p := nativePlugin{id: id, scope: scope}
		if s, ok := row["projectPath"].(string); ok {
			p.project = &s
		}
		if scope != "user" && (current == "" || p.project == nil || normalized(current) != normalized(*p.project)) {
			continue
		}
		p.canOperate = scope == "user" || p.project != nil && isDir(*p.project)
		p.installPath, _ = row["installPath"].(string)
		p.enabled, _ = row["enabled"].(bool)
		if v, ok := row["version"].(string); ok {
			p.version = v
		} else {
			p.version = pluginVersion(p.installPath)
		}
		found = append(found, p)
	}
	project := func(p nativePlugin) string {
		if p.project == nil {
			return ""
		}
		return "\x01" + *p.project
	}
	slices.SortStableFunc(found, func(a, b nativePlugin) int {
		if c := strings.Compare(a.id, b.id); c != 0 {
			return c
		}
		if c := strings.Compare(a.scope, b.scope); c != 0 {
			return c
		}
		return strings.Compare(project(a), project(b))
	})
	return found, nil
}

func claudeCLI(dir *string, args ...string) (string, error) {
	c := cmdSpec{name: "claude", args: args, path: runtimePath(), timeout: 60 * time.Second}
	if dir != nil {
		c.dir = *dir
	}
	r := spawn(c)
	line := "claude " + strings.Join(args, " ")
	switch {
	case r.timedOut:
		return "", errors.New(line + ": timeout after 60s")
	case r.err != nil:
		return "", errors.New("claude: " + osErr(r.err))
	case !r.ok:
		return "", errors.New(line + ": " + trimSpace(r.stdout+r.stderr))
	}
	return r.stdout + r.stderr, nil
}

func cwd() string { d, _ := os.Getwd(); return d }

func nativePlugins() ([]nativePlugin, error) {
	dir, err := claudeDir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "plugins", "installed_plugins.json")
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("stat %s: %s", path, osErr(err))
	}
	out, err := claudeCLI(nil, "plugin", "list", "--json")
	if err != nil {
		return nil, err
	}
	return parseNative(out, cwd())
}

// nativeDo runs "claude plugin <verb> <id> --scope <scope>".
func nativeDo(verb, name string) error {
	plugins, err := nativePlugins()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(plugins, func(p nativePlugin) bool { return p.id == name })
	if i < 0 {
		return errors.New("no plugin called " + name)
	}
	p := plugins[i]
	if !p.canOperate {
		return errors.New("plugins.nativeProjectUnavailable")
	}
	_, err = claudeCLI(p.project, "plugin", verb, name, "--scope", p.scope)
	return err
}

func marketplaceLatest(claude, id string) *string {
	name, market, ok := strings.Cut(id, "@")
	if !ok {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(claude, "plugins", "marketplaces", market, ".claude-plugin", "marketplace.json"))
	if err != nil {
		return nil
	}
	var v map[string]any
	if json.Unmarshal(b, &v) != nil {
		return nil
	}
	list, _ := v["plugins"].([]any)
	for _, x := range list {
		if p, _ := x.(map[string]any); p["name"] == name {
			if s, ok := p["version"].(string); ok {
				return &s
			}
			return nil
		}
	}
	return nil
}

var pluginWatch struct {
	sync.Mutex
	w     *fsnotify.Watcher
	paths map[string]bool
}

func watchedPaths(project string) ([]string, error) {
	claude, err := claudeDir()
	if err != nil {
		return nil, err
	}
	h, err := home()
	if err != nil {
		return nil, err
	}
	paths := []string{h}
	if isDir(claude) {
		paths = []string{claude}
		if p := filepath.Join(claude, "plugins"); isDir(p) {
			paths = append(paths, p)
		}
	}
	if project != "" {
		if s := filepath.Join(project, ".claude"); isDir(s) {
			paths = append(paths, s)
		} else {
			paths = append(paths, project)
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths), nil
}

// StopPluginWatcher closes the watcher; the next bundle listing starts a new one.
func StopPluginWatcher() {
	pluginWatch.Lock()
	defer pluginWatch.Unlock()
	if pluginWatch.w != nil {
		_ = pluginWatch.w.Close()
		pluginWatch.w, pluginWatch.paths = nil, nil
	}
}

// ensurePluginWatcher emits plugins-updated when a settings or plugin registry file changes.
func ensurePluginWatcher(project string) error {
	paths, err := watchedPaths(project)
	if err != nil {
		return err
	}
	pluginWatch.Lock()
	defer pluginWatch.Unlock()
	if pluginWatch.w == nil {
		w, err := fsnotify.NewWatcher()
		if err != nil {
			return fmt.Errorf("initialize Claude plugin watcher: %w", err)
		}
		go func() {
			defer applog.Keep()
			for {
				select {
				case e, ok := <-w.Events:
					if !ok {
						return
					}
					switch filepath.Base(e.Name) {
					case "settings.json", "settings.local.json", "installed_plugins.json", "plugins", ".claude":
						appctx.Emit("plugins-updated", map[string]any{})
					}
				case _, ok := <-w.Errors:
					if !ok {
						return
					}
				}
			}
		}()
		pluginWatch.w, pluginWatch.paths = w, map[string]bool{}
	}
	for _, p := range paths {
		if !pluginWatch.paths[p] {
			if err := pluginWatch.w.Add(p); err != nil {
				return fmt.Errorf("watch %s: %w", p, err)
			}
			pluginWatch.paths[p] = true
		}
	}
	return nil
}
