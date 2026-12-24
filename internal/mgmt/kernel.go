package mgmt

import (
	"errors"
	"fmt"
	"log/slog"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

// KernelSettings is setting kernel/settings: the management switch and the optional credential.
type KernelSettings struct {
	APIEnabled bool   `json:"api_enabled"`
	AuthToken  string `json:"auth_token"`
}

// 测试面板发送结果：真实状态码、耗时、响应正文。
//
//tsgen:export
type ApiTestResult struct {
	Status     uint16 `json:"status"`
	DurationMs uint64 `json:"duration_ms"`
	Body       string `json:"body"`
}

// parseKernelSettings deserialises as serde does the Rust struct: missing fields take the default,
// unknown ones are ignored, a sequence fills the fields in order.
func parseKernelSettings(v any) (KernelSettings, error) {
	s := KernelSettings{APIEnabled: true}
	enabled := func(v any) error {
		b, ok := v.(bool)
		if !ok {
			return errors.New(invalidType(v, "a boolean"))
		}
		s.APIEnabled = b
		return nil
	}
	token := func(v any) error {
		t, ok := v.(string)
		if !ok {
			return errors.New(invalidType(v, "a string"))
		}
		s.AuthToken = t
		return nil
	}
	switch o := v.(type) {
	case map[string]any:
		if f, ok := o["api_enabled"]; ok {
			if err := enabled(f); err != nil {
				return s, err
			}
		}
		if f, ok := o["auth_token"]; ok {
			if err := token(f); err != nil {
				return s, err
			}
		}
	case []any:
		if len(o) > 2 {
			return s, fmt.Errorf("invalid length %d, expected fewer elements in array", len(o))
		}
		for i, set := range []func(any) error{enabled, token}[:len(o)] {
			if err := set(o[i]); err != nil {
				return s, err
			}
		}
	default:
		return s, errors.New(invalidType(v, "struct KernelSettings"))
	}
	return s, nil
}

// LoadKernelSettings reads the settings; none or unreadable means the default.
func LoadKernelSettings(d *db.DB) KernelSettings {
	def := KernelSettings{APIEnabled: true}
	raw, ok := router.RawSetting(d, "kernel", "settings")
	if !ok {
		return def
	}
	v, _ := decodeJSON([]byte(raw))
	s, err := parseKernelSettings(v)
	if err != nil {
		slog.Warn("parse kernel settings failed, using defaults", "error", err)
		return def
	}
	return s
}

func setKernelSettings(d *db.DB, args any) error {
	s, err := parseKernelSettings(Arg(args, "settings"))
	if err != nil {
		return badArg("settings", err.Error())
	}
	b, err := encode(s)
	if err != nil {
		return fmt.Errorf("serialize kernel settings: %w", err)
	}
	if err := db.SetSetting(d, "kernel", "settings", string(b)); err != nil {
		return fmt.Errorf("upsert setting: %w", err)
	}
	router.InvalidateSettings(d)
	return nil
}
