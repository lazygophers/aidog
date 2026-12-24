package aitools

// The MCP server commands (aidog_mcp domain.rs, aidog_core ai_tools_cmd/mcp.rs).

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/extconf"
	"github.com/lazygophers/aidog/internal/platform"
)

// McpServerInfo is one stored server with secrets masked.
type McpServerInfo struct {
	ID            int64             `json:"id"`
	Name          string            `json:"name"`
	Transport     string            `json:"transport"`
	Command       string            `json:"command"`
	Args          []string          `json:"args"`
	Env           map[string]string `json:"env"`
	URL           string            `json:"url"`
	Headers       map[string]string `json:"headers"`
	EnabledAgents []string          `json:"enabledAgents"`
	CreatedAt     int64             `json:"createdAt"`
	UpdatedAt     int64             `json:"updatedAt"`
	Description   string            `json:"description"`
}

type McpScanItem struct {
	Name            string            `json:"name"`
	Transport       string            `json:"transport"`
	Command         string            `json:"command"`
	Args            []string          `json:"args"`
	Env             map[string]string `json:"env"`
	URL             string            `json:"url"`
	Headers         map[string]string `json:"headers"`
	FoundInAgents   []string          `json:"foundInAgents"`
	AlreadyImported bool              `json:"alreadyImported"`
}

// McpPayload is McpUpdatePayload, and with SourceAgent McpImportPayload.
type McpPayload struct {
	Name        string            `json:"name"`
	Transport   string            `json:"transport"`
	Command     string            `json:"command"`
	Args        []string          `json:"args"`
	Env         map[string]string `json:"env"`
	URL         string            `json:"url"`
	Headers     map[string]string `json:"headers"`
	SourceAgent string            `json:"sourceAgent"`
}

type ImportReport struct {
	Imported []string `json:"imported"`
	Skipped  []string `json:"skipped"`
}

type McpDrift struct {
	Name   string `json:"name"`
	Agent  string `json:"agent"`
	Reason string `json:"reason"`
}

type McpSyncStatus struct {
	OK               bool       `json:"ok"`
	LastReconciledAt *int64     `json:"lastReconciledAt"`
	Drift            []McpDrift `json:"drift"`
}

type SelfInstallReport struct {
	Name   string   `json:"name"`
	URL    string   `json:"url"`
	Agents []string `json:"agents"`
}

func maskEnv(m map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		lk := strings.Map(asciiLower, k)
		if slices.ContainsFunc([]string{"token", "key", "secret", "auth", "password", "pass", "credential"},
			func(s string) bool { return strings.Contains(lk, s) }) {
			v = "***"
		}
		out[k] = v
	}
	return out
}

func mergeMasked(incoming, old map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range incoming {
		if o, ok := old[k]; ok && v == "***" {
			v = o
		}
		out[k] = v
	}
	return out
}

func (r mcpRow) info() McpServerInfo {
	c := r.config()
	return McpServerInfo{r.id, r.name, r.transport, r.command, c.Args, maskEnv(c.Env), r.url, maskEnv(c.Headers),
		slugs(r.enabledSet()), r.created, r.updated, r.description}
}

func newRow(name string, c extconf.MCPServer, enabled string) mcpRow {
	now := nowMs()
	if c.Args == nil {
		c.Args = []string{}
	}
	return mcpRow{name: name, transport: c.Transport, command: c.Command, argsJSON: jsonText(c.Args),
		envJSON: jsonText(maps.Clone(orEmpty(c.Env))), url: c.URL, headersJSON: jsonText(orEmpty(c.Headers)),
		enabled: enabled, created: now, updated: now}
}

