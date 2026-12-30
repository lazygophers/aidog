package aitools

// Removing everything AiDog wrote into the agents' configuration.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/BurntSushi/toml"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/setting"
	"github.com/lazygophers/aidog/internal/extconf"
	"github.com/lazygophers/aidog/internal/router"
)

type UninstallAction struct {
	Surface string  `json:"surface"`
	Target  string  `json:"target"`
	Op      string  `json:"op"`
	Detail  string  `json:"detail"`
	Error   *string `json:"error,omitempty"`
}

type step struct {
	UninstallAction
	apply func() error
}

var tmpSeq atomic.Uint64

// atomicWrite goes through a temporary sibling; mode 0 keeps the default permissions.
func atomicWrite(path, content string, mode fs.FileMode) error {
	parent := filepath.Dir(path)
	if err := os.MkdirAll(parent, 0o777); err != nil {
		return fmt.Errorf("create dir %s: %w", parent, err)
	}
	tmp := fmt.Sprintf("%s.%d.%d.aidogtmp", path, os.Getpid(), tmpSeq.Add(1))
	err := os.WriteFile(tmp, []byte(content), 0o666)
	if err != nil {
		err = fmt.Errorf("write %s: %w", tmp, err)
	} else if mode != 0 {
		if e := os.Chmod(tmp, mode); e != nil {
			err = fmt.Errorf("chmod %s: %w", tmp, e)
		}
	}
	if err == nil {
		if e := os.Rename(tmp, path); e != nil {
			err = fmt.Errorf("rename to %s: %w", path, e)
		}
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

func writeObject(path string, v any) error { return atomicWrite(path, extconf.Pretty(v), 0) }

func codexDir() (string, error) {
	p, err := extconf.CodexConfigPath()
	return filepath.Dir(p), err
}

func isAidogProfile(content []byte) bool {
	var t map[string]any
	if _, err := toml.Decode(string(content), &t); err != nil {
		return false
	}
	providers, _ := t["model_providers"].(map[string]any)
	_, has := providers["aidog"]
	return t["model_provider"] == "aidog" || has
}

// dirNames keeps the order the filesystem gives.
func dirNames(dir string) []string {
	f, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer f.Close()
	names, _ := f.Readdirnames(-1)
	return names
}

// aidogFiles lists the per group codex profiles and settings files AiDog generated.
func aidogFiles() (profiles, settings []string) {
	if dir, err := codexDir(); err == nil {
		for _, n := range dirNames(dir) {
			if n != "config.toml" && strings.HasSuffix(n, ".config.toml") {
				if b, err := os.ReadFile(filepath.Join(dir, n)); err == nil && isAidogProfile(b) {
					profiles = append(profiles, filepath.Join(dir, n))
				}
			}
		}
	}
	if dir, err := homeFile(".aidog"); err == nil {
		for _, n := range dirNames(dir) {
			if strings.HasPrefix(n, "settings.") && strings.HasSuffix(n, ".json") {
				settings = append(settings, filepath.Join(dir, n))
			}
		}
	}
	return profiles, settings
}

var scriptNames = []string{"aidog-notify-complete.py", "aidog-notify.py", "aidog-notify-complete.sh", "aidog-notify-waiting.sh"}

func deleteFile(path string) func() error {
	return func() error {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", path, err)
		}
		return nil
	}
}

func restoreKey(d *db.DB, path, key, backup string) func() error {
	return func() error {
		old, ok := extconf.GetSetting(d, backupScope, backup)
		root, err := readObject(path)
		if err != nil {
			return err
		}
		o := object(root)
		keep := false
		if !ok || old == nil {
			if o != nil {
				o.Del(key)
			}
		} else {
			if o == nil {
				return errors.New(path + " root is not an object")
			}
			keep = o.Has(key) && same(o.Get(key), old)
			o.Set(key, old)
		}
		if err := writeObject(path, root); err != nil || keep {
			return err
		}
		return deleteSetting(d, backupScope, backup)
	}
}

func deleteSetting(d *db.DB, scope, key string) error {
	_, err := d.Main.Writer.Setting.Update().Where(setting.Scope(scope), setting.Key(key)).SetDeletedAt(nowMs()).Save(db.Bg)
	router.InvalidateSettings(d)
	if err != nil {
		return fmt.Errorf("delete setting: %w", err)
	}
	return nil
}

// removeLeaf drops a dotted path, and the parents it leaves empty.
func removeLeaf(v any, parts []string) bool {
	o := object(v)
	if o == nil {
		return false
	}
	if len(parts) == 1 {
		_, ok := o.Del(parts[0])
		return ok
	}
	child := o.Get(parts[0])
	removed := o.Has(parts[0]) && removeLeaf(child, parts[1:])
	if c := object(child); removed && c != nil && c.Len() == 0 {
		o.Del(parts[0])
	}
	return removed
}

func agentsWithEntry(name string) (out []agent) {
	for _, a := range agents {
		if e, _ := a.find(name); e != nil {
			out = append(out, a)
		}
	}
	return out
}

func uninstallSteps(d *db.DB) ([]step, error) {
	var steps []step
	add := func(surface, target, op, detail string, apply func() error) {
		steps = append(steps, step{UninstallAction{Surface: surface, Target: target, Op: op, Detail: detail}, apply})
	}
	h, err := home()
	if err != nil {
		return nil, err
	}

	if found := agentsWithEntry(selfName); len(found) > 0 {
		add("mcp", selfName, "remove", fmt.Sprintf("从 agent 配置移除自装 MCP 条目（%s）", strings.Join(slugs(found), "、")), func() error {
			for _, a := range agentsWithEntry(selfName) {
				if err := extconf.RemoveMCPServer(a.slug, selfName); err != nil {
					warn("remove self mcp entry", err, "agent", a.slug)
				}
			}
			return nil
		})
	}
	row, err := getServer(d, selfName)
	if err != nil {
		return nil, err
	}
	if row != nil {
		add("mcp", "db:"+selfName, "remove", "删除 DB mcp_server 自装记录", func() error { return deleteRow(d, selfName) })
	}

	dotJSON := filepath.Join(h, ".claude.json")
	cj, err := readObject(dotJSON)
	if err != nil {
		return nil, err
	}
	if strings.Contains(text(field(cj, "ANTHROPIC_BASE_URL")), "/claude/v1/messages") {
		add("claude_env", "ANTHROPIC_BASE_URL", "restore_or_remove", "恢复/移除代理 base_url 注入",
			restoreKey(d, dotJSON, "ANTHROPIC_BASE_URL", "claude_json.ANTHROPIC_BASE_URL"))
	}
	if field(cj, "hasCompletedOnboarding") == true {
		add("claude_env", "hasCompletedOnboarding", "restore_or_remove", "恢复/移除跳过 onboarding 注入",
			restoreKey(d, dotJSON, onboarding.key, onboarding.backup))
	}
	configJSON := filepath.Join(h, ".claude", "config.json")
	cc, err := readObject(configJSON)
	if err != nil {
		return nil, err
	}
	if field(cc, "primaryApiKey") == "any" {
		add("claude_tools", "primaryApiKey", "restore_or_remove", "恢复/移除插件 primaryApiKey=any",
			restoreKey(d, configJSON, primaryAPIKey.key, primaryAPIKey.backup))
	}

	managed, _ := extconf.GetSetting(d, "claude_default_group", "managed_paths")
	list, _ := managed.([]any)
	if leaves := stringsOf(list); len(leaves) > 0 {
		path := filepath.Join(h, ".claude", "settings.json")
		if exists(path) {
			add("claude_settings", strings.Join(leaves, ", "), "remove", "按 DB 快照移除默认组托管叶子", func() error {
				root, err := readObject(path)
				if err != nil {
					return err
				}
				for _, l := range leaves {
					removeLeaf(root, strings.Split(l, "."))
				}
				if o := object(root); o != nil && o.Len() == 0 {
					return deleteFile(path)()
				}
				return writeObject(path, root)
			})
		}
		add("claude_settings", "db:managed_paths", "remove", "清除 DB 托管叶子快照",
			func() error { return deleteSetting(d, "claude_default_group", "managed_paths") })
	}

	profiles, settings := aidogFiles()
	for _, p := range settings {
		add("group_settings", filepath.Base(p), "delete_file", "删除 aidog 分组 settings 文件", deleteFile(p))
	}
	for _, p := range profiles {
		add("codex_profile", filepath.Base(p), "delete_file", "删除 aidog 生成的 codex 分组 profile", deleteFile(p))
	}

	cfg, err := extconf.CodexConfigRead()
	if err != nil {
		return nil, err
	}
	if cfg.Get("model_provider") == "aidog" || object(cfg.Get("model_providers")) != nil && object(cfg.Get("model_providers")).Has("aidog") {
		add("codex_profile", "config.toml: model_provider / model_providers.aidog", "remove",
			"移除 codex 默认 profile 的 aidog 注入", extconf.RemoveDefaultCodexProfile)
	}
	notify, _ := cfg.Get("notify").([]any)
	if slices.ContainsFunc(notify, func(x any) bool { return strings.Contains(text(x), "aidog-notify") }) {
		add("codex_notify", "config.toml: notify", "remove", "移除指向 aidog 通知脚本的 notify", func() error {
			cfg, err := extconf.CodexConfigRead()
			if err != nil {
				return err
			}
			extconf.RemoveCodexNotify(cfg)
			return extconf.CodexConfigWrite(cfg)
		})
	}

	modelsPath, err := extconf.PiModelsPath()
	if err == nil {
		settingsPath, err := extconf.PiSettingsPath()
		if err != nil {
			return nil, err
		}
		pm, err := readObject(modelsPath)
		if err != nil {
			return nil, err
		}
		ps, err := readObject(settingsPath)
		if err != nil {
			return nil, err
		}
		providers := object(field(pm, "providers"))
		ours := providers != nil && slices.ContainsFunc(providers.Keys(), func(k string) bool { return strings.HasPrefix(k, "aidog-") })
		if ours || strings.HasPrefix(text(field(ps, "defaultProvider")), "aidog-") {
			add("pi", "models.json / settings.json", "remove", "移除 aidog- 前缀 provider 与我们写的 defaultProvider", extconf.ClearPi)
		}
	}

	for _, name := range scriptNames {
		if p := filepath.Join(h, ".aidog", "scripts", name); exists(p) {
			add("hooks", name, "delete_file", "删除 aidog hook 通知脚本", deleteFile(p))
		}
	}
	return steps, nil
}

// AgentConfigUninstall plans (dryRun) or runs the removal; a failed step carries its error.
func AgentConfigUninstall(d *db.DB, dryRun bool) ([]UninstallAction, error) {
	steps, err := uninstallSteps(d)
	if err != nil {
		return nil, err
	}
	out := []UninstallAction{}
	for _, s := range steps {
		if !dryRun {
			if err := s.apply(); err != nil {
				msg := err.Error()
				s.Error = &msg
			}
		}
		out = append(out, s.UninstallAction)
	}
	return out, nil
}
