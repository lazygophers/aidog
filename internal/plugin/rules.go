package plugin

// The rules of a "rules" middleware entry (Rust plugin_pkg.rs::parse_plugin_rule_config).

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/rustre"
)

type leaf struct {
	Kind      string `json:"kind"`
	Target    string `json:"target"`
	Field     string `json:"field"`
	MatchType string `json:"match_type"`
	Pattern   string `json:"pattern"`
	Validator string `json:"validator"`
}

type actionParams struct {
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

type action struct {
	Kind   string       `json:"kind"`
	Params actionParams `json:"params"`
}

type appliesTo struct {
	Platforms []int64  `json:"platforms"`
	Groups    []string `json:"groups"`
	Models    []string `json:"models"`
}

var (
	targets     = []string{"request_body", "request_headers", "response_body", "response_headers", "status", "model"}
	matchTypes  = []string{"regex", "contains", "exact"}
	actionKinds = []string{"mask", "block", "warn", "inject", "override", "classify", "budget_gate"}
	categories  = []string{"prompt_limit", "content_filter", "pdf_limit", "thinking_error", "parameter_error", "invalid_request", "cache_limit"}
)

func variant(o map[string]any, key string, names []string) (string, error) {
	v, ok := o[key]
	if !ok {
		return "", fmt.Errorf("missing field `%s`", key)
	}
	s, _ := v.(string)
	if !slices.Contains(names, s) {
		return "", fmt.Errorf("unknown variant `%s`, expected one of `%s`", s, strings.Join(names, "`, `"))
	}
	return s, nil
}

// condition normalises a condition tree to the form Rust stores; it also collects the leaves.
func condition(v any, leaves *[]*leaf) (any, error) {
	o, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("invalid type: %s, expected internally tagged enum ConditionNode", jsonKind(v))
	}
	kind, err := variant(o, "kind", []string{"all", "any", "not", "leaf"})
	if err != nil {
		return nil, err
	}
	switch kind {
	case "all", "any":
		list, ok := o["children"].([]any)
		if !ok {
			return nil, errors.New("missing field `children`")
		}
		children := []any{}
		for _, c := range list {
			n, err := condition(c, leaves)
			if err != nil {
				return nil, err
			}
			children = append(children, n)
		}
		return struct {
			Kind     string `json:"kind"`
			Children []any  `json:"children"`
		}{kind, children}, nil
	case "not":
		child, err := condition(o["child"], leaves)
		if err != nil {
			return nil, err
		}
		return struct {
			Kind  string `json:"kind"`
			Child any    `json:"child"`
		}{kind, child}, nil
	}
	l := &leaf{Kind: kind}
	if l.Target, err = variant(o, "target", targets); err != nil {
		return nil, err
	}
	if l.MatchType, err = variant(o, "match_type", matchTypes); err != nil {
		return nil, err
	}
	r := &reader{o: o}
	l.Field, l.Pattern, l.Validator = r.text("field", false), r.text("pattern", true), r.text("validator", false)
	*leaves = append(*leaves, l)
	return l, r.err
}

func responseSide(target string) bool {
	return strings.HasPrefix(target, "response_") || target == "status"
}