func orEmpty(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

func (p McpPayload) config() extconf.MCPServer {
	return extconf.MCPServer{Transport: parseTransport(p.Transport), Command: p.Command, Args: p.Args, Env: p.Env, URL: p.URL, Headers: p.Headers}
}

func McpList(d *db.DB) ([]McpServerInfo, error) {
	rows, err := listServers(d)
	out := []McpServerInfo{}
	for _, r := range rows {
		out = append(out, r.info())
	}
	return out, err
}

// McpScan merges the servers of every agent file, by name.
func McpScan(d *db.DB) ([]McpScanItem, error) {
	stored := map[string]bool{}
	if rows, err := listServers(d); err == nil {
		for _, r := range rows {
			stored[r.name] = true
		}
	}
	merged := map[string]*McpScanItem{}
	for _, a := range agents {
		list, err := a.entries()
		if err != nil {
			warn("mcp scan: read agent config failed", err, "agent", a.slug)
		}
		for _, e := range list {
			it := merged[e.name]
			if it == nil {
				it = &McpScanItem{e.name, e.cfg.Transport, e.cfg.Command, e.cfg.Args, maskEnv(e.cfg.Env), e.cfg.URL,
					maskEnv(e.cfg.Headers), []string{}, stored[e.name]}
				merged[e.name] = it
			}
			it.FoundInAgents = append(it.FoundInAgents, a.slug)
		}
	}
	out := []McpScanItem{}
	for _, name := range slices.Sorted(maps.Keys(merged)) {
		out = append(out, *merged[name])
	}
	return out, nil
}

func McpImport(d *db.DB, items []McpPayload) (ImportReport, error) {
	rep := ImportReport{[]string{}, []string{}}
	for _, it := range items {
		a, ok := agentBySlug(it.SourceAgent)
		if !ok {
			rep.Skipped = append(rep.Skipped, it.Name)
			continue
		}
		// The file wins over the (masked) values the scan sent back.
		var cfg extconf.MCPServer
		if e, err := a.find(it.Name); e != nil {
			cfg = e.cfg
		} else {
			if err != nil {
				warn("mcp import: read source agent config failed", err)
			}
			cfg = it.config()
		}
		if err := upsertServer(d, newRow(it.Name, cfg, a.slug)); err != nil {
			warn("mcp import: upsert failed", err)
			rep.Skipped = append(rep.Skipped, it.Name)
			continue
		}
		rep.Imported = append(rep.Imported, it.Name)
	}
	return rep, nil
}

// McpImportJSON imports pasted {"mcpServers": {...}} or {name: {...}}; existing names are kept.
func McpImportJSON(d *db.DB, pasted string) (ImportReport, error) {
	rep := ImportReport{[]string{}, []string{}}
	v, err := extconf.Parse([]byte(strings.TrimFunc(pasted, unicode.IsSpace)))
	if err != nil {
		return rep, fmt.Errorf("JSON 解析失败: %w", err)
	}
	servers := object(v)
	if servers == nil {
		return rep, errors.New("顶层必须是 JSON object")
	}
	if m := object(servers.Get("mcpServers")); m != nil {
		servers = m
	}
	var names []string
	for _, n := range servers.Keys() {
		if object(servers.Get(n)) != nil {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return rep, errors.New(`未解析到有效 MCP 配置（需 {"mcpServers":{名称:{...}}} 或 {名称:{...}} 格式）`)
	}
	for _, n := range names {
		old, err := getServer(d, n)
		if err != nil {
			return rep, err
		}
		if old != nil {
			rep.Skipped = append(rep.Skipped, n)
			continue
		}
		if err := upsertServer(d, newRow(n, parseEntry("claude-code", object(servers.Get(n))), "")); err != nil {
			warn("mcp import_pasted: upsert failed", err)
			rep.Skipped = append(rep.Skipped, n)
			continue
		}
		rep.Imported = append(rep.Imported, n)
	}
	return rep, nil
}

// McpShareExport is the server with its secrets, as a Claude Code entry.
func McpShareExport(d *db.DB, name string) (any, error) {
	r, err := mustServer(d, name)
	if err != nil {
		return nil, err
	}
	c := r.config()
	o := extconf.NewObject("type", c.Transport)
	if c.Transport == "stdio" {
		args := []any{}
		for _, a := range c.Args {
			args = append(args, a)
		}
		o.Set("command", c.Command)
		o.Set("args", args)
		if len(c.Env) > 0 {
			o.Set("env", c.Env)
		}
	} else {
		o.Set("url", c.URL)
		if len(c.Headers) > 0 {
			o.Set("headers", c.Headers)
		}
	}
	return map[string]any{"mcpServers": map[string]any{name: map[string]any(toMap(o))}}, nil
}

func toMap(o *extconf.Object) map[string]any {
	m := map[string]any{}
	for _, k := range o.Keys() {
		m[k] = o.Get(k)
	}
	return m
}

func McpSetAgent(d *db.DB, name, slug string, enabled bool) error {
	a, ok := agentBySlug(slug)
	if !ok {
		return errors.New("unknown agent slug: " + slug)
	}
	r, err := mustServer(d, name)
	if err != nil {
		return err
	}
	c := r.config()
	if enabled && !supports(a, c.Transport) {
		return fmt.Errorf("transport %s not supported by %s", c.Transport, a.display)
	}
	set := r.enabledSet()
	isA := func(x agent) bool { return x.slug == a.slug }
	if !enabled {
		set = slices.DeleteFunc(set, isA)
	} else if !slices.ContainsFunc(set, isA) {
		set = append(set, a)
	}
	// A bundle entry the user edited is left alone.
	mine := owned(d, a, name)
	same := false
	if mine {
		if same, err = unchanged(d, a, name); err != nil {
			return err
		}
	}
	if !mine || same {
		if enabled {
			if err := extconf.SetMCPServer(a.slug, name, c); err != nil {
				return fmt.Errorf("write %s config: %w", a.slug, err)
			}
		} else if err := extconf.RemoveMCPServer(a.slug, name); err != nil {
			return fmt.Errorf("remove %s config: %w", a.slug, err)
		}
		if mine {
			if err := recordAfter(d, a, name); err != nil {
				return err
			}
		}
	}
	if _, err := d.Main.Write.Exec("UPDATE mcp_server SET enabled_agents = ?1, updated_at = ?2 WHERE name = ?3",
		strings.Join(slugs(set), ","), nowMs(), name); err != nil {
		return fmt.Errorf("set mcp enabled agents: %w", err)
	}
	return nil
}

func McpAdd(d *db.DB, p McpPayload) (*McpServerInfo, error) {
	name := strings.TrimFunc(p.Name, unicode.IsSpace)
	if name == "" {
		return nil, errors.New("name is required")
	}
	old, err := getServer(d, name)
	if err != nil {
		return nil, err
	}
	if old != nil {
		return nil, errors.New("mcp server already exists: " + name)
	}
	if err := upsertServer(d, newRow(name, p.config(), "")); err != nil {
		return nil, err
	}
	return stored(d, name, "mcp server not found after insert: ")
}

func stored(d *db.DB, name, missing string) (*McpServerInfo, error) {
	r, err := getServer(d, name)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, errors.New(missing + name)
	}
	info := r.info()
	return &info, nil
}

func McpDelete(d *db.DB, name string) error {
	r, err := getServer(d, name)
	if err != nil {
		return err
	}
	if r != nil {
		set := r.enabledSet()
		for _, a := range agents {
			mine := owned(d, a, name)
			if !mine && !slices.ContainsFunc(set, func(x agent) bool { return x.slug == a.slug }) {
				continue
			}
			remove := true
			if mine {
				if remove, err = unchanged(d, a, name); err != nil {
					warn("mcp delete: read plugin-owned entry failed", err, "agent", a.slug)
				}
			}
			if remove {
				if err := extconf.RemoveMCPServer(a.slug, name); err != nil {
					warn("mcp delete: remove from agent config failed", err, "agent", a.slug)
				}
			}
			if mine {
				if err := clearOwned(d, a, name); err != nil {
					return err
				}
			}
		}
	}
	return deleteRow(d, name)
}

func McpUpdate(d *db.DB, oldName string, p McpPayload) (*McpServerInfo, error) {
	old, err := mustServer(d, oldName)
	if err != nil {
		return nil, err
	}
	for _, a := range old.enabledSet() {
		if !owned(d, a, oldName) {
			continue
		}
		same, err := unchanged(d, a, oldName)
		if err != nil {
			return nil, err
		}
		if !same {
			return nil, fmt.Errorf("plugin-owned MCP %s was modified; kept user version", oldName)
		}
		if p.Name != oldName {
			return nil, fmt.Errorf("plugin-owned MCP %s cannot be renamed", oldName)
		}
	}
	was := old.config()
	cfg := p.config()
	cfg.Env, cfg.Headers = mergeMasked(p.Env, was.Env), mergeMasked(p.Headers, was.Headers)
	var kept []agent
	for _, a := range old.enabledSet() {
		if supports(a, cfg.Transport) {
			kept = append(kept, a)
			continue
		}
		if err := extconf.RemoveMCPServer(a.slug, oldName); err != nil {
			warn("mcp update: remove dropped agent config failed", err, "agent", a.slug)
		}
		if owned(d, a, oldName) {
			if err := clearOwned(d, a, oldName); err != nil {
				return nil, err
			}
		}
	}
	for _, a := range kept {
		mine := owned(d, a, oldName)
		if p.Name != old.name {
			if err := extconf.RemoveMCPServer(a.slug, oldName); err != nil {
				warn("mcp update: remove old-name agent config failed", err, "agent", a.slug)
			}
		}
		if err := extconf.SetMCPServer(a.slug, p.Name, cfg); err != nil {
			return nil, fmt.Errorf("write %s config: %w", a.slug, err)
		}
		if mine {
			if err := recordAfter(d, a, oldName); err != nil {
				return nil, err
			}
		}
	}
	if p.Name != old.name {
		if err := deleteRow(d, oldName); err != nil {
			return nil, err
		}
	}
	row := newRow(p.Name, cfg, strings.Join(slugs(kept), ","))
	row.description, row.created = old.description, old.created
	if err := upsertServer(d, row); err != nil {
		return nil, err
	}
	return stored(d, row.name, "mcp update: row vanished after upsert: ")
}

// McpResync writes every enabled server again and returns how many writes succeeded.
func McpResync(d *db.DB) (int, error) {
	rows, err := listServers(d)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, r := range rows {
		for _, a := range r.enabledSet() {
			mine := owned(d, a, r.name)
			if mine {
				same, err := unchanged(d, a, r.name)
				if err != nil {
					warn("mcp resync: read plugin-owned entry failed", err, "agent", a.slug)
				}
				if !same {
					continue
				}
			}
			if err := extconf.SetMCPServer(a.slug, r.name, r.config()); err != nil {
				warn("mcp resync: write agent config failed", err, "agent", a.slug, "server", r.name)
				continue
			}
			count++
			if mine {
				if err := recordAfter(d, a, r.name); err != nil {
					warn("mcp resync: update plugin ownership record failed", err, "agent", a.slug)
				}
			}
		}
	}
	if err := setSetting(d, "mcp", "last_reconciled_at", nowMs()); err != nil {
		warn("mcp resync: persist last_reconciled_at failed", err)
	}
	return count, nil
}

func sameConfig(a, b extconf.MCPServer) bool {
	switch {
	case a.Transport == "stdio" && b.Transport == "stdio":
		return a.Command == b.Command && slices.Equal(a.Args, b.Args) && maps.Equal(a.Env, b.Env)
	case a.Transport != "stdio" && b.Transport != "stdio":
		return a.URL == b.URL && maps.Equal(a.Headers, b.Headers)
	}
	return false
}

// McpStatus lists the enabled entries that are missing or differ on disk.
func McpStatus(d *db.DB) (McpSyncStatus, error) {
	st := McpSyncStatus{Drift: []McpDrift{}}
	rows, err := listServers(d)
	if err != nil {
		return st, err
	}
	for _, r := range rows {
		for _, a := range r.enabledSet() {
			reason := "missing"
			if e, _ := a.find(r.name); e != nil {
				if sameConfig(r.config(), e.cfg) {
					continue
				}
				reason = "modified"
			}
			st.Drift = append(st.Drift, McpDrift{r.name, a.slug, reason})
		}
	}
	var at int64
	if getSetting(d, "mcp", "last_reconciled_at", &at) {
		st.LastReconciledAt = &at
	}
	st.OK = len(st.Drift) == 0
	return st, nil
}

func McpSetDescription(d *db.DB, name, description string) error {
	res, err := d.Main.Write.Exec("UPDATE mcp_server SET description = ?1, updated_at = ?2 WHERE name = ?3",
		strings.TrimFunc(description, unicode.IsSpace), nowMs(), name)
	if err != nil {
		return fmt.Errorf("set mcp description: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("mcp server not found: " + name)
	}
	return nil
}

const selfName = "aidog"

// McpSelfInstall registers this proxy's own /mcp in Claude Code and Codex.
func McpSelfInstall(d *db.DB) (*SelfInstallReport, error) {
	groups, err := platform.ListGroups(d)
	if err != nil {
		return nil, err
	}
	if len(groups) == 0 {
		return nil, errors.New("尚无分组：先创建一个分组（HTTP MCP 用分组 key 鉴权）")
	}
	group := groups[0]
	for _, g := range groups {
		if g.IsDefault {
			group = g
			break
		}
	}
	port, err := extconf.ProxyPort(d)
	if err != nil {
		return nil, err
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/mcp", port)
	p := McpPayload{Name: selfName, Transport: "http", URL: url, Headers: map[string]string{"Authorization": "Bearer " + group.GroupKey}}
	old, err := getServer(d, selfName)
	if err != nil {
		return nil, err
	}
	if old != nil {
		_, err = McpUpdate(d, selfName, p)
	} else {
		_, err = McpAdd(d, p)
	}
	if err != nil {
		return nil, err
	}
	installed := []string{"claude-code", "codex"}
	for _, a := range installed {
		if err := McpSetAgent(d, selfName, a, true); err != nil {
			return nil, err
		}
	}
	return &SelfInstallReport{selfName, url, installed}, nil
}
