// Package logquery serves the proxy_log / request_log / tool_log queries, the statistics built on
// them and the retention cleanup. Port of Rust aidog_logs, aidog_stats and the matching commands
// of aidog_core.
package logquery

import (
	"database/sql"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

// nowMs is the clock of every command.
var nowMs = func() int64 { return time.Now().UnixMilli() }

const dayMs = 86_400_000

// query collects WHERE conditions with their arguments.
type query struct {
	parts []string
	args  []any
}

func (q *query) add(part string, args ...any) {
	q.parts = append(q.parts, part)
	q.args = append(q.args, args...)
}

// in adds "col [NOT] IN (?,...)".
func (q *query) in(col, op string, values []string) {
	q.add(col+" "+op+" ("+marks(len(values))+")", anys(values)...)
}

func (q *query) and() string { return strings.Join(q.parts, " AND ") }

func marks(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

func anys[T any](v []T) []any {
	out := make([]any, len(v))
	for i := range v {
		out[i] = v[i]
	}
	return out
}

// collect runs a query and scans each row with f; the result is never nil.
func collect[T any](d *sql.DB, f func(*sql.Rows) (T, error), q string, args ...any) ([]T, error) {
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := f(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func oneString(rows *sql.Rows) (s string, err error) { return s, rows.Scan(&s) }

// plain removes the JSON quotes some name columns carry.
func plain(raw string) string {
	var s string
	if json.Unmarshal([]byte(raw), &s) == nil {
		return s
	}
	return raw
}

// setting decodes a stored setting over def, which is kept when absent; an invalid value gives bad.
func setting[T any](d *db.DB, scope, key string, absent, def T) T {
	raw, ok := router.RawSetting(d, scope, key)
	if !ok {
		return absent
	}
	v := def
	if err := json.Unmarshal([]byte(raw), &v); err != nil || strings.TrimSpace(raw) == "null" {
		return absent
	}
	return v
}

// saveSetting stores v with sorted keys and drops the settings cache.
func saveSetting(d *db.DB, scope, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var generic any
	if err := json.Unmarshal(b, &generic); err != nil {
		return err
	}
	if b, err = json.Marshal(generic); err != nil {
		return err
	}
	if err := db.SetSetting(d, scope, key, string(b)); err != nil {
		return err
	}
	router.InvalidateSettings(d)
	return nil
}

func warn(what string, err error) {
	if err != nil {
		slog.Warn(what, "error", err)
	}
}
