package extconf

// Notification hook scripts and their injection (hooks.rs, aidog_hooks).

import (
	_ "embed"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/lazygophers/aidog/internal/db"
)

var (
	//go:embed assets/aidog-notify-complete.py
	notifyCompletePy string
	//go:embed assets/aidog-notify.py
	notifyEventPy string
	//go:embed assets/aidog-subagent-cap.mjs
	subagentCapMjs string
)

const (
	markerHooks      = "_aidog_hooks"
	scriptComplete   = "aidog-notify-complete.py"
	scriptWaiting    = "aidog-notify-waiting.py"
	scriptEvent      = "aidog-notify.py"
	scriptCap        = "aidog-subagent-cap.mjs"
	legacyCompleteSh = "aidog-notify-complete.sh"
	legacyWaitingSh  = "aidog-notify-waiting.sh"
)

var ccHookEvents = []string{"SessionStart", "Setup", "InstructionsLoaded", "UserPromptSubmit", "UserPromptExpansion",
	"MessageDisplay", "PreToolUse", "PermissionRequest", "PermissionDenied", "PostToolUse", "PostToolUseFailure",
	"PostToolBatch", "Notification", "SubagentStart", "SubagentStop", "Stop", "StopFailure", "TeammateIdle",
	"TaskCreated", "TaskCompleted", "ConfigChange", "CwdChanged", "FileChanged", "WorktreeCreate", "WorktreeRemove",
	"PreCompact", "PostCompact", "Elicitation", "ElicitationResult", "SessionEnd"}

// loginPath is the PATH of the interactive login shell merged with ours (aidog_skills env.rs).
var loginPath = sync.OnceValue(func() string {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	current := os.Getenv("PATH")
	out, err := exec.Command(shell, "-ilc", "echo $PATH").Output()
	login := strings.TrimSpace(string(out))
	if err != nil || login == "" {
		return current
	}
	var parts []string
	for _, p := range strings.Split(login+":"+current, ":") {
		if p != "" && !slices.Contains(parts, p) {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, ":")
})

var uvAvailable = func() bool {
	for _, dir := range filepath.SplitList(loginPath()) {
		if p := filepath.Join(dir, "uv"); exists(p) {
			return exec.Command(p, "--version").Run() == nil
		}
	}
	return false
}

// invoker builds the command string that runs a generated script.
type invoker struct{ uv bool }

func scriptInvoker(d *db.DB) invoker {
	if v, ok := setting(d, "app", "script_executor"); ok {
		if s, ok := v.(string); ok {
			return invoker{s == "uv"}
		}
	}
	return invoker{uvAvailable()}
}

func (i invoker) command(path string) string {
	if strings.ContainsFunc(path, unicode.IsSpace) {
		path = `"` + path + `"`
	}
	if i.uv {
		return "uv run --script " + path
	}
	return "python3 " + path
}

func dataDir() (string, error) {
	h, err := home()
	return filepath.Join(h, ".aidog"), err
}

func scriptsDir() (string, error) {
	data, err := dataDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(data, "scripts")
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return "", fmt.Errorf("create ~/.aidog/scripts: %w", err)
	}
	return dir, nil
}

func removeIfThere(path string) {
	if exists(path) {
		if err := os.Remove(path); err != nil {
			slog.Warn("cleanup legacy script", "path", path, "error", err)
		}
	}
}

func writeScript(path, content string) error {
	if err := writeFile(path, content); err != nil {
		return fmt.Errorf("write hook script %s: %w", filepath.Base(path), err)
	}
	return os.Chmod(path, 0o755)
}

type scriptPaths struct{ complete, event string }

