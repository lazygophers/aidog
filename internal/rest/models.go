package rest

import (
	"cmp"
	"encoding/json"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/billing"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/maindb"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/modelentry"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/platformpreset"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/pluginentry"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/pluginpackage"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/predicate"
	"github.com/lazygophers/aidog/internal/extconf"
	"github.com/lazygophers/aidog/internal/platform"
)

// ModelEntry is one catalogue row as the UI reads it.
type ModelEntry struct {
	PlatformCode         string   `json:"platform_code"`
	ModelID              string   `json:"model_id"`
	DisplayName          string   `json:"display_name"`
	CanonicalModel       string   `json:"canonical_model"`
	Family               string   `json:"family"`
	Version              string   `json:"version"`
	Predecessor          string   `json:"predecessor"`
	Capabilities         []string `json:"capabilities"`
	BuiltinToolsExcluded []string `json:"builtin_tools_excluded"`
	MaxInputTokens       *int64   `json:"max_input_tokens"`
	MaxOutputTokens      *int64   `json:"max_output_tokens"`
	ContextWindow        *int64   `json:"context_window"`
	Official             bool     `json:"official"`
	PriceData            string   `json:"price_data"`
	UpdatedAt            int64    `json:"updated_at"`
}

// PlatformPreset is one platform_preset row.
type PlatformPreset struct {
	Code       string `json:"code"`
	PresetData string `json:"preset_data"`
	UpdatedAt  int64  `json:"updated_at"`
}

// ModelEntryGroup is the entries of one canonical model.
type ModelEntryGroup struct {
	CanonicalModel  string       `json:"canonical_model"`
	DisplayName     string       `json:"display_name"`
	PrimaryPlatform string       `json:"primary_platform"`
	Entries         []ModelEntry `json:"entries"`
}

// ModelInfoSnapshot is the model information page in one reply.
type ModelInfoSnapshot struct {
	Groups      []ModelEntryGroup `json:"groups"`
	Platforms   []PlatformPreset  `json:"platforms"`
	PricingOnly []string          `json:"pricing_only"`
	// Bundled is always false: the compiled registry holds no platform.
	Bundled bool `json:"bundled"`
}

func strs(raw string) []string {
	out := []string{}
	if json.Unmarshal([]byte(raw), &out) != nil || out == nil {
		return []string{}
	}
	return out
}

// normalizedPrice rewrites a legacy price shape; anything else keeps its text.
func normalizedPrice(raw string) string {
	old := parse(raw)
	if !strings.Contains(raw, "input_cost_per_token") || old == nil {
		return raw
	}
	before, _ := compact(old)
	after, _ := compact(billing.ParsePriceData(raw))
	if before == after {
		return raw
	}
	return after
}

// liveEntries selects the live model_entry rows.
func liveEntries(d *db.DB, where ...predicate.ModelEntry) *maindb.ModelEntryQuery {
	return d.Main.Reader.ModelEntry.Query().Where(modelentry.DeletedAt(0)).Where(where...)
}

var byModel = []modelentry.OrderOption{modelentry.ByPlatformCode(), modelentry.ByModelID()}

// entries reads the rows of q.
func entries(q *maindb.ModelEntryQuery) ([]ModelEntry, error) {
	rows, err := q.All(db.Bg)
	if err != nil {
		return nil, err
	}
	out := []ModelEntry{}
	for _, r := range rows {
		e := ModelEntry{PlatformCode: r.PlatformCode, ModelID: r.ModelID, CanonicalModel: strings.ToLower(r.CanonicalModel), Family: r.Family,
			Version: r.Version, Predecessor: strings.ToLower(r.Predecessor), Capabilities: strs(r.Capabilities),
			BuiltinToolsExcluded: strs(r.BuiltinToolsExcluded), MaxInputTokens: r.MaxInputTokens, MaxOutputTokens: r.MaxOutputTokens,
			ContextWindow: r.ContextWindow, Official: r.Official, PriceData: r.PriceData, UpdatedAt: r.UpdatedAt, DisplayName: r.DisplayName}
		if e.DisplayName = strings.TrimSpace(e.DisplayName); e.DisplayName == "" {
			e.DisplayName = e.ModelID
		}
		e.PriceData = normalizedPrice(e.PriceData)
		out = append(out, e)
	}
	return out, nil
}

