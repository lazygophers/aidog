package router

import (
	"log/slog"
	"slices"
	"sort"
	"strings"
)

// AutoReviewModel stands in for the requested model of an auto mode review request.
const AutoReviewModel = "aidog-auto-mode-review-haiku"

var tierFamilies = []string{"opus", "sonnet", "haiku", "gpt", "fable"}

type customDef struct {
	name  string
	exact bool
}

type customEntry struct {
	customDef
	chain []string
}

func parseCustomDefs(v []any) []customDef {
	var out []customDef
	for _, item := range v {
		o, _ := item.(map[string]any)
		name, _ := o["name"].(string)
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		valid := len(name) <= 24 && strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789-") == ""
		if !valid || builtinSlots[name] || slices.ContainsFunc(out, func(d customDef) bool { return d.name == name }) {
			slog.Warn("custom_model_slots: invalid, builtin-colliding or duplicate slot name; skipped", "slot", name)
			continue
		}
		out = append(out, customDef{name, o["match"] == "exact"})
	}
	return out
}

func buildCustom(defs []customDef, values any) []customEntry {
	m, _ := values.(map[string]any)
	var out []customEntry
	for _, d := range defs {
		var chain []string
		switch v := m[d.name].(type) {
		case string:
			chain = modelList(v)
		case []any:
			chain = modelList(strs(v)...)
		}
		if len(chain) > 0 {
			out = append(out, customEntry{d, chain})
		}
	}
	// Exact names first, then the longest contains pattern.
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.exact != b.exact {
			return a.exact
		}
		return !a.exact && len(a.name) > len(b.name)
	})
	return out
}

func (d customDef) hits(lower string) bool {
	if d.exact {
		return lower == d.name
	}
	return strings.Contains(lower, d.name)
}

func baseModel(m string) string {
	base, _, _ := strings.Cut(m, "[")
	return base
}

// resolveChain maps the requested model to a platform's chain and says which slot did it.
func resolveChain(m Models, custom []customEntry, model string) ([]string, string) {
	base := baseModel(model)
	lower := strings.ToLower(base)
	for _, e := range custom {
		if e.hits(lower) {
			return slices.Clone(e.chain), "slot-custom:" + e.name
		}
	}
	for i, slot := range [][]string{m.Opus, m.Sonnet, m.Haiku, m.GPT, m.Fable} {
		if strings.Contains(lower, tierFamilies[i]) && len(slot) > 0 {
			return slices.Clone(slot), "slot-" + tierFamilies[i]
		}
	}
	if len(m.Default) > 0 {
		return slices.Clone(m.Default), "slot-default"
	}
	return []string{base}, "passthrough"
}
