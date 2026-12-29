package importexport

// SQL of the export and import (aidog_db and aidog_mcp): platform rows live in platform.db,
// setting, mcp_server, middleware_rule and model_entry in the main database.

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/maindb"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/mcpserver"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/middlewarerule"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/modelentry"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/pluginmiddlewarerule"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/setting"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb/group"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb/groupplatform"
	platformrow "github.com/lazygophers/aidog/internal/db/ent/platformdb/platform"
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
	rows, err := d.Main.Reader.McpServer.Query().Order(mcpserver.ByName()).All(db.Bg)
	if err != nil {
		return nil, fmt.Errorf("list mcp servers: %w", err)
	}
	var out []McpServerRow
	for _, x := range rows {
		r := McpServerRow{ID: x.ID, Name: x.Name, Transport: x.Transport, Command: x.Command, ArgsJSON: x.ArgsJSON, EnvJSON: x.EnvJSON, URL: x.URL,
			HeadersJSON: x.HeadersJSON, EnabledAgents: x.EnabledAgents, CreatedAt: x.CreatedAt, UpdatedAt: x.UpdatedAt, Description: x.Description}
		for _, f := range []*string{&r.EnvJSON, &r.HeadersJSON} {
			if *f, err = d.DecryptField(*f); err != nil {
				return nil, fmt.Errorf("list mcp servers: %w", err)
			}
		}
		out = append(out, r)
	}
	return out, nil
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
	err = d.Main.Writer.McpServer.Create().SetName(r.Name).SetTransport(r.Transport).SetCommand(r.Command).SetArgsJSON(r.ArgsJSON).SetEnvJSON(env).
		SetURL(r.URL).SetHeadersJSON(headers).SetEnabledAgents(r.EnabledAgents).SetCreatedAt(r.CreatedAt).SetUpdatedAt(r.UpdatedAt).
		SetDescription(r.Description).OnConflictColumns(mcpserver.FieldName).Update(func(u *maindb.McpServerUpsert) {
		u.UpdateTransport().UpdateCommand().UpdateArgsJSON().UpdateEnvJSON().UpdateURL().UpdateHeadersJSON().UpdateEnabledAgents().UpdateUpdatedAt()
	}).Exec(db.Bg)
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
	rows, err := d.Main.Reader.ModelEntry.Query().Where(modelentry.DeletedAt(0)).Order(modelentry.ByPlatformCode(), modelentry.ByModelID()).All(db.Bg)
	if err != nil {
		return nil, err
	}
	var out []ModelEntry
	for _, r := range rows {
		out = append(out, ModelEntry{PlatformCode: r.PlatformCode, ModelID: r.ModelID, DisplayName: r.DisplayName,
			CanonicalModel: strings.ToLower(r.CanonicalModel), Family: r.Family, Version: r.Version, Predecessor: strings.ToLower(r.Predecessor),
			Capabilities: stringList(r.Capabilities), BuiltinToolsExcluded: stringList(r.BuiltinToolsExcluded), MaxInputTokens: r.MaxInputTokens,
			MaxOutputTokens: r.MaxOutputTokens, ContextWindow: r.ContextWindow, Official: r.Official, PriceData: r.PriceData, UpdatedAt: r.UpdatedAt})
	}
	return out, nil
}

// upsertModel only overwrites rows that came with the app.
func upsertModel(d *db.DB, e ModelEntry) error {
	caps, _ := json.Marshal(e.Capabilities)
	excluded, _ := json.Marshal(e.BuiltinToolsExcluded)
	at := now()
	err := d.Main.Writer.ModelEntry.Create().SetPlatformCode(e.PlatformCode).SetModelID(e.ModelID).SetCanonicalModel(e.CanonicalModel).
		SetFamily(e.Family).SetVersion(e.Version).SetPredecessor(e.Predecessor).SetCapabilities(string(caps)).
		SetBuiltinToolsExcluded(string(excluded)).SetNillableMaxInputTokens(e.MaxInputTokens).SetNillableMaxOutputTokens(e.MaxOutputTokens).
		SetNillableContextWindow(e.ContextWindow).SetOfficial(e.Official).SetPriceData(e.PriceData).SetCreatedAt(at).SetUpdatedAt(at).
		SetDeletedAt(0).SetDisplayName(e.DisplayName).
		OnConflict(sql.ConflictColumns(modelentry.FieldPlatformCode, modelentry.FieldModelID),
			sql.UpdateWhere(sql.P(func(b *sql.Builder) { b.WriteString("`" + modelentry.FieldSource + "` = ").Arg("bundled") })),
			sql.ResolveWith(func(u *sql.UpdateSet) {
				for _, c := range []string{modelentry.FieldCanonicalModel, modelentry.FieldFamily, modelentry.FieldVersion, modelentry.FieldPredecessor,
					modelentry.FieldCapabilities, modelentry.FieldBuiltinToolsExcluded, modelentry.FieldMaxInputTokens, modelentry.FieldMaxOutputTokens,
					modelentry.FieldContextWindow, modelentry.FieldOfficial, modelentry.FieldPriceData, modelentry.FieldUpdatedAt,
					modelentry.FieldDisplayName, modelentry.FieldDeletedAt} {
					u.SetExcluded(c)
				}
			})).Exec(db.Bg)
	// A row the app did not ship stays, which ent reports as a row not inserted.
	_, err = db.Inserted(err)
	if err != nil {
		return fmt.Errorf("upsert model entries: %w", err)
	}
	return nil
}

