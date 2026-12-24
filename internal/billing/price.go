// Package billing prices a request and deducts it from a platform's estimates.
// Port of Rust aidog_db/src/price_resolve.rs, aidog_core/src/gateway/billing.rs and estimate/*.rs.
//
// Every product is wrapped in float64() so the compiler cannot fuse it into an FMA: amounts
// have to be bit for bit what Rust computes.
package billing

import (
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

// CNYPerUSD converts CNY priced entries; every stored cost is USD.
const CNYPerUSD = 6.6675

// Price is in USD per token.
type Price struct {
	Input, Output, CacheRead, CacheWrite, CacheWrite1h float64
	Source                                             string
}

// Resolution is the price of one (platform, model).
type Resolution struct {
	Price
	// PeakApplied means the prices already are the peak ones: no platform multiplier on top.
	PeakApplied, SourceCNY bool
	// UnitPrice is set for entries billed per call or per amount (token prices are then 0).
	UnitPrice *float64
	// Divisor is the amount one UnitPrice buys (char 1000, second 1); 0 means per call.
	Divisor float64
}

func (r Resolution) Multiplier(m float64) float64 {
	if r.PeakApplied {
		return 1
	}
	return m
}

// RequestFee is the per call or per amount part. A missing count bills one call, but nothing
// for amounts.
func (r Resolution) RequestFee(units int64) float64 {
	switch {
	case r.UnitPrice == nil:
		return 0
	case r.Divisor == 0:
		return float64(*r.UnitPrice * float64(max(units, 1)))
	case units > 0:
		return float64(*r.UnitPrice*float64(units)) / r.Divisor
	}
	return 0
}

// Unestimable marks an amount billed entry without a count, so its 0 is not read as free.
func (r Resolution) Unestimable(units int64) bool {
	return r.UnitPrice != nil && r.Divisor != 0 && units <= 0
}

func object(v any) map[string]any { m, _ := v.(map[string]any); return m }

func number(v any) float64 { f, _ := v.(float64); return f }

// integer mirrors serde's as_i64: a number written as an integer.
func integer(v any) (int64, bool) {
	f, ok := v.(float64)
	return int64(f), ok && f == math.Trunc(f)
}

// SerdeFloat is serdeFloat for writers of files other tools read.
func SerdeFloat(s string) float64 { return serdeFloat(s) }

// serdeFloat parses a JSON number as serde_json does without its float_roundtrip feature:
// the digits as a u64, then one multiplication or division by a power of ten. Past 2^53 that
// rounds twice and can differ from strconv by one unit in the last place.
func serdeFloat(s string) float64 {
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	mantissa, expText, _ := strings.Cut(strings.ToLower(s), "e")
	whole, frac, _ := strings.Cut(mantissa, ".")
	exp, _ := strconv.Atoi(expText)
	var sig uint64
	full := false
	for i, c := range []byte(whole + frac) {
		d := uint64(c - '0')
		full = full || sig > math.MaxUint64/10 || sig == math.MaxUint64/10 && d > math.MaxUint64%10
		switch {
		case !full:
			sig = sig*10 + d
			if i >= len(whole) {
				exp--
			}
		case i < len(whole):
			exp++
		}
	}
	f := float64(sig)
	for f != 0 {
		if exp >= -308 && exp <= 308 {
			p, _ := strconv.ParseFloat("1e"+strconv.Itoa(max(exp, -exp)), 64)
			if exp >= 0 {
				f = float64(f * p)
			} else {
				f /= p
			}
			break
		}
		if exp > 0 {
			f = math.Inf(1)
			break
		}
		f /= 1e308
		exp += 308
	}
	if neg {
		return -f
	}
	return f
}

func serdeNumbers(v any) any {
	switch x := v.(type) {
	case json.Number:
		return serdeFloat(string(x))
	case map[string]any:
		for k, e := range x {
			x[k] = serdeNumbers(e)
		}
	case []any:
		for i, e := range x {
			x[i] = serdeNumbers(e)
		}
	}
	return v
}

func parseJSON(raw string) any {
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return nil
	}
	return serdeNumbers(v)
}

// ParsePriceData decodes a model_entry's price_data, moving the old flat price keys under "price".
func ParsePriceData(raw string) any {
	v := parseJSON(raw)
	legacyPriceInto(object(v))
	return v
}

var legacyKeys = [][2]string{{"input_cost_per_token", "input"}, {"output_cost_per_token", "output"},
	{"cache_read_input_token_cost", "cache_read"}, {"cache_creation_input_token_cost", "cache_write"}}

