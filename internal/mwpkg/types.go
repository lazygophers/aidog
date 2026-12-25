// Package mwpkg is the middleware management commands: rules, settings, statistics, the "try"
// panel and the redaction records (Rust proxy_cmd/{middleware,redaction}.rs and
// aidog_db/src/middleware.rs).
package mwpkg

// The argument and stored types, decoded as serde does (Rust models/middleware.rs).

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/lazygophers/aidog/internal/platform"
)

// float prints a whole number with ".0", as serde does.
type float float64

func (f float) MarshalJSON() ([]byte, error) {
	s := strconv.FormatFloat(float64(f), 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return []byte(s), nil
}

// Condition is a condition tree; Kind is all, any, not or leaf.
type Condition struct {
	Kind                                         string
	Children                                     []Condition
	Child                                        *Condition
	Target, Field, MatchType, Pattern, Validator string
}

func (c Condition) MarshalJSON() ([]byte, error) {
	switch c.Kind {
	case "all", "any":
		return marshal(groupCondition{c.Kind, c.Children})
	case "not":
		return marshal(notCondition{c.Kind, c.Child})
	}
	return marshal(struct {
		Kind      string `json:"kind"`
		Target    string `json:"target"`
		Field     string `json:"field"`
		MatchType string `json:"match_type"`
		Pattern   string `json:"pattern"`
		Validator string `json:"validator"`
	}{c.Kind, c.Target, c.Field, c.MatchType, c.Pattern, c.Validator})
}

// The wire forms of the group kinds; tools/tsgen reads them as union variants.
type groupCondition struct {
	Kind     string      `json:"kind"`
	Children []Condition `json:"children"`
}

type notCondition struct {
	Kind  string     `json:"kind"`
	Child *Condition `json:"child"`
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
	BudgetUSD       float    `json:"budget_usd"`
}

func defaultParams() Params {
	return Params{Replacement: "****", Fields: []string{}, Mode: "fixed", Retryable: true}
}

// Action is one step of a rule.
type Action struct {
	Kind   string `json:"kind"`
	Params Params `json:"params"`
}

// AppliesTo limits a rule; empty lists do not limit.
type AppliesTo struct {
	Platforms []int64  `json:"platforms"`
	Groups    []string `json:"groups"`
	Models    []string `json:"models"`
}

func anywhere() AppliesTo { return AppliesTo{[]int64{}, []string{}, []string{}} }

// Input is CreateMiddlewareRule and UpdateMiddlewareRule.
type Input struct {
	id          int64
	name        string
	description string
	conditions  Condition
	actions     []Action
	applies     AppliesTo
	priority    int64
	enabled     bool
	isBuiltin   bool
}

// marshal is compact JSON without HTML escaping, the form serde_json writes.
func marshal(v any) ([]byte, error) {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	err := enc.Encode(v)
	return []byte(strings.TrimSuffix(b.String(), "\n")), err
}

func text(v any) string { b, _ := marshal(v); return string(b) }

// parse reads a whole stored document keeping number literals.
func parse(s string) (any, error) {
	if !json.Valid([]byte(s)) {
		return nil, errors.New("invalid JSON")
	}
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v any
	err := dec.Decode(&v)
	return v, err
}

type setters map[string]func(any) error

// object decodes a serde struct: known keys through their setter, required keys present.
func object(v any, set setters, required ...string) error {
	o, ok := v.(map[string]any)
	if !ok {
		return structErr(v, "a map")
	}
	for _, k := range slices.Sorted(maps.Keys(o)) {
		if f := set[k]; f != nil {
			if err := f(o[k]); err != nil {
				return err
			}
		}
	}
	for _, k := range required {
		if _, ok := o[k]; !ok {
			return fmt.Errorf("missing field `%s`", k)
		}
	}
	return nil
}

// into is the setter of a plain field.
func into(dst any) func(any) error { return func(v any) error { return platform.Decode(v, dst) } }

// structErr words a non-object as serde does for the struct.
func structErr(v any, expected string) error {
	msg := platform.Decode(v, new(bool)).Error()
	got, _, _ := strings.Cut(msg, ", expected ")
	return errors.New(got + ", expected " + expected)
}

func enum(dst *string, names ...string) func(any) error {
	return func(v any) error {
		s, ok := v.(string)
		if !ok {
			return structErr(v, "string or map")
		}
		if !slices.Contains(names, s) {
			if len(names) == 2 {
				return fmt.Errorf("unknown variant `%s`, expected `%s` or `%s`", s, names[0], names[1])
			}
			return fmt.Errorf("unknown variant `%s`, expected one of `%s`", s, strings.Join(names, "`, `"))
		}
		*dst = s
		return nil
	}
}

func list[T any](dst *[]T, item func(any) (T, error)) func(any) error {
	return func(v any) error {
		a, ok := v.([]any)
		if !ok {
			return structErr(v, "a sequence")
		}
		*dst = make([]T, len(a))
		for i, x := range a {
			t, err := item(x)
			if err != nil {
				return err
			}
			(*dst)[i] = t
		}
		return nil
	}
}

func condition(v any) (c Condition, err error) {
	o, ok := v.(map[string]any)
	if !ok {
		return c, structErr(v, "internally tagged enum ConditionNode")
	}
	kind, ok := o["kind"]
	if !ok {
		return c, errors.New("missing field `kind`")
	}
	if err = enum(&c.Kind, "all", "any", "not", "leaf")(kind); err != nil {
		return c, err
	}
	switch c.Kind {
	case "all", "any":
		err = object(v, setters{"children": list(&c.Children, condition)}, "children")
	case "not":
		err = object(v, setters{"child": func(x any) error {
			child, err := condition(x)
			c.Child = &child
			return err
		}}, "child")
	default:
		err = object(v, setters{
			"target":     enum(&c.Target, "request_body", "request_headers", "response_body", "response_headers", "status", "model"),
			"field":      into(&c.Field),
			"match_type": enum(&c.MatchType, "regex", "contains", "exact"),
			"pattern":    into(&c.Pattern),
			"validator":  into(&c.Validator),
		}, "target", "match_type", "pattern")
	}
	return c, err
}

func action(v any) (Action, error) {
	a := Action{Params: defaultParams()}
	if _, ok := v.(map[string]any); !ok {
		return a, structErr(v, "struct ActionStep")
	}
	p := &a.Params
	return a, object(v, setters{
		"kind": enum(&a.Kind, "mask", "block", "warn", "inject", "override", "classify", "budget_gate"),
		"params": func(x any) error {
			if _, ok := x.(map[string]any); !ok {
				return structErr(x, "struct ActionParams")
			}
			return object(x, setters{
				"replacement": into(&p.Replacement), "fields": into(&p.Fields), "mode": enum(&p.Mode, "fixed", "reversible"),
				"placeholder_type": into(&p.PlaceholderType), "inject_mode": into(&p.InjectMode), "target": into(&p.Target),
				"value": into(&p.Value), "category": into(&p.Category), "retryable": into(&p.Retryable),
				"override_status": into(&p.OverrideStatus), "override_body": into(&p.OverrideBody),
				"observe": into(&p.Observe), "budget_usd": into((*float64)(&p.BudgetUSD)),
			})
		},
	}, "kind")
}

func appliesTo(v any) (AppliesTo, error) {
	a := anywhere()
	if _, ok := v.(map[string]any); !ok {
		return a, structErr(v, "struct AppliesTo")
	}
	return a, object(v, setters{"platforms": into(&a.Platforms), "groups": into(&a.Groups), "models": into(&a.Models)})
}

// Decode reads the input of create (update false) or update.
func Decode(v any, update bool) (in Input, err error) {
	name := "CreateMiddlewareRule"
	in = Input{actions: []Action{}, applies: anywhere(), enabled: true}
	set := setters{
		"name": into(&in.name), "description": into(&in.description), "priority": into(&in.priority), "enabled": into(&in.enabled),
		"conditions": func(x any) (err error) { in.conditions, err = condition(x); return err },
		"actions":    list(&in.actions, action),
		"applies_to": func(x any) (err error) { in.applies, err = appliesTo(x); return err },
	}
	required := []string{"name", "conditions"}
	if update {
		name = "UpdateMiddlewareRule"
		set["id"] = into(&in.id)
		required = []string{"id", "name", "conditions"}
	} else {
		set["is_builtin"] = into(&in.isBuiltin)
	}
	if _, ok := v.(map[string]any); !ok {
		return in, structErr(v, "struct "+name)
	}
	return in, object(v, set, required...)
}

// validate is Rust's validate_rule_phases and validate_rule_actions.
func validate(in Input) error {
	var phase *bool
	var walk func(c Condition) error
	walk = func(c Condition) error {
		switch c.Kind {
		case "all", "any":
			for _, x := range c.Children {
				if err := walk(x); err != nil {
					return err
				}
			}
		case "not":
			return walk(*c.Child)
		default:
			if c.Pattern == "" {
				return fmt.Errorf("empty pattern not allowed on leaf target '%s'", c.Target)
			}
			response := c.Target == "response_body" || c.Target == "response_headers" || c.Target == "status"
			if phase != nil && *phase != response {
				return fmt.Errorf("mixed-phase conditions not allowed: leaf target '%s' on opposite side", c.Target)
			}
			phase = &response
		}
		return nil
	}
	if err := walk(in.conditions); err != nil {
		return err
	}
	for _, s := range in.actions {
		t := s.Params.PlaceholderType
		if strings.ContainsFunc(t, func(r rune) bool { return !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') }) {
			return fmt.Errorf("placeholder_type '%s' must be [A-Z0-9_]+", t)
		}
		if s.Kind == "mask" && s.Params.Mode == "fixed" && slices.Contains(s.Params.Fields, "all") {
			return errors.New("mask with fields 'all' requires mode 'reversible' (fixed replacement is not supported for all content)")
		}
	}
	return nil
}
