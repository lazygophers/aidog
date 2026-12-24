package db

// BuiltinRule is the built-in spec of one rule, as the text columns it is stored in.
type BuiltinRule struct {
	Description, Conditions, Actions string
	Priority                         int
	Enabled                          bool
}

// BuiltinRuleSpec finds a built-in rule by name (Rust schema.rs::builtin_rule_spec_by_name).
func BuiltinRuleSpec(name string, keyPrefixes []string) (BuiltinRule, bool) {
	specs, err := builtinRuleSpecs(keyPrefixes)
	if err != nil {
		return BuiltinRule{}, false
	}
	for _, s := range specs {
		if s.Name == name {
			return BuiltinRule{s.Description, toJSON(s.Conditions), toJSON(s.Actions), s.Priority, s.Enabled}, true
		}
	}
	return BuiltinRule{}, false
}
