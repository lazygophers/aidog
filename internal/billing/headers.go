package billing

// What the upstream's response headers say about limits left.

import (
	"encoding/json"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb"
	pt "github.com/lazygophers/aidog/internal/db/ent/platformdb/platform"
	"github.com/lazygophers/aidog/internal/router"
)

type rateLimit struct {
	Vendor            string `json:"vendor"`
	RequestsRemaining *int64 `json:"requests_remaining,omitempty"`
	RequestsLimit     *int64 `json:"requests_limit,omitempty"`
	TokensRemaining   *int64 `json:"tokens_remaining,omitempty"`
	TokensLimit       *int64 `json:"tokens_limit,omitempty"`
	ResetsAt          *int64 `json:"resets_at,omitempty"`
	ObservedAt        int64  `json:"observed_at"`
}

func parseRateLimit(h http.Header, now int64) *rateLimit {
	has := func(n string) bool { return len(h.Values(n)) > 0 }
	num := func(n string) *int64 {
		v, err := strconv.ParseInt(strings.TrimSpace(h.Get(n)), 10, 64)
		if err != nil {
			return nil
		}
		return &v
	}
	first := func(a, b string) string {
		if has(a) {
			return h.Get(a)
		}
		return h.Get(b)
	}
	switch {
	case has("anthropic-ratelimit-requests-remaining") || has("anthropic-ratelimit-tokens-remaining"):
		r := &rateLimit{Vendor: "anthropic", ObservedAt: now,
			RequestsRemaining: num("anthropic-ratelimit-requests-remaining"), RequestsLimit: num("anthropic-ratelimit-requests-limit"),
			TokensRemaining: num("anthropic-ratelimit-tokens-remaining"), TokensLimit: num("anthropic-ratelimit-tokens-limit")}
		if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(first("anthropic-ratelimit-requests-reset", "anthropic-ratelimit-tokens-reset"))); err == nil {
			ms := t.UnixMilli()
			r.ResetsAt = &ms
		}
		return r
	case has("x-ratelimit-remaining-requests") || has("x-ratelimit-remaining-tokens"):
		r := &rateLimit{Vendor: "openai", ObservedAt: now,
			RequestsRemaining: num("x-ratelimit-remaining-requests"), RequestsLimit: num("x-ratelimit-limit-requests"),
			TokensRemaining: num("x-ratelimit-remaining-tokens"), TokensLimit: num("x-ratelimit-limit-tokens")}
		// A Go duration with h, m, s and ms units only.
		s := strings.TrimSpace(first("x-ratelimit-reset-requests", "x-ratelimit-reset-tokens"))
		if d, err := time.ParseDuration(s); err == nil && s != "" && s != "0" && !strings.ContainsAny(s, "+-nuµμ") {
			ms := now + int64(math.Round(float64(d)/1e6))
			r.ResetsAt = &ms
		}
		return r
	case has("x-ratelimit-remaining"):
		return &rateLimit{Vendor: "openrouter", ObservedAt: now,
			RequestsRemaining: num("x-ratelimit-remaining"), RequestsLimit: num("x-ratelimit-limit"), ResetsAt: num("x-ratelimit-reset")}
	}
	return nil
}

type unifiedTier struct {
	name  string
	util  float64
	start *int64
}

func unifiedTiers(h http.Header) (out []unifiedTier) {
	read := func(n string) (float64, bool) {
		v, err := strconv.ParseFloat(strings.TrimSpace(h.Get(n)), 64)
		return v, err == nil && !math.IsInf(v, 0) && !math.IsNaN(v)
	}
	for _, w := range []struct {
		header, name string
		cycle        time.Duration
	}{{"5h", "five_hour", 5 * time.Hour}, {"7d", "weekly_limit", 7 * 24 * time.Hour}} {
		util, ok := read("anthropic-ratelimit-unified-" + w.header + "-utilization")
		if !ok || util < 0 {
			continue
		}
		t := unifiedTier{name: w.name, util: min(util*100, 100)}
		if reset, ok := read("anthropic-ratelimit-unified-" + w.header + "-reset"); ok && reset > 0 {
			ms := int64(math.Round(reset * 1000))
			if ms <= 1_000_000_000_000 {
				ms *= 1000
			}
			start := ms - w.cycle.Milliseconds()
			t.start = &start
		}
		out = append(out, t)
	}
	return out
}

// RecordHeaders stores the limits an upstream answer reports for the platform.
func RecordHeaders(d *db.DB, platform int64, h http.Header) {
	if r := parseRateLimit(h, time.Now().UnixMilli()); r != nil {
		if b, err := json.Marshal(r); err == nil {
			record(d, platform, func(u *platformdb.PlatformUpdate) { u.SetRateLimit(string(b)) })
		}
	}
	tiers := unifiedTiers(h)
	if len(tiers) == 0 {
		return
	}
	tx, err := d.Platform.Writer.Tx(db.Bg)
	if err != nil {
		slog.Warn("record subscription windows", "error", err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	row, err := tx.Platform.Query().Where(pt.ID(platform)).Select(pt.FieldEstCodingPlan).First(db.Bg)
	if err != nil {
		slog.Warn("record subscription windows", "error", err)
		return
	}
	plan := parsePlan(row.EstCodingPlan)
	changed := false
	for _, u := range tiers {
		i := slices.IndexFunc(plan.Tiers, func(t tier) bool { return t.Name == u.name })
		var prev tier
		if i >= 0 {
			prev = plan.Tiers[i]
		}
		next := prev
		next.Name, next.Util, next.UtilAtReal, next.TokensSince, next.RequestsSince = u.name, u.util, u.util, 0, 0
		next.HasBase, next.Limit = false, 0
		if next.Unit == "" {
			next.Unit = "tokens"
		}
		if u.start != nil {
			next.WindowStart = *u.start
		}
		// Fit the per-token or per-request coefficient from what was spent since the last reading.
		spent := prev.TokensSince
		if next.Unit == "prompt_count" {
			spent = prev.RequestsSince
		}
		if u.util >= prev.UtilAtReal && spent > 0 {
			if fitted := (u.util - prev.UtilAtReal) / spent; fitted > 0 {
				if next.Unit == "prompt_count" {
					next.PerRequest = fitted
				} else {
					next.PerToken = fitted
				}
			}
		}
		if i >= 0 && math.Abs(next.Util-prev.Util) < 1e-9 && next.WindowStart == prev.WindowStart {
			continue
		}
		changed = true
		if i >= 0 {
			plan.Tiers[i] = next
		} else {
			plan.Tiers = append(plan.Tiers, next)
		}
	}
	if !changed {
		return
	}
	out, err := json.Marshal(plan)
	if err == nil {
		_, err = tx.Platform.Update().Where(pt.ID(platform)).SetEstCodingPlan(string(out)).Save(db.Bg)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		slog.Warn("record subscription windows", "error", err)
	} else {
		appctx.Emit("proxy-log-updated", platform)
	}
	router.InvalidatePlatforms(d)
}

// Depleted returns the first enabled manual budget with nothing left.
func Depleted(d *db.DB, platform int64) (kind, unit string, amount float64, ok bool) {
	raw, found := storedBudgets(d.Platform.Reader.Platform, platform)
	if !found {
		return "", "", 0, false
	}
	now := time.Now().UnixMilli()
	for _, b := range parseBudgets(raw) {
		if !b.Enabled {
			continue
		}
		b.reset(now)
		if b.Amount-b.Consumed <= 0 {
			return b.Kind, b.Unit, b.Amount, true
		}
	}
	return "", "", 0, false
}
