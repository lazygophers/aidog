package mgmt

// Skills, profiles, context compression and plugin commands (Rust aidog_core ai_tools_cmd).

import (
	"errors"
	"slices"

	"github.com/lazygophers/aidog/internal/aitools"
	"github.com/lazygophers/aidog/internal/db"
)

func init() {
	domains = append(domains, skillCommands, profileCommands, compressCommands, pluginBundleCommands)
}

func serdeScope(v any) (aitools.SkillScope, error) {
	var s aitools.SkillScope
	o, ok := v.(map[string]any)
	if !ok {
		return s, errors.New(invalidType(v, "internally tagged enum SkillScope"))
	}
	tag, ok := o["kind"]
	if !ok {
		return s, errors.New("missing field `kind`")
	}
	kind, err := serdeString(tag)
	if err != nil {
		return s, err
	}
	s.Kind = kind
	switch kind {
	case "global":
		return s, nil
	case "project":
		p, ok := o["path"]
		if !ok {
			return s, errors.New("missing field `path`")
		}
		s.Path, err = serdeString(p)
		return s, err
	}
	return s, errors.New("unknown variant `" + kind + "`, expected `global` or `project`")
}

func serdeAgent(v any) (aitools.SkillAgent, error) {
	s, err := serdeString(v)
	if err == nil && !slices.Contains([]string{"claude", "codex", "gemini-cli", "opencode"}, s) {
		err = errors.New("unknown variant `" + s + "`, expected one of `claude`, `codex`, `gemini-cli`, `opencode`")
	}
	return aitools.SkillAgent(s), err
}

