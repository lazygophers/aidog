// Package ent holds one generated client per database file, so a query for a table of another
// file does not compile. The tables are defined in <file>/schema/schema.go.
//
// Indexes are created in the order listed there, and SQLite takes the one created last when two look
// equally good: a new index goes last, and reordering them changes query plans.
package ent

//go:generate go tool ent generate --feature sql/upsert,sql/modifier,sql/execquery ./maindb/schema
//go:generate go tool ent generate --feature sql/upsert,sql/modifier,sql/execquery ./platformdb/schema
//go:generate go tool ent generate --feature sql/upsert,sql/modifier,sql/execquery ./logdb/schema
//go:generate go tool ent generate --feature sql/upsert,sql/modifier,sql/execquery ./usagedb/schema
//go:generate go tool ent generate --feature sql/upsert,sql/modifier,sql/execquery ./redactiondb/schema
