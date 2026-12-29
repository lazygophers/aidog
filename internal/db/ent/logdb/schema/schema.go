// Package schema defines the tables of log.db. It is their only definition: after a change run
// "go generate ./internal/db/ent"; the next start adds new tables, columns and indexes itself.
package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"

	"github.com/lazygophers/aidog/internal/db/ent/body"
)

func table(name string) []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: name}}
}

// ProxyLog is table proxy_log.
type ProxyLog struct{ ent.Schema }

func (ProxyLog) Annotations() []schema.Annotation { return table("proxy_log") }

func (ProxyLog) Fields() []ent.Field {
	return []ent.Field{
		field.String("id"),
		field.Text("group_key").Default(""),
		field.Text("model").Default(""),
		field.Text("actual_model").Default(""),
		field.Text("source_protocol").Default(""),
		field.Text("target_protocol").Default(""),
		field.Int64("platform_id").Default(0),
		field.Text("request_headers").GoType(body.Text("")).Default("{}"),
		field.Text("request_body").GoType(body.Text("")).Default(""),
		field.Text("upstream_request_headers").GoType(body.Text("")).Default(""),
		field.Text("upstream_request_body").GoType(body.Text("")).Default(""),
		field.Text("response_body").GoType(body.Text("")).Default(""),
		field.Text("request_url").Default(""),
		field.Text("upstream_request_url").Default(""),
		field.Text("upstream_response_headers").GoType(body.Text("")).Default(""),
		field.Int64("upstream_status_code").Default(0),
		field.Text("user_response_headers").GoType(body.Text("")).Default(""),
		field.Text("user_response_body").GoType(body.Text("")).Default(""),
		field.Int64("status_code").Default(0),
		field.Int64("duration_ms").Default(0),
		field.Int64("input_tokens").Default(0),
		field.Int64("output_tokens").Default(0),
		field.Int64("cache_tokens").Default(0),
		field.Int64("created_at").Default(0),
		field.Int64("updated_at").Default(0),
		field.Int64("deleted_at").Default(0),
		field.Float("est_cost").Default(0),
		field.Bool("is_stream").Default(false),
		field.Text("attempts").Default("[]"),
		field.Int64("retry_count").Default(0),
		field.Text("blocked_by").Default(""),
		field.Text("blocked_reason").Default(""),
		field.Bool("done").Default(false),
		field.Text("field_trace").Default(""),
		field.Int64("cache_write_tokens").Default(0),
		field.Int64("cache_write_1h_tokens").Default(0),
		field.Bool("body_omitted").Default(false),
		field.Text("routing").Default(""),
		field.Text("client").Default(""),
		field.Text("user_agent").Default(""),
		field.Text("session_key").Default(""),
		field.Int64("up_bytes").Default(0),
		field.Int64("down_bytes").Default(0),
		field.Text("request_class").Default(""),
		field.Text("agent_type").Default(""),
		field.Text("prompt_id").Default(""),
		field.Text("session_id").Default(""),
		field.Text("agent_id").Default(""),
		field.Text("parent_agent_id").Default(""),
		field.Text("compaction").Default(""),
		field.Text("context_compacted").Default(""),
		field.Text("prev_tool_durations").Default(""),
		field.Text("fee_state").Default(""),
	}
}

func (ProxyLog) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("session_id").StorageKey("idx_proxy_log_session_id").Annotations(entsql.IndexWhere("deleted_at = 0")),
		index.Fields("prompt_id").StorageKey("idx_proxy_log_prompt_id").Annotations(entsql.IndexWhere("deleted_at = 0")),
		index.Fields("session_key", "created_at").StorageKey("idx_proxy_log_session_created").Annotations(entsql.IndexWhere("deleted_at = 0")),
		index.Fields("blocked_reason", "created_at").StorageKey("idx_proxy_log_blocked_reason_created"),
		index.Fields("platform_id", "source_protocol", "created_at").StorageKey("idx_proxy_log_platform_protocol_created").Annotations(entsql.IndexWhere("deleted_at = 0")),
		index.Fields("source_protocol", "created_at").StorageKey("idx_proxy_log_source_protocol_created").Annotations(entsql.IndexWhere("deleted_at = 0")),
		index.Fields("group_key", "created_at").StorageKey("idx_proxy_log_group_created").Annotations(entsql.IndexWhere("deleted_at = 0")),
		index.Fields("platform_id", "created_at").StorageKey("idx_proxy_log_platform_created").Annotations(entsql.IndexWhere("deleted_at = 0")),
		index.Fields("status_code", "created_at").StorageKey("idx_proxy_log_status_created").Annotations(entsql.IndexWhere("deleted_at = 0")),
		index.Fields("group_key", "est_cost", "input_tokens", "output_tokens", "cache_tokens", "status_code").StorageKey("idx_proxy_log_group_key_stats").Annotations(entsql.IndexWhere("deleted_at = 0")),
		index.Fields("created_at", "est_cost", "input_tokens", "output_tokens", "cache_tokens", "status_code").StorageKey("idx_proxy_log_stats").Annotations(entsql.IndexWhere("deleted_at = 0")),
		index.Fields("actual_model").StorageKey("idx_proxy_log_actual_model").Annotations(entsql.IndexWhere("deleted_at = 0")),
		index.Fields("model").StorageKey("idx_proxy_log_model").Annotations(entsql.IndexWhere("deleted_at = 0")),
	}
}

