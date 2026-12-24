package importexport

// SQL of the export and import (aidog_db and aidog_mcp): platform rows live in platform.db,
// setting, mcp_server, middleware_rule and model_entry in the main database.

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/platform"
)

// McpServerRow is one mcp_server row in clear; the field order is the export order.
type McpServerRow struct {
	ID            int64  `json:"id" serde:"req"`
	Name          string `json:"name" serde:"req"`
	Transport     string `json:"transport" serde:"req"`
	Command       string `json:"command" serde:"req"`
	ArgsJSON      string `json:"args_json" serde:"req"`
	EnvJSON       string `json:"env_json" serde:"req"`
	URL           string `json:"url" serde:"req"`
	HeadersJSON   string `json:"headers_json" serde:"req"`
	EnabledAgents string `json:"enabled_agents" serde:"req"`
	CreatedAt     int64  `json:"created_at" serde:"req"`
	UpdatedAt     int64  `json:"updated_at" serde:"req"`
	Description   string `json:"description"`
}

// ModelEntry is one stored model_entry row (display_name as stored, possibly empty).
type ModelEntry struct {
	PlatformCode         string   `json:"platform_code" serde:"req"`
	ModelID              string   `json:"model_id" serde:"req"`
	DisplayName          string   `json:"display_name" serde:"req"`
	CanonicalModel       string   `json:"canonical_model" serde:"req"`
	Family               string   `json:"family" serde:"req"`
	Version              string   `json:"version" serde:"req"`
	Predecessor          string   `json:"predecessor" serde:"req"`
	Capabilities         []string `json:"capabilities" serde:"req"`
	BuiltinToolsExcluded []string `json:"builtin_tools_excluded" serde:"req"`
	MaxInputTokens       *int64   `json:"max_input_tokens"`
	MaxOutputTokens      *int64   `json:"max_output_tokens"`
	ContextWindow        *int64   `json:"context_window"`
	Official             bool     `json:"official" serde:"req"`
	PriceData            string   `json:"price_data" serde:"req"`
	UpdatedAt            int64    `json:"updated_at" serde:"req"`
}

func now() int64 { return time.Now().UnixMilli() }

func mcpRows(d *db.DB) ([]McpServerRow, error) {
	rows, err := d.Main.Read.Query(`SELECT id, name, transport, command, args_json, env_json, url, headers_json, enabled_agents,
		created_at, updated_at, description FROM mcp_server ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list mcp servers: %w", err)
	}
	defer rows.Close()
	var out []McpServerRow
	for rows.Next() {
		var r McpServerRow
		if err := rows.Scan(&r.ID, &r.Name, &r.Transport, &r.Command, &r.ArgsJSON, &r.EnvJSON, &r.URL, &r.HeadersJSON,
			&r.EnabledAgents, &r.CreatedAt, &r.UpdatedAt, &r.Description); err != nil {
			return nil, fmt.Errorf("list mcp servers: %w", err)
		}
		for _, f := range []*string{&r.EnvJSON, &r.HeadersJSON} {
			if *f, err = d.DecryptField(*f); err != nil {
				return nil, fmt.Errorf("list mcp servers: %w", err)
			}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func upsertMCP(d *db.DB, r McpServerRow) error {
	env, err := d.EncryptField(r.EnvJSON)
	if err != nil {
		return fmt.Errorf("upsert mcp server: encrypt env_json: %w", err)
	}
	headers, err := d.EncryptField(r.HeadersJSON)
	if err != nil {
		return fmt.Errorf("upsert mcp server: encrypt headers_json: %w", err)
	}
	_, err = d.Main.Write.Exec(`INSERT INTO mcp_server
		(name, transport, command, args_json, env_json, url, headers_json, enabled_agents, created_at, updated_at, description)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11)
		ON CONFLICT(name) DO UPDATE SET transport=excluded.transport, command=excluded.command, args_json=excluded.args_json,
		env_json=excluded.env_json, url=excluded.url, headers_json=excluded.headers_json,
		enabled_agents=excluded.enabled_agents, updated_at=excluded.updated_at`,
		r.Name, r.Transport, r.Command, r.ArgsJSON, env, r.URL, headers, r.EnabledAgents, r.CreatedAt, r.UpdatedAt, r.Description)
	if err != nil {
		return fmt.Errorf("upsert mcp server: %w", err)
	}
	return nil
}

func stringList(raw string) []string {
	out := []string{}
	if json.Unmarshal([]byte(raw), &out) != nil || out == nil {
		return []string{}
	}
	return out
}

func modelRows(d *db.DB) ([]ModelEntry, error) {
	rows, err := d.Main.Read.Query(`SELECT platform_code, model_id, canonical_model, family, version, predecessor, capabilities,
		builtin_tools_excluded, max_input_tokens, max_output_tokens, context_window, official, price_data, updated_at, display_name
		FROM model_entry WHERE deleted_at = 0 ORDER BY platform_code, model_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ModelEntry
	for rows.Next() {
		var e ModelEntry
		var caps, excluded string
		var official int64
		if err := rows.Scan(&e.PlatformCode, &e.ModelID, &e.CanonicalModel, &e.Family, &e.Version, &e.Predecessor, &caps, &excluded,
			&e.MaxInputTokens, &e.MaxOutputTokens, &e.ContextWindow, &official, &e.PriceData, &e.UpdatedAt, &e.DisplayName); err != nil {
			return nil, err
		}
		e.CanonicalModel, e.Predecessor = strings.ToLower(e.CanonicalModel), strings.ToLower(e.Predecessor)
		e.Capabilities, e.BuiltinToolsExcluded, e.Official = stringList(caps), stringList(excluded), official != 0
		out = append(out, e)
	}
	return out, rows.Err()
}

