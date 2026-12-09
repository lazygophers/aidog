// 平台行三列（额度 / 限频 / 高峰期）：J2c 设计稿「J2b 平台行」。
// 色义：绿 = 额度，蓝 = 限频，琥珀 = 高峰，红 = 即将用尽 / 超限；颜色之外一律有文字或图标。
import type { TFunction } from "i18next";
import type { PlatformQuotaWindowLevel, PlatformRateOccupancy, PlatformHealthDetail, RateLimitsConfig } from "../../services/api";
import type { TimeWindow } from "../../domains/platforms/defaults";
import { formatMoney, formatNumber } from "../../utils/formatters";
import { formatResetCountdown, tierLabel } from "../../domains/platforms/health";
import type { computeQuotaDisplay, computeManualBudgetDisplay } from "../../domains/platforms/health";
import { wallTimeInTz } from "../../utils/timeWindow";

const compact = (n: number) => formatNumber(n).replace(/\.0(?=[KMB])/, "");
const TRACK = "color-mix(in srgb, var(--foreground) 8%, transparent)";
const WARN_ICON = (
  <svg aria-hidden="true" width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" style={{ flexShrink: 0 }}>
    <path d="M8 2.2l6.2 11H1.8z" /><path d="M8 6.6v3.2M8 11.6h.01" />
  </svg>
);

const CLOCK_ICON = (
  <svg aria-hidden="true" width="12" height="12" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" style={{ flexShrink: 0 }}>
    <circle cx="8" cy="8" r="6" /><path d="M8 4.6V8l2.2 1.4" />
  </svg>
);

function Bar({ pct, color, testId }: { pct: number; color: string; testId?: string }) {
  return (
    <span style={{ display: "block", height: 5, borderRadius: 99, background: TRACK, overflow: "hidden", minWidth: 0 }}>
      <span data-testid={testId} className="aidog-barfill" style={{ display: "block", height: "100%", borderRadius: 99, width: `${Math.max(0, Math.min(100, pct))}%`, background: color }} />
    </span>
  );
}

// ───────────── 额度 ─────────────
export interface QuotaItem {
  id: string;
  label: string;
  /** 已用百分比 0-100；未知（只有余额没有总量）= null */
  usedPct: number | null;
  remainText: string;
  totalText?: string;
  resetText: string;
}

const DIM_KEY: Record<string, [string, string]> = {
  tokens: ["platform.detail.qwTokens", "Tokens"],
  usd: ["platform.detail.qwUsd", "Amount"],
  count: ["platform.detail.qwCount", "Requests"],
};

export function dimLabel(t: TFunction, dim: string): string {
  const [k, fb] = DIM_KEY[dim] ?? [dim, dim];
  return t(k, fb);
}

const MODE_KEY: Record<string, [string, string]> = {
  sliding: ["platform.detail.modeSliding", "Sliding"],
  calendar_day: ["platform.detail.modeCalendarDay", "Calendar day"],
  calendar_hour: ["platform.detail.modeCalendarHour", "Calendar hour"],
};
export function modeLabel(t: TFunction, mode: string): string {
  const [k, fb] = MODE_KEY[mode] ?? [mode, mode];
  return t(k, fb);
}

