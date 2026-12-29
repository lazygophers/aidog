// Package schema defines the tables of aidog.db. It is their only definition: after a change run
// "go generate ./internal/db/ent"; the next start adds new tables, columns and indexes itself.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

func table(name string) []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: name}}
}

// MigrationDone is table migration_done.
type MigrationDone struct{ ent.Schema }

func (MigrationDone) Annotations() []schema.Annotation { return table("migration_done") }

func (MigrationDone) Fields() []ent.Field {
	return []ent.Field{
		field.String("id"),
	}
}

// Setting is table setting.
type Setting struct{ ent.Schema }

func (Setting) Annotations() []schema.Annotation { return table("setting") }

func (Setting) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.Text("scope").Default(""),
		field.Text("key").Default(""),
		field.Text("value").Default("{}"),
		field.Int64("created_at").Default(0),
		field.Int64("updated_at").Default(0),
		field.Int64("deleted_at").Default(0),
	}
}

func (Setting) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("scope", "key").Unique(),
	}
}

// MiddlewareRule is table middleware_rule.
type MiddlewareRule struct{ ent.Schema }

func (MiddlewareRule) Annotations() []schema.Annotation { return table("middleware_rule") }

func (MiddlewareRule) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.Text("name"),
		field.Text("description").Default(""),
		field.Text("conditions").Default(""),
		field.Text("actions").Default("[]"),
		field.Text("applies_to").Default("{}"),
		field.Int64("priority").Default(0),
		field.Bool("enabled").Default(true),
		field.Bool("is_builtin").Default(false),
		field.Bool("failed").Default(false),
		field.Bool("user_modified").Default(false),
		field.Int64("created_at"),
		field.Int64("updated_at"),
	}
}

func (MiddlewareRule) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("enabled", "priority").StorageKey("idx_mw_rule_lookup"),
	}
}

// McpServer is table mcp_server.
type McpServer struct{ ent.Schema }

func (McpServer) Annotations() []schema.Annotation { return table("mcp_server") }

func (McpServer) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.Text("name").Unique(),
		field.Text("transport").Default("stdio"),
		field.Text("command").Default(""),
		field.Text("args_json").Default("[]"),
		field.Text("env_json").Default("{}"),
		field.Text("url").Default(""),
		field.Text("headers_json").Default("{}"),
		field.Text("enabled_agents").Default(""),
		field.Int64("created_at"),
		field.Int64("updated_at"),
		field.Text("description").Default(""),
	}
}

// StatsAggHourly is table stats_agg_hourly.
type StatsAggHourly struct{ ent.Schema }

func (StatsAggHourly) Annotations() []schema.Annotation { return table("stats_agg_hourly") }

func (StatsAggHourly) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.Text("time_hour"),
		field.Text("model").Default(""),
		field.Text("group_key").Default(""),
		field.Int64("platform_id").Default(0),
		field.Text("client").Default(""),
		field.Text("req_model").Default(""),
		field.Text("request_class").Default(""),
		field.Int64("request_count").Default(0),
		field.Int64("success_count").Default(0),
		field.Int64("error_count").Default(0),
		field.Int64("sum_input_tokens").Default(0),
		field.Int64("sum_output_tokens").Default(0),
		field.Int64("sum_cache_tokens").Default(0),
		field.Float("sum_est_cost").Default(0),
		field.Int64("sum_duration_ms").Default(0),
		field.Int64("created_at").Default(0),
		field.Int64("updated_at").Default(0),
		field.Int64("deleted_at").Default(0),
	}
}

func (StatsAggHourly) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("time_hour", "model", "group_key", "platform_id", "client", "req_model", "request_class").Unique(),
		index.Fields("time_hour").StorageKey("idx_stats_agg_time"),
		index.Fields("platform_id").StorageKey("idx_stats_agg_platform"),
	}
}

// ModelEntry is table model_entry.
type ModelEntry struct{ ent.Schema }

func (ModelEntry) Annotations() []schema.Annotation { return table("model_entry") }

func (ModelEntry) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.String("platform_code"),
		field.String("model_id"),
		field.Text("canonical_model").Default(""),
		field.Text("family").Default(""),
		field.Text("version").Default(""),
		field.Text("predecessor").Default(""),
		field.Text("capabilities").Default("[]"),
		field.Text("builtin_tools_excluded").Default("[]"),
		field.Int64("max_input_tokens").Optional().Nillable(),
		field.Int64("max_output_tokens").Optional().Nillable(),
		field.Int64("context_window").Optional().Nillable(),
		field.Bool("official").Default(false),
		field.Text("price_data").Default("{}"),
		field.Int64("created_at").Default(0),
		field.Int64("updated_at").Default(0),
		field.Int64("deleted_at").Default(0),
		field.Text("display_name").Default(""),
		field.Text("source").Default("bundled"),
	}
}

func (ModelEntry) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("canonical_model").StorageKey("idx_model_entry_canonical"),
		index.Fields("platform_code", "model_id").Unique(),
	}
}

// PlatformPreset is table platform_preset.
type PlatformPreset struct{ ent.Schema }

func (PlatformPreset) Annotations() []schema.Annotation { return table("platform_preset") }

