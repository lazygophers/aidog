// Package middleware runs the rules of the gateway: blocking, masking (fixed and reversible),
// injection, error classification and budget gates. Plugin WASM hooks are not here.
package middleware

import (
	"encoding/json"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/convert"
	"github.com/lazygophers/aidog/internal/db"
	mr "github.com/lazygophers/aidog/internal/db/ent/maindb/middlewarerule"
	pm "github.com/lazygophers/aidog/internal/db/ent/maindb/pluginmiddlewarerule"
	pk "github.com/lazygophers/aidog/internal/db/ent/maindb/pluginpackage"
	"github.com/lazygophers/aidog/internal/router"
	"github.com/lazygophers/aidog/internal/rustre"
)

// Node is a condition tree; Kind is all, any, not or leaf.
type Node struct {
	Kind      string  `json:"kind"`
	Children  []*Node `json:"children"`
	Child     *Node   `json:"child"`
	Target    string  `json:"target"`
	Field     string  `json:"field"`
	MatchType string  `json:"match_type"`
	Pattern   string  `json:"pattern"`
	Validator string  `json:"validator"`

	re *rustre.Regexp
}

// Params are the settings of one action.
type Params struct {
	Replacement     string   `json:"replacement"`
	Fields          []string `json:"fields"`
	Mode            string   `json:"mode"`
	PlaceholderType string   `json:"placeholder_type"`
	InjectMode      string   `json:"inject_mode"`
	Target          string   `json:"target"`
	Value           string   `json:"value"`
	Category        string   `json:"category"`
	Retryable       bool     `json:"retryable"`
	OverrideStatus  *uint16  `json:"override_status"`
	OverrideBody    *string  `json:"override_body"`
	Observe         bool     `json:"observe"`
	BudgetUSD       float64  `json:"budget_usd"`
}

// Action is mask, block, warn, inject, override, classify or budget_gate.
type Action struct {
	Kind   string
	Params Params
}

func (a *Action) UnmarshalJSON(b []byte) error {
	var raw struct {
		Kind   string          `json:"kind"`
		Params json.RawMessage `json:"params"`
	}
	a.Params = Params{Replacement: "****", Retryable: true}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	a.Kind = raw.Kind
	if len(raw.Params) == 0 {
		return nil
	}
	return json.Unmarshal(raw.Params, &a.Params)
}

func (a Action) reversible() bool { return a.Kind == "mask" && a.Params.Mode == "reversible" }

type appliesTo struct {
	Platforms []int64  `json:"platforms"`
	Groups    []string `json:"groups"`
	Models    []string `json:"models"`
}

type rule struct {
	id          int64
	name        string
	description string
	conditions  *Node
	actions     []Action
	applies     appliesTo
}

func (r *rule) label() string { return "rule#" + strconv.FormatInt(r.id, 10) + " " + r.name }

// mount says which of the two inbound stages a rule belongs to.
type mount int

const (
	mountGroup    mount = iota // rules not limited to platforms
	mountPlatform              // rules limited to platforms
	mountAny
)

// Engine is the rule set of one request.
type Engine struct {
	db    *db.DB
	rules []*rule
	// Enabled is the master switch (setting middleware/settings).
	Enabled bool
	// OnFixed is told when a fixed mask rule changed something.
	OnFixed func(ruleID int64, name string)
	// sets answers the request-body regex leaves of all rules in one pass per text (setmatch.go).
	sets setMemo
}

func responseSide(target string) bool {
	return target == "response_body" || target == "response_headers" || target == "status"
}

func (n *Node) valid() bool {
	switch n.Kind {
	case "all", "any":
		return !slices.ContainsFunc(n.Children, func(c *Node) bool { return c == nil || !c.valid() })
	case "not":
		return n.Child != nil && n.Child.valid()
	case "leaf":
		return (responseSide(n.Target) || n.Target == "request_body" || n.Target == "request_headers" || n.Target == "model") &&
			(n.MatchType == "regex" || n.MatchType == "contains" || n.MatchType == "exact")
	}
	return false
}

