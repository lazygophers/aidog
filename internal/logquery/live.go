package logquery

// Live platform data: health, quota windows, rate occupancy, alerts, proxy status, daily budget.
// Port of Rust proxy_cmd/{ui_data,proxy_log}.rs.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

// Limiter is the running gateway's rate limiter, nil while there is none.
var Limiter atomic.Pointer[router.Limiter]

var runPort, startedAt atomic.Int64

// MarkStarted records that the gateway listens on port.
func MarkStarted(port int) {
	runPort.Store(int64(port))
	startedAt.Store(nowMs())
}

// 代理状态明细（`proxy_status_detail`）。旧命令 `proxy_status`（bool）保持不变。
//
//tsgen:export
type ProxyStatusDetail struct {
	Running bool `json:"running"`
	// 运行中 = 实际监听端口；未运行 = 已保存的设置端口。
	Port uint16 `json:"port"`
	// 本次启动时刻（unix ms）；未运行 = 0。已运行时长由前端算。
	StartedAtMs int64 `json:"started_at_ms"`
}

func GetProxyStatus(d *db.DB) ProxyStatusDetail {
	if p := runPort.Load(); p != 0 {
		return ProxyStatusDetail{true, uint16(p), startedAt.Load()}
	}
	saved := setting(d, "proxy", "settings", struct{ Port uint16 }{9890}, struct{ Port uint16 }{9890})
	return ProxyStatusDetail{Port: saved.Port}
}

// DailyBudget is the global daily budget, nil when unset.
func DailyBudget(d *db.DB) *float64 {
	v := setting[*float64](d, "budget", "daily", nil, nil)
	if v == nil || *v <= 0 {
		return nil
	}
	return v
}

func SetDailyBudget(d *db.DB, v *float64) error {
	if v != nil && !(*v > 0) {
		return fmt.Errorf("daily budget must be a finite number > 0, got %s", strconv.FormatFloat(*v, 'f', -1, 64))
	}
	return saveSetting(d, "budget", "daily", v)
}

// platformRow is what these views read of a platform.
type platformRow struct {
	id                       uint64
	name, kind, extra        string
	status                   string
	autoDisabledUntil, until int64
}

func platforms(d *db.DB) ([]platformRow, error) {
	return collect(d.Platform.Read, func(rows *sql.Rows) (p platformRow, err error) {
		err = rows.Scan(&p.id, &p.name, &p.kind, &p.extra, &p.status, &p.autoDisabledUntil, &p.until)
		p.kind, p.status = plain(p.kind), plain(p.status)
		return p, err
	}, "SELECT id, name, platform_type, extra, status, auto_disabled_until, expires_at FROM platform WHERE deleted_at = 0 ORDER BY sort_order, created_at")
}

// 平台健康明细（`platform_health_detail`）：`platform_health_state` 行现算 +
// 高峰禁用态从 `platform.extra` 现算（`disable_during_peak` + 命中 peak 窗口）。
// 剩余秒数 = `max(0, until_ms - now) / 1000`，0 = 无冷却 / 已过期。
//
//tsgen:export
type PlatformHealthDetail struct {
	PlatformID int64 `json:"platform_id"`
	// 持久化行 breaker_state == "open"（展示用；准入按请求分组模式现算）。
	BreakerOpen  bool  `json:"breaker_open"`
	BreakerFails int64 `json:"breaker_fails"`
	// 最近一次熔断算出的踢出截止（unix ms；仅快照展示）。
	BreakerUntilMs int64 `json:"breaker_until_ms"`
	// 429 配额冷却剩余秒。
	QuotaCooldownSecs int64 `json:"quota_cooldown_secs"`
	// 额度真查判定冷却剩余秒。
	QuotaVerdictSecs int64 `json:"quota_verdict_secs"`
	// 401/403 鉴权冷却剩余秒。
	AuthCooldownSecs int64 `json:"auth_cooldown_secs"`
	// 402 余额冷却剩余秒。
	BalanceCooldownSecs int64 `json:"balance_cooldown_secs"`
	// 最近一次 connect 失败时刻（unix ms；0 = 无记录）。
	LastConnectFailMs int64 `json:"last_connect_fail_ms"`
	// `disable_during_peak` 开且当前命中 peak 窗口（路由排除中）。
	PeakDisabled bool  `json:"peak_disabled"`
	UpdatedAt    int64 `json:"updated_at"`
}