export function buildQuotaItems(args: {
  t: TFunction;
  quota: ReturnType<typeof computeQuotaDisplay>;
  mb: ReturnType<typeof computeManualBudgetDisplay>;
  windows: PlatformQuotaWindowLevel[];
  currencySymbolMoney: (n: number) => string;
}): QuotaItem[] {
  const { t, quota, mb, windows, currencySymbolMoney } = args;
  const items: QuotaItem[] = [];
  for (const w of windows) {
    const [k, fb] = DIM_KEY[w.dimension] ?? [w.dimension, w.dimension];
    const left = Math.max(0, w.budget - w.used);
    items.push({
      id: `w:${w.key}`,
      label: t(k, fb),
      usedPct: w.budget > 0 ? (w.used / w.budget) * 100 : 0,
      remainText: w.dimension === "usd" ? currencySymbolMoney(left) : formatNumber(left),
      totalText: w.dimension === "usd" ? currencySymbolMoney(w.budget) : formatNumber(w.budget),
      resetText: w.resets_at_ms > 0 ? formatResetCountdown(new Date(w.resets_at_ms).toISOString()) : "",
    });
  }
  for (const tier of quota.tiers) {
    items.push({
      id: `t:${tier.name}`,
      label: tierLabel(tier.name),
      usedPct: 100 - tier.remainPct,
      remainText: tier.remaining != null ? formatNumber(tier.remaining) : `${tier.remainPct.toFixed(0)}%`,
      resetText: formatResetCountdown(tier.resetsAt),
    });
  }
  if (quota.tiers.length === 0 && quota.balanceRemaining != null) {
    const acu = quota.currency === "ACU";
    items.push({
      id: "balance",
      label: t("platform.col.balance", "Balance"),
      usedPct: quota.balanceTotal != null && quota.balanceTotal > 0 ? (1 - quota.balanceRemaining / quota.balanceTotal) * 100 : null,
      remainText: acu ? formatNumber(quota.balanceRemaining) : formatMoney(quota.balanceRemaining),
      totalText: !acu && quota.balanceTotal != null ? formatMoney(quota.balanceTotal) : undefined,
      resetText: "",
    });
  }
  if (items.length === 0 && mb && mb.hasData) {
    items.push({
      id: "manual",
      label: t("platform.detail.budget", "Budget"),
      usedPct: (1 - mb.ratio) * 100,
      remainText: mb.unit === "usd" ? formatMoney(Math.max(0, mb.remaining)) : formatNumber(Math.max(0, mb.remaining)),
      totalText: mb.unit === "usd" ? formatMoney(mb.amount) : formatNumber(mb.amount),
      resetText: "",
    });
  }
  return items;
}

function levelColor(usedPct: number | null): string {
  if (usedPct == null) return "var(--color-success)";
  if (usedPct >= 85) return "var(--color-danger)";
  if (usedPct >= 60) return "var(--color-warning)";
  return "var(--color-success)";
}

