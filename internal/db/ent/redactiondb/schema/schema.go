// Package schema defines the tables of redaction.db. It is their only definition: after a change run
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

// RedactionMapping is table redaction_mapping.
type RedactionMapping struct{ ent.Schema }

func (RedactionMapping) Annotations() []schema.Annotation { return table("redaction_mapping") }

func (RedactionMapping) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.Bytes("digest").Unique(),
		field.Text("original"),
		field.Text("placeholder").Unique(),
		field.Int64("last_used_at"),
		field.Int64("expires_at"),
	}
}

func (RedactionMapping) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("expires_at").StorageKey("redaction_expiry"),
	}
}

// RedactionFixed is table redaction_fixed.
type RedactionFixed struct{ ent.Schema }

func (RedactionFixed) Annotations() []schema.Annotation { return table("redaction_fixed") }

func (RedactionFixed) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.Text("request_id"),
		field.Int64("rule_id"),
		field.Text("rule_name"),
		field.Int64("created_at"),
		field.Int64("expires_at"),
	}
}

func (RedactionFixed) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("expires_at").StorageKey("redaction_fixed_expiry"),
		index.Fields("request_id", "rule_id").Unique(),
	}
}

// MiddlewareHitStat is table middleware_hit_stat.
type MiddlewareHitStat struct{ ent.Schema }

func (MiddlewareHitStat) Annotations() []schema.Annotation { return table("middleware_hit_stat") }

func (MiddlewareHitStat) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.Int64("rule_id"),
		field.String("month"),
		field.Text("rule_name"),
		field.Int64("hits").Default(0),
	}
}

func (MiddlewareHitStat) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("rule_id", "month").Unique(),
	}
}