// ModelEntries is model_entry_list.
func ModelEntries(d *db.DB, code *string) ([]ModelEntry, error) {
	if code != nil {
		return entries(liveEntries(d, modelentry.PlatformCode(*code)).Order(byModel...))
	}
	return entries(liveEntries(d).Order(byModel...))
}

func first(es []ModelEntry, err error) (*ModelEntry, error) {
	if err != nil || len(es) == 0 {
		return nil, err
	}
	return &es[0], nil
}

// ModelEntryOf is model_entry_get.
func ModelEntryOf(d *db.DB, code, model string) (*ModelEntry, error) {
	return first(entries(liveEntries(d, modelentry.PlatformCode(code), modelentry.ModelID(model))))
}

// priced returns e with its price document in normal form when that document has a price.
func priced(e ModelEntry) (ModelEntry, bool) {
	pd := billing.ParsePriceData(e.PriceData)
	m, _ := pd.(map[string]any)
	ok := billing.ResolveFrom(m, false, 0, 0, 0, 0).Source != "fallback"
	e.PriceData, _ = compact(pd)
	return e, ok
}

// priceEntry is model_entry_for_price: the platform's own priced entry, else an official one.
func priceEntry(d *db.DB, code, model string) (*ModelEntry, error) {
	original, err := ModelEntryOf(d, code, model)
	if err != nil {
		return nil, err
	}
	own := original != nil
	if !own {
		original, err = first(entries(liveEntries(d, modelentry.ModelID(model)).
			Order(modelentry.ByOfficial(sql.OrderDesc()), modelentry.ByPlatformCode()).Limit(1)))
		if err != nil {
			return nil, err
		}
	}
	var fallback *ModelEntry
	if original != nil {
		e, ok := priced(*original)
		if own && ok {
			return &e, nil
		}
		fallback = &e
	}
	lookup := model
	if prefix, rest, found := strings.Cut(model, "/"); code == "magpie" && found {
		if prefix == "group" {
			return fallback, nil
		}
		lookup = rest
	}
	all, err := entries(liveEntries(d, modelentry.ModelID(lookup)).Order(byModel...))
	if err != nil {
		return nil, err
	}
	for _, e := range all {
		if e, ok := priced(e); e.Official && ok {
			return &e, nil
		}
	}
	return fallback, nil
}

