package billing

import (
	"encoding/json"
	"log/slog"

	"github.com/lazygophers/aidog/internal/db"
	pp "github.com/lazygophers/aidog/internal/db/ent/maindb/platformpreset"
	pt "github.com/lazygophers/aidog/internal/db/ent/platformdb/platform"
	"github.com/lazygophers/aidog/internal/router"
)

// SearchUnits is the reserved tool count carrying a rerank call's billed units.
const SearchUnits = "__search_units"

// Usage is the token counts of one call.
type Usage struct{ Input, Output, CacheRead, CacheWrite, CacheWrite1h int64 }

func (u Usage) total() int64 {
	return u.Input + u.Output + u.CacheRead + u.CacheWrite + u.CacheWrite1h
}

// ToolCount is how often a server tool ran.
type ToolCount struct {
	Name string
	N    int64
}

// Call is what a price depends on.
type Call struct {
	Model, PlatformType, Extra string
	Usage
	// PlatformID and CreatedAt (unix ms) are both needed for peak pricing.
	PlatformID, CreatedAt int64
	Tools                 []ToolCount
}

// Detail is a cost with what it was based on.
type Detail struct {
	Cost       float64
	Source     string
	IsPeak     bool
	Multiplier float64
}

// fallbackPrices are setting pricing/sync, in $ per million tokens.
func fallbackPrices(d *db.DB) (float64, float64) {
	v := struct {
		In  float64 `json:"fallback_input_price"`
		Out float64 `json:"fallback_output_price"`
	}{3, 3}
	router.Setting(d, "pricing", "sync", &v)
	return v.In, v.Out
}

// tokenCost is the price of the tokens before any multiplier.
func tokenCost(u Usage, p Price) float64 {
	return float64(float64(u.Input)*p.Input) +
		float64(float64(u.Output)*p.Output) +
		float64(float64(u.CacheRead)*p.CacheRead) +
		float64(float64(u.CacheWrite)*p.CacheWrite) +
		float64(float64(u.CacheWrite1h)*p.CacheWrite1h)
}

type presetKey string

func presetData(d *db.DB, code string) map[string]any {
	return router.Cached(d, router.CachePresets, presetKey(code), func() (map[string]any, bool) {
		raws, err := d.Main.Reader.PlatformPreset.Query().Where(pp.ID(code), pp.DeletedAt(0)).Select(pp.FieldPresetData).Strings(db.Bg)
		if err != nil || len(raws) == 0 {
			return nil, err == nil
		}
		raw := raws[0]
		return object(parseJSON(raw)), true
	})
}

// toolFee bills server tools by the platform preset's tools_pricing; undeclared tools cost 0.
func toolFee(d *db.DB, code string, counts []ToolCount) float64 {
	var cost float64
	var pricing map[string]any
	read := false
	for _, c := range counts {
		if c.Name == SearchUnits || c.N <= 0 {
			continue
		}
		if !read {
			pricing, read = object(presetData(d, code)["tools_pricing"]), true
		}
		entry := object(pricing[c.Name])
		per := number(entry["per_1000"])
		if per <= 0 {
			slog.Warn("tool call counts without tools_pricing declaration; billed as 0", "tool", c.Name, "platform_type", code)
			continue
		}
		usd := float64(per / 1000 * float64(c.N))
		if entry["currency"] == "CNY" {
			usd /= CNYPerUSD
		}
		cost += usd
	}
	return cost
}

func searchUnits(counts []ToolCount) (n int64) {
	for _, c := range counts {
		if c.Name == SearchUnits {
			n += c.N
		}
	}
	return n
}

// priced is the resolution of a call at time at, and the platform multiplier to apply to it.
func priced(d *db.DB, c Call, windows []router.Window, at int64) (Resolution, bool, float64) {
	in, out := fallbackPrices(d)
	isPeak := router.InWindow(windows, at, c.Model)
	r := Resolve(d, c.PlatformType, c.Model, in, out, c.Input, at, isPeak)
	return r, isPeak, r.Multiplier(router.Multiplier(windows, at, c.Model))
}

// InputPrice orders pay-as-you-go platforms (router.State.Price).
func InputPrice(d *db.DB) func(platformType, model string, now int64, isPeak bool, multiplier float64) float64 {
	return func(platformType, model string, now int64, isPeak bool, multiplier float64) float64 {
		in, out := fallbackPrices(d)
		r := Resolve(d, platformType, model, in, out, 0, now, isPeak)
		return float64(r.Input * r.Multiplier(multiplier))
	}
}

// LogCost prices a finished proxy_log row from the platform's current type and extra.
func LogCost(d *db.DB, c Call) float64 {
	row, err := d.Platform.Reader.Platform.Query().Where(pt.ID(c.PlatformID), pt.DeletedAt(0)).
		Select(pt.FieldPlatformType, pt.FieldExtra).First(db.Bg)
	if err == nil {
		c.Extra = row.Extra
		// Stored as a JSON string by the management commands.
		if json.Unmarshal([]byte(row.PlatformType), &c.PlatformType) != nil {
			c.PlatformType = row.PlatformType
		}
	}
	return EstCost(d, c).Cost
}

// EstCost is the estimated cost of one call in USD.
func EstCost(d *db.DB, c Call) Detail {
	// Pass-through and unknown platforms are not priced: any number would be made up.
	if c.PlatformType == "passthrough" || c.PlatformType == "unknown" {
		return Detail{Source: "unsupported", Multiplier: 1}
	}
	var windows []router.Window
	if c.PlatformID > 0 && c.CreatedAt > 0 {
		windows = router.PeakFor(d, c.PlatformType, c.Extra)
	}
	r, isPeak, mult := priced(d, c, windows, c.CreatedAt)
	if c.CreatedAt <= 0 {
		mult = 1
	}
	units := searchUnits(c.Tools)
	cost := float64(tokenCost(c.Usage, r.Price)*mult) + toolFee(d, c.PlatformType, c.Tools) + r.RequestFee(units)
	source := r.Source
	if r.Unestimable(units) {
		source += "+unestimable"
	}
	return Detail{Cost: cost, Source: source, IsPeak: isPeak, Multiplier: mult}
}