func PlatformHealth(d *db.DB, platform uint64) (PlatformHealthDetail, error) {
	now := nowMs()
	h := PlatformHealthDetail{PlatformID: int64(platform)}
	wrap := func(err error) (PlatformHealthDetail, error) { return h, fmt.Errorf("platform health detail: %w", err) }
	var state string
	var quota, verdict, auth, balance int64
	err := d.Platform.Read.QueryRow("SELECT breaker_state, breaker_until_ms, quota_cooldown_until_ms, quota_verdict_until_ms, auth_cooldown_until_ms, "+
		"balance_cooldown_until_ms, last_connect_fail_ms, updated_at, breaker_fails FROM platform_health_state WHERE platform_id = ?", h.PlatformID).
		Scan(&state, &h.BreakerUntilMs, &quota, &verdict, &auth, &balance, &h.LastConnectFailMs, &h.UpdatedAt, &h.BreakerFails)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return wrap(err)
	}
	left := func(until int64) int64 { return max(until-now, 0) / 1000 }
	h.BreakerOpen = state == "open"
	h.QuotaCooldownSecs, h.QuotaVerdictSecs, h.AuthCooldownSecs, h.BalanceCooldownSecs = left(quota), left(verdict), left(auth), left(balance)
	var extra, kind string
	err = d.Platform.Read.QueryRow("SELECT extra, platform_type FROM platform WHERE id = ? AND deleted_at = 0", h.PlatformID).Scan(&extra, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return h, nil
	}
	if err != nil {
		return wrap(err)
	}
	var x struct {
		Disable bool `json:"disable_during_peak"`
	}
	if json.Unmarshal([]byte(extra), &x) == nil && x.Disable {
		h.PeakDisabled = router.InWindow(router.PeakFor(d, plain(kind), extra), now, "")
	}
	return h, nil
}

// 平台额度窗口水位（F 板块）。
//
//tsgen:export
type PlatformQuotaWindowLevel struct {
	Key            string  `json:"key"`
	DimensionEntry string  `json:"dimension"`
	ResetMode      string  `json:"reset_mode"`
	Used           float64 `json:"used"`
	Budget         float64 `json:"budget"`
	RemainingRatio float64 `json:"remaining_ratio"`
	ResetsAtMs     int64   `json:"resets_at_ms"`
}

func windowLevels(d *db.DB, platform uint64, extra string) []PlatformQuotaWindowLevel {
	out := []PlatformQuotaWindowLevel{}
	err := router.WindowLevels(d, int64(platform), extra, nowMs(), func(key, dimension, mode string, used, budget float64, resets int64) {
		if mode != "calendar_day" && mode != "calendar_hour" {
			mode = "sliding"
		}
		ratio := 0.0
		if budget > 0 {
			ratio = min(max((budget-used)/budget, 0), 1)
		}
		out = append(out, PlatformQuotaWindowLevel{key, dimension, mode, used, budget, ratio, resets})
	})
	warn("load quota usage", err)
	return out
}

func QuotaWindowLevels(d *db.DB, platform uint64) ([]PlatformQuotaWindowLevel, error) {
	var extra string
	err := d.Platform.Read.QueryRow("SELECT extra FROM platform WHERE id = ? AND deleted_at = 0", int64(platform)).Scan(&extra)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	return windowLevels(d, platform, extra), nil
}

// 平台限频实时占用（F 板块限频行）：extra.rate_limits 内存计数快照。
// 全部为进程内存真实计数，代理从未启动过 → 空列表；代理停止后读最后实例的快照（同 cooldown_snapshot 口径）。
//
//tsgen:export
type PlatformRateOccupancy struct {
	// 桶的模型名；空串 = 平台级桶。
	Model string `json:"model"`
	// 并发在途。
	InFlight int64 `json:"in_flight"`
	// 60 秒滑动窗口内请求数。
	RpmUsed int64 `json:"rpm_used"`
	// 窗口内 token 占用（含预占，settle 修正）。
	TpmUsed int64 `json:"tpm_used"`
}

