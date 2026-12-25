package mgmt

// serde also reads a struct written as a JSON array, fields in declaration order, and an internally
// tagged enum as [tag, fields...]. These commands accept that form as Rust does: it is turned into
// the object form before the command's own decoder runs. The error texts are serde_json's.

import (
	"encoding/json"
	"fmt"
	"strings"
)

// seqForm rewrites the array form of the struct arguments of command name, in place in args.
func seqForm(name string, args any) error {
	o, ok := args.(map[string]any)
	if !ok {
		return nil
	}
	for _, spec := range strings.Fields(seqArgs[name]) {
		arg, typ, _ := strings.Cut(spec, ":")
		v, ok := o[arg]
		if !ok {
			continue
		}
		out, err := fromSeq(v, typ)
		if err != nil {
			return badArg(arg, err.Error())
		}
		o[arg] = out
	}
	return nil
}

// seqRaw is seqForm for an ordered command: only the top level of each argument is rewritten, so
// nested values keep the key order they were written in.
func seqRaw(name string, body []byte) ([]byte, error) {
	var args map[string]json.RawMessage
	if seqArgs[name] == "" || json.Unmarshal(body, &args) != nil {
		return body, nil
	}
	changed := false
	for _, spec := range strings.Fields(seqArgs[name]) {
		arg, typ, _ := strings.Cut(spec, ":")
		var list []json.RawMessage
		if raw := args[arg]; len(raw) == 0 || raw[0] != '[' || json.Unmarshal(raw, &list) != nil || seqStructs[typ] == "" {
			continue
		}
		items := make([]any, len(list))
		for i, item := range list {
			items[i] = item
		}
		o, err := positional(items, seqStructs[typ], "struct "+typ, "fewer elements in array")
		if err != nil {
			return body, badArg(arg, err.Error())
		}
		if args[arg], err = encode(o); err != nil {
			return body, err
		}
		changed = true
	}
	if !changed {
		return body, nil
	}
	return encode(args)
}

// fromSeq converts v of type typ ("T", "[T" list, "{T" map).
func fromSeq(v any, typ string) (any, error) {
	switch typ[0] {
	case '[':
		list, ok := v.([]any)
		if !ok {
			return v, nil
		}
		out := make([]any, len(list))
		for i, x := range list {
			var err error
			if out[i], err = fromSeq(x, typ[1:]); err != nil {
				return nil, err
			}
		}
		return out, nil
	case '{':
		m, ok := v.(map[string]any)
		if !ok {
			return v, nil
		}
		out := map[string]any{}
		for k, x := range m {
			var err error
			if out[k], err = fromSeq(x, typ[1:]); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	if enum, ok := seqEnums[typ]; ok {
		if list, ok := v.([]any); ok {
			if len(list) == 0 {
				return v, nil
			}
			tag, _ := list[0].(string)
			fields, ok := enum.variants[tag]
			if !ok {
				return v, nil // the command's decoder words the unknown tag
			}
			n := len(strings.Fields(fields))
			what := "struct variant " + typ + "::" + strings.ToUpper(tag[:1]) + tag[1:]
			if typ == "ConditionNode" && tag == "leaf" {
				what = "struct ConditionLeaf" // a newtype variant
			}
			o, err := positional(list[1:], fields, what, elements(n)+" in sequence")
			if err != nil {
				return nil, err
			}
			o[enum.tag] = tag
			return nested(o, fields)
		}
		o, ok := v.(map[string]any)
		if !ok {
			return v, nil
		}
		tag, _ := o[enum.tag].(string)
		return nested(o, enum.variants[tag])
	}
	switch v := v.(type) {
	case []any:
		o, err := positional(v, seqStructs[typ], "struct "+typ, "fewer elements in array")
		if err != nil {
			return nil, err
		}
		return nested(o, seqStructs[typ])
	case map[string]any:
		return nested(v, seqStructs[typ])
	}
	return v, nil
}

func elements(n int) string {
	if n == 1 {
		return "1 element"
	}
	return fmt.Sprintf("%d elements", n)
}

// positional names the items of list after the fields; "!" marks a field without a serde default.
func positional(list []any, spec, what, tooLong string) (map[string]any, error) {
	fields := strings.Fields(spec)
	for i := len(list); i < len(fields); i++ {
		if strings.Contains(fields[i], "!") {
			return nil, fmt.Errorf("invalid length %d, expected %s with %s", i, what, elements(len(fields)))
		}
	}
	if len(list) > len(fields) {
		return nil, fmt.Errorf("invalid length %d, expected %s", len(list), tooLong)
	}
	o := map[string]any{}
	for i, x := range list {
		key, _, _ := strings.Cut(fields[i], ":")
		o[strings.TrimSuffix(key, "!")] = x
	}
	return o, nil
}

// nested converts the nested values of an object, on a copy when anything is nested.
func nested(o map[string]any, spec string) (map[string]any, error) {
	out := o
	copied := false
	for _, f := range strings.Fields(spec) {
		key, typ, nested := strings.Cut(f, ":")
		key = strings.TrimSuffix(key, "!")
		v, ok := o[key]
		if !nested || !ok {
			continue
		}
		x, err := fromSeq(v, typ)
		if err != nil {
			return nil, err
		}
		if !copied {
			out, copied = map[string]any{}, true
			for k, v := range o {
				out[k] = v
			}
		}
		out[key] = x
	}
	return out, nil
}
