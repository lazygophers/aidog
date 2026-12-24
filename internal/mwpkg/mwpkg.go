package mwpkg

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/convert"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/middleware"
	"github.com/lazygophers/aidog/internal/router"
)

const columns = `id, name, description, conditions, actions, applies_to, priority, enabled, is_builtin, failed, created_at, updated_at, user_modified,
	EXISTS (SELECT 1 FROM plugin_middleware_rule WHERE middleware_rule_id = middleware_rule.id)`

func scan(row interface{ Scan(...any) error }) (r Rule, err error) {
	var conditions, actions, applies string
	var enabled, builtin, failed, modified int64
	if err = row.Scan(&r.ID, &r.Name, &r.Description, &conditions, &actions, &applies, &r.Priority, &enabled, &builtin, &failed,
		&r.CreatedAt, &r.UpdatedAt, &modified, &r.IsPlugin); err != nil {
		return r, err
	}
	r.Enabled, r.IsBuiltin, r.Failed, r.UserModified = enabled == 1, builtin == 1, failed == 1, modified == 1
	c, ok := storedCondition(conditions)
	if !ok {
		c = Condition{Kind: "leaf", Target: "request_body", MatchType: "exact", Pattern: "\x00unparseable-rule"}
		r.Failed = true
	}
	r.Conditions, r.Actions, r.AppliesTo = c, storedActions(actions), storedApplies(applies)
	return r, nil
}

func storedCondition(s string) (Condition, bool) {
	v, err := parse(s)
	if err != nil {
		return Condition{}, false
	}
	c, err := condition(v)
	return c, err == nil
}

func storedActions(s string) []Action {
	out := []Action{}
	v, err := parse(s)
	if err != nil || list(&out, action)(v) != nil {
		return []Action{}
	}
	return out
}

func storedApplies(s string) AppliesTo {
	v, err := parse(s)
	if err != nil {
		return anywhere()
	}
	a, err := appliesTo(v)
	if err != nil {
		return anywhere()
	}
	return a
}

// dbErr words a database error as Rust's tokio_rusqlite does.
func dbErr(err error) error {
	msg := err.Error()
	if errors.Is(err, sql.ErrNoRows) {
		msg = "Query returned no rows"
	}
	return errors.New("Error(" + strconv.Quote(msg) + ")")
}

func get(d *db.DB, id int64) (Rule, error) {
	return scan(d.Main.Write.QueryRow("SELECT "+columns+" FROM middleware_rule WHERE id = ?", id))
}