func upsertSetting(d *db.DB, scope, key, value string) error {
	at := now()
	err := d.Main.Writer.Setting.Create().SetScope(scope).SetKey(key).SetValue(value).SetCreatedAt(at).SetUpdatedAt(at).SetDeletedAt(0).
		OnConflictColumns(setting.FieldScope, setting.FieldKey).
		Update(func(u *maindb.SettingUpsert) { u.UpdateValue().UpdateUpdatedAt().UpdateDeletedAt() }).Exec(db.Bg)
	if err != nil {
		return fmt.Errorf("upsert setting: %w", err)
	}
	return nil
}

// upsertRule writes a rule by name (not unique in the table); plugin rules are left alone.
func upsertRule(d *db.DB, name string, cols []any, failed bool) error {
	// cols: description, conditions, actions, applies_to, priority, enabled, is_builtin.
	description, conditions, actions, applies := cols[0].(string), cols[1].(string), cols[2].(string), cols[3].(string)
	priority, enabled, builtin := cols[4].(int64), cols[5].(bool), cols[6].(bool)
	w := d.Main.Writer
	rule, err := w.MiddlewareRule.Query().Where(middlewarerule.Name(name), func(s *sql.Selector) {
		p := sql.Table(pluginmiddlewarerule.Table)
		s.Where(sql.NotExists(sql.Select(p.C(pluginmiddlewarerule.FieldID)).From(p).
			Where(sql.ColumnsEQ(p.C(pluginmiddlewarerule.FieldMiddlewareRuleID), s.C(middlewarerule.FieldID)))))
	}).Select(middlewarerule.FieldID).First(db.Bg)
	at := now()
	if err == nil {
		err = w.MiddlewareRule.Update().Where(middlewarerule.ID(rule.ID)).SetDescription(description).SetConditions(conditions).
			SetActions(actions).SetAppliesTo(applies).SetPriority(priority).SetEnabled(enabled).SetIsBuiltin(builtin).SetFailed(failed).
			SetUpdatedAt(at).Exec(db.Bg)
	} else {
		err = w.MiddlewareRule.Create().SetName(name).SetDescription(description).SetConditions(conditions).SetActions(actions).
			SetAppliesTo(applies).SetPriority(priority).SetEnabled(enabled).SetIsBuiltin(builtin).SetFailed(failed).
			SetCreatedAt(at).SetUpdatedAt(at).Exec(db.Bg)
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
	tx, err := d.Platform.Writer.Tx(db.Bg)
	if err != nil {
		return fmt.Errorf("insert platform: %w", err)
	}
	defer tx.Rollback()
	at := now()
	err = tx.Platform.Create().SetName(platform.UniqueName(tx.Platform, name)).SetPlatformType(string(row["platform_type"])).SetBaseURL(row.str("base_url")).
		SetAPIKey(row.str("api_key")).SetExtra(extraWithBreaker(row)).SetModels(compact(models)).
		SetAvailableModels(row.strOr("available_models", "[]")).SetEndpoints(row.strOr("endpoints", "[]")).SetEnabled(row.boolean("enabled")).
		SetStatus(row.str("status")).SetAutoDisabledUntil(row.int("auto_disabled_until")).SetAutoDisableStrikes(row.int("auto_disable_strikes")).
		SetCreatedAt(at).SetUpdatedAt(at).SetDeletedAt(0).SetEstBalanceRemaining(row.float("est_balance_remaining")).
		SetEstCodingPlan(row.str("est_coding_plan")).SetLastRealQueryAt(row.int("last_real_query_at")).SetEstimateCount(row.int("estimate_count")).
		SetShowInTray(row.boolean("show_in_tray")).SetTrayDisplay(row.str("tray_display")).SetSortOrder(row.int("sort_order")).
		SetManualBudgets(row.str("manual_budgets")).SetQuotaSource(quota).Exec(db.Bg)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		return fmt.Errorf("insert platform: %w", err)
	}
	return nil
}

func ids(q *platformdb.PlatformClient) (map[int64]bool, error) {
	list, err := q.Query().Where(platformrow.DeletedAt(0)).IDs(db.Bg)
	if err != nil {
		return nil, err
	}
	out := map[int64]bool{}
	for _, id := range list {
		out[id] = true
	}
	return out, nil
}

// ensureGroup finds or creates the group by name and attaches the platforms not in before.
func ensureGroup(d *db.DB, name string, before map[int64]bool) error {
	tx, err := d.Platform.Writer.Tx(db.Bg)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var gid int64
	found, err := tx.Group.Query().Where(group.Name(name), group.DeletedAt(0)).Select(group.FieldID).First(db.Bg)
	if err == nil {
		gid = found.ID
	} else {
		var u [16]byte
		if _, err := rand.Read(u[:]); err != nil {
			return err
		}
		u[6], u[8] = u[6]&0x0f|0x40, u[8]&0x3f|0x80
		at := now()
		created, err := tx.Group.Create().SetName(name).SetGroupKey(fmt.Sprintf("gk_%x", u)).SetRoutingMode(`"load_balance"`).
			SetAutoFromPlatform("").SetSortOrder(0).SetCreatedAt(at).SetUpdatedAt(at).Save(db.Bg)
		if err != nil {
			return err
		}
		gid = created.ID
	}
	all, err := ids(tx.Platform)
	if err != nil {
		return err
	}
	for pid := range all {
		if before[pid] {
			continue
		}
		at := now()
		if err := tx.GroupPlatform.Create().SetGroupID(gid).SetPlatformID(pid).SetCreatedAt(at).SetUpdatedAt(at).
			OnConflictColumns(groupplatform.FieldGroupID, groupplatform.FieldPlatformID).
			Update(func(u *platformdb.GroupPlatformUpsert) { u.SetDeletedAt(0).UpdateUpdatedAt() }).Exec(db.Bg); err != nil {
			return err
		}
	}
	return tx.Commit()
}