// generateHookScripts rewrites the scripts and returns the commands that run them.
func generateHookScripts(inv invoker) (scriptPaths, error) {
	var out scriptPaths
	dir, err := scriptsDir()
	if err != nil {
		return out, err
	}
	data := filepath.Dir(dir)
	event := filepath.Join(dir, scriptEvent)
	if err := writeScript(event, notifyEventPy); err != nil {
		return out, err
	}
	removeIfThere(filepath.Join(data, legacyWaitingSh))
	removeIfThere(filepath.Join(dir, scriptWaiting))
	if err := writeScript(filepath.Join(dir, scriptCap), subagentCapMjs); err != nil {
		return out, err
	}
	complete := filepath.Join(dir, scriptComplete)
	if err := writeScript(complete, notifyCompletePy); err != nil {
		return out, err
	}
	removeIfThere(filepath.Join(data, legacyCompleteSh))
	return scriptPaths{inv.command(complete), inv.command(event)}, nil
}

// enabledHookEvents are the events of the notification settings, the default two without any.
func enabledHookEvents(d *db.DB) []string {
	v, _ := setting(d, "notification", "settings")
	// A document without rules is the old shape, which reads as the defaults.
	if o := obj(v); o != nil && o.Has("rules") {
		if per := obj(o.Get("per_event")); per != nil && per.Len() > 0 {
			var out []string
			for _, k := range sortedKeys(per) {
				if get(per.m[k], "enabled") == true {
					out = append(out, k)
				}
			}
			return out
		}
	}
	return []string{"Stop", "PermissionRequest"}
}

func hooksEnabled(config any) bool { return get(get(config, markerHooks), "enabled") == true }

func isAidogScript(cmd string) bool {
	return slices.ContainsFunc([]string{scriptEvent, scriptComplete, scriptWaiting, legacyCompleteSh, legacyWaitingSh},
		func(s string) bool { return strings.Contains(cmd, s) })
}

// removeEventHook drops the aidog commands of one event, and what that empties.
func removeEventHook(hooks *Object, event string) {
	list, ok := hooks.Get(event).([]any)
	if !ok {
		return
	}
	kept := []any{}
	for _, m := range list {
		if inner, ok := get(m, "hooks").([]any); ok {
			inner = slices.DeleteFunc(slices.Clone(inner), func(h any) bool { s, ok := get(h, "command").(string); return ok && isAidogScript(s) })
			obj(m).Set("hooks", inner)
			if len(inner) == 0 {
				continue
			}
		}
		kept = append(kept, m)
	}
	if len(kept) == 0 {
		hooks.Del(event)
	} else {
		hooks.Set(event, kept)
	}
}

// removeClaudeHooks takes the aidog hooks and marker out of a Claude Code config.
func removeClaudeHooks(config any) {
	o := obj(config)
	if o == nil {
		return
	}
	o.Del(markerHooks)
	hooks := obj(o.Get("hooks"))
	if hooks == nil {
		return
	}
	for _, e := range ccHookEvents {
		removeEventHook(hooks, e)
	}
	if hooks.Len() == 0 {
		o.Del("hooks")
	}
}

// injectClaudeHooks points every enabled event at the event script and returns the object.
func injectClaudeHooks(config any, s scriptPaths, events []string) *Object {
	removeClaudeHooks(config)
	o := obj(config)
	if o == nil {
		o = NewObject()
	}
	o.Set(markerHooks, NewObject("enabled", true))
	if len(events) == 0 {
		return o
	}
	hooks := obj(o.Get("hooks"))
	if hooks == nil {
		hooks = NewObject()
		o.Set("hooks", hooks)
	}
	for _, e := range events {
		removeEventHook(hooks, e)
		entry := NewObject("hooks", []any{NewObject("type", "command", "command", s.event)})
		list, ok := hooks.Get(e).([]any)
		if !ok {
			list = nil
		}
		hooks.Set(e, append(list, entry))
	}
	return o
}

func injectCodexNotify(config *Object, script string) { config.Set("notify", []any{script}) }

// removeCodexNotify removes notify only when it runs an aidog script.
func removeCodexNotify(config *Object) {
	if slices.ContainsFunc(arr(config.Get("notify")), func(v any) bool { s, ok := v.(string); return ok && isAidogScript(s) }) {
		config.Del("notify")
	}
}

// RemoveCodexNotify drops a notify command pointing at an aidog script.
func RemoveCodexNotify(config *Object) { removeCodexNotify(config) }
