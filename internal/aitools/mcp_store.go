package aitools

// Table mcp_server (main database; env and headers encrypted).

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/extconf"
)

type mcpRow struct {
	id                                  int64
	name, transport, command, argsJSON  string
	envJSON, url, headersJSON, enabled  string
	created, updated                    int64
	description                         string
}

const mcpColumns = "id, name, transport, command, args_json, env_json, url, headers_json, enabled_agents, created_at, updated_at, description"

func queryServers(d *db.DB, where string, args ...any) ([]mcpRow, error) {
	rows, err := d.Main.Read.Query("SELECT "+mcpColumns+" FROM mcp_server "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []mcpRow
	for rows.Next() {
		var r mcpRow
		if err := rows.Scan(&r.id, &r.name, &r.transport, &r.command, &r.argsJSON, &r.envJSON, &r.url, &r.headersJSON,
			&r.enabled, &r.created, &r.updated, &r.description); err != nil {
			return nil, err
		}
		for _, f := range []*string{&r.envJSON, &r.headersJSON} {
			if *f, err = d.DecryptField(*f); err != nil {
				return nil, err
			}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func listServers(d *db.DB) ([]mcpRow, error) {
	rows, err := queryServers(d, "ORDER BY name")
	if err != nil {
		return nil, fmt.Errorf("list mcp servers: %w", err)
	}
	return rows, nil
}

// getServer is nil when there is no server of that name.
func getServer(d *db.DB, name string) (*mcpRow, error) {
	rows, err := queryServers(d, "WHERE name = ?1", name)
	if err != nil {
		return nil, fmt.Errorf("get mcp server: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return &rows[0], nil
}

func mustServer(d *db.DB, name string) (*mcpRow, error) {
	r, err := getServer(d, name)
	if err == nil && r == nil {
		err = errors.New("mcp server not found: " + name)
	}
	return r, err
}

func upsertServer(d *db.DB, r mcpRow) error {
	env, err := d.EncryptField(r.envJSON)
	if err != nil {
		return fmt.Errorf("upsert mcp server: encrypt env_json: %w", err)
	}
	headers, err := d.EncryptField(r.headersJSON)
	if err != nil {
		return fmt.Errorf("upsert mcp server: encrypt headers_json: %w", err)
	}
	_, err = d.Main.Write.Exec(`INSERT INTO mcp_server
		(name, transport, command, args_json, env_json, url, headers_json, enabled_agents, created_at, updated_at, description)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11)
		ON CONFLICT(name) DO UPDATE SET transport=excluded.transport, command=excluded.command, args_json=excluded.args_json,
		env_json=excluded.env_json, url=excluded.url, headers_json=excluded.headers_json,
		enabled_agents=excluded.enabled_agents, updated_at=excluded.updated_at`,
		r.name, r.transport, r.command, r.argsJSON, env, r.url, headers, r.enabled, r.created, r.updated, r.description)
	if err != nil {
		return fmt.Errorf("upsert mcp server: %w", err)
	}
	return nil
}

func deleteRow(d *db.DB, name string) error {
	if _, err := d.Main.Write.Exec("DELETE FROM mcp_server WHERE name = ?1", name); err != nil {
		return fmt.Errorf("delete mcp server: %w", err)
	}
	return nil
}

func (r mcpRow) enabledSet() []agent {
	var out []agent
	for _, s := range strings.Split(r.enabled, ",") {
		if a, ok := agentBySlug(s); ok {
			out = append(out, a)
		}
	}
	return out
}

func slugs(list []agent) []string {
	out := []string{}
	for _, a := range list {
		out = append(out, a.slug)
	}
	return out
}

func stringList(raw string) []string {
	v, err := extconf.Parse([]byte(raw))
	list, ok := v.([]any)
	if err != nil || !ok || slices.ContainsFunc(list, func(x any) bool { _, ok := x.(string); return !ok }) {
		return []string{}
	}
	return stringsOf(v)
}

func stringDict(raw string) map[string]string {
	v, err := extconf.Parse([]byte(raw))
	o := object(v)
	if err != nil || o == nil {
		return map[string]string{}
	}
	m := stringMap(o)
	if len(m) != o.Len() {
		return map[string]string{}
	}
	return m
}

func (r mcpRow) config() extconf.MCPServer {
	return extconf.MCPServer{Transport: parseTransport(r.transport), Command: r.command, Args: stringList(r.argsJSON),
		Env: stringDict(r.envJSON), URL: r.url, Headers: stringDict(r.headersJSON)}
}
