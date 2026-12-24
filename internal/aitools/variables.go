package aitools

// Environment variables injected into Claude Code and Codex (variables.rs).

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"unicode"

	"github.com/BurntSushi/toml"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/extconf"
)

type Variable struct {
	Key     string   `json:"key"`
	Value   string   `json:"value"`
	Clients []string `json:"clients"`
}

type VariableChange struct {
	Key     string   `json:"key"`
	Kind    string   `json:"kind"`
	Clients []string `json:"clients"`
}

type VariablesHistoryEntry struct {
	AtMs    int64            `json:"at_ms"`
	Changes []VariableChange `json:"changes"`
	Written []string         `json:"written"`
}

var variableClients = []string{"claude_code", "codex"}

func (v Variable) appliesTo(client string) bool {
	return len(v.Clients) == 0 || slices.Contains(v.Clients, client)
}

func (v Variable) scope() []string {
	out := []string{}
	for _, c := range variableClients {
		if v.appliesTo(c) {
			out = append(out, c)
		}
	}
	return out
}

func validKey(k string) bool {
	for i, r := range k {
		if !(r == '_' || r < 128 && unicode.IsLetter(r) || i > 0 && r >= '0' && r <= '9') {
			return false
		}
	}
	return k != "" && len(k) <= 128
}

func (v Variable) validate() error {
	if !validKey(v.Key) || len(v.Value) > 8192 {
		return errors.New("invalid environment variable: " + v.Key)
	}
	for _, c := range v.Clients {
		if !slices.Contains(variableClients, c) {
			return fmt.Errorf("unknown client for %s: %s", v.Key, c)
		}
	}
	return nil
}

func diffVariables(prev, next []Variable) []VariableChange {
	keys := []string{}
	for _, v := range slices.Concat(prev, next) {
		keys = append(keys, v.Key)
	}
	slices.Sort(keys)
	out := []VariableChange{}
	find := func(l []Variable, k string) *Variable {
		if i := slices.IndexFunc(l, func(v Variable) bool { return v.Key == k }); i >= 0 {
			return &l[i]
		}
		return nil
	}
	for _, k := range slices.Compact(keys) {
		p, n := find(prev, k), find(next, k)
		switch {
		case p == nil:
			out = append(out, VariableChange{k, "added", n.scope()})
		case n == nil:
			out = append(out, VariableChange{k, "removed", []string{}})
		case p.Value != n.Value:
			out = append(out, VariableChange{k, "changed", n.scope()})
		case !slices.Equal(p.scope(), n.scope()):
			out = append(out, VariableChange{k, "scope", n.scope()})
		}
	}
	return out
}

// applied remembers what a variable replaced; before nil means the key did not exist.
type applied struct {
	Before any `json:"before"`
	After  any `json:"after"`
}

// loadLedger reads a stored ledger; an old entry that is a bare string is the written value.
func loadLedger(d *db.DB, key string) map[string]applied {
	out := map[string]applied{}
	v, _ := extconf.GetSetting(d, "global", key)
	o := object(v)
	if o == nil {
		return out
	}
	for _, k := range o.Keys() {
		switch x := o.Get(k).(type) {
		case *extconf.Object:
			if x.Has("after") {
				out[k] = applied{x.Get("before"), x.Get("after")}
			}
		case string:
			out[k] = applied{nil, x}
		}
	}
	return out
}

func storeLedger(d *db.DB, key string, ledger map[string]applied) error {
	o := extconf.NewObject()
	for _, k := range slices.Sorted(maps.Keys(ledger)) {
		o.Set(k, extconf.NewObject("before", ledger[k].Before, "after", ledger[k].After))
	}
	return extconf.PutSetting(d, "global", key, o)
}

// same compares two JSON values ignoring key order.
func same(a, b any) bool {
	decode := func(v any) any {
		var out any
		_ = json.Unmarshal([]byte(extconf.Compact(v)), &out)
		return out
	}
	return reflect.DeepEqual(decode(a), decode(b))
}

// envApply sets the variables in env and restores what dropped ones replaced.
func envApply(env *extconf.Object, ledger map[string]applied, variables []Variable) (map[string]applied, error) {
	next := map[string]applied{}
	for _, v := range variables {
		if err := v.validate(); err != nil {
			return nil, err
		}
		if v.Value == "" {
			continue
		}
		var current any
		if env.Has(v.Key) {
			current = env.Get(v.Key)
		}
		rec := applied{current, v.Value}
		if old, ok := ledger[v.Key]; ok && env.Has(v.Key) && same(current, old.After) {
			rec.Before = old.Before
		}
		env.Set(v.Key, v.Value)
		next[v.Key] = rec
	}
	for _, k := range slices.Sorted(maps.Keys(ledger)) {
		r := ledger[k]
		if _, kept := next[k]; kept || !env.Has(k) || !same(env.Get(k), r.After) {
			continue
		}
		if r.Before != nil {
			env.Set(k, r.Before)
		} else {
			env.Del(k)
		}
	}
	return next, nil
}

// lines is str::lines.
func lines(s string) []string {
	if s == "" {
		return nil
	}
	out := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i := range out {
		out[i] = strings.TrimSuffix(out[i], "\r")
	}
	return out
}