func (PlatformPreset) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("code"),
		field.Text("preset_data").Default("{}"),
		field.Int64("created_at").Default(0),
		field.Int64("updated_at").Default(0),
		field.Int64("deleted_at").Default(0),
		field.Text("source").Default("bundled"),
	}
}

// QuotaSnapshot is table quota_snapshot.
type QuotaSnapshot struct{ ent.Schema }

func (QuotaSnapshot) Annotations() []schema.Annotation { return table("quota_snapshot") }

func (QuotaSnapshot) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.Int64("platform_id"),
		field.Float("est_balance_remaining").Default(0),
		field.Int64("created_at").Default(0),
	}
}

func (QuotaSnapshot) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("platform_id", "created_at").StorageKey("idx_quota_snapshot_platform"),
	}
}

// QuotaTierSnapshot is table quota_tier_snapshot.
type QuotaTierSnapshot struct{ ent.Schema }

func (QuotaTierSnapshot) Annotations() []schema.Annotation { return table("quota_tier_snapshot") }

func (QuotaTierSnapshot) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.Int64("platform_id"),
		field.Text("tier_name").Default(""),
		field.Text("unit").Default(""),
		field.Float("utilization").Default(0),
		field.Float("limit_value").Optional().Nillable(),
		field.Float("remaining").Optional().Nillable(),
		field.Text("resets_at").Default(""),
		field.Int64("queried_at").Default(0),
	}
}

func (QuotaTierSnapshot) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("platform_id", "tier_name", "unit", "queried_at").Unique(),
		index.Fields("platform_id", "tier_name", "queried_at").StorageKey("idx_quota_tier_snapshot_platform"),
	}
}

// PluginPackage is table plugin_package.
type PluginPackage struct{ ent.Schema }

func (PluginPackage) Annotations() []schema.Annotation { return table("plugin_package") }

func (PluginPackage) Fields() []ent.Field {
	return []ent.Field{
		field.String("id"),
		field.Text("version").Default(""),
		field.Bool("official").Default(false),
		field.Text("manifest_json").Default("{}"),
		field.Int64("installed_at").Default(0),
		field.Int64("updated_at").Default(0),
		field.Text("trusted_author_fp").Default(""),
		field.Bool("enabled").Default(true),
		field.Text("install_source").Default("unknown"),
		field.Text("install_generation").Default(""),
		field.Text("market_id").Default(""),
		field.Bool("auto_update").Default(false),
	}
}

// PluginEntry is table plugin_entry.
type PluginEntry struct{ ent.Schema }

func (PluginEntry) Annotations() []schema.Annotation { return table("plugin_entry") }

func (PluginEntry) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.String("package_id"),
		field.String("entry_id"),
		field.Text("kind").Default(""),
		field.Text("status").Default("registered"),
		field.Text("code").Default(""),
		field.Text("type").Default(""),
		field.Text("config_json").Default("{}"),
	}
}

func (PluginEntry) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("package_id", "entry_id").Unique(),
	}
}

// PluginMiddlewareRule is table plugin_middleware_rule.
type PluginMiddlewareRule struct{ ent.Schema }

func (PluginMiddlewareRule) Annotations() []schema.Annotation { return table("plugin_middleware_rule") }

func (PluginMiddlewareRule) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.String("package_id"),
		field.String("entry_id"),
		field.String("rule_key"),
		field.Int64("middleware_rule_id").Unique(),
	}
}

func (PluginMiddlewareRule) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("package_id", "entry_id", "rule_key").Unique(),
	}
}

// PluginMarket is table plugin_market.
type PluginMarket struct{ ent.Schema }

func (PluginMarket) Annotations() []schema.Annotation { return table("plugin_market") }

func (PluginMarket) Fields() []ent.Field {
	return []ent.Field{
		field.String("id"),
		field.Text("index_url").Unique(),
		field.Text("pubkey_b64").Optional().Nillable(),
		field.Int64("created_at").Default(0),
	}
}

// PluginTrustedAuthor is table plugin_trusted_author.
type PluginTrustedAuthor struct{ ent.Schema }

func (PluginTrustedAuthor) Annotations() []schema.Annotation { return table("plugin_trusted_author") }

func (PluginTrustedAuthor) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("fingerprint"),
		field.Text("alias").Default(""),
		field.Text("pubkey_b64"),
		field.Int64("added_at").Default(0),
	}
}

// PluginIndexCache is table plugin_index_cache.
type PluginIndexCache struct{ ent.Schema }

func (PluginIndexCache) Annotations() []schema.Annotation { return table("plugin_index_cache") }

func (PluginIndexCache) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("url"),
		field.Bytes("body"),
		field.Text("etag").Default(""),
		field.Text("last_modified").Default(""),
		field.Int64("fetched_at").Default(0),
	}
}

// SessionNameCache is table session_name_cache.
type SessionNameCache struct{ ent.Schema }

func (SessionNameCache) Annotations() []schema.Annotation { return table("session_name_cache") }

func (SessionNameCache) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.String("client"),
		field.String("session_id"),
		field.Text("value").Default("{}"),
		field.Int64("updated_at").Default(0),
	}
}

func (SessionNameCache) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("client", "session_id").Unique(),
	}
}