func remapUnit(v any) map[string]any {
	out := map[string]any{}
	for _, k := range legacyKeys {
		if x, ok := object(v)[k[0]]; ok {
			out[k[1]] = x
		}
	}
	return out
}

func remapTiers(v any, threshold string) any {
	tiers, ok := v.([]any)
	if !ok {
		return v
	}
	out := make([]any, len(tiers))
	for i, t := range tiers {
		m := remapUnit(t)
		if x, ok := object(t)[threshold]; ok {
			m[threshold] = x
		}
		if x, ok := object(t)["context_tiers"]; ok {
			m["context_tiers"] = remapTiers(x, "min_tokens")
		}
		out[i] = m
	}
	return out
}

func legacyPriceInto(doc map[string]any) {
	if _, has := doc["price"]; has {
		return
	}
	if _, old := doc["input_cost_per_token"]; !old {
		return
	}
	price := remapUnit(doc)
	for k, v := range remapUnit(doc["default_price"]) {
		if _, ok := price[k]; !ok {
			price[k] = v
		}
	}
	if v, ok := doc["peak"]; ok {
		price["peak"] = remapUnit(v)
	}
	if v, ok := doc["context_tiers"]; ok {
		price["context_tiers"] = remapTiers(v, "min_tokens")
	}
	if v, ok := doc["time_tiers"]; ok {
		price["time_tiers"] = remapTiers(v, "start_at")
	}
	for _, k := range legacyKeys {
		delete(doc, k[0])
	}
	for _, k := range []string{"default_price", "peak", "context_tiers", "time_tiers"} {
		delete(doc, k)
	}
	doc["price"] = price
}

// overlay replaces the prices a tier or peak block states.
func (p *Price) overlay(tier map[string]any) {
	for key, dst := range map[string]*float64{"input": &p.Input, "output": &p.Output, "cache_read": &p.CacheRead,
		"cache_write": &p.CacheWrite, "cache_write_1h": &p.CacheWrite1h} {
		if v, ok := tier[key].(float64); ok {
			*dst = v
		}
	}
}

// highest returns the last tier with the highest threshold that is within reached.
func highest(tiers any, key string, reached func(int64) bool) map[string]any {
	var best map[string]any
	var at int64
	list, _ := tiers.([]any)
	for _, t := range list {
		v, ok := integer(object(t)[key])
		if ok && reached(v) && (best == nil || v >= at) {
			best, at = object(t), v
		}
	}
	return best
}

func timeTier(price map[string]any, now int64) map[string]any {
	if now <= 0 {
		return nil
	}
	return highest(price["time_tiers"], "start_at", func(at int64) bool { return at <= now/1000 })
}

var unitDivisors = map[string]float64{"char": 1000, "second": 1, "request": 0, "image": 0, "mp": 0}

// ResolveFrom prices one entry. A nil entry, or one without any price, gets the fallback
// prices, given in $ per million tokens.
func ResolveFrom(pd map[string]any, isPeak bool, fallbackIn, fallbackOut float64, inputTokens, now int64) Resolution {
	fallback := Price{Input: fallbackIn / 1_000_000, Output: fallbackOut / 1_000_000, Source: "fallback"}
	if pd == nil {
		return Resolution{Price: fallback}
	}
	price := object(pd["price"])
	if price["free"] == true {
		return Resolution{Price: Price{Source: "model_entry+free"}}
	}
	isCNY := price["currency"] == "CNY"
	unit, _ := price["unit"].(string)
	if divisor, ok := unitDivisors[unit]; ok {
		if up, ok := price["unit_price"].(float64); ok {
			source := "model_entry+" + unit
			// A time tier's price beats the first unit tier, which beats the entry's own.
			if tier := timeTier(price, now); tier != nil {
				if v, ok := tier["unit_price"].(float64); ok {
					up, source = v, source+"+time"
				}
			} else if list, _ := price["unit_tiers"].([]any); len(list) > 0 {
				if v, ok := object(list[0])["unit_price"].(float64); ok {
					up = v
				}
			}
			if isCNY {
				up /= CNYPerUSD
			}
			return Resolution{Price: Price{Source: source}, SourceCNY: isCNY, UnitPrice: &up, Divisor: divisor}
		}
	}
	p := fallback
	if in, out := number(price["input"]), number(price["output"]); in > 0 || out > 0 {
		p = Price{Input: in, Output: out, CacheRead: number(price["cache_read"]), CacheWrite: number(price["cache_write"]), Source: "model_entry"}
		p.CacheWrite1h = p.CacheWrite
		if v, ok := price["cache_write_1h"].(float64); ok {
			p.CacheWrite1h = v
		}
		// Time tiers first: a later price list carries its own context tiers.
		owner := price
		if tier := timeTier(price, now); tier != nil {
			p.overlay(tier)
			p.Source += "+time"
			owner = tier
		}
		if tier := highest(owner["context_tiers"], "min_tokens", func(min int64) bool { return min <= inputTokens }); tier != nil {
			p.overlay(tier)
			p.Source += "+tier"
		}
	}
	r := Resolution{Price: p}
	if peak := object(price["peak"]); isPeak && (number(peak["input"]) > 0 || number(peak["output"]) > 0) {
		r.Price.overlay(peak)
		r.Source += "+peak"
		r.PeakApplied = true
	}
	// The fallback prices already are USD.
	if r.SourceCNY = isCNY && r.Source != "fallback"; r.SourceCNY {
		for _, v := range []*float64{&r.Input, &r.Output, &r.CacheRead, &r.CacheWrite, &r.CacheWrite1h} {
			*v /= CNYPerUSD
		}
	}
	return r
}