// NotificationDelivery is table notification_delivery.
type NotificationDelivery struct{ ent.Schema }

func (NotificationDelivery) Annotations() []schema.Annotation { return table("notification_delivery") }

func (NotificationDelivery) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.Text("action_key"),
		field.Text("channel"),
		field.Text("status"),
		field.Text("error").Default(""),
		field.Int64("duration_ms").Default(0),
		field.Int64("created_at"),
	}
}

func (NotificationDelivery) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("action_key", "created_at").StorageKey("idx_notif_delivery_action").Annotations(entsql.DescColumns("created_at")),
	}
}

// Notification is table notification.
type Notification struct{ ent.Schema }

func (Notification) Annotations() []schema.Annotation { return table("notification") }

func (Notification) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.Text("notif_type"),
		field.Text("title").Default(""),
		field.Text("body").Default(""),
		field.Int64("created_at"),
		field.Text("source").Default("hook"),
		field.Text("severity").Default("info"),
		field.Text("vars_json").Default("{}"),
		field.Text("action_key").Default(""),
		field.Int64("read_at").Optional().Nillable(),
	}
}

func (Notification) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("created_at").StorageKey("idx_notification_created"),
	}
}

// ApiCallLog is table api_call_log.
type ApiCallLog struct{ ent.Schema }

func (ApiCallLog) Annotations() []schema.Annotation { return table("api_call_log") }

func (ApiCallLog) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.Int64("created_at").Default(0),
		field.Text("command").Default(""),
		field.Int64("status_code").Default(0),
		field.Bool("success").Default(false),
		field.Int64("duration_ms").Default(0),
		field.Text("user_agent").Default(""),
		field.Text("source").Default("third_party"),
	}
}

func (ApiCallLog) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("created_at").StorageKey("idx_api_call_log_created"),
	}
}

// ToolLog is table tool_log.
type ToolLog struct{ ent.Schema }

func (ToolLog) Annotations() []schema.Annotation { return table("tool_log") }

func (ToolLog) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.Int64("created_at").Default(0),
		field.Text("tool").Default(""),
		field.Text("trigger").Default(""),
		field.Text("group_name").Default(""),
		field.Text("platform").Default(""),
		field.Text("query").Default(""),
		field.Int64("result_count").Default(0),
		field.Text("engines").Default("[]"),
		field.Int64("duration_ms").Default(0),
		field.Bool("success").Default(false),
		field.Text("error").Default(""),
		field.Text("result").Default(""),
	}
}

func (ToolLog) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("created_at").StorageKey("idx_tool_log_created"),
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

// RequestLog is table request_log.
type RequestLog struct{ ent.Schema }

func (RequestLog) Annotations() []schema.Annotation { return table("request_log") }

func (RequestLog) Fields() []ent.Field {
	return []ent.Field{
		field.String("id"),
		field.Text("kind").Default(""),
		field.Text("group_key").Default(""),
		field.Int64("platform_id").Default(0),
		field.Text("target_protocol").Default(""),
		field.Int64("status_code").Default(0),
		field.Int64("upstream_status_code").Default(0),
		field.Int64("duration_ms").Default(0),
		field.Text("user_agent").Default(""),
		field.Text("request_url").Default(""),
		field.Text("request_headers").GoType(body.Text("")).Default(""),
		field.Text("request_body").GoType(body.Text("")).Default(""),
		field.Text("user_response_headers").GoType(body.Text("")).Default(""),
		field.Text("user_response_body").GoType(body.Text("")).Default(""),
		field.Text("upstream_request_url").Default(""),
		field.Text("upstream_request_headers").GoType(body.Text("")).Default(""),
		field.Text("upstream_request_body").GoType(body.Text("")).Default(""),
		field.Text("upstream_response_headers").GoType(body.Text("")).Default(""),
		field.Text("response_body").GoType(body.Text("")).Default(""),
		field.Int64("created_at").Default(0),
	}
}

func (RequestLog) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("platform_id", "kind", "created_at").StorageKey("idx_request_log_platform_kind"),
		index.Fields("created_at").StorageKey("idx_request_log_created"),
	}
}
