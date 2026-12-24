package mgmt

// Argument extraction and the serde error texts, as Rust http_command.rs.

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Arg is the value of the named argument (lowerCamelCase first, then as written); nil when missing.
func Arg(args any, name string) any {
	o, _ := args.(map[string]any)
	parts := strings.Split(name, "_")
	for i := 1; i < len(parts); i++ {
		if parts[i] != "" {
			parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
		}
	}
	if v, ok := o[strings.Join(parts, "")]; ok {
		return v
	}
	return o[name]
}

// badArg is the 400 rejection for an argument that does not deserialise.
func badArg(name, msg string) error {
	return &Error{400, fmt.Sprintf("invalid args `%s`: %s", name, msg)}
}

// unexpected words a JSON value as serde does.
func unexpected(v any) string {
	switch v := v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean `" + strconv.FormatBool(v) + "`"
	case string:
		return "string " + strconv.Quote(v)
	case []any:
		return "sequence"
	case map[string]any:
		return "map"
	case json.Number:
		if _, err := strconv.ParseInt(v.String(), 10, 64); err == nil {
			return "integer `" + v.String() + "`"
		}
		if _, err := strconv.ParseUint(v.String(), 10, 64); err == nil {
			return "integer `" + v.String() + "`"
		}
		f, _ := v.Float64()
		s := strconv.FormatFloat(f, 'f', -1, 64)
		if !strings.Contains(s, ".") {
			s += ".0"
		}
		return "floating point `" + s + "`"
	}
	return "value"
}

func invalidType(v any, expected string) string {
	return "invalid type: " + unexpected(v) + ", expected " + expected
}

// optionalInt is an Option<i64> argument.
func optionalInt(args any, name string) (*int64, error) {
	v := Arg(args, name)
	if v == nil {
		return nil, nil
	}
	if n, ok := v.(json.Number); ok {
		if i, err := strconv.ParseInt(n.String(), 10, 64); err == nil {
			return &i, nil
		}
		if _, err := strconv.ParseUint(n.String(), 10, 64); err == nil {
			return nil, badArg(name, "invalid value: "+unexpected(v)+", expected i64")
		}
	}
	return nil, badArg(name, invalidType(v, "i64"))
}