// upsertModel only overwrites rows that came with the app.
func upsertModel(d *db.DB, e ModelEntry) error {
	caps, _ := json.Marshal(e.Capabilities)
	excluded, _ := json.Marshal(e.BuiltinToolsExcluded)
	_, err := d.Main.Write.Exec(`INSERT INTO model_entry (platform_code, model_id, canonical_model, family, version, predecessor,
		capabilities, builtin_tools_excluded, max_input_tokens, max_output_tokens, context_window, official, price_data,
		created_at, updated_at, deleted_at, display_name)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?14, 0, ?15)
		ON CONFLICT(platform_code, model_id) DO UPDATE SET canonical_model = ?3, family = ?4, version = ?5, predecessor = ?6,
		capabilities = ?7, builtin_tools_excluded = ?8, max_input_tokens = ?9, max_output_tokens = ?10, context_window = ?11,
		official = ?12, price_data = ?13, updated_at = ?14, display_name = ?15, deleted_at = 0
		WHERE EXISTS(SELECT 1 FROM model_entry t WHERE t.platform_code = excluded.platform_code
		AND t.model_id = excluded.model_id AND t.source = 'bundled')`,
		e.PlatformCode, e.ModelID, e.CanonicalModel, e.Family, e.Version, e.Predecessor, string(caps), string(excluded),
		e.MaxInputTokens, e.MaxOutputTokens, e.ContextWindow, e.Official, e.PriceData, now(), e.DisplayName)
	if err != nil {
		return fmt.Errorf("upsert model entries: %w", err)
	}
	return nil
}

func upsertSetting(d *db.DB, scope, key, value string) error {
	_, err := d.Main.Write.Exec(`INSERT INTO setting (scope, key, value, created_at, updated_at) VALUES (?1, ?2, ?3, ?4, ?4)
		ON CONFLICT(scope, key) DO UPDATE SET value = ?3, updated_at = ?4, deleted_at = 0`, scope, key, value, now())
	if err != nil {
		return fmt.Errorf("upsert setting: %w", err)
	}
	return nil
}