func (n *Node) compile() {
	for _, c := range n.Children {
		c.compile()
	}
	if n.Child != nil {
		n.Child.compile()
	}
	if n.Kind == "leaf" && n.MatchType == "regex" {
		// A pattern that does not compile never matches.
		n.re, _ = rustre.Compile(n.Pattern)
	}
}

func (n *Node) anyLeaf(f func(*Node) bool) bool {
	switch n.Kind {
	case "leaf":
		return f(n)
	case "not":
		return n.Child.anyLeaf(f)
	}
	return slices.ContainsFunc(n.Children, func(c *Node) bool { return c.anyLeaf(f) })
}

// Load returns an engine over the cached switch and rules; the rules are shared and never written.
func Load(d *db.DB) *Engine {
	e := &Engine{db: d, Enabled: true}
	if stored, ok := router.RawSetting(d, "middleware", "settings"); ok {
		s := struct {
			Enabled bool `json:"enabled"`
		}{true}
		if json.Unmarshal([]byte(stored), &s) == nil {
			e.Enabled = s.Enabled
		}
	}
	if !e.Enabled {
		return e
	}
	e.rules = router.Cached(d, router.CacheRules, struct{}{}, func() ([]*rule, bool) { return readRules(d) })
	return e
}

// OfEnabledPackage keeps the rules no disabled plugin package owns.
func OfEnabledPackage(s *sql.Selector) {
	t, p := sql.Table(pm.Table).As("pm"), sql.Table(pk.Table).As("p")
	s.Where(sql.NotExists(sql.Select(t.C(pm.FieldID)).From(t).Join(p).On(p.C(pk.FieldID), t.C(pm.FieldPackageID)).
		Where(sql.And(sql.ColumnsEQ(t.C(pm.FieldMiddlewareRuleID), s.C(mr.FieldID)), sql.EQ(p.C(pk.FieldEnabled), false)))))
}

func readRules(d *db.DB) (out []*rule, ok bool) {
	rows, err := d.Main.Reader.MiddlewareRule.Query().Where(mr.Enabled(true), mr.Failed(false), OfEnabledPackage).
		Order(mr.ByPriority(), mr.ByID()).
		Select(mr.FieldName, mr.FieldDescription, mr.FieldConditions, mr.FieldActions, mr.FieldAppliesTo).All(db.Bg)
	if err != nil {
		slog.Warn("middleware: load rules", "error", err)
		return nil, false
	}
	for _, row := range rows {
		r := &rule{}
		r.id, r.name, r.description = row.ID, row.Name, row.Description
		conditions, actions, applies := row.Conditions, row.Actions, row.AppliesTo
		if json.Unmarshal([]byte(conditions), &r.conditions) != nil || r.conditions == nil || !r.conditions.valid() {
			slog.Warn("middleware: unreadable conditions, rule skipped", "rule", r.id)
			continue
		}
		if json.Unmarshal([]byte(actions), &r.actions) != nil {
			r.actions = nil
		}
		_ = json.Unmarshal([]byte(applies), &r.applies)
		r.conditions.compile()
		out = append(out, r)
	}
	return out, true
}

// Only is an engine over the listed rules that stores nothing (the "try" command).
func Only(d *db.DB, enabled bool, ids map[int64]bool) *Engine {
	r, _ := readRules(d)
	return &Engine{Enabled: enabled, rules: slices.DeleteFunc(r, func(r *rule) bool { return !ids[r.id] })}
}

// Scope is where a request is: its group and, once routed, its platform.
type Scope struct {
	Group    string
	Platform int64 // 0 before routing
	Model    string
}

// phase lists the rules of one side that apply to the scope.
func (e *Engine) phase(response bool, m mount, s Scope) (out []*rule) {
	if !e.Enabled {
		return nil
	}
	for _, r := range e.rules {
		at := r.applies
		switch {
		case r.conditions.anyLeaf(func(n *Node) bool { return responseSide(n.Target) }) != response,
			m == mountGroup && len(at.Platforms) > 0,
			m == mountPlatform && len(at.Platforms) == 0,
			len(at.Platforms) > 0 && (s.Platform == 0 || !slices.Contains(at.Platforms, s.Platform)),
			len(at.Groups) > 0 && !slices.Contains(at.Groups, s.Group),
			len(at.Models) > 0 && !slices.Contains(at.Models, s.Model):
		default:
			out = append(out, r)
		}
	}
	return out
}

