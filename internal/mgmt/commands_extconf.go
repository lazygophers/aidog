package mgmt

// Commands that write or read other tools' configuration files, and the settings sync the group
// commands trigger (Rust sync_settings.rs, hooks.rs, gateway/{codex,pi}.rs, settings.rs).

import (
	"encoding/json"
	"log/slog"
	"slices"
	"strings"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/extconf"
)

func init() { domains = append(domains, extconfCommands) }

// rawArg is the named argument of an ordered command with its key order kept; nil when missing.
func rawArg(input any, name string) any {
	raw, _ := input.(json.RawMessage)
	v, _ := extconf.Parse(raw)
	o, ok := v.(*extconf.Object)
	if !ok {
		return nil
	}
	// lowerCamelCase first, then the name as written (Arg).
	parts := strings.Split(name, "_")
	for i := 1; i < len(parts); i++ {
		parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
	}
	if camel := strings.Join(parts, ""); o.Has(camel) {
		return o.Get(camel)
	}
	return o.Get(name)
}

// ordered answers with v in its own key order, secrets masked like every other response.
func ordered(v any, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	text := extconf.Compact(v)
	masked, _ := decodeJSON([]byte(text))
	maskValue(masked)
	v, err = extconf.Parse([]byte(text))
	if err != nil {
		return nil, err
	}
	return json.RawMessage(extconf.Compact(applyStrings(v, masked))), nil
}

// applyStrings copies the strings of the same shaped generic value into v.
func applyStrings(v, from any) any {
	switch x := v.(type) {
	case *extconf.Object:
		m, _ := from.(map[string]any)
		for _, k := range x.Keys() {
			x.Set(k, applyStrings(x.Get(k), m[k]))
		}
	case []any:
		if a, ok := from.([]any); ok && len(a) == len(x) {
			for i := range x {
				x[i] = applyStrings(x[i], a[i])
			}
		}
	case string:
		if s, ok := from.(string); ok {
			return s
		}
	}
	return v
}

// orderedCmd marks a command that gets the request body as written and answers in its own order.
func orderedCmd(c Command) Command { c.Ordered = true; return c }

// syncAfter lists the group commands after which the settings files are rewritten.
var syncAfter = []string{"group_create", "group_update", "group_delete", "group_set_platforms", "group_reorder",
	"group_platform_reorder", "group_platform_set_level_priority", "group_platform_move", "group_set_default"}

// withSync makes the group commands sync after they succeed; only group_set_default reports a
// failed sync (platform_cmd/group.rs).
func withSync(d *db.DB, cmds []Command) []Command {
	for i, c := range cmds {
		if !slices.Contains(syncAfter, c.Name) {
			continue
		}
		run := c.Run
		cmds[i].Run = func(args any) (any, error) {
			out, err := run(args)
			if err != nil {
				return out, err
			}
			if _, err := extconf.SyncStored(d); err != nil {
				if c.Name == "group_set_default" {
					return nil, err
				}
				slog.Warn("sync group settings failed", "command", c.Name, "error", err)
			}
			return out, nil
		}
	}
	return cmds
}

func extconfCommands(d *db.DB) []Command {
	none := func(err error) (any, error) { return nil, err }
	path := func(f func() (string, error)) func(any) (any, error) {
		return func(any) (any, error) { return f() }
	}
	hook := func(f func(*db.DB, string) error) func(any) (any, error) {
		return with2("group", "client", func(_, client string) (any, error) { return none(f(d, client)) })
	}
	return []Command{
		mutate("export_claude_config", with1("port", func(port uint16) (any, error) { return extconf.ExportClaudeConfig(d, int(port)) })),
		mutate("sync_group_settings", func(any) (any, error) { return extconf.SyncStored(d) }),
		query("get_managed_paths", func(any) (any, error) { return extconf.ManagedPaths(d), nil }),

		query("codex_config_path", path(extconf.CodexConfigPath)),
		orderedCmd(query("codex_config_read", func(any) (any, error) { return ordered(extconf.CodexConfigRead()) })),
		orderedCmd(mutate("codex_config_write", func(in any) (any, error) {
			return none(extconf.CodexConfigWrite(rawArg(in, "value")))
		})),
		query("pi_models_path", path(extconf.PiModelsPath)),
		orderedCmd(query("pi_settings_read", func(any) (any, error) { return ordered(extconf.PiSettingsRead()) })),
		orderedCmd(mutate("pi_settings_write", func(in any) (any, error) {
			return none(extconf.PiSettingsWrite(rawArg(in, "config")))
		})),

		mutate("inject_hooks", hook(extconf.InjectHooks)),
		mutate("remove_hooks", hook(extconf.RemoveHooks)),
		query("get_default_hooks_enabled", func(any) (any, error) { return extconf.DefaultHooksEnabled(d), nil }),
		mutate("set_default_hooks_enabled", with1("enabled", func(on bool) (any, error) { return none(extconf.SetDefaultHooksEnabled(d, on)) })),
		orderedCmd(query("build_notify_hooks_fragment", func(any) (any, error) { return ordered(extconf.NotifyHooksFragment(d)) })),

		orderedCmd(query("preview_statusline_script", func(in any) (any, error) {
			raw, _ := in.(json.RawMessage)
			generic, _ := decodeJSON(raw)
			kind, err := argument[string](generic, "script_type")
			if err != nil {
				return nil, err
			}
			return extconf.PreviewStatusline(d, rawArg(in, "stored"), kind != "subagent"), nil
		})),
		orderedCmd(query("read_claude_code_settings", func(any) (any, error) { return ordered(extconf.ReadClaudeSettings()) })),
		query("claude_output_styles_list", func(any) (any, error) { return extconf.OutputStyles() }),
	}
}
