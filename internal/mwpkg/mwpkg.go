package mwpkg

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/convert"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/proxylog"
	"github.com/lazygophers/aidog/internal/db/ent/maindb"
	mr "github.com/lazygophers/aidog/internal/db/ent/maindb/middlewarerule"
	pm "github.com/lazygophers/aidog/internal/db/ent/maindb/pluginmiddlewarerule"
	mh "github.com/lazygophers/aidog/internal/db/ent/redactiondb/middlewarehitstat"
	rm "github.com/lazygophers/aidog/internal/db/ent/redactiondb/redactionmapping"
	"github.com/lazygophers/aidog/internal/middleware"
	"github.com/lazygophers/aidog/internal/router"
)

// ruleOf decodes a stored row; plugin says a package owns it.
func ruleOf(x *maindb.MiddlewareRule, plugin bool) Rule {
	r := Rule{ID: x.ID, Name: x.Name, Description: x.Description, Priority: x.Priority, Enabled: x.Enabled, IsBuiltin: x.IsBuiltin,
		Failed: x.Failed, CreatedAt: x.CreatedAt, UpdatedAt: x.UpdatedAt, UserModified: x.UserModified, IsPlugin: plugin}
	c, ok := storedCondition(x.Conditions)
	if !ok {
		c = Condition{Kind: "leaf", Target: "request_body", MatchType: "exact", Pattern: "\x00unparseable-rule"}
		r.Failed = true
	}
	r.Conditions, r.Actions, r.AppliesTo = c, storedActions(x.Actions), storedApplies(x.AppliesTo)
	return r
}

