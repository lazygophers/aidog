package aitools

// Table mcp_server (main database; env and headers encrypted).

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/maindb"
	ms "github.com/lazygophers/aidog/internal/db/ent/maindb/mcpserver"
	"github.com/lazygophers/aidog/internal/extconf"
)

type mcpRow struct {
	id                                 int64
	name, transport, command, argsJSON string
	envJSON, url, headersJSON, enabled string
	created, updated                   int64
	description                        string
}

func queryServers(d *db.DB, q *maindb.McpServerQuery) ([]mcpRow, error) {
	rows, err := q.All(db.Bg)
	if err != nil {
		return nil, err
	}
	var out []mcpRow
	for _, x := range rows {
		r := mcpRow{x.ID, x.Name, x.Transport, x.Command, x.ArgsJSON, x.EnvJSON, x.URL, x.HeadersJSON, x.EnabledAgents, x.CreatedAt,
			x.UpdatedAt, x.Description}
		for _, f := range []*string{&r.envJSON, &r.headersJSON} {
			if *f, err = d.DecryptField(*f); err != nil {
				return nil, err
			}
		}
		out = append(out, r)
	}
	return out, nil
}

func listServers(d *db.DB) ([]mcpRow, error) {
	rows, err := queryServers(d, d.Main.Reader.McpServer.Query().Order(ms.ByName()))
	if err != nil {
		return nil, fmt.Errorf("list mcp servers: %w", err)
	}
	return rows, nil
}

// getServer is nil when there is no server of that name.
func getServer(d *db.DB, name string) (*mcpRow, error) {
	rows, err := queryServers(d, d.Main.Reader.McpServer.Query().Where(ms.Name(name)))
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
	err = d.Main.Writer.McpServer.Create().SetName(r.name).SetTransport(r.transport).SetCommand(r.command).SetArgsJSON(r.argsJSON).
		SetEnvJSON(env).SetURL(r.url).SetHeadersJSON(headers).SetEnabledAgents(r.enabled).SetCreatedAt(r.created).SetUpdatedAt(r.updated).
		SetDescription(r.description).OnConflictColumns(ms.FieldName).Update(func(u *maindb.McpServerUpsert) {
		u.UpdateTransport().UpdateCommand().UpdateArgsJSON().UpdateEnvJSON().UpdateURL().UpdateHeadersJSON().UpdateEnabledAgents().
			UpdateUpdatedAt()
	}).Exec(db.Bg)
	if err != nil {
		return fmt.Errorf("upsert mcp server: %w", err)
	}
	return nil
}

func deleteRow(d *db.DB, name string) error {
	if _, err := d.Main.Writer.McpServer.Delete().Where(ms.Name(name)).Exec(db.Bg); err != nil {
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