func serdeAgents(v any) ([]aitools.SkillAgent, error) {
	l, ok := v.([]any)
	if !ok {
		return nil, errors.New(invalidType(v, "a sequence"))
	}
	out := []aitools.SkillAgent{}
	for _, x := range l {
		a, err := serdeAgent(x)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

// required decodes an argument with its own decoder.
func required[T any](args any, name string, decode func(any) (T, error)) (T, error) {
	v, err := decode(Arg(args, name))
	if err != nil {
		err = badArg(name, err.Error())
	}
	return v, err
}

// scoped is a command whose last argument is the skill scope.
func scoped[R any](f func(aitools.SkillScope) R) func(any) (any, error) {
	return func(args any) (any, error) {
		s, err := required(args, "scope", serdeScope)
		if err != nil {
			return nil, err
		}
		return f(s), nil
	}
}

func skillCommands(d *db.DB) []Command {
	return []Command{
		query("skills_check_env", func(any) (any, error) { return aitools.SkillsCheckEnv(), nil }),
		query("skills_browse_catalog", func(any) (any, error) { return aitools.SkillsBrowseCatalog(), nil }),
		query("skills_search", one("keyword", func(k string) ([]aitools.CatalogEntry, error) { return aitools.SkillsSearch(d, k), nil })),
		query("skills_list_installed", scoped(aitools.SkillsListInstalled)),
		mutate("skills_list_refresh", scoped(func(s aitools.SkillScope) aitools.CachedSkills { return aitools.SkillsListRefresh(d, s) })),
		mutate("skills_enable", func(args any) (any, error) {
			name, err := logArg[string](args, "name")
			if err != nil {
				return nil, err
			}
			path, err := logArg[string](args, "path")
			if err != nil {
				return nil, err
			}
			agent, err := required(args, "agent", serdeAgent)
			if err != nil {
				return nil, err
			}
			s, err := required(args, "scope", serdeScope)
			if err != nil {
				return nil, err
			}
			return aitools.SkillsEnable(d, name, path, agent, s), nil
		}),
		mutate("skills_disable", func(args any) (any, error) {
			name, err := logArg[string](args, "name")
			if err != nil {
				return nil, err
			}
			agent, err := required(args, "agent", serdeAgent)
			if err != nil {
				return nil, err
			}
			s, err := required(args, "scope", serdeScope)
			if err != nil {
				return nil, err
			}
			return aitools.SkillsDisable(d, name, agent, s), nil
		}),
		mutate("skills_install", func(args any) (any, error) {
			id, err := logArg[string](args, "id")
			if err != nil {
				return nil, err
			}
			agents, err := required(args, "agents", serdeAgents)
			if err != nil {
				return nil, err
			}
			s, err := required(args, "scope", serdeScope)
			if err != nil {
				return nil, err
			}
			return aitools.SkillsInstall(d, id, agents, s), nil
		}),
		mutate("skills_install_batch", func(args any) (any, error) {
			ids, err := logArg[[]string](args, "ids")
			if err != nil {
				return nil, err
			}
			agents, err := required(args, "agents", serdeAgents)
			if err != nil {
				return nil, err
			}
			s, err := required(args, "scope", serdeScope)
			if err != nil {
				return nil, err
			}
			return aitools.SkillsInstallBatch(d, ids, agents, s), nil
		}),
		query("skill_detail", one("installed_path", aitools.SkillDetail)),
		query("skill_read_file", two("installed_path", "rel", aitools.SkillReadFile)),
		mutate("skills_update", scoped(func(s aitools.SkillScope) aitools.SkillsOpResult { return aitools.SkillsUpdate(d, s) })),
		query("skills_check_updates", scoped(func(s aitools.SkillScope) aitools.SkillsUpdateCheck { return aitools.SkillsCheckUpdates(d, s) })),
		mutate("skills_uninstall_all", scoped(func(s aitools.SkillScope) aitools.SkillsOpResult { return aitools.SkillsUninstallAll(d, s) })),
		mutate("skills_uninstall", func(args any) (any, error) {
			name, err := logArg[string](args, "name")
			if err != nil {
				return nil, err
			}
			s, err := required(args, "scope", serdeScope)
			if err != nil {
				return nil, err
			}
			return aitools.SkillsUninstall(d, name, s), nil
		}),
		mutate("skills_uninstall_batch", func(args any) (any, error) {
			names, err := logArg[[]string](args, "names")
			if err != nil {
				return nil, err
			}
			s, err := required(args, "scope", serdeScope)
			if err != nil {
				return nil, err
			}
			return aitools.SkillsUninstallBatch(d, names, s), nil
		}),
		mutate("skills_align_agents", func(args any) (any, error) {
			from, err := required(args, "from", serdeAgent)
			if err != nil {
				return nil, err
			}
			to, err := required(args, "to", serdeAgent)
			if err != nil {
				return nil, err
			}
			s, err := required(args, "scope", serdeScope)
			if err != nil {
				return nil, err
			}
			return aitools.SkillsAlignAgents(d, from, to, s), nil
		}),
		mutate("skills_enable_all", func(args any) (any, error) {
			agent, err := required(args, "agent", serdeAgent)
			if err != nil {
				return nil, err
			}
			s, err := required(args, "scope", serdeScope)
			if err != nil {
				return nil, err
			}
			return aitools.SkillsEnableAll(d, agent, s), nil
		}),
	}
}

func profileCommands(d *db.DB) []Command {
	return []Command{
		mutate("profile_save", two("name", "overwrite", func(name string, overwrite bool) (*aitools.ProfileMeta, error) {
			return aitools.ProfileSave(d, name, overwrite)
		})),
		mutate("profile_apply", two("name", "dry_run", func(name string, dry bool) ([]aitools.ProfileDiffItem, error) {
			return aitools.ProfileApply(d, name, dry)
		})),
		query("profile_list", none(aitools.ProfileList)),
		mutate("profile_delete", one("name", func(name string) (any, error) { return nil, aitools.ProfileDelete(name) })),
	}
}

func compressCommands(d *db.DB) []Command {
	return []Command{
		query("context_compress_status", none(func() (*aitools.ContextCompressStatus, error) { return aitools.CompressStatus(d) })),
		mutate("context_compress_install", one("tool", func(tool string) (*aitools.ContextCompressStatus, error) { return aitools.CompressInstall(d, tool) })),
		mutate("context_compress_rtk_set", one("on", func(on bool) (*aitools.RtkSetResult, error) { return aitools.CompressRtkSet(d, on) })),
		mutate("context_compress_rtk_set_client", two("client", "on", func(client string, on bool) (*aitools.RtkSetResult, error) {
			return aitools.CompressRtkSetClient(d, client, on)
		})),
		mutate("context_compress_sqz_set", one("on", func(on bool) (*aitools.ContextCompressStatus, error) { return aitools.CompressSqzSet(d, on) })),
		query("context_compress_stats", func(any) (any, error) { return aitools.CompressStats(d), nil }),
		query("context_compress_stats_cached", func(any) (any, error) { return aitools.CompressStatsCached(d), nil }),
		query("context_mode_sessions", func(any) (any, error) { return aitools.ContextModeSessions(), nil }),
	}
}

func pluginBundleCommands(d *db.DB) []Command {
	return []Command{
		query("plugins_bundle_list", func(any) (any, error) { return aitools.BundleList(d), nil }),
		query("plugins_bundle_probe", one("source", func(s string) ([]aitools.PluginCandidate, error) { return aitools.BundleProbe(d, s) })),
		mutate("plugins_bundle_install", func(args any) (any, error) {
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
			return aitools.BundleInstall(d, source, agents, selected)
		}),
		mutate("plugins_bundle_set", two("name", "on", func(name string, on bool) (*aitools.PluginViewList, error) { return aitools.BundleSet(d, name, on) })),
		mutate("plugins_bundle_set_agents", two("name", "agents", func(name string, agents []string) (*aitools.PluginViewList, error) {
			return aitools.BundleSetAgents(d, name, agents)
		})),
		mutate("plugins_bundle_remove", one("name", func(name string) (*aitools.PluginViewList, error) { return aitools.BundleRemove(d, name) })),
		mutate("plugins_bundle_update", one("name", func(name string) (*aitools.PluginViewList, error) { return aitools.BundleUpdate(d, name) })),
		query("plugins_bundle_check_updates", none(func() ([]aitools.BundleUpdateInfo, error) { return aitools.BundleCheckUpdates(d) })),
		query("plugins_codex_list", none(aitools.CodexPlugins)),
		mutate("plugins_codex_add", one("plugin_id", func(id string) (*aitools.CodexPluginsView, error) { return aitools.CodexPluginsDo("add", id) })),
		mutate("plugins_codex_remove", one("plugin_id", func(id string) (*aitools.CodexPluginsView, error) { return aitools.CodexPluginsDo("remove", id) })),
		mutate("plugins_codex_marketplace_add", one("source", func(s string) (*aitools.CodexPluginsView, error) {
			return aitools.CodexPluginsDo("marketplace", "add", s)
		})),
		mutate("plugins_codex_marketplace_remove", one("name", func(n string) (*aitools.CodexPluginsView, error) {
			return aitools.CodexPluginsDo("marketplace", "remove", n)
		})),
	}
}
