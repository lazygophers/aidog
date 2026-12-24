package mgmt

// MCP, subagent, variable and coding tool commands (Rust aidog_core ai_tools_cmd, aidog_mcp).

import (
	"errors"
	"fmt"

	"github.com/lazygophers/aidog/internal/aitools"
	"github.com/lazygophers/aidog/internal/db"
)

func init() { domains = append(domains, mcpCommands, extensionCommands) }

// serdeStruct checks that v is an object with every required field, each of the right shape.
func serdeStruct(v any, name string, strs, lists, maps []string) (map[string]any, error) {
	o, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New(invalidType(v, "struct "+name))
	}
	check := func(keys []string, good func(any) error) error {
		for _, k := range keys {
			x, ok := o[k]
			if !ok {
				return fmt.Errorf("missing field `%s`", k)
			}
			if err := good(x); err != nil {
				return err
			}
		}
		return nil
	}
	if err := check(strs, func(x any) error { _, err := serdeString(x); return err }); err != nil {
		return nil, err
	}
	if err := check(lists, func(x any) error { _, err := serdeStrings(x); return err }); err != nil {
		return nil, err
	}
	err := check(maps, func(x any) error { _, err := serdeStringMap(x); return err })
	return o, err
}

func serdeString(v any) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", errors.New(invalidType(v, "a string"))
	}
	return s, nil
}

func serdeStrings(v any) ([]string, error) {
	list, ok := v.([]any)
	if !ok {
		return nil, errors.New(invalidType(v, "a sequence"))
	}
	out := make([]string, len(list))
	for i, x := range list {
		s, err := serdeString(x)
		if err != nil {
			return nil, err
		}
		out[i] = s
	}
	return out, nil
}

func serdeStringMap(v any) (map[string]string, error) {
	o, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New(invalidType(v, "a map"))
	}
	out := map[string]string{}
	for k, x := range o {
		s, err := serdeString(x)
		if err != nil {
			return nil, err
		}
		out[k] = s
	}
	return out, nil
}

func mcpPayload(v any, name string, extra ...string) (aitools.McpPayload, error) {
	var p aitools.McpPayload
	o, err := serdeStruct(v, name, append([]string{"name", "transport", "command", "url"}, extra...),
		[]string{"args"}, []string{"env", "headers"})
	if err != nil {
		return p, err
	}
	p.Name, p.Transport, p.Command, p.URL = o["name"].(string), o["transport"].(string), o["command"].(string), o["url"].(string)
	p.Args, _ = serdeStrings(o["args"])
	p.Env, _ = serdeStringMap(o["env"])
	p.Headers, _ = serdeStringMap(o["headers"])
	p.SourceAgent, _ = o["sourceAgent"].(string)
	return p, nil
}

func payloadArg(args any) (aitools.McpPayload, error) {
	p, err := mcpPayload(Arg(args, "payload"), "McpUpdatePayload")
	if err != nil {
		return p, badArg("payload", err.Error())
	}
	return p, nil
}

func mcpCommands(d *db.DB) []Command {
	return []Command{
		query("mcp_list", none(func() ([]aitools.McpServerInfo, error) { return aitools.McpList(d) })),
		query("mcp_scan", none(func() ([]aitools.McpScanItem, error) { return aitools.McpScan(d) })),
		mutate("mcp_import", func(args any) (any, error) {
			list, ok := Arg(args, "items").([]any)
			if !ok {
				return nil, badArg("items", invalidType(Arg(args, "items"), "a sequence"))
			}
			items := []aitools.McpPayload{}
			for _, x := range list {
				p, err := mcpPayload(x, "McpImportPayload", "sourceAgent")
				if err != nil {
					return nil, badArg("items", err.Error())
				}
				items = append(items, p)
			}
			return aitools.McpImport(d, items)
		}),
		mutate("mcp_import_json", one("json", func(s string) (aitools.ImportReport, error) { return aitools.McpImportJSON(d, s) })),
		mutate("mcp_set_agent", three("name", "agent", "enabled", func(name, agent string, on bool) (any, error) {
			return nil, aitools.McpSetAgent(d, name, agent, on)
		})),
		mutate("mcp_delete", one("name", func(name string) (any, error) { return nil, aitools.McpDelete(d, name) })),
		mutate("mcp_add", func(args any) (any, error) {
			p, err := payloadArg(args)
			if err != nil {
				return nil, err
			}
			return aitools.McpAdd(d, p)
		}),
		mutate("mcp_update", func(args any) (any, error) {
			old, err := logArg[string](args, "old_name")
			if err != nil {
				return nil, err
			}
			p, err := payloadArg(args)
			if err != nil {
				return nil, err
			}
			return aitools.McpUpdate(d, old, p)
		}),
		mutate("mcp_resync", none(func() (int, error) { return aitools.McpResync(d) })),
		query("mcp_sync_status", none(func() (aitools.McpSyncStatus, error) { return aitools.McpStatus(d) })),
		mutate("mcp_set_description", two("name", "description", func(name, text string) (any, error) {
			return nil, aitools.McpSetDescription(d, name, text)
		})),
		query("mcp_recommended_list", none(func() ([]aitools.RecommendedEntry, error) { return aitools.McpRecommendedList(d) })),
		mutate("mcp_self_install", none(func() (*aitools.SelfInstallReport, error) { return aitools.McpSelfInstall(d) })),
	}
}