// view is what conditions are tested against; "" headers means none.
type view struct {
	// e, when set, answers request-body regex leaves from one pass over reqText.
	e                          *Engine
	reqText, reqHeaders, model string
	respBody, respHeaders      string
	status                     int
	response                   bool
}

func headerValue(headers, name string) (string, bool) {
	var m map[string]any
	if json.Unmarshal([]byte(headers), &m) != nil {
		return "", false
	}
	for k, v := range m {
		if strings.EqualFold(k, name) {
			return valueText(v), true
		}
	}
	return "", false
}

func valueText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return convert.Text(v)
}

func jsonPath(root any, path string) (any, bool) {
	for _, seg := range strings.Split(path, ".") {
		switch v := root.(type) {
		case map[string]any:
			x, ok := v[seg]
			if !ok {
				return nil, false
			}
			root = x
		case []any:
			i, err := strconv.Atoi(seg)
			if err != nil || i < 0 || i >= len(v) {
				return nil, false
			}
			root = v[i]
		default:
			return nil, false
		}
	}
	return root, true
}

func (n *Node) eval(v *view) bool {
	switch n.Kind {
	case "all":
		return !slices.ContainsFunc(n.Children, func(c *Node) bool { return !c.eval(v) })
	case "any":
		return slices.ContainsFunc(n.Children, func(c *Node) bool { return c.eval(v) })
	case "not":
		return !n.Child.eval(v)
	}
	var text string
	var ok bool
	switch n.Target {
	case "request_body":
		// The parsed request body is never filled, so a field path sees the whole text too.
		text, ok = v.reqText, !v.response
	case "request_headers":
		text, ok = headerValue(v.reqHeaders, n.Field)
	case "response_body":
		// Nor the parsed response body: a field path never matches there.
		text, ok = v.respBody, v.response && n.Field == ""
	case "response_headers":
		text, ok = headerValue(v.respHeaders, n.Field)
	case "status":
		text, ok = strconv.Itoa(v.status), v.status != 0
	case "model":
		text, ok = v.model, true
	}
	if !ok {
		return false
	}
	switch n.MatchType {
	case "regex":
		if n.re == nil {
			return false
		}
		if n.Target == "request_body" && v.e != nil {
			if hit, known := v.e.setHit(n, text); known && (!hit || n.Validator == "") {
				return hit
			}
		}
		if n.Validator == "" {
			return n.re.MatchString(text)
		}
		for _, loc := range n.re.FindAllStringSubmatchIndex(text) {
			if validate(n.Validator, text[loc[0]:loc[1]]) {
				return true
			}
		}
		return false
	case "contains":
		return strings.Contains(text, n.Pattern) && validate(n.Validator, n.Pattern)
	}
	return text == n.Pattern && validate(n.Validator, n.Pattern)
}

// patterns are the leaves of one target that rewriting uses; those under "not" are left out.
func (n *Node) patterns(target string) (out []*Node) {
	switch n.Kind {
	case "all", "any":
		for _, c := range n.Children {
			out = append(out, c.patterns(target)...)
		}
	case "leaf":
		if n.Target == target {
			out = append(out, n)
		}
	}
	return out
}

// replace rewrites what the leaf matches in s.
func (n *Node) replace(s, replacement string) string {
	switch n.MatchType {
	case "regex":
		if n.re == nil {
			return s
		}
		return n.re.Replace(s, func(hit string, expand func(string) string) string {
			if n.Validator != "" && !validate(n.Validator, hit) {
				return hit
			}
			return expand(replacement)
		})
	case "contains":
		if n.Pattern != "" && validate(n.Validator, n.Pattern) {
			return strings.ReplaceAll(s, n.Pattern, replacement)
		}
	case "exact":
		if s == n.Pattern && validate(n.Validator, n.Pattern) {
			return replacement
		}
	}
	return s
}

func (e *Engine) fixed(r *rule, kind, before, after string) {
	if kind == "mask" && before != after && e.OnFixed != nil {
		e.OnFixed(r.id, r.name)
	}
}
