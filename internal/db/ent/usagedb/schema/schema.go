// Package schema defines the tables of client_usage.db. It is their only definition: after a change run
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

// ClientCall is table client_call.
type ClientCall struct{ ent.Schema }

func (ClientCall) Annotations() []schema.Annotation { return table("client_call") }

func (ClientCall) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.Text("client_code").Default(""),
		field.Text("session_id").Default(""),
		field.Bool("is_sidechain").Default(false),
		field.Int64("call_time_ms").Default(0),
		field.Text("model").Default(""),
		field.Int64("input_tokens").Default(0),
		field.Int64("output_tokens").Default(0),
		field.Int64("cache_read_tokens").Default(0),
		field.Int64("cache_write_tokens").Default(0),
		field.Int64("reasoning_tokens").Default(0),
		field.Float("cost").Optional().Nillable(),
		field.Text("source_file_id").Default(""),
		field.Int64("file_pos").Default(0),
	}
}

func (ClientCall) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("client_code", "session_id", "call_time_ms", "cost", "input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens", "reasoning_tokens", "is_sidechain").StorageKey("idx_client_call_usage"),
		index.Fields("source_file_id", "file_pos").Unique(),
	}
}

// ClientFileProgress is table client_file_progress.
type ClientFileProgress struct{ ent.Schema }

func (ClientFileProgress) Annotations() []schema.Annotation { return table("client_file_progress") }

func (ClientFileProgress) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.Text("client_code"),
		field.Text("path"),
		field.Int64("file_size").Default(0),
		field.Int64("mtime_ms").Default(0),
		field.Int64("read_offset").Default(0),
		field.Int64("parse_errors").Default(0),
		field.Text("last_msg_id").Default(""),
		field.Text("session_id").Default(""),
	}
}

func (ClientFileProgress) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("client_code", "session_id", "mtime_ms").StorageKey("idx_client_file_session"),
		index.Fields("client_code", "path").Unique(),
	}
}

// ClientSession is table client_session.
type ClientSession struct{ ent.Schema }

func (ClientSession) Annotations() []schema.Annotation { return table("client_session") }

func (ClientSession) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.Text("client_code"),
		field.Text("session_id"),
		field.Text("title").Default(""),
		field.Text("workdir").Default(""),
		field.Int64("first_call_ms").Default(0),
		field.Int64("last_call_ms").Default(0),
	}
}

func (ClientSession) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("client_code", "session_id").Unique(),
	}
}

// ClientSessionHidden is table client_session_hidden.
type ClientSessionHidden struct{ ent.Schema }

func (ClientSessionHidden) Annotations() []schema.Annotation { return table("client_session_hidden") }

func (ClientSessionHidden) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.String("client_code"),
		field.String("session_id"),
		field.Int64("hidden_at").Default(0),
	}
}

func (ClientSessionHidden) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("client_code", "session_id").Unique(),
	}
}

// ClientImportState is table client_import_state.
type ClientImportState struct{ ent.Schema }

func (ClientImportState) Annotations() []schema.Annotation { return table("client_import_state") }

func (ClientImportState) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("client_code"),
		field.Int64("finished_at_ms").Default(0),
		field.Int64("calls_imported").Default(0),
	}
}