// ModelPrices is model_prices_resolve.
func ModelPrices(d *db.DB, code string, models []string) ([]*ModelEntry, error) {
	out := []*ModelEntry{}
	for _, m := range models {
		e, err := priceEntry(d, code, m)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// disabledCodes are the platform codes of switched off plugin packages.
func disabledCodes(d *db.DB) (map[string]bool, error) {
	codes, err := d.Main.Reader.PluginEntry.Query().Where(pluginentry.Kind("platform"), pluginentry.CodeNEQ(""), func(s *sql.Selector) {
		p := sql.Table(pluginpackage.Table)
		s.Where(sql.In(s.C(pluginentry.FieldPackageID), sql.Select(p.C(pluginpackage.FieldID)).From(p).Where(sql.EQ(p.C(pluginpackage.FieldEnabled), false))))
	}).Select(pluginentry.FieldCode).Strings(db.Bg)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, c := range codes {
		out[c] = true
	}
	return out, nil
}

// presets are the live platform_preset rows of enabled packages, by code.
func presets(d *db.DB, disabled map[string]bool) ([]PlatformPreset, error) {
	rows, err := d.Main.Reader.PlatformPreset.Query().Where(platformpreset.DeletedAt(0)).Order(platformpreset.ByID()).
		Select(platformpreset.FieldPresetData, platformpreset.FieldUpdatedAt).All(db.Bg)
	if err != nil {
		return nil, err
	}
	out := []PlatformPreset{}
	for _, r := range rows {
		if !disabled[r.ID] {
			out = append(out, PlatformPreset{Code: r.ID, PresetData: r.PresetData, UpdatedAt: r.UpdatedAt})
		}
	}
	return out, nil
}

// Snapshot is model_info_snapshot.
func Snapshot(d *db.DB) (*ModelInfoSnapshot, error) {
	disabled, err := disabledCodes(d)
	if err != nil {
		return nil, err
	}
	all, err := ModelEntries(d, nil)
	if err != nil {
		return nil, err
	}
	all = slices.DeleteFunc(all, func(e ModelEntry) bool { return disabled[e.PlatformCode] })
	platforms, err := presets(d, disabled)
	if err != nil {
		return nil, err
	}
	selectable := map[string]bool{}
	for _, p := range platforms {
		selectable[p.Code] = true
	}
	pricingOnly := map[string]bool{}
	for _, e := range all {
		if !selectable[e.PlatformCode] {
			pricingOnly[e.PlatformCode] = true
		}
	}
	slices.SortStableFunc(all, func(a, b ModelEntry) int { return cmp.Compare(a.CanonicalModel, b.CanonicalModel) })
	groups := []ModelEntryGroup{}
	for _, e := range all {
		if n := len(groups); n > 0 && groups[n-1].CanonicalModel == e.CanonicalModel {
			groups[n-1].Entries = append(groups[n-1].Entries, e)
			continue
		}
		groups = append(groups, ModelEntryGroup{CanonicalModel: e.CanonicalModel, Entries: []ModelEntry{e}})
	}
	for i := range groups {
		g := &groups[i]
		sel := func(e ModelEntry) bool { return !pricingOnly[e.PlatformCode] }
		same := func(e ModelEntry) bool { return e.ModelID == g.CanonicalModel }
		for _, want := range []func(ModelEntry) bool{
			func(e ModelEntry) bool { return same(e) && e.Official && sel(e) },
			func(e ModelEntry) bool { return same(e) && sel(e) },
			func(e ModelEntry) bool { return e.Official && sel(e) },
			sel,
			func(e ModelEntry) bool { return e.Official },
			func(ModelEntry) bool { return true },
		} {
			if j := slices.IndexFunc(g.Entries, want); j >= 0 {
				g.PrimaryPlatform, g.DisplayName = g.Entries[j].PlatformCode, g.Entries[j].DisplayName
				break
			}
		}
	}
	only := slices.Sorted(maps.Keys(pricingOnly))
	if only == nil {
		only = []string{}
	}
	return &ModelInfoSnapshot{Groups: groups, Platforms: platforms, PricingOnly: only}, nil
}

// DefaultsJSON is get_defaults_json: the platform presets document.
func DefaultsJSON(d *db.DB) (string, error) {
	disabled, err := disabledCodes(d)
	if err != nil {
		return "", err
	}
	rows, err := presets(d, disabled)
	if err != nil {
		return "", err
	}
	var index struct {
		Stamp int64 `json:"last_updated"`
	}
	if err := json.Unmarshal(platform.RegistryIndex(), &index); err != nil {
		return "", err
	}
	stamp, protocols := index.Stamp, extconf.NewObject()
	for _, p := range rows {
		stamp = max(stamp, p.UpdatedAt/1000)
		if o, ok := ordered(p.PresetData).(*extconf.Object); ok {
			protocols.Set(p.Code, o)
		} else {
			slog.Warn("platform preset json unreadable, protocol skipped", "code", p.Code)
		}
	}
	return extconf.Compact(extconf.NewObject("last_updated", json.Number(strconv.FormatInt(stamp, 10)), "protocols", protocols)), nil
}