// assign sets (value non nil) or removes a key of [shell_environment_policy.set], line by line.
func assign(source, key string, value *string) string {
	l := lines(source)
	start := slices.IndexFunc(l, func(s string) bool { return trimSpace(s) == "[shell_environment_policy.set]" })
	if start < 0 {
		if value == nil {
			return source
		}
		if len(l) > 0 && l[len(l)-1] != "" {
			l = append(l, "")
		}
		l = append(l, "[shell_environment_policy.set]", key+" = "+quoteTOML(*value))
		return strings.Join(l, "\n") + "\n"
	}
	end := len(l)
	for i := start + 1; i < len(l); i++ {
		if strings.HasPrefix(strings.TrimLeftFunc(l[i], unicode.IsSpace), "[") {
			end = i
			break
		}
	}
	at := -1
	for i := start + 1; i < end; i++ {
		if k, _, ok := strings.Cut(l[i], "="); ok && trimSpace(k) == key {
			at = i
			break
		}
	}
	switch {
	case value != nil && at >= 0:
		l[at] = key + " = " + quoteTOML(*value)
	case value != nil:
		l = slices.Insert(l, end, key+" = "+quoteTOML(*value))
	case at >= 0:
		l = slices.Delete(l, at, at+1)
	}
	return strings.Join(l, "\n") + "\n"
}

func quoteTOML(v string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, c := range v {
		switch c {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if unicode.IsControl(c) {
				fmt.Fprintf(&b, "\\u%04X", c)
			} else {
				b.WriteRune(c)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func codexApply(source string, ledger map[string]applied, variables []Variable) (string, map[string]applied, error) {
	var parsed map[string]any
	if _, err := toml.Decode(source, &parsed); err != nil {
		return "", nil, fmt.Errorf("invalid Codex config.toml: %w", err)
	}
	current := map[string]string{}
	policy, _ := parsed["shell_environment_policy"].(map[string]any)
	set, _ := policy["set"].(map[string]any)
	for _, k := range slices.Sorted(maps.Keys(set)) {
		s, ok := set[k].(string)
		if !ok {
			return "", nil, fmt.Errorf("Codex variable %s is not a string", k)
		}
		current[k] = s
	}
	next := map[string]applied{}
	writes := map[string]*string{}
	matches := func(key string, after any) bool {
		c, ok := current[key]
		a, isString := after.(string)
		return ok == isString && c == a
	}
	for _, v := range variables {
		if err := v.validate(); err != nil {
			return "", nil, err
		}
		if v.Value == "" {
			continue
		}
		var before any
		if c, ok := current[v.Key]; ok {
			before = c
		}
		if old, ok := ledger[v.Key]; ok && matches(v.Key, old.After) {
			before = old.Before
		}
		writes[v.Key] = &v.Value
		next[v.Key] = applied{before, v.Value}
	}
	for k, r := range ledger {
		if _, kept := next[k]; kept || !matches(k, r.After) {
			continue
		}
		writes[k] = nil
		if b, ok := r.Before.(string); ok {
			writes[k] = &b
		}
	}
	out := source
	for _, k := range slices.Sorted(maps.Keys(writes)) {
		out = assign(out, k, writes[k])
	}
	var check map[string]any
	if _, err := toml.Decode(out, &check); err != nil {
		return "", nil, fmt.Errorf("invalid Codex config.toml after update: %w", err)
	}
	return out, next, nil
}

// VariablesSave stores the list and writes it into both clients' settings.
func VariablesSave(d *db.DB, variables []Variable) error {
	for i, v := range variables {
		if err := v.validate(); err != nil {
			return err
		}
		if v.Clients == nil {
			variables[i].Clients = []string{}
		}
	}
	var prev []Variable
	if !getSetting(d, "global", "extension_variables", &prev) {
		prev = nil
	}
	if err := setSetting(d, "global", "extension_variables", variables); err != nil {
		return err
	}
	pick := func(client string) []Variable {
		return slices.DeleteFunc(slices.Clone(variables), func(v Variable) bool { return !v.appliesTo(client) })
	}
	written := []string{}

	stored, _ := extconf.GetSetting(d, "global", "claude_code")
	cfg := object(stored)
	if cfg == nil || cfg.Len() == 0 {
		cfg = object(extconf.OSSPreset())
	}
	before := extconf.Compact(cfg)
	env := object(cfg.Get("env"))
	if env == nil {
		env = extconf.NewObject()
	}
	ledger, err := envApply(env, loadLedger(d, "variables_claude_applied"), pick("claude_code"))
	if err != nil {
		return err
	}
	if env.Len() == 0 {
		cfg.Del("env")
	} else {
		cfg.Set("env", env)
	}
	old, err := extconf.Parse([]byte(before))
	if err != nil {
		return err
	}
	if !same(old, cfg) {
		written = append(written, "claude_code")
	}
	if err := extconf.PutSetting(d, "global", "claude_code", cfg); err != nil {
		return err
	}
	extconf.TrySync(d)
	if err := storeLedger(d, "variables_claude_applied", ledger); err != nil {
		return err
	}

	path, err := extconf.CodexConfigPath()
	if err != nil {
		return err
	}
	source, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	text, codexLedger, err := codexApply(string(source), loadLedger(d, "variables_codex_applied"), pick("codex"))
	if err != nil {
		return err
	}
	if text != string(source) {
		var mode fs.FileMode
		if st, err := os.Stat(path); err == nil {
			mode = st.Mode().Perm()
		}
		if err := atomicWrite(path, text, mode); err != nil {
			return err
		}
		written = append(written, "codex")
	}
	if err := storeLedger(d, "variables_codex_applied", codexLedger); err != nil {
		return err
	}

	if changes := diffVariables(prev, variables); len(changes) > 0 || len(written) > 0 {
		history := append([]VariablesHistoryEntry{{nowMs(), changes, written}}, VariablesHistory(d)...)
		if err := setSetting(d, "global", "variables_history", history[:min(len(history), 50)]); err != nil {
			warn("store variables history", err)
		}
	}
	return nil
}

func VariablesHistory(d *db.DB) []VariablesHistoryEntry {
	var list []VariablesHistoryEntry
	if !getSetting(d, "global", "variables_history", &list) || list == nil {
		return []VariablesHistoryEntry{}
	}
	return list
}
