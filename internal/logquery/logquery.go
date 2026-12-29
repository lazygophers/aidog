// Package logquery serves the proxy_log / request_log / tool_log queries, the statistics built on
// them and the retention cleanup.
package logquery

import (
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

// nowMs is the clock of every command.
var nowMs = func() int64 { return time.Now().UnixMilli() }

const dayMs = 86_400_000

// query collects the WHERE predicates of one statement.
type query []func(*sql.Selector)

func (q *query) add(p ...func(*sql.Selector)) { *q = append(*q, p...) }

func (q query) where(s *sql.Selector) {
	for _, p := range q {
		p(s)
	}
}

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
