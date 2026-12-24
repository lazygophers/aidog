package aitools

// Codex plugins through the codex CLI (ai_tools_cmd/plugins.rs).

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

type CodexPlugin struct {
	PluginID        string `json:"pluginId"`
	Name            string `json:"name"`
	MarketplaceName string `json:"marketplaceName"`
	Version         string `json:"version"`
	Installed       bool   `json:"installed"`
	Enabled         bool   `json:"enabled"`
}

type CodexMarketplace struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	Root   string `json:"root"`
}

type CodexPluginsView struct {
	Installed    []CodexPlugin      `json:"installed"`
	Marketplaces []CodexMarketplace `json:"marketplaces"`
}

func codexRun(args ...string) (string, error) {
	c := cmdSpec{name: "codex", args: args, path: runtimePath(), timeout: 60 * time.Second}
	if dir, err := codexDir(); err == nil {
		c.env = []string{"CODEX_HOME=" + dir}
	}
	r := spawn(c)
	line := "codex " + strings.Join(args, " ")
	switch {
	case r.timedOut:
		return "", errors.New(line + ": timeout after 60s")
	case r.err != nil:
		return "", errors.New("codex: " + osErr(r.err))
	case !r.ok:
		return "", errors.New(line + ": " + trimSpace(r.stdout+r.stderr))
	}
	return r.stdout, nil
}

func codexJSON(out string) (map[string]any, error) {
	i := strings.Index(out, "{")
	if i < 0 {
		return nil, errors.New("codex: no JSON object in output")
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(trimSpace(out[i:])), &v); err != nil {
		return nil, errors.New("codex: invalid JSON: " + err.Error())
	}
	return v, nil
}

func CodexPlugins() (*CodexPluginsView, error) {
	out, err := codexRun("plugin", "list", "--json")
	if err != nil {
		return nil, err
	}
	v, err := codexJSON(out)
	if err != nil {
		return nil, err
	}
	view := &CodexPluginsView{[]CodexPlugin{}, []CodexMarketplace{}}
	list, ok := v["installed"].([]any)
	if !ok {
		return nil, errors.New("codex: installed: invalid type: null, expected a sequence")
	}
	b, _ := json.Marshal(list)
	if err := json.Unmarshal(b, &view.Installed); err != nil {
		return nil, errors.New("codex: installed: " + err.Error())
	}
	if out, err = codexRun("plugin", "marketplace", "list", "--json"); err != nil {
		return nil, err
	}
	if v, err = codexJSON(out); err != nil {
		return nil, err
	}
	markets, _ := v["marketplaces"].([]any)
	for _, m := range markets {
		o, _ := m.(map[string]any)
		src, _ := o["marketplaceSource"].(map[string]any)
		name, _ := o["name"].(string)
		source, _ := src["source"].(string)
		root, _ := o["root"].(string)
		view.Marketplaces = append(view.Marketplaces, CodexMarketplace{name, source, root})
	}
	slices.SortStableFunc(view.Installed, func(a, b CodexPlugin) int { return strings.Compare(a.PluginID, b.PluginID) })
	slices.SortStableFunc(view.Marketplaces, func(a, b CodexMarketplace) int { return strings.Compare(a.Name, b.Name) })
	return view, nil
}

// CodexPluginsDo runs one "codex plugin ..." change and returns the new view.
func CodexPluginsDo(args ...string) (*CodexPluginsView, error) {
	if _, err := codexRun(append([]string{"plugin"}, args...)...); err != nil {
		return nil, err
	}
	return CodexPlugins()
}
