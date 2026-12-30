package platform

// Decoding of command arguments and stored JSON with serde's rules and error texts.

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
)

type serdeDecoder interface{ decodeSerde(v any) error }

// defaulter sets the serde defaults before the present fields are read.
type defaulter interface{ defaults() }

// Decode reads a JSON value (numbers as json.Number) into dst. A struct field tagged serde:"req"
// must be present; a pointer field is an Option.
func Decode(v any, dst any) error { return decodeValue(v, reflect.ValueOf(dst).Elem()) }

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
		if isInteger(v) {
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

func isInteger(n json.Number) bool {
	_, e1 := strconv.ParseInt(n.String(), 10, 64)
	_, e2 := strconv.ParseUint(n.String(), 10, 64)
	return e1 == nil || e2 == nil
}

func invalidType(v any, expected string) error {
	return errors.New("invalid type: " + unexpected(v) + ", expected " + expected)
}

// variant checks a serde unit enum value.
func variant(v any, names []string) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", invalidType(v, "string or map")
	}
	for _, n := range names {
		if s == n {
			return s, nil
		}
	}
	return "", fmt.Errorf("unknown variant `%s`, expected one of `%s`", s, strings.Join(names, "`, `"))
}

func decodeInt(v any, dst reflect.Value) error {
	kind := dst.Kind()
	unsigned := kind == reflect.Uint16 || kind == reflect.Uint32 || kind == reflect.Uint64
	name := map[reflect.Kind]string{reflect.Int32: "i32", reflect.Int64: "i64", reflect.Int: "i64", reflect.Uint16: "u16", reflect.Uint32: "u32", reflect.Uint64: "u64"}[kind]
	n, ok := v.(json.Number)
	if !ok || !isInteger(n) {
		return invalidType(v, name)
	}
	bad := fmt.Errorf("invalid value: %s, expected %s", unexpected(v), name)
	if unsigned {
		u, err := strconv.ParseUint(n.String(), 10, dst.Type().Bits())
		if err != nil {
			return bad
		}
		dst.SetUint(u)
		return nil
	}
	i, err := strconv.ParseInt(n.String(), 10, dst.Type().Bits())
	if err != nil {
		return bad
	}
	dst.SetInt(i)
	return nil
}

func decodeValue(v any, dst reflect.Value) error {
	if d, ok := dst.Addr().Interface().(serdeDecoder); ok {
		return d.decodeSerde(v)
	}
	switch dst.Kind() {
	case reflect.Pointer:
		if v == nil {
			dst.SetZero()
			return nil
		}
		p := reflect.New(dst.Type().Elem())
		if err := decodeValue(v, p.Elem()); err != nil {
			return err
		}
		dst.Set(p)
	case reflect.Interface:
		if v != nil {
			dst.Set(reflect.ValueOf(v))
		}
	case reflect.String:
		s, ok := v.(string)
		if !ok {
			return invalidType(v, "a string")
		}
		dst.SetString(s)
	case reflect.Bool:
		b, ok := v.(bool)
		if !ok {
			return invalidType(v, "a boolean")
		}
		dst.SetBool(b)
	case reflect.Int, reflect.Int32, reflect.Int64, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return decodeInt(v, dst)
	case reflect.Float64:
		n, ok := v.(json.Number)
		f, err := n.Float64()
		if !ok || err != nil || math.IsInf(f, 0) {
			return invalidType(v, "f64")
		}
		dst.SetFloat(f)
	case reflect.Slice:
		a, ok := v.([]any)
		if !ok {
			return invalidType(v, "a sequence")
		}
		s := reflect.MakeSlice(dst.Type(), len(a), len(a))
		for i, x := range a {
			if err := decodeValue(x, s.Index(i)); err != nil {
				return err
			}
		}
		dst.Set(s)
	case reflect.Struct:
		return decodeStruct(v, dst)
	default:
		return fmt.Errorf("unsupported argument type %s", dst.Type())
	}
	return nil
}

func decodeStruct(v any, dst reflect.Value) error {
	o, ok := v.(map[string]any)
	if !ok {
		return invalidType(v, "struct "+dst.Type().Name())
	}
	if d, ok := dst.Addr().Interface().(defaulter); ok {
		d.defaults()
	}
	for i := range dst.NumField() {
		f := dst.Type().Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" || name == "-" || f.Tag.Get("serde") == "-" {
			continue
		}
		x, present := o[name]
		if !present {
			if f.Tag.Get("serde") == "req" {
				return fmt.Errorf("missing field `%s`", name)
			}
			continue
		}
		if err := decodeValue(x, dst.Field(i)); err != nil {
			return err
		}
	}
	return nil
}