func RateOccupancy(platform uint64) []PlatformRateOccupancy {
	out := []PlatformRateOccupancy{}
	if lim := Limiter.Load(); lim != nil {
		lim.Snapshot(int64(platform), nowMs(), func(model string, inFlight, rpm, tpm int64) {
			out = append(out, PlatformRateOccupancy{model, inFlight, rpm, tpm})
		})
	}
	// The platform-wide bucket has the empty name, so it sorts first.
	slices.SortFunc(out, func(a, b PlatformRateOccupancy) int { return strings.Compare(a.Model, b.Model) })
	return out
}

type QuotaOverviewItem struct {
	PlatformID   uint64                   `json:"platform_id"`
	PlatformName string                   `json:"platform_name"`
	Tightest     PlatformQuotaWindowLevel `json:"tightest"`
}

// tightest is the first window with the least left, nil without windows.
func tightest(d *db.DB, p platformRow) *PlatformQuotaWindowLevel {
	var best *PlatformQuotaWindowLevel
	for _, l := range windowLevels(d, p.id, p.extra) {
		if best == nil || l.RemainingRatio < best.RemainingRatio {
			best = &l
		}
	}
	return best
}

func QuotaOverview(d *db.DB) ([]QuotaOverviewItem, error) {
	list, err := platforms(d)
	if err != nil {
		return nil, err
	}
	out := []QuotaOverviewItem{}
	for _, p := range list {
		if l := tightest(d, p); l != nil {
			out = append(out, QuotaOverviewItem{p.id, p.name, *l})
		}
	}
	return out, nil
}

type LiveItem struct {
	PlatformID            uint64                     `json:"platform_id"`
	PlatformHealthDetail  PlatformHealthDetail       `json:"health"`
	Windows               []PlatformQuotaWindowLevel `json:"windows"`
	PlatformRateOccupancy []PlatformRateOccupancy    `json:"occupancy"`
}

func PlatformLiveAll(d *db.DB) ([]LiveItem, error) {
	list, err := platforms(d)
	if err != nil {
		return nil, err
	}
	out := []LiveItem{}
	for _, p := range list {
		h, err := PlatformHealth(d, p.id)
		if err != nil {
			return nil, err
		}
		out = append(out, LiveItem{p.id, h, windowLevels(d, p.id, p.extra), RateOccupancy(p.id)})
	}
	return out, nil
}

// AlertItem is not generated: tsgen cannot write a blank doc line as ts-rs did.
type AlertItem struct {
	Kind         string  `json:"kind"`
	Reason       string  `json:"reason"`
	PlatformID   uint64  `json:"platform_id"`
	PlatformName string  `json:"platform_name"`
	Value        float64 `json:"value"`
	UntilMs      int64   `json:"until_ms"`
}

type Alerts struct {
	Count uint32      `json:"count"`
	Items []AlertItem `json:"items"`
}

const quotaAlertRatio = 0.1

func AlertsSummary(d *db.DB) (Alerts, error) {
	now := nowMs()
	list, err := platforms(d)
	if err != nil {
		return Alerts{}, err
	}
	items := []AlertItem{}
	for _, p := range list {
		add := func(kind, reason string, value float64, until int64) {
			items = append(items, AlertItem{kind, reason, p.id, p.name, value, until})
		}
		switch p.status {
		case "disabled": // the user's own choice
			continue
		case "auto_disabled":
			add("offline", "auto_disabled", 0, p.autoDisabledUntil)
			continue
		}
		if p.until > 0 && now >= p.until {
			add("expired", "", 0, p.until)
			continue
		}
		h, err := PlatformHealth(d, p.id)
		if err != nil {
			return Alerts{}, err
		}
		for i, secs := range []int64{h.QuotaCooldownSecs, h.QuotaVerdictSecs, h.AuthCooldownSecs, h.BalanceCooldownSecs} {
			if secs > 0 {
				add("cooldown", []string{"rate_limit", "quota_verdict", "auth", "balance"}[i], float64(secs), now+secs*1000)
			}
		}
		if h.BreakerOpen && h.BreakerUntilMs > now {
			add("breaker", "", float64(h.BreakerFails), h.BreakerUntilMs)
		}
		if h.PeakDisabled {
			add("peak_disabled", "", 0, 0)
		}
		if l := tightest(d, p); l != nil && l.RemainingRatio <= quotaAlertRatio {
			add("quota", l.Key, 1-l.RemainingRatio, l.ResetsAtMs)
		}
	}
	return Alerts{uint32(len(items)), items}, nil
}
