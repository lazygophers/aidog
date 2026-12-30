package aitools

// Token savings reported by rtk, sqz and context-mode.

import (
	"database/sql"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/db"
)

type RtkGainStats struct {
	TotalCommands uint64  `json:"total_commands"`
	TotalInput    uint64  `json:"total_input"`
	TotalOutput   uint64  `json:"total_output"`
	TotalSaved    uint64  `json:"total_saved"`
	AvgSavingsPct float64 `json:"avg_savings_pct"`
}

type SqzStats struct {
	TotalCompressions uint64  `json:"totalCompressions"`
	TokensIn          uint64  `json:"tokensIn"`
	TokensOut         uint64  `json:"tokensOut"`
	TokensSaved       uint64  `json:"tokensSaved"`
	AvgReduction      float64 `json:"avgReduction"`
}

type RtkDaily struct {
	Date         string  `json:"date"`
	Commands     uint64  `json:"commands"`
	InputTokens  uint64  `json:"input_tokens"`
	OutputTokens uint64  `json:"output_tokens"`
	SavedTokens  uint64  `json:"saved_tokens"`
	SavingsPct   float64 `json:"savings_pct"`
}

type SqzDaily struct {
	Date         string  `json:"date"`
	SavedTokens  uint64  `json:"saved_tokens"`
	UsedTokens   *uint64 `json:"used_tokens"`
	Compressions *uint64 `json:"compressions"`
}

type ContextModeStats struct {
	TotalCalls          uint64  `json:"total_calls"`
	KeptOut             uint64  `json:"kept_out"`
	TotalProcessed      uint64  `json:"total_processed"`
	TokensSaved         uint64  `json:"tokens_saved"`
	DollarsSaved        float64 `json:"dollars_saved"`
	TokensSavedLifetime uint64  `json:"tokens_saved_lifetime"`
	DollarsSavedLife    float64 `json:"dollars_saved_lifetime"`
	Sessions            uint64  `json:"sessions"`
}

type contextModeFile struct {
	TotalCalls          uint64  `json:"total_calls"`
	KeptOut             uint64  `json:"kept_out"`
	TotalProcessed      uint64  `json:"total_processed"`
	TokensSaved         uint64  `json:"tokens_saved"`
	DollarsSavedSession float64 `json:"dollars_saved_session"`
	TokensSavedLifetime uint64  `json:"tokens_saved_lifetime"`
	DollarsSavedLife    float64 `json:"dollars_saved_lifetime"`
}

type ContextModeSessionRatio struct {
	SessionID    string  `json:"session_id"`
	ReductionPct float64 `json:"reduction_pct"`
	TokensSaved  uint64  `json:"tokens_saved"`
	TotalCalls   uint64  `json:"total_calls"`
}

type ContextCompressStats struct {
	Rtk         *RtkGainStats     `json:"rtk"`
	Sqz         *SqzStats         `json:"sqz"`
	RtkDaily    []RtkDaily        `json:"rtk_daily"`
	SqzDaily    []SqzDaily        `json:"sqz_daily"`
	ContextMode *ContextModeStats `json:"context_mode"`
}

type CachedContextCompressStats struct {
	Stats     ContextCompressStats `json:"stats"`
	FetchedAt int64                `json:"fetched_at"`
}

const statsCacheKey = "context_compress_stats_cache"

// strict decodes raw into T only when every listed member is there and not null, as serde does.
func strict[T any](raw []byte, keys ...string) (*T, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return nil, false
	}
	for _, k := range keys {
		if v, ok := m[k]; !ok || string(v) == "null" {
			return nil, false
		}
	}
	var v T
	if json.Unmarshal(raw, &v) != nil {
		return nil, false
	}
	return &v, true
}

func member(out string, key string) []byte {
	var m map[string]json.RawMessage
	_ = json.Unmarshal([]byte(out), &m)
	return m[key]
}

func parseRtkDaily(out string) []RtkDaily {
	var raw []json.RawMessage
	days := []RtkDaily{}
	if json.Unmarshal(member(out, "daily"), &raw) != nil {
		return days
	}
	for _, r := range raw {
		d, ok := strict[RtkDaily](r, "date", "commands", "input_tokens", "output_tokens", "saved_tokens", "savings_pct")
		if !ok {
			return []RtkDaily{}
		}
		days = append(days, *d)
	}
	return days
}

// parseSqzGain reads "MM-DD │ … │ 1,234 saved"; a date after today belongs to last year.
func parseSqzGain(out string, today time.Time) []SqzDaily {
	days := []SqzDaily{}
	for _, line := range textLines(out) {
		parts := strings.Split(line, "│")
		if len(parts) < 3 {
			continue
		}
		ms, ds, ok := strings.Cut(trimSpace(parts[0]), "-")
		m, e1 := strconv.ParseUint(ms, 10, 32)
		day, e2 := strconv.ParseUint(ds, 10, 32)
		amount, ok2 := strings.CutSuffix(trimSpace(parts[2]), " saved")
		saved, e3 := strconv.ParseUint(strings.ReplaceAll(trimSpace(amount), ",", ""), 10, 64)
		if !ok || !ok2 || e1 != nil || e2 != nil || e3 != nil {
			continue
		}
		date := time.Date(today.Year(), time.Month(m), int(day), 0, 0, 0, 0, time.UTC)
		if date.Month() != time.Month(m) || date.Day() != int(day) {
			continue
		}
		if date.After(today) {
			if last := date.AddDate(-1, 0, 0); last.Day() == int(day) {
				date = last
			}
		}
		days = append(days, SqzDaily{Date: date.Format("2006-01-02"), SavedTokens: saved})
	}
	return days
}