// optional decodes an Option argument of one plain type.
func optional[T any](args any, name string, decode func(any) (T, error)) (*T, error) {
	v := Arg(args, name)
	if v == nil {
		return nil, nil
	}
	t, err := decode(v)
	if err != nil {
		return nil, badArg(name, err.Error())
	}
	return &t, nil
}

func serdeBool(v any) (bool, error) {
	b, ok := v.(bool)
	if !ok {
		return false, errors.New(invalidType(v, "a boolean"))
	}
	return b, nil
}

func subagentArg(v any) (aitools.Subagent, error) {
	var s aitools.Subagent
	o, err := serdeStruct(v, "Subagent", []string{"name", "description", "prompt"}, nil, nil)
	if err != nil {
		return s, err
	}
	s.Name, s.Description, s.Prompt = o["name"].(string), o["description"].(string), o["prompt"].(string)
	for key, dst := range map[string]*[]string{"agents": &s.Agents, "skills": &s.Skills, "mcp_servers": &s.McpServers} {
		if x, ok := o[key]; ok {
			if *dst, err = serdeStrings(x); err != nil {
				return s, err
			}
		}
	}
	for key, dst := range map[string]**string{"codex_model": &s.CodexModel, "from": &s.From, "from_hash": &s.FromHash, "bundle": &s.Bundle} {
		if x := o[key]; x != nil {
			t, err := serdeString(x)
			if err != nil {
				return s, err
			}
			*dst = &t
		}
	}
	if x, ok := o["written"]; ok {
		s.Written, err = serdeStringMap(x)
	}
	return s, err
}

func variablesArg(args any) ([]aitools.Variable, error) {
	v := Arg(args, "variables")
	list, ok := v.([]any)
	if !ok {
		return nil, badArg("variables", invalidType(v, "a sequence"))
	}
	out := []aitools.Variable{}
	for _, x := range list {
		o, err := serdeStruct(x, "Variable", []string{"key", "value"}, nil, nil)
		if err != nil {
			return nil, badArg("variables", err.Error())
		}
		item := aitools.Variable{Key: o["key"].(string), Value: o["value"].(string)}
		if c, ok := o["clients"]; ok {
			if item.Clients, err = serdeStrings(c); err != nil {
				return nil, badArg("variables", err.Error())
			}
		}
		out = append(out, item)
	}
	return out, nil
}

func extensionCommands(d *db.DB) []Command {
	return []Command{
		query("subagents_list", none(func() ([]aitools.SubagentView, error) { return aitools.SubagentsList(d) })),
		mutate("subagents_save", func(args any) (any, error) {
			old, err := optional(args, "old_name", serdeString)
			if err != nil {
				return nil, err
			}
			s, err := subagentArg(Arg(args, "subagent"))
			if err != nil {
				return nil, badArg("subagent", err.Error())
			}
			return aitools.SubagentsSave(d, old, s)
		}),
		mutate("subagents_delete", one("name", func(name string) ([]string, error) { return aitools.SubagentsDelete(d, name) })),
		query("subagents_import_preview", one("source", aitools.SubagentsImportPreview)),
		mutate("subagents_import", func(args any) (any, error) {
			source, err := logArg[string](args, "source")
			if err != nil {
				return nil, err
			}
			agents, err := logArg[[]string](args, "agents")
			if err != nil {
				return nil, err
			}
			selected, err := optional(args, "selected", serdeStrings)
			if err != nil {
				return nil, err
			}
			var only []string
			if selected != nil {
				only = *selected
			}
			return aitools.SubagentsImport(d, source, agents, only)
		}),
		mutate("variables_save", func(args any) (any, error) {
			list, err := variablesArg(args)
			if err != nil {
				return nil, err
			}
			return nil, aitools.VariablesSave(d, list)
		}),
		query("variables_history", none(func() ([]aitools.VariablesHistoryEntry, error) { return aitools.VariablesHistory(d), nil })),
		query("coding_tools_settings_get", none(func() (aitools.CodingToolsSettings, error) { return aitools.CodingSettingsGet(d), nil })),
		mutate("coding_tools_settings_set", func(args any) (any, error) {
			apply, err := optional(args, "apply_to_claude_plugin", serdeBool)
			if err != nil {
				return nil, err
			}
			skip, err := optional(args, "skip_claude_onboarding", serdeBool)
			if err != nil {
				return nil, err
			}
			return aitools.CodingSettingsSet(d, apply, skip)
		}),
		query("check_uv", none(func() (bool, error) { return aitools.CheckUV(), nil })),
		mutate("install_uv", none(func() (bool, error) { return aitools.InstallUV(d) })),
		mutate("set_script_executor", one("executor", func(e string) (any, error) { return nil, aitools.SetScriptExecutor(d, e) })),
		mutate("agent_config_uninstall", one("dry_run", func(dry bool) ([]aitools.UninstallAction, error) { return aitools.AgentConfigUninstall(d, dry) })),
	}
}