// List is every rule in execution order, without those of disabled packages.
func List(d *db.DB) ([]Rule, error) {
	rows, err := d.Main.Read.Query("SELECT " + columns + ` FROM middleware_rule
		WHERE NOT EXISTS (SELECT 1 FROM plugin_middleware_rule pm JOIN plugin_package p ON p.id = pm.package_id
			WHERE pm.middleware_rule_id = middleware_rule.id AND p.enabled = 0)
		ORDER BY priority ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Rule{}
	for rows.Next() {
		r, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// changed drops the loaded rules after a write (Rust engine.reload).
func changed(d *db.DB) { middleware.InvalidateRules(d) }

func Create(d *db.DB, in Input) (Rule, error) {
	if err := validate(in); err != nil {
		return Rule{}, err
	}
	res, err := d.Main.Write.Exec(`INSERT INTO middleware_rule
		(name, description, conditions, actions, applies_to, priority, enabled, is_builtin, failed, created_at, updated_at)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, 0, ?9, ?9)`,
		in.name, in.description, text(in.conditions), text(in.actions), text(in.applies), in.priority, in.enabled, in.isBuiltin, time.Now().UnixMilli())
	if err != nil {
		return Rule{}, fmt.Errorf("create middleware rule: %w", dbErr(err))
	}
	id, _ := res.LastInsertId()
	r, err := get(d, id)
	if err != nil {
		return Rule{}, fmt.Errorf("create middleware rule: %w", dbErr(err))
	}
	changed(d)
	return r, nil
}

// Update writes a rule. A plugin rule only changes its switch; a built-in rule keeps its name
// and is marked modified once its content differs from the spec.
func Update(d *db.DB, in Input, keyPrefixes []string) (Rule, error) {
	if err := validate(in); err != nil {
		return Rule{}, err
	}
	fail := func(err error) (Rule, error) { return Rule{}, fmt.Errorf("update middleware rule: %w", dbErr(err)) }
	var builtin, priority, modified int64
	var name, description, conditions, actions, applies string
	var plugin bool
	if err := d.Main.Write.QueryRow(`SELECT is_builtin, name, description, priority, conditions, actions, applies_to, user_modified,
		EXISTS (SELECT 1 FROM plugin_middleware_rule WHERE middleware_rule_id = middleware_rule.id) FROM middleware_rule WHERE id = ?`, in.id).
		Scan(&builtin, &name, &description, &priority, &conditions, &actions, &applies, &modified, &plugin); err != nil {
		return fail(err)
	}
	// Stored JSON is compared by meaning; unreadable conditions count as changed.
	c, readable := storedCondition(conditions)
	sameContent := description == in.description && priority == in.priority && readable && text(c) == text(in.conditions) &&
		text(storedActions(actions)) == text(in.actions) && text(storedApplies(applies)) == text(in.applies)
	now := time.Now().UnixMilli()
	var err error
	switch {
	case plugin:
		if name != in.name || !sameContent {
			return fail(errors.New("Invalid parameter name: plugin middleware rule is read-only"))
		}
		_, err = d.Main.Write.Exec("UPDATE middleware_rule SET enabled = ?2, updated_at = ?3 WHERE id = ?1", in.id, in.enabled, now)
	default:
		if builtin == 1 {
			if in.name != name {
				return fail(errors.New("builtin middleware rule cannot be renamed"))
			}
			switch {
			case matchesSpec(name, in, keyPrefixes):
				modified = 0
			case !sameContent:
				modified = 1
			}
		}
		_, err = d.Main.Write.Exec(`UPDATE middleware_rule SET name = ?2, description = ?3, conditions = ?4, actions = ?5,
			applies_to = ?6, priority = ?7, enabled = ?8, user_modified = ?9, updated_at = ?10 WHERE id = ?1`,
			in.id, in.name, in.description, text(in.conditions), text(in.actions), text(in.applies), in.priority, in.enabled, modified, now)
	}
	if err != nil {
		return fail(err)
	}
	r, err := get(d, in.id)
	if err != nil {
		return fail(err)
	}
	changed(d)
	return r, nil
}

// matchesSpec: is the input the built-in content again.
func matchesSpec(name string, in Input, keyPrefixes []string) bool {
	s, ok := db.BuiltinRuleSpec(name, keyPrefixes)
	if !ok || s.Description != in.description || int64(s.Priority) != in.priority || text(in.applies) != text(anywhere()) {
		return false
	}
	c, readable := storedCondition(s.Conditions)
	return readable && text(c) == text(in.conditions) && text(storedActions(s.Actions)) == text(in.actions)
}

// Delete removes a user rule, or a built-in one that can no longer be read.
func Delete(d *db.DB, id int64) error {
	fail := func(err error) error { return fmt.Errorf("delete middleware rule: %w", dbErr(err)) }
	var builtin, failed int64
	var conditions string
	var plugin bool
	if err := d.Main.Write.QueryRow(`SELECT is_builtin, failed, conditions,
		EXISTS (SELECT 1 FROM plugin_middleware_rule WHERE middleware_rule_id = middleware_rule.id) FROM middleware_rule WHERE id = ?`, id).
		Scan(&builtin, &failed, &conditions, &plugin); err != nil {
		return fail(err)
	}
	if plugin {
		return fail(errors.New("Invalid parameter name: plugin middleware rule cannot be deleted"))
	}
	if _, readable := storedCondition(conditions); builtin == 1 && failed != 1 && readable {
		return fail(errors.New("builtin middleware rule cannot be deleted (toggle enabled instead)"))
	}
	if _, err := d.Main.Write.Exec("DELETE FROM middleware_rule WHERE id = ?", id); err != nil {
		return fail(err)
	}
	changed(d)
	return nil
}

// Reset puts a built-in rule back to its spec, switch included.
func Reset(d *db.DB, id int64, keyPrefixes []string) (Rule, error) {
	var name string
	var builtin int64
	if err := d.Main.Read.QueryRow("SELECT name, is_builtin FROM middleware_rule WHERE id = ?", id).Scan(&name, &builtin); err != nil {
		return Rule{}, dbErr(err)
	}
	if builtin != 1 {
		return Rule{}, fmt.Errorf("middleware rule %d is not a builtin rule", id)
	}
	s, ok := db.BuiltinRuleSpec(name, keyPrefixes)
	if !ok {
		return Rule{}, fmt.Errorf("no builtin spec found for rule '%s'", name)
	}
	_, err := d.Main.Write.Exec(`UPDATE middleware_rule SET description = ?2, conditions = ?3, actions = ?4, priority = ?5,
		applies_to = '{}', enabled = ?6, user_modified = 0, failed = 0, updated_at = ?7 WHERE id = ?1`,
		id, s.Description, s.Conditions, s.Actions, s.Priority, s.Enabled, time.Now().UnixMilli())
	var r Rule
	if err == nil {
		r, err = get(d, id)
	}
	if err != nil {
		return Rule{}, fmt.Errorf("reset middleware rule to builtin: %w", dbErr(err))
	}
	changed(d)
	return r, nil
}

// MonthStats counts this local month's fixed mask hits and blocked requests, and the live placeholders.
func MonthStats(d *db.DB) (s Stats, err error) {
	now := time.Now()
	hits, err := RuleHits(d)
	if err != nil {
		return s, err
	}
	for _, h := range hits {
		s.MonthHits += h.Hits
	}
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.Local).UnixMilli()
	if err := d.Log.Read.QueryRow(`SELECT COUNT(*) FROM proxy_log WHERE deleted_at = 0 AND created_at >= ?
		AND blocked_by NOT IN ('', 'router', 'upstream') AND blocked_reason NOT IN ('observe', 'privacy_scrub_unavailable')`, start).
		Scan(&s.MonthBlocked); err != nil {
		return s, err
	}
	if err := d.Redaction.QueryRow("SELECT COUNT(*) FROM redaction_mapping WHERE expires_at > ?", now.Unix()).Scan(&s.ActivePlaceholders); err != nil {
		return s, fmt.Errorf("redaction active count: %w", err)
	}
	return s, nil
}

// RuleHits are this month's fixed mask hits per rule, most first.
func RuleHits(d *db.DB) ([]RuleHit, error) {
	out := []RuleHit{}
	err := query(d.Redaction, func(rows *sql.Rows) error {
		var h RuleHit
		err := rows.Scan(&h.RuleID, &h.RuleName, &h.Hits)
		out = append(out, h)
		return err
	}, "SELECT rule_id, rule_name, hits FROM middleware_hit_stat WHERE month = ? ORDER BY hits DESC, rule_id", time.Now().Format("2006-01"))
	if err != nil {
		return nil, fmt.Errorf("redaction month hits: %w", err)
	}
	return out, nil
}

func query(c *sql.DB, row func(*sql.Rows) error, q string, args ...any) error {
	rows, err := c.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := row(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Budgets are the current month's windows of all budget gates, whatever the master switch says.
func Budgets(d *db.DB) ([]BudgetStatus, error) {
	out := []BudgetStatus{}
	middleware.Gates(d, func(id int64, name string, budget, spent float64) {
		out = append(out, BudgetStatus{id, name, float(budget), float(spent), float(budget - spent)})
	})
	return out, nil
}

// Try runs the enabled request rules on a sample text, storing nothing. Hits are found by adding
// one rule at a time.
func Try(d *db.DB, sample string) (TryResult, error) {
	out := TryResult{Hits: []string{}, HitDetails: []TryHit{}, Unmatched: []string{}}
	all, err := List(d)
	if err != nil {
		return out, err
	}
	on := GetSettings(d).Enabled
	ids := map[int64]bool{}
	run := func() (masked, restored string) {
		e := middleware.Only(d, on, ids)
		message := map[string]any{"role": "user", "content": sample}
		body := map[string]any{"messages": []any{message}}
		e.Body(body, convert.Anthropic, middleware.Scope{}, "")
		mapping := e.Mask(body, convert.Anthropic, middleware.Scope{}, "")
		masked, _ = message["content"].(string)
		if mapping == nil {
			return masked, masked
		}
		return masked, mapping.Plain(masked)
	}
	prev := sample
	for _, r := range all {
		if !r.Enabled {
			continue
		}
		ids[r.ID] = true
		if masked, _ := run(); masked != prev {
			out.Hits = append(out.Hits, r.Name)
			out.HitDetails = append(out.HitDetails, TryHit{r.Name, changedPieces(prev, masked)})
			prev = masked
		} else if on {
			out.Unmatched = append(out.Unmatched, r.Name)
		}
	}
	out.Masked, out.Restored = run()
	return out, nil
}

// changedPieces counts the words of after that are not in the longest common subsequence.
func changedPieces(before, after string) int64 {
	a, b := strings.Fields(before), strings.Fields(after)
	if len(a) > 2000 || len(b) > 2000 {
		return 1
	}
	row := make([]int, len(b)+1)
	for _, x := range a {
		diagonal := 0
		for j := 1; j <= len(b); j++ {
			above := row[j]
			if x == b[j-1] {
				row[j] = diagonal + 1
			} else {
				row[j] = max(above, row[j-1])
			}
			diagonal = above
		}
	}
	return int64(max(len(b)-row[len(b)], 1))
}

// GetSettings is the stored master switch; on when absent or unreadable.
func GetSettings(d *db.DB) Settings {
	s := Settings{true}
	if raw, ok := router.RawSetting(d, "middleware", "settings"); ok {
		if v, err := parse(raw); err == nil {
			if decoded, err := DecodeSettings(v); err == nil {
				return decoded
			}
		}
	}
	return s
}

// DecodeSettings reads MiddlewareSettings.
func DecodeSettings(v any) (Settings, error) {
	s := Settings{true}
	if _, ok := v.(map[string]any); !ok {
		return s, structErr(v, "struct MiddlewareSettings")
	}
	return s, object(v, setters{"enabled": into(&s.Enabled)})
}

func SetSettings(d *db.DB, s Settings) error {
	if err := db.SetSetting(d, "middleware", "settings", text(s)); err != nil {
		return err
	}
	router.InvalidateSettings(d)
	return nil
}

// Columns decodes a snapshot rule into its name and stored description, conditions, actions,
// applies_to, priority, enabled and is_builtin.
func Columns(v any) (string, []any, error) {
	in, err := Decode(v, false)
	return in.name, []any{in.description, text(in.conditions), text(in.actions), text(in.applies), in.priority, in.enabled, in.isBuiltin}, err
}