const entryQuery = "SELECT price_data FROM model_entry WHERE deleted_at = 0 AND model_id = ?"

func document(raw string) map[string]any {
	// An unreadable document is still an entry, without a price.
	if pd := object(ParsePriceData(raw)); pd != nil {
		return pd
	}
	return map[string]any{}
}

func priceable(pd map[string]any) bool {
	return ResolveFrom(pd, false, 0, 0, 0, 0).Source != "fallback"
}

// ModelEntry is the cached catalogue entry of (platform type, model), shared: read only.
type ModelEntry struct {
	// Doc is nil when no platform has the model.
	Doc map[string]any
	// MaxOutput is the max_output_tokens column.
	MaxOutput *int64
	// Borrowed marks another platform's entry.
	Borrowed bool
}

// Entry is the platform's own entry, else any platform's, official first
// (model_entry_for_billing, cached as in Rust).
func Entry(d *db.DB, code, model string) ModelEntry {
	return router.Cached(d, router.CacheModelEntries, [2]string{code, model}, func() (e ModelEntry, ok bool) {
		const query = "SELECT max_output_tokens, price_data FROM model_entry WHERE deleted_at = 0 AND model_id = ?"
		var raw string
		err := d.Main.Read.QueryRow(query+" AND platform_code = ?", model, code).Scan(&e.MaxOutput, &raw)
		if errors.Is(err, sql.ErrNoRows) {
			e.Borrowed = true
			err = d.Main.Read.QueryRow(query+" ORDER BY official DESC, platform_code LIMIT 1", model).Scan(&e.MaxOutput, &raw)
		}
		if err != nil {
			return ModelEntry{}, errors.Is(err, sql.ErrNoRows)
		}
		e.Doc = document(raw)
		return e, true
	})
}

// lookup picks the entry to price with (model_entry_for_price): the platform's own when it has a
// price, else the first official priced one, else whatever entry there is (own, or another
// platform's, which mirror platforms without model files rely on). borrowed marks another platform's.
func lookup(d *db.DB, code, model string) (pd map[string]any, borrowed bool) {
	e := Entry(d, code, model)
	pd, borrowed = e.Doc, e.Borrowed && e.Doc != nil
	if pd != nil && !borrowed && priceable(pd) {
		return pd, false
	}
	name := model
	// magpie names models provider/model, except its own groups.
	if provider, rest, ok := strings.Cut(model, "/"); ok && code == "magpie" {
		if provider == "group" {
			return pd, borrowed
		}
		name = rest
	}
	// Rust reads the official entries from the database every time.
	rows, err := d.Main.Read.Query(entryQuery+" AND official != 0 ORDER BY platform_code", name)
	if err != nil {
		return pd, borrowed
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) == nil {
			if official := document(raw); priceable(official) {
				return official, true
			}
		}
	}
	return pd, borrowed
}

// Resolve prices model on the platform type code; now <= 0 skips the time tiers.
func Resolve(d *db.DB, code, model string, fallbackIn, fallbackOut float64, inputTokens, now int64, isPeak bool) Resolution {
	pd, borrowed := lookup(d, code, model)
	r := ResolveFrom(pd, isPeak, fallbackIn, fallbackOut, inputTokens, now)
	if rest, ok := strings.CutPrefix(r.Source, "model_entry"); borrowed && ok {
		r.Source = "official_entry" + rest
	}
	return r
}
