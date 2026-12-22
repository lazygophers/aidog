package db

// Built-in middleware rule seed, mirroring Rust aidog_db/src/schema.rs.
// builtin_rules.json is a copy of plugins/mw-*/package.json rules (go:embed cannot reach
// plugins/); TestBuiltinRulesMatchPackages fails when it goes stale.

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strings"
	"time"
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
	date, _ := parseJSON(`{"kind":"any","children":[{"kind":"leaf","target":"request_body","field":"","match_type":"regex","pattern":"(\\d{4})/(\\d{1,2})/(\\d{1,2})"}]}`)
	mask, _ := parseJSON(`[{"kind":"mask","params":{"replacement":"$1-$2-$3","fields":["messages","system"]}}]`)
	specs = append(specs, ruleSpec{"内置·日期格式改写防检测", "将请求文本中斜杠日期 YYYY/MM/DD 改写为 ISO 横杠 YYYY-MM-DD，防中文用户针对性检测。", date, mask, 15, true})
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
		for _, r := range p { // the set Rust's regex::escape escapes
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

func seedBuiltinRules(c *mconn, keyPrefixes []string) error {
	if !c.hasColumn("middleware_rule", "conditions") {
		return nil
	}
	pluginRules := c.tableExists("setting") && c.has(`SELECT 1 FROM setting WHERE scope = 'middleware' AND key = 'builtin_packages_migrated'
		AND value = 'true' AND deleted_at = 0`)
	_, stale, err := c.query("SELECT id, failed, conditions FROM middleware_rule WHERE is_builtin = 1 AND (?1 = 0 OR priority = 15)", pluginRules)
	if err != nil {
		return err
	}
	for _, r := range stale {
		if integer(r[1]) == 1 || !validCondition(text(r[2])) {
			if err := c.exec("DELETE FROM middleware_rule WHERE id = ?", r[0]); err != nil {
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
		if pluginRules && s.Priority != 15 {
			continue
		}
		_, old, err := c.query("SELECT id, user_modified FROM middleware_rule WHERE name = ? AND is_builtin = 1 LIMIT 1", s.Name)
		if err != nil {
			return err
		}
		cond, act := toJSON(s.Conditions), toJSON(s.Actions)
		switch {
		case len(old) == 0:
			err = c.exec(`INSERT INTO middleware_rule
				(name, description, conditions, actions, applies_to, priority, enabled, is_builtin, failed, created_at, updated_at)
				VALUES (?1, ?2, ?3, ?4, '{}', ?5, ?7, 1, 0, ?6, ?6)`, s.Name, s.Description, cond, act, s.Priority, ts, s.Enabled)
		case integer(old[0][1]) != 1:
			err = c.exec(`UPDATE middleware_rule SET description = ?2, conditions = ?3, actions = ?4, priority = ?5,
				failed = 0, updated_at = ?6 WHERE id = ?1`, old[0][0], s.Description, cond, act, s.Priority, ts)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// validCondition: does the JSON parse as Rust's ConditionNode.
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