// upsertRule writes a rule by name (not unique in the table); plugin rules are left alone.
func upsertRule(d *db.DB, name string, cols []any, failed bool) error {
	var id int64
	err := d.Main.Write.QueryRow(`SELECT id FROM middleware_rule WHERE name = ?1 AND NOT EXISTS
		(SELECT 1 FROM plugin_middleware_rule WHERE middleware_rule_id = middleware_rule.id)`, name).Scan(&id)
	// cols: description, conditions, actions, applies_to, priority, enabled, is_builtin.
	args := append(append([]any{}, cols...), failed, now())
	if err == nil {
		_, err = d.Main.Write.Exec(`UPDATE middleware_rule SET description = ?2, conditions = ?3, actions = ?4, applies_to = ?5,
			priority = ?6, enabled = ?7, is_builtin = ?8, failed = ?9, updated_at = ?10 WHERE id = ?1`, append([]any{id}, args...)...)
	} else {
		_, err = d.Main.Write.Exec(`INSERT INTO middleware_rule
			(name, description, conditions, actions, applies_to, priority, enabled, is_builtin, failed, created_at, updated_at)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?10)`, append([]any{name}, args...)...)
	}
	if err != nil {
		return fmt.Errorf("upsert middleware rule: %w", err)
	}
	return nil
}

// insertPlatform always adds a row: platforms have no identity across machines.
func insertPlatform(d *db.DB, name string, row object) error {
	models := platform.Models{}
	if s := row.str("models"); strings.TrimSpace(s) != "" {
		if platform.Decode(value([]byte(s)), &models) != nil {
			models = platform.Models{}
		}
	}
	quota := ""
	if row.str("quota_source") == "manual" {
		quota = "manual"
	}
	tx, err := d.Platform.Write.Begin()
	if err != nil {
		return fmt.Errorf("insert platform: %w", err)
	}
	defer tx.Rollback()
	_, err = tx.Exec(`INSERT INTO platform
		(name, platform_type, base_url, api_key, extra, models, available_models, endpoints,
		 enabled, status, auto_disabled_until, auto_disable_strikes, created_at, updated_at, deleted_at,
		 est_balance_remaining, est_coding_plan, last_real_query_at, estimate_count,
		 show_in_tray, tray_display, sort_order, manual_budgets, quota_source)
		VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11,?12,?13,?13,0,?14,?15,?16,?17,?18,?19,?20,?21,?22)`,
		platform.UniqueName(tx, name), string(row["platform_type"]), row.str("base_url"), row.str("api_key"), extraWithBreaker(row),
		compact(models), row.strOr("available_models", "[]"), row.strOr("endpoints", "[]"),
		row.boolean("enabled"), row.str("status"), row.int("auto_disabled_until"), row.int("auto_disable_strikes"), now(),
		row.float("est_balance_remaining"), row.str("est_coding_plan"), row.int("last_real_query_at"), row.int("estimate_count"),
		row.boolean("show_in_tray"), row.str("tray_display"), row.int("sort_order"), row.str("manual_budgets"), quota)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		return fmt.Errorf("insert platform: %w", err)
	}
	return nil
}

func ids(q interface {
	Query(string, ...any) (*sql.Rows, error)
}) (map[int64]bool, error) {
	rows, err := q.Query("SELECT id FROM platform WHERE deleted_at = 0")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// ensureGroup finds or creates the group by name and attaches the platforms not in before.
func ensureGroup(d *db.DB, name string, before map[int64]bool) error {
	tx, err := d.Platform.Write.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var gid int64
	if tx.QueryRow(`SELECT id FROM "group" WHERE name = ?1 AND deleted_at = 0`, name).Scan(&gid) != nil {
		var u [16]byte
		if _, err := rand.Read(u[:]); err != nil {
			return err
		}
		u[6], u[8] = u[6]&0x0f|0x40, u[8]&0x3f|0x80
		res, err := tx.Exec(`INSERT INTO "group" (name, group_key, routing_mode, auto_from_platform, sort_order, created_at, updated_at)
			VALUES (?1, ?2, '"load_balance"', '', 0, ?3, ?3)`, name, fmt.Sprintf("gk_%x", u), now())
		if err != nil {
			return err
		}
		if gid, err = res.LastInsertId(); err != nil {
			return err
		}
	}
	all, err := ids(tx)
	if err != nil {
		return err
	}
	for pid := range all {
		if before[pid] {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO group_platform (group_id, platform_id, created_at, updated_at) VALUES (?1, ?2, ?3, ?3)
			ON CONFLICT(group_id, platform_id) DO UPDATE SET deleted_at = 0, updated_at = ?3`, gid, pid, now()); err != nil {
			return err
		}
	}
	return tx.Commit()
}