// pluginOwned tells whether a package owns the rule, read through the writer like the rule.
func pluginOwned(d *db.DB, id int64) (bool, error) {
	return d.Main.Writer.PluginMiddlewareRule.Query().Where(pm.MiddlewareRuleID(id)).Exist(db.Bg)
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

// dbErr words a database error in the form 0.1.22 uses.
func dbErr(err error) error {
	msg := db.Cause(err).Error()
	if maindb.IsNotFound(err) {
		msg = "Query returned no rows"
	}
	return errors.New("Error(" + strconv.Quote(msg) + ")")
}

// stored reads one rule with its ownership.
func storedRule(d *db.DB, id int64) (*maindb.MiddlewareRule, bool, error) {
	x, err := d.Main.Writer.MiddlewareRule.Get(db.Bg, id)
	if err != nil {
		return nil, false, err
	}
	plugin, err := pluginOwned(d, id)
	return x, plugin, err
}

func get(d *db.DB, id int64) (Rule, error) {
	x, plugin, err := storedRule(d, id)
	if err != nil {
		return Rule{}, err
	}
	return ruleOf(x, plugin), nil
}

// List is every rule in execution order, without those of disabled packages.
func List(d *db.DB) ([]Rule, error) {
	rows, err := d.Main.Reader.MiddlewareRule.Query().Where(middleware.OfEnabledPackage).Order(mr.ByPriority(), mr.ByID()).All(db.Bg)
	if err != nil {
		return nil, err
	}
	links, err := d.Main.Reader.PluginMiddlewareRule.Query().Select(pm.FieldMiddlewareRuleID).All(db.Bg)
	if err != nil {
		return nil, err
	}
	owned := map[int64]bool{}
	for _, l := range links {
		owned[l.MiddlewareRuleID] = true
	}
	out := []Rule{}
	for _, x := range rows {
		out = append(out, ruleOf(x, owned[x.ID]))
	}
	return out, nil
}

// changed drops the loaded rules after a write.
func changed(d *db.DB) { middleware.InvalidateRules(d) }

func Create(d *db.DB, in Input) (Rule, error) {
	if err := validate(in); err != nil {
		return Rule{}, err
	}
	now := time.Now().UnixMilli()
	row, err := d.Main.Writer.MiddlewareRule.Create().SetName(in.name).SetDescription(in.description).SetConditions(text(in.conditions)).
		SetActions(text(in.actions)).SetAppliesTo(text(in.applies)).SetPriority(in.priority).SetEnabled(in.enabled).
		SetIsBuiltin(in.isBuiltin).SetFailed(false).SetCreatedAt(now).SetUpdatedAt(now).Save(db.Bg)
	if err != nil {
		return Rule{}, fmt.Errorf("create middleware rule: %w", dbErr(err))
	}
	id := row.ID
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
	x, plugin, err := storedRule(d, in.id)
	if err != nil {
		return fail(err)
	}
	name, description, priority, modified := x.Name, x.Description, x.Priority, x.UserModified
	conditions, actions, applies := x.Conditions, x.Actions, x.AppliesTo
	// Stored JSON is compared by meaning; unreadable conditions count as changed.
	c, readable := storedCondition(conditions)
	sameContent := description == in.description && priority == in.priority && readable && text(c) == text(in.conditions) &&
		text(storedActions(actions)) == text(in.actions) && text(storedApplies(applies)) == text(in.applies)
	now := time.Now().UnixMilli()
	switch {
	case plugin:
		if name != in.name || !sameContent {
			return fail(errors.New("Invalid parameter name: plugin middleware rule is read-only"))
		}
		_, err = d.Main.Writer.MiddlewareRule.Update().Where(mr.ID(in.id)).SetEnabled(in.enabled).SetUpdatedAt(now).Save(db.Bg)
	default:
		if x.IsBuiltin {
			if in.name != name {
				return fail(errors.New("builtin middleware rule cannot be renamed"))
			}
			switch {
			case matchesSpec(name, in, keyPrefixes):
				modified = false
			case !sameContent:
				modified = true
			}
		}
		_, err = d.Main.Writer.MiddlewareRule.Update().Where(mr.ID(in.id)).SetName(in.name).SetDescription(in.description).
			SetConditions(text(in.conditions)).SetActions(text(in.actions)).SetAppliesTo(text(in.applies)).SetPriority(in.priority).
			SetEnabled(in.enabled).SetUserModified(modified).SetUpdatedAt(now).Save(db.Bg)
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
	x, plugin, err := storedRule(d, id)
	if err != nil {
		return fail(err)
	}
	if plugin {
		return fail(errors.New("Invalid parameter name: plugin middleware rule cannot be deleted"))
	}
	if _, readable := storedCondition(x.Conditions); x.IsBuiltin && !x.Failed && readable {
		return fail(errors.New("builtin middleware rule cannot be deleted (toggle enabled instead)"))
	}
	if _, err := d.Main.Writer.MiddlewareRule.Delete().Where(mr.ID(id)).Exec(db.Bg); err != nil {
		return fail(err)
	}
	changed(d)
	return nil
}

// Reset puts a built-in rule back to its spec, switch included.
func Reset(d *db.DB, id int64, keyPrefixes []string) (Rule, error) {
	x, err := d.Main.Reader.MiddlewareRule.Query().Where(mr.ID(id)).Select(mr.FieldName, mr.FieldIsBuiltin).First(db.Bg)
	if err != nil {
		return Rule{}, dbErr(err)
	}
	name := x.Name
	if !x.IsBuiltin {
		return Rule{}, fmt.Errorf("middleware rule %d is not a builtin rule", id)
	}
	s, ok := db.BuiltinRuleSpec(name, keyPrefixes)
	if !ok {
		return Rule{}, fmt.Errorf("no builtin spec found for rule '%s'", name)
	}
	_, err = d.Main.Writer.MiddlewareRule.Update().Where(mr.ID(id)).SetDescription(s.Description).SetConditions(s.Conditions).
		SetActions(s.Actions).SetPriority(int64(s.Priority)).SetAppliesTo("{}").SetEnabled(s.Enabled).SetUserModified(false).
		SetFailed(false).SetUpdatedAt(time.Now().UnixMilli()).Save(db.Bg)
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
	blocked, err := d.Log.Reader.ProxyLog.Query().Where(proxylog.DeletedAt(0), proxylog.CreatedAtGTE(start),
		proxylog.BlockedByNotIn("", "router", "upstream"), proxylog.BlockedReasonNotIn("observe", "privacy_scrub_unavailable")).Modify(db.Rows).Int(db.Bg)
	if err != nil {
		return s, err
	}
	s.MonthBlocked = int64(blocked)
	active, err := d.Masks.RedactionMapping.Query().Where(rm.ExpiresAtGT(now.Unix())).Count(db.Bg)
	if err != nil {
		return s, fmt.Errorf("redaction active count: %w", err)
	}
	s.ActivePlaceholders = int64(active)
	return s, nil
}

// RuleHits are this month's fixed mask hits per rule, most first.
func RuleHits(d *db.DB) ([]RuleHit, error) {
	out := []RuleHit{}
	rows, err := d.Masks.MiddlewareHitStat.Query().Where(mh.Month(time.Now().Format("2006-01"))).
		Order(mh.ByHits(sql.OrderDesc()), mh.ByRuleID()).All(db.Bg)
	if err != nil {
		return nil, fmt.Errorf("redaction month hits: %w", err)
	}
	for _, r := range rows {
		out = append(out, RuleHit{RuleID: r.RuleID, RuleName: r.RuleName, Hits: r.Hits})
	}
	return out, nil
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
