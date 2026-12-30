package db

// Built-in middleware rule seed.
// builtin_rules.json is a copy of plugins/mw-*/package.json rules (go:embed cannot reach
// plugins/); TestBuiltinRulesMatchPackages fails when it goes stale.

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/db/ent/maindb"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/middlewarerule"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/setting"
)

//go:embed builtin_rules.json
var builtinRulesJSON []byte

const (
	builtinSecretPattern = `(?i)\b(?:sk-[A-Za-z0-9._\-]{16,}|(?:gh[pousr]_|github_pat_)[A-Za-z0-9_]{20,}|glpat-[A-Za-z0-9._\-]{16,}|xox[baprs]-[A-Za-z0-9\-]{10,}|(?:AKIA|ASIA)[0-9A-Z]{16}|AIza[A-Za-z0-9_\-]{20,}|(?:ya29|AQ)\.[A-Za-z0-9._\-]{16,}|eyJ[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]{8,}|(?:bfl|gsk|hf|fal|r8|nvapi|pplx|tvly|csk|ark|tp|xai|dop_v1|rk|pk|ak)[_\-][A-Za-z0-9._\-]{8,}|(?:key|token|auth|sess|session|cred|bearer)[_\-](?:[A-Za-z0-9._\-]{11,}[0-9][A-Za-z0-9._\-]*|[A-Za-z0-9._\-]*[0-9][A-Za-z0-9._\-]{11,})|[A-Za-z][A-Za-z0-9]{1,11}[_\-](?:[A-Za-z0-9._\-]{15,}[0-9][A-Za-z0-9._\-]*|[A-Za-z0-9._\-]*[0-9][A-Za-z0-9._\-]{15,}))`
	builtinEmailPattern  = `[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}`
	cloudSecretRuleName  = "内置·云厂商密钥脱敏"
)

type ruleSpec struct {
	Name        string
	Description string
	Conditions  any
	Actions     any
	Priority    int
	Enabled     bool
}

// builtinRuleSpecs: keyPrefixes are the platform key prefixes of the effective presets
// (none at migration time: the compiled-in registry is empty).
func builtinRuleSpecs(keyPrefixes []string) ([]ruleSpec, error) {
	var specs []ruleSpec
	if err := json.Unmarshal(builtinRulesJSON, &specs); err != nil {
		return nil, err
	}
	slices.SortStableFunc(specs, func(a, b ruleSpec) int { return a.Priority - b.Priority })
	for i := range specs {
		if specs[i].Name == cloudSecretRuleName {
			specs[i].Conditions = map[string]any{"kind": "any", "children": []any{map[string]any{
				"kind": "leaf", "target": "request_body", "field": "", "match_type": "regex",
				"pattern": cloudSecretPattern(keyPrefixes), "validator": ""}}}
		}
	}
	return specs, nil
}

func cloudSecretPattern(keyPrefixes []string) string {
	var esc []string
	for _, p := range keyPrefixes {
		var b strings.Builder
		for _, r := range p { // the regex metacharacters that get escaped
			if strings.ContainsRune(`\.+*?()|[]{}^$#&-~`, r) {
				b.WriteByte('\\')
			}
			b.WriteRune(r)
		}
		esc = append(esc, b.String())
	}
	slices.Sort(esc)
	vendor := ""
	if esc = slices.Compact(esc); len(esc) > 0 {
		vendor = "|(?:" + strings.Join(esc, "|") + `)[A-Za-z0-9._\-]{12,}`
	}
	return `(?:\b(?:AKIA|ASIA)[0-9A-Z]{16}\b|(?i:aws)[A-Za-z_\-]{0,20}(?:secret|key)[A-Za-z_\-]{0,20}\s*[=:]\s*[\x22']?[A-Za-z0-9/+]{40}` + vendor + ")"
}

func seedBuiltinRules(tx *maindb.Tx, keyPrefixes []string) error {
	pluginRules, err := tx.Setting.Query().Where(setting.Scope("middleware"), setting.Key("builtin_packages_migrated"),
		setting.Value("true"), setting.DeletedAt(0)).Exist(Bg)
	if err != nil || pluginRules {
		return err // every built-in rule comes from a package now, the date rewrite included
	}
	stale, err := tx.MiddlewareRule.Query().Where(middlewarerule.IsBuiltin(true)).
		Select(middlewarerule.FieldID, middlewarerule.FieldFailed, middlewarerule.FieldConditions).All(Bg)
	if err != nil {
		return err
	}
	for _, r := range stale {
		if r.Failed || !validCondition(r.Conditions) {
			if err := tx.MiddlewareRule.DeleteOneID(r.ID).Exec(Bg); err != nil {
				return err
			}
		}
	}
	specs, err := builtinRuleSpecs(keyPrefixes)
	if err != nil {
		return err
	}
	ts := time.Now().UnixMilli()
	for _, s := range specs {
		old, err := tx.MiddlewareRule.Query().Where(middlewarerule.Name(s.Name), middlewarerule.IsBuiltin(true)).First(Bg)
		cond, act := toJSON(s.Conditions), toJSON(s.Actions)
		switch {
		case maindb.IsNotFound(err):
			err = tx.MiddlewareRule.Create().SetName(s.Name).SetDescription(s.Description).SetConditions(cond).SetActions(act).
				SetPriority(int64(s.Priority)).SetEnabled(s.Enabled).SetIsBuiltin(true).SetCreatedAt(ts).SetUpdatedAt(ts).Exec(Bg)
		case err == nil && !old.UserModified:
			err = tx.MiddlewareRule.UpdateOneID(old.ID).SetDescription(s.Description).SetConditions(cond).SetActions(act).
				SetPriority(int64(s.Priority)).SetFailed(false).SetUpdatedAt(ts).Exec(Bg)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// validCondition: does the JSON parse as a condition tree.
func validCondition(s string) bool {
	v, ok := parseJSON(s)
	return ok && validNode(v)
}

func validNode(v any) bool {
	o, ok := v.(map[string]any)
	if !ok {
		return false
	}
	str := func(k string, allowed ...string) bool {
		s, ok := o[k].(string)
		return ok && (len(allowed) == 0 || slices.Contains(allowed, s))
	}
	switch o["kind"] {
	case "all", "any":
		children, ok := o["children"].([]any)
		return ok && !slices.ContainsFunc(children, func(c any) bool { return !validNode(c) })
	case "not":
		return validNode(o["child"])
	case "leaf":
		for _, k := range []string{"field", "validator"} {
			if _, has := o[k]; has && !str(k) {
				return false
			}
		}
		return str("pattern") && str("match_type", "regex", "contains", "exact") &&
			str("target", "request_body", "request_headers", "response_body", "response_headers", "status", "model")
	}
	return false
}