func parseRule(v any) (r rule, err error) {
	o, ok := v.(map[string]any)
	if !ok {
		return r, fmt.Errorf("invalid type: %s, expected struct PluginRule", jsonKind(v))
	}
	in := struct {
		ID          string `json:"id" serde:"req"`
		Name        string `json:"name" serde:"req"`
		Description string `json:"description"`
		Priority    int64  `json:"priority"`
		Enabled     any    `json:"enabled"`
	}{}
	if err := platform.Decode(o, &in); err != nil {
		return r, err
	}
	r = rule{key: in.ID, name: in.Name, description: in.Description, priority: in.Priority, enabled: true}
	if e, has := o["enabled"]; has {
		b, ok := e.(bool)
		if !ok {
			return r, fmt.Errorf("invalid type: %s, expected a boolean", jsonKind(e))
		}
		r.enabled = b
	}
	if _, has := o["conditions"]; !has {
		return r, errors.New("missing field `conditions`")
	}
	var leaves []*leaf
	cond, err := condition(o["conditions"], &leaves)
	if err != nil {
		return r, err
	}
	actions := []action{}
	if list, has := o["actions"]; has {
		items, ok := list.([]any)
		if !ok {
			return r, fmt.Errorf("invalid type: %s, expected a sequence", jsonKind(list))
		}
		for _, item := range items {
			m, _ := item.(map[string]any)
			a := action{Params: actionParams{Replacement: "****", Mode: "fixed", Retryable: true, Fields: []string{}}}
			if a.Kind, err = variant(m, "kind", actionKinds); err != nil {
				return r, err
			}
			if p, has := m["params"]; has {
				if err := platform.Decode(p, &a.Params); err != nil {
					return r, err
				}
				a.Params.Fields = orEmpty(a.Params.Fields)
				if a.Params.Mode != "fixed" && a.Params.Mode != "reversible" {
					return r, fmt.Errorf("unknown variant `%s`, expected `fixed` or `reversible`", a.Params.Mode)
				}
			}
			actions = append(actions, a)
		}
	}
	applies := appliesTo{}
	if a, has := o["applies_to"]; has {
		if err := platform.Decode(a, &applies); err != nil {
			return r, err
		}
	}
	applies.Platforms, applies.Groups, applies.Models = orEmpty(applies.Platforms), orEmpty(applies.Groups), orEmpty(applies.Models)
	r.conditions, r.actions, r.applies = string(encodeJSON(cond)), string(encodeJSON(actions)), string(encodeJSON(applies))

	// validate_rule_phases, validate_rule_actions, validate_plugin_matchers, in that order.
	var side *bool
	for _, l := range leaves {
		if l.Pattern == "" {
			return r, fmt.Errorf("empty pattern not allowed on leaf target '%s'", l.Target)
		}
		p := responseSide(l.Target)
		if side != nil && *side != p {
			return r, fmt.Errorf("mixed-phase conditions not allowed: leaf target '%s' on opposite side", l.Target)
		}
		side = &p
	}
	for _, a := range actions {
		t := a.Params.PlaceholderType
		if strings.Trim(t, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_") != "" {
			return r, fmt.Errorf("placeholder_type '%s' must be [A-Z0-9_]+", t)
		}
		if a.Kind == "mask" && a.Params.Mode == "fixed" && slices.Contains(a.Params.Fields, "all") {
			return r, errors.New("mask with fields 'all' requires mode 'reversible' (fixed replacement is not supported for all content)")
		}
	}
	for _, l := range leaves {
		if !slices.Contains([]string{"", "luhn", "iban", "cn_id"}, l.Validator) {
			return r, errors.New("unknown plugin rule validator")
		}
		if l.MatchType == "regex" {
			if _, err := rustre.Compile(l.Pattern); err != nil {
				return r, errors.New("invalid or oversized plugin rule regex")
			}
		}
	}
	for _, a := range actions {
		if a.Kind == "classify" && !slices.Contains(categories, a.Params.Category) {
			return r, errors.New("unknown plugin error classification category")
		}
	}
	return r, nil
}

func parseRules(config any) (out []rule, err error) {
	o, ok := config.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("invalid type: %s, expected struct PluginRuleConfig", jsonKind(config))
	}
	list, ok := o["rules"].([]any)
	if !ok {
		return nil, errors.New("missing field `rules`")
	}
	ids := map[string]bool{}
	for _, v := range list {
		r, err := parseRule(v)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(r.key) == "" || ids[r.key] {
			return nil, errors.New("empty or duplicate plugin rule id")
		}
		ids[r.key] = true
		out = append(out, r)
	}
	return out, nil
}
