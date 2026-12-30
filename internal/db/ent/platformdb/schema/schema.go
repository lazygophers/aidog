// Package schema defines the tables of platform.db. It is their only definition: after a change run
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

// Platform is table platform.
type Platform struct{ ent.Schema }

func (Platform) Annotations() []schema.Annotation { return table("platform") }

func (Platform) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.Text("name").Default(""),
		field.Text("platform_type").Default(""),
		field.Text("base_url").Default(""),
		field.Text("api_key").Default(""),
		field.Text("extra").Default(""),
		field.Text("models").Default("{}"),
		field.Text("available_models").Default("[]"),
		field.Text("endpoints").Default("[]"),
		field.Bool("enabled").Default(true),
		field.Float("est_balance_remaining").Default(0),
		field.Text("est_coding_plan").Default(""),
		field.Text("rate_limit").Default(""),
		field.Int64("last_real_query_at").Default(0),
		field.Int64("estimate_count").Default(0),
		field.Bool("show_in_tray").Default(false),
		field.Text("tray_display").Default("balance"),
		field.Int64("created_at").Default(0),
		field.Int64("updated_at").Default(0),
		field.Int64("deleted_at").Default(0),
		field.Int64("sort_order").Default(0),
		field.Text("manual_budgets").Default("[]"),
		field.Text("status").Default("enabled"),
		field.Int64("auto_disabled_until").Default(0),
		field.Int64("auto_disable_strikes").Default(0),
		field.Int64("expires_at").Default(0),
		field.Text("last_error").Default(""),
		field.Int64("last_error_at").Default(0),
		field.Text("quota_script").Default(""),
		field.Text("quota_source").Default(""),
	}
}

// Group is table group.
type Group struct{ ent.Schema }

func (Group) Annotations() []schema.Annotation { return table("group") }

func (Group) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.Text("name").Unique(),
		field.Text("group_key").Unique(),
		field.Text("routing_mode").Default(""),
		field.Text("auto_from_platform").Default(""),
		field.Text("source_protocol").Default("anthropic"),
		field.Text("model_mappings").Default("[]"),
		field.Int64("request_timeout_secs").Default(0),
		field.Int64("connect_timeout_secs").Default(0),
		field.Int64("created_at").Default(0),
		field.Int64("updated_at").Default(0),
		field.Int64("deleted_at").Default(0),
		field.Int64("sort_order").Default(0),
		field.Int64("max_retries").Default(10),
		field.Bool("is_default").Default(false),
		field.Text("env_vars").Default("[]"),
		field.Text("extra").Default(""),
		field.Text("purpose").Default(""),
	}
}

// GroupPlatform is table group_platform.
type GroupPlatform struct{ ent.Schema }

func (GroupPlatform) Annotations() []schema.Annotation { return table("group_platform") }

func (GroupPlatform) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.Int64("group_id").Default(0),
		field.Int64("platform_id").Default(0),
		field.Int64("priority").Default(0),
		field.Int64("weight").Default(1),
		field.Int64("level_priority").Default(5),
		field.Int64("created_at").Default(0),
		field.Int64("updated_at").Default(0),
		field.Int64("deleted_at").Default(0),
	}
}

func (GroupPlatform) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("group_id", "platform_id").Unique(),
	}
}

// MigrationDone is table migration_done.
type MigrationDone struct{ ent.Schema }

func (MigrationDone) Annotations() []schema.Annotation { return table("migration_done") }

func (MigrationDone) Fields() []ent.Field {
	return []ent.Field{
		field.String("id"),
	}
}

// PlatformHealthState is table platform_health_state.
type PlatformHealthState struct{ ent.Schema }

func (PlatformHealthState) Annotations() []schema.Annotation { return table("platform_health_state") }

func (PlatformHealthState) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").StorageKey("platform_id").Annotations(entsql.Annotation{Incremental: new(bool)}),
		field.Text("breaker_state").Default("closed"),
		field.Int64("breaker_until_ms").Default(0),
		field.Int64("quota_cooldown_until_ms").Default(0),
		field.Int64("auth_cooldown_until_ms").Default(0),
		field.Int64("balance_cooldown_until_ms").Default(0),
		field.Int64("last_connect_fail_ms").Default(0),
		field.Int64("updated_at").Default(0),
		field.Int64("breaker_fails").Default(0),
		field.Int64("breaker_last_fail_ms").Default(0),
		field.Int64("quota_verdict_until_ms").Default(0),
	}
}

// QuotaWindowUsage is table quota_window_usage.
type QuotaWindowUsage struct{ ent.Schema }

func (QuotaWindowUsage) Annotations() []schema.Annotation { return table("quota_window_usage") }

func (QuotaWindowUsage) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.Int64("platform_id"),
		field.String("window_key"),
		field.Int64("window_start_at").Default(0),
		field.Float("consumed").Default(0),
	}
}

func (QuotaWindowUsage) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("platform_id", "window_key").Unique(),
	}
}