export function QuotaCell({ items, t, refreshBtn, manualRemainingTestId }: {
  items: QuotaItem[]; t: TFunction; refreshBtn?: React.ReactNode; manualRemainingTestId?: boolean;
}) {
  if (items.length === 0) {
    return <span style={{ fontSize: 14, color: "var(--text-tertiary)" }}>{"—"}</span>;
  }
  // 主角 = 已用比例最高者；未知比例的排最后
  const sorted = [...items].sort((a, b) => (b.usedPct ?? -1) - (a.usedPct ?? -1));
  const main = sorted[0];
  const others = sorted.slice(1);
  const col = levelColor(main.usedPct);
  const hot = main.usedPct != null && main.usedPct >= 85;
  return (
    <span data-testid="row-quota-tier" data-tier={main.id} style={{ display: "flex", flexDirection: "column", gap: 4, minWidth: 0 }}>
      <span style={{ display: "flex", alignItems: "baseline", gap: 6, fontSize: 14, minWidth: 0 }}>
        <span style={{ color: "var(--text-secondary)", whiteSpace: "nowrap" }}>{main.label}</span>
        <span className="num" style={{ fontVariantNumeric: "tabular-nums", whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis", minWidth: 0 }}>
          <span style={{ color: "var(--text-tertiary)" }}>{t("platform.quotaRemainShort", "left")} </span>
          <span data-testid={manualRemainingTestId ? "row-manual-remaining" : undefined} style={{ color: "var(--foreground)", fontWeight: 600 }}>{main.remainText}</span>
          {main.totalText && <span style={{ color: "var(--text-tertiary)" }}>{" / "}{main.totalText}</span>}
        </span>
        <span style={{ marginLeft: "auto", display: "inline-flex", alignItems: "center", gap: 4, color: col, fontWeight: 650, flexShrink: 0 }}>
          {hot && WARN_ICON}
          <span className="num" style={{ fontVariantNumeric: "tabular-nums" }}>{main.usedPct != null ? `${main.usedPct.toFixed(0)}%` : "—"}</span>
          {refreshBtn}
        </span>
      </span>
      <Bar pct={main.usedPct ?? 0} color={col} testId="row-quota-bar" />
      <span style={{ display: "flex", justifyContent: "space-between", gap: 8, fontSize: 14, color: "var(--text-tertiary)", minWidth: 0 }}>
        <span style={{ whiteSpace: "nowrap", display: "inline-flex", alignItems: "center", gap: 4 }}>{CLOCK_ICON}{main.resetText ? t("platform.quotaResetIn", "resets in {{v}}", { v: main.resetText }) : t("platform.quotaNoReset", "no reset")}</span>
        {others.length > 0 && (
          <span style={{ display: "inline-flex", gap: 8, overflow: "hidden", whiteSpace: "nowrap", minWidth: 0 }}>
            {others.filter((o) => o.usedPct != null).slice(0, 2).map((o) => (
              <span key={o.id} data-testid="row-quota-other" className="num" style={{ fontVariantNumeric: "tabular-nums", color: levelColor(o.usedPct) === "var(--color-success)" ? undefined : levelColor(o.usedPct) }}>
                {o.label} {o.usedPct != null ? `${o.usedPct.toFixed(0)}%` : "—"}
              </span>
            ))}
          </span>
        )}
      </span>
    </span>
  );
}

// ───────────── 限频 ─────────────
const RATE_BLUE = "var(--chart-6)";

function fmtCooldown(secs: number): string {
  const s = Math.max(0, Math.round(secs));
  const m = Math.floor(s / 60);
  return m > 0 ? `${m}:${String(s % 60).padStart(2, "0")}` : `${s}s`;
}

export function cooldownSecs(h: PlatformHealthDetail | null): number {
  if (!h) return 0;
  return Math.max(h.quota_cooldown_secs, h.balance_cooldown_secs, h.auth_cooldown_secs, h.quota_verdict_secs);
}

export function RateCell({ limits, occ, health, t }: {
  limits: RateLimitsConfig | undefined; occ: PlatformRateOccupancy[]; health: PlatformHealthDetail | null; t: TFunction;
}) {
  const cd = cooldownSecs(health);
  if (cd > 0) {
    return (
      <span data-testid="row-rate-cooldown" style={{
        display: "flex", flexDirection: "column", gap: 2, padding: "5px 9px", borderRadius: 10, minWidth: 0,
        background: "color-mix(in srgb, var(--color-warning) 12%, transparent)",
        border: "1px solid color-mix(in srgb, var(--color-warning) 35%, transparent)", color: "var(--color-warning)",
      }}>
        <span style={{ display: "inline-flex", alignItems: "center", gap: 5, fontWeight: 650, fontSize: 14 }}>{WARN_ICON}{t("platform.rateCooldown", "Rate-limit cooldown")}</span>
        <span className="num" style={{ fontSize: 14, fontVariantNumeric: "tabular-nums" }}>
          {t("platform.rateCooldownLeft", "{{v}} left", { v: fmtCooldown(cd) })}
          {health && health.breaker_fails > 0 ? ` · ${t("platform.rateCooldownNth", "attempt {{n}}", { n: health.breaker_fails })}` : ""}
        </span>
      </span>
    );
  }
  const base = occ.find((o) => o.model === "") ?? occ[0];
  const rows: { key: string; label: string; used: number; cap: number; text: string }[] = [];
  if (limits?.rpm) rows.push({ key: "rpm", label: "RPM", used: base?.rpm_used ?? 0, cap: limits.rpm, text: `${base?.rpm_used ?? 0}/${limits.rpm}` });
  if (limits?.tpm) rows.push({ key: "tpm", label: "TPM", used: base?.tpm_used ?? 0, cap: limits.tpm, text: `${compact(base?.tpm_used ?? 0)}/${compact(limits.tpm)}` });
  if (limits?.concurrency) rows.push({ key: "cc", label: t("platform.rateConcurrency", "Conc."), used: base?.in_flight ?? 0, cap: limits.concurrency, text: `${base?.in_flight ?? 0}/${limits.concurrency}` });
  if (rows.length === 0) {
    return <span style={{ fontSize: 14, color: "var(--text-tertiary)" }}>{t("platform.rateNone", "No rate limit")}</span>;
  }
  return (
    <span data-testid="row-rate" style={{ display: "flex", flexDirection: "column", gap: 2, minWidth: 0 }}>
      {rows.map((r) => {
        const pct = r.cap > 0 ? (r.used / r.cap) * 100 : 0;
        const col = pct >= 90 ? "var(--color-danger)" : pct >= 70 ? "var(--color-warning)" : RATE_BLUE;
        return (
          <span key={r.key} style={{ display: "grid", gridTemplateColumns: "40px minmax(16px,1fr) auto", alignItems: "center", gap: 6, fontSize: 14 }}>
            <span style={{ color: "var(--text-tertiary)" }}>{r.label}</span>
            <Bar pct={pct} color={col} />
            <span className="num" style={{ fontVariantNumeric: "tabular-nums", color: pct >= 70 ? col : "var(--text-secondary)", fontWeight: pct >= 70 ? 650 : 500, whiteSpace: "nowrap" }}>{r.text}</span>
          </span>
        );
      })}
    </span>
  );
}

// ───────────── 高峰期 ─────────────
export interface PeakInfo {
  state: "none" | "peak" | "off";
  multiplier: number;
  /** 当前时刻（小时，含小数），取首个窗口时区 */
  nowHour: number;
  segments: { from: number; to: number }[];
  /** 高峰中：结束小时；非高峰：下次开始小时 */
  edgeHour: number | null;
  nextMultiplier: number;
}

export function computePeakInfo(windows: TimeWindow[], inPeak: boolean, hitMultiplier: number, nowMs: number): PeakInfo {
  if (!windows || windows.length === 0) {
    const d = new Date(nowMs);
    return { state: "none", multiplier: 1, nowHour: d.getHours() + d.getMinutes() / 60, segments: [], edgeHour: null, nextMultiplier: 1 };
  }
  const w0 = windows[0];
  const wt = wallTimeInTz(nowMs, w0.timezone);
  const nowHour = wt.hour + wt.minute / 60;
  const segments: { from: number; to: number }[] = [];
  for (const w of windows) {
    const s = w.start_hour ?? 0, e = w.end_hour ?? 24;
    if (e > s) segments.push({ from: s, to: e });
    else { segments.push({ from: s, to: 24 }); if (e > 0) segments.push({ from: 0, to: e }); }
  }
  let edge: number | null = null;
  let nextMul = hitMultiplier;
  if (inPeak) {
    const hit = windows.find((w) => { const s = w.start_hour ?? 0, e = w.end_hour ?? 24; return e > s ? nowHour >= s && nowHour < e : nowHour >= s || nowHour < e; });
    edge = hit ? (hit.end_hour ?? 24) % 24 : null;
  } else {
    const sorted = [...windows].sort((a, b) => (a.start_hour ?? 0) - (b.start_hour ?? 0));
    const nxt = sorted.find((w) => (w.start_hour ?? 0) > nowHour) ?? sorted[0];
    edge = nxt ? (nxt.start_hour ?? 0) : null;
    nextMul = nxt?.multiplier ?? 1;
  }
  return { state: inPeak ? "peak" : "off", multiplier: hitMultiplier, nowHour, segments, edgeHour: edge, nextMultiplier: nextMul };
}

export function PeakTimeline({ info, height = 8, ticks = false, nowLabel }: { info: PeakInfo; height?: number; ticks?: boolean; nowLabel?: string }) {
  return (
    <span style={{ display: "block", minWidth: 0, position: "relative", paddingTop: nowLabel ? 20 : 0 }}>
      {nowLabel && (
        <span data-testid="peak-now-label" className="num" style={{ position: "absolute", top: 0, left: `${(info.nowHour / 24) * 100}%`, transform: "translateX(-50%)", fontSize: 14, lineHeight: "16px", fontWeight: 600, fontVariantNumeric: "tabular-nums" }}>{nowLabel}</span>
      )}
      <span style={{ display: "block", position: "relative", height, borderRadius: 99, background: TRACK }}>
        {info.segments.map((s, i) => (
          <span key={i} style={{ display: "block", position: "absolute", top: 0, bottom: 0, left: `${(s.from / 24) * 100}%`, width: `${((s.to - s.from) / 24) * 100}%`, background: "var(--color-warning)", opacity: 0.85, borderRadius: 2 }} />
        ))}
        <span data-testid="peak-now" style={{ display: "block", position: "absolute", top: -3, bottom: -3, left: `${(info.nowHour / 24) * 100}%`, width: 2, background: "var(--foreground)", borderRadius: 1 }} />
      </span>
      {ticks && (
        <span style={{ display: "flex", justifyContent: "space-between", fontSize: 14, color: "var(--text-tertiary)", marginTop: 4 }} className="num">
          {[0, 6, 12, 18, 24].map((h) => <span key={h}>{h}</span>)}
        </span>
      )}
    </span>
  );
}

function hourText(h: number | null): string {
  return h == null ? "" : `${String(h).padStart(2, "0")}:00`;
}

const LOCK_ICON = (
  <svg aria-hidden="true" width="12" height="12" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" style={{ flexShrink: 0 }}>
    <rect x="3" y="7" width="10" height="7" rx="1.6" /><path d="M5.2 7V5a2.8 2.8 0 0 1 5.6 0v2" />
  </svg>
);

export function PeakCell({ info, disableDuringPeak, t }: { info: PeakInfo; disableDuringPeak: boolean; t: TFunction }) {
  if (info.state === "none") {
    return (
      <span data-testid="row-peak" style={{ display: "flex", flexDirection: "column", gap: 4, minWidth: 0 }}>
        <span style={{ fontSize: 14, color: "var(--text-tertiary)", whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" }}>{t("platform.peakNone", "No peak window")}</span>
        <PeakTimeline info={info} />
      </span>
    );
  }
  const peak = info.state === "peak";
  return (
    <span data-testid="row-peak" data-state={info.state} style={{ display: "flex", flexDirection: "column", gap: 3, minWidth: 0 }}>
      <span style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 6, fontSize: 14, minWidth: 0 }}>
        <span style={{
          display: "inline-flex", alignItems: "center", gap: 5, padding: "0 8px", borderRadius: 99, fontWeight: 650, whiteSpace: "nowrap", flexShrink: 0,
          color: peak ? "var(--color-warning)" : "var(--text-secondary)",
          background: peak ? "color-mix(in srgb, var(--color-warning) 14%, transparent)" : TRACK,
          border: `1px solid ${peak ? "color-mix(in srgb, var(--color-warning) 38%, transparent)" : "var(--border)"}`,
        }}>
          {peak && WARN_ICON}
          {peak ? t("platform.peakX", "Peak ×{{x}}", { x: info.multiplier }) : t("platform.peakOff", "Off-peak")}
        </span>
        <span style={{ display: "inline-flex", alignItems: "center", gap: 4, minWidth: 0, overflow: "hidden", color: disableDuringPeak ? "var(--primary)" : "var(--text-tertiary)", whiteSpace: "nowrap", fontWeight: disableDuringPeak ? 650 : 500 }}>
          {LOCK_ICON}<span style={{ overflow: "hidden", textOverflow: "ellipsis" }}>{disableDuringPeak ? t("platform.peakDisableOn", "Disable on") : t("platform.peakDisableOff", "Disable off")}</span>
        </span>
      </span>
      <PeakTimeline info={info} />
      <span style={{ fontSize: 14, color: "var(--text-tertiary)", whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" }}>
        {peak
          ? t("platform.peakEndsAt", "until {{h}}", { h: hourText(info.edgeHour) })
          : t("platform.peakNextAt", "next {{h}} ×{{x}}", { h: hourText(info.edgeHour), x: info.nextMultiplier })}
      </span>
    </span>
  );
}