func sqzDailyFromDB(path string) ([]SqzDaily, bool) {
	if !exists(path) {
		return nil, false
	}
	conn, err := sql.Open("sqlite3", "file:"+path+"?mode=ro")
	if err != nil {
		return nil, false
	}
	defer conn.Close()
	rows, err := conn.Query("SELECT substr(created_at, 1, 10) AS d, SUM(tokens_original), SUM(tokens_original - tokens_compressed), COUNT(*) FROM compression_log GROUP BY d ORDER BY d")
	if err != nil {
		return nil, false
	}
	defer rows.Close()
	out := []SqzDaily{}
	for rows.Next() {
		var date string
		var used, saved, n int64
		if rows.Scan(&date, &used, &saved, &n) != nil {
			return nil, false
		}
		u, c := uint64(max(used, 0)), uint64(n)
		out = append(out, SqzDaily{date, uint64(max(saved, 0)), &u, &c})
	}
	return out, rows.Err() == nil
}

func readContextMode(path string) (*contextModeFile, bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, false, err
	}
	f, ok := strict[contextModeFile](b, "total_calls", "kept_out", "total_processed", "tokens_saved", "dollars_saved_session", "tokens_saved_lifetime", "dollars_saved_lifetime")
	return f, ok, nil
}

func contextModeDir() (string, bool) {
	p, err := homeFile(".claude", "context-mode", "sessions")
	return p, err == nil
}

func contextModeTotals(dir string) *ContextModeStats {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var a ContextModeStats
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".json" || e.Name() == ".json" {
			continue
		}
		f, ok, err := readContextMode(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil
		}
		if !ok {
			continue
		}
		a.Sessions++
		a.TotalCalls += f.TotalCalls
		a.KeptOut += f.KeptOut
		a.TotalProcessed += f.TotalProcessed
		a.TokensSaved += f.TokensSaved
		a.DollarsSaved += f.DollarsSavedSession
		a.TokensSavedLifetime = max(a.TokensSavedLifetime, f.TokensSavedLifetime)
		a.DollarsSavedLife = max(a.DollarsSavedLife, f.DollarsSavedLife)
	}
	if a.Sessions == 0 {
		return nil
	}
	return &a
}

func ContextModeSessions() []ContextModeSessionRatio {
	out := []ContextModeSessionRatio{}
	dir, ok := contextModeDir()
	if !ok {
		return out
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		id, a := strings.CutPrefix(e.Name(), "stats-")
		id, b := strings.CutSuffix(id, ".json")
		if !a || !b {
			continue
		}
		f, ok, _ := readContextMode(filepath.Join(dir, e.Name()))
		if !ok {
			continue
		}
		pct := 0.0
		if f.TotalProcessed > 0 {
			pct = float64(f.KeptOut) / float64(f.TotalProcessed) * 100
		}
		out = append(out, ContextModeSessionRatio{id, math.Round(pct*10) / 10, f.TokensSaved, f.TotalCalls})
	}
	slices.SortFunc(out, func(a, b ContextModeSessionRatio) int { return strings.Compare(a.SessionID, b.SessionID) })
	return out
}

func CompressStats(d *db.DB) ContextCompressStats {
	output := func(name string, args ...string) (string, bool) {
		out, err := cliRun(cmdSpec{name: name, args: args})
		return out, err == nil
	}
	s := ContextCompressStats{RtkDaily: []RtkDaily{}, SqzDaily: []SqzDaily{}}
	if out, ok := output("rtk", "gain", "-d", "--format", "json"); ok {
		s.Rtk, _ = strict[RtkGainStats](member(out, "summary"), "total_commands", "total_input", "total_output", "total_saved", "avg_savings_pct")
		s.RtkDaily = parseRtkDaily(out)
	}
	if out, ok := output("sqz", "stats", "--json"); ok {
		s.Sqz, _ = strict[SqzStats]([]byte(out), "totalCompressions", "tokensIn", "tokensOut", "tokensSaved", "avgReduction")
	}
	var days []SqzDaily
	found := false
	if path, err := homeFile(".sqz", "sessions.db"); err == nil {
		days, found = sqzDailyFromDB(path)
	}
	if found {
		s.SqzDaily = days
	} else if out, ok := output("sqz", "gain", "--days", "3650"); ok {
		now := time.Now().UTC()
		s.SqzDaily = parseSqzGain(out, time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC))
	}
	if dir, ok := contextModeDir(); ok {
		s.ContextMode = contextModeTotals(dir)
	}
	if err := setSetting(d, "global", statsCacheKey, CachedContextCompressStats{s, nowMs()}); err != nil {
		warn("context_compress stats cache store failed", err)
	}
	return s
}

func CompressStatsCached(d *db.DB) *CachedContextCompressStats {
	var c struct {
		Stats     *ContextCompressStats `json:"stats"`
		FetchedAt *int64                `json:"fetched_at"`
	}
	if !getSetting(d, "global", statsCacheKey, &c) || c.Stats == nil || c.FetchedAt == nil {
		return nil
	}
	if c.Stats.RtkDaily == nil {
		c.Stats.RtkDaily = []RtkDaily{}
	}
	if c.Stats.SqzDaily == nil {
		c.Stats.SqzDaily = []SqzDaily{}
	}
	return &CachedContextCompressStats{*c.Stats, *c.FetchedAt}
}
