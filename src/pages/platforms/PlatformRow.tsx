// PlatformRow — G3 设计稿「平台管理页」行式布局（.scratch/重设计-终稿/5-平台管理页.html）。
// 10 列 grid（稿 .row）：handle 26 / logo 34 / ident 1.35fr / 配额 1fr / 今日 74 / 成功率 62 /
// 延迟 58 / 模型 58 / 最近测速 150 / 操作 108。色一律走主题 token（稿的 #08090A 画布映射
// var(--background) 系），几何（列宽/间距/字号）1:1 按稿。
import { useEffect, useMemo, useState } from "react";
import type { TFunction } from "i18next";
import type { Platform, PlatformUsageStats, PlatformQuota, LastTestResult } from "../../services/api";
import { parseRateLimitsBundle, parseProxyEnabled, parseDisableDuringPeak } from "../../services/api";
import { useProxyConfigured } from "../../domains/platforms/proxyConfig";
import { formatNumber, formatMoney, formatAmount, formatPercent, formatDurationMs, formatRelativeTime, successRate as calcSuccessRate } from "../../utils/formatters";
import { isCurrentlyPeak } from "../../utils/timeWindow";
import { ProtocolLogo } from "../../domains/platforms/ProtocolLogo";
import { useProtocolMeta } from "../../domains/platforms/useProtocolMeta";
import { getUnavailablePlatformCodes } from "../../domains/platforms/defaults";
import { onRegistryUpdated } from "../../services/api/pricing";
import { allConfiguredModelValues, computeQuotaDisplay, computeManualBudgetDisplay, tierLabel, formatResetCountdown, formatResetClock } from "../../domains/platforms/health";
import {
  DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem,
} from "@/components/ui/dropdown-menu";
import { useDisplayCurrency } from "../../utils/displayCurrency";
import { useBalanceCurrencies } from "../../utils/balanceCurrency";

// 行 grid 列宽模板与窄屏收列规则见 globals.css 的 .prow-grid（行外层 .prow-c 是容器，随卡片宽度而非视口宽度）。

/** 未分组段列头（稿 .cols），与行 grid 同列宽。 */
export function PlatformRowCols({ t, riseDelay }: { t: TFunction; riseDelay?: number }) {
  return (
    <div className="prow-c"><div data-testid="platform-row-cols" className={`prow-grid${riseDelay != null ? " aidog-anim-rise" : ""}`}
      style={{
      display: "grid", gap: 10,
      padding: "0 14px 0 8px", fontSize: 14, color: "var(--text-tertiary)", letterSpacing: "0.02em",
      ...(riseDelay != null ? { animationDelay: `${riseDelay}ms` } : {}),
    }}>
      <span /><span />
      <span>{t("platform.col.name", "Platform")}</span>
      <span>{t("platform.col.quota", "Balance / quota")}</span>
      <span style={{ textAlign: "right" }}>{t("platform.col.today", "Today")}</span>
      <span style={{ textAlign: "right" }}>{t("platform.col.successRate", "Success")}</span>
      <span style={{ textAlign: "right" }}>{t("platform.col.latency", "Latency")}</span>
      <span style={{ textAlign: "right" }}>{t("platform.col.models", "Models")}</span>
      <span>{t("platform.col.lastTest", "Last test")}</span>
      <span style={{ textAlign: "right" }}>{t("platform.col.ops", "Actions")}</span>
    </div></div>
  );
}

/** per-group 候选优先级（1-10）数字输入框：失焦/回车提交，clamp 1-10，Esc 还原。列表页行与分组详情成员表共用。 */
export function LevelPriorityInput({ value, onChange, testId, title }: {
  value: number; onChange: (v: number) => void; testId: string; title?: string;
}) {
  const [draft, setDraft] = useState(String(value));
  useEffect(() => { setDraft(String(value)); }, [value]);
  const commit = () => {
    const n = Math.round(Number(draft));
    const clamped = draft.trim() !== "" && Number.isFinite(n) ? Math.min(10, Math.max(1, n)) : value;
    setDraft(String(clamped));
    if (clamped !== value) onChange(clamped);
  };
  return (
    <input data-testid={testId} type="text" inputMode="numeric" title={title} value={draft}
      onChange={(e) => { if (/^-?\d{0,2}$/.test(e.target.value)) setDraft(e.target.value); }}
      onBlur={commit}
      onKeyDown={(e) => {
        if (e.key === "Enter") e.currentTarget.blur();
        else if (e.key === "Escape") { setDraft(String(value)); e.currentTarget.blur(); }
      }}
      onClick={(e) => e.stopPropagation()}
      style={{ width: 26, height: 18, lineHeight: 1, border: "1px solid var(--border)", borderRadius: 4,
        background: "transparent", color: "var(--text-secondary)", cursor: "pointer", fontSize: 14, padding: 0,
        fontFamily: "var(--font-mono, monospace)", textAlign: "center", flexShrink: 0, marginLeft: 2 }} />
  );
}

function hostOf(base_url: string): string {
  try { return new URL(base_url).host; } catch { return base_url; }
}

/** 毫秒戳 → HH:mm（稿 5「自动禁用 · HH:mm 重试」徽标）。 */
function hhmm(ms: number): string {
  const d = new Date(ms);
  return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}

export interface PlatformRowProps {
  platform: Platform;
  usage?: PlatformUsageStats;
  quotaRaw?: PlatformQuota;
  quotaPreferReal?: boolean; // 真查校准标记：命中时配额列优先真实 quota（computeQuotaDisplay 口径）
  lastTest?: LastTestResult;
  manualResult?: "ok" | "fail";
  testing?: boolean;
  /** 稿 5 stagger 入场 delay（ms，封顶 720）；不传不播动画。 */
  riseDelay?: number;
  expanded?: boolean;
  selecting?: boolean;
  selected?: boolean;
  levelPriority?: number;
  /** 身份列底部显示该平台最近一次请求结果（成功/失败 + 原因 + 相对时间，读 last_error / last_error_at）。分组成员表用。 */
  showLastOutcome?: boolean;
  t: TFunction;
  lang: string;
  /** 列 1 插槽：多选 checkbox 或拖拽把手（组内排序把手 / 未分组 pointer 拖拽把手由父级渲染）。 */
  lead?: React.ReactNode;
  onSelect?: () => void;
  onToggleExpanded?: (next: boolean) => void;
  onToggle?: (p: Platform) => void;
  onEdit?: (p: Platform) => void;
  /** 详情全页入口（T2）：与编辑按钮并列显示。 */
  onDetail?: (p: Platform) => void;
  onShare?: (p: Platform) => void;
  onDuplicate?: (p: Platform) => void;
  onViewLogs?: (p: Platform) => void;
  onQuickTest?: (p: Platform) => void;
  /** 自定义测试（ModelTestPanel，含生图测试模式）：⋯ 菜单项；不传不渲染。 */
  onCustomTest?: (p: Platform) => void;
  onDelete?: (id: number) => void;
  onLevelPriorityChange?: (v: number) => void;
  /** 余额手动刷新（放余额条右侧；不传不渲染） */
  onRefreshQuota?: (p: Platform) => void;
  refreshing?: boolean;
}

const STAT_GAP = 10;

function StatCell({ v, l, tone, testId }: { v: string; l: string; tone?: "ok" | "warn" | "dim"; testId?: string }) {
  return (
    <div data-testid={testId} style={{ display: "flex", flexDirection: "column", gap: 1, minWidth: 0 }}>
      <span className="num" style={{
        fontSize: 14, fontWeight: 580, textAlign: "right", fontVariantNumeric: "tabular-nums",
        color: tone === "ok" ? "var(--color-success)" : tone === "warn" ? "var(--color-warning)" : tone === "dim" ? "var(--text-tertiary)" : "var(--foreground)",
      }}>{v}</span>
      <span style={{ fontSize: 14, color: "var(--text-tertiary)", textAlign: "right" }}>{l}</span>
    </div>
  );
}

export function PlatformRow({
  platform: p, usage: u, quotaRaw, quotaPreferReal, lastTest, manualResult, testing, onRefreshQuota, refreshing,
  riseDelay, expanded, selecting, selected, levelPriority, showLastOutcome,
  t, lang, lead, onSelect, onToggleExpanded, onToggle,
  onEdit, onDetail, onShare, onDuplicate, onViewLogs, onQuickTest, onCustomTest, onDelete, onLevelPriorityChange,
}: PlatformRowProps) {
  const dispCur = useDisplayCurrency();
  const [unavailable, setUnavailable] = useState(false);
  useEffect(() => {
    let mounted = true;
    const refresh = () => { void getUnavailablePlatformCodes().then(codes => {
      if (mounted) setUnavailable(codes.includes(p.platform_type));
    }); };
    refresh();
    const off = onRegistryUpdated(refresh, 600);
    return () => { mounted = false; off(); };
  }, [p.platform_type]);
  const { isCpProtocol, defaultModels, peakWindows, holidayCalendar } = useProtocolMeta(p.platform_type, p.extra ?? "", lang);
  // 转发生效模型：显式槽位优先，没配回落 preset 默认。
  const configuredModels = useMemo(() => {
    const explicit = allConfiguredModelValues(p);
    return explicit.length > 0 ? explicit : defaultModels;
  }, [p.models, p.extra, defaultModels]);
  const rateLimitsBundle = useMemo(() => parseRateLimitsBundle(p.extra ?? ""), [p.extra]);
  // 限频徽标计数：平台级 RPM/TPM 配置记 1 窗 + 额度窗口数（稿 5「限频 N 窗口」）。
  const rlBase = rateLimitsBundle.rate_limits;
  const rlConfigured = !!(rlBase && ((rlBase.rpm ?? 0) > 0 || (rlBase.rps ?? 0) > 0 || (rlBase.tpm ?? 0) > 0 || !!rlBase.rules?.some(r => r.enabled !== false)));
  const qwCount = rateLimitsBundle.quota_windows?.length ?? 0;
  const rlCount = (rlConfigured ? 1 : 0) + qwCount;
  const disableDuringPeak = useMemo(() => parseDisableDuringPeak(p.extra ?? ""), [p.extra]);
  // 「代理」徽标（issue #64 T03）：平台开关开 且 全局代理地址非空才显示（地址空 = 实际直连）。
  const proxyConfigured = useProxyConfigured();
  const showProxyBadge = useMemo(
    () => parseProxyEnabled(p.extra ?? "") && proxyConfigured,
    [p.extra, proxyConfigured],
  );
  const nowMs = Date.now();
  const inPeak = isCurrentlyPeak(peakWindows, nowMs, "", holidayCalendar);
  const hitWin = inPeak ? peakWindows.find(w => isCurrentlyPeak([w], nowMs, "", holidayCalendar)) : undefined;
  // 配额列统一口径：真查校准（quotaPreferReal）→ est 预估 → 无数据。
  const balCcys = useBalanceCurrencies();
  const quota = useMemo(() => computeQuotaDisplay(p, quotaRaw, !!quotaPreferReal, balCcys[String(p.id)]), [p, quotaRaw, quotaPreferReal, balCcys, dispCur]);
  const mb = useMemo(() => computeManualBudgetDisplay(p.manual_budgets), [p.manual_budgets]);
  const sRate = u && u.total_requests > 0 ? calcSuccessRate(u.success_count, u.total_requests) : null;
  const host = hostOf(p.base_url);
  const hasCodingEndpoint = (p.endpoints ?? []).some(ep => ep.coding_plan);
  const status = p.status;
  const enabled = status === "enabled";
  const testOk = manualResult ? manualResult === "ok" : lastTest ? lastTest.success : null;
  const ago = lastTest ? formatRelativeTime(lastTest.created_at) : null;
  const badgeStyle = (fg: string, bg: string, bd: string): React.CSSProperties => ({
    fontSize: 14, fontWeight: 600, borderRadius: 5, padding: "1.5px 6px", whiteSpace: "nowrap", flexShrink: 0,
    color: fg, background: bg, border: `1px solid ${bd}`,
  });

  const iconBtn = (extra?: React.CSSProperties): React.CSSProperties => ({
    width: 24, height: 24, borderRadius: 7, display: "inline-flex", alignItems: "center", justifyContent: "center",
    color: "var(--text-tertiary)", cursor: "pointer", border: "1px solid transparent", background: "transparent",
    transition: "background .15s, color .15s, border-color .15s", ...extra,
  });

  const refreshBtn = onRefreshQuota && (
    <button type="button" data-testid="row-refresh-quota" title={t("platform.quotaRefresh", "Refresh quota")}
      disabled={refreshing} onClick={(e) => { e.stopPropagation(); onRefreshQuota(p); }}
      style={{ border: "none", background: "transparent", padding: 0, cursor: "pointer", color: "var(--text-tertiary)", display: "inline-flex", lineHeight: 0 }}>
      <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor"
        strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round"
        className={refreshing ? "spin" : undefined}>
        <path d="M21 12a9 9 0 1 1-2.64-6.36" />
        <polyline points="21 3 21 9 15 9" />
      </svg>
    </button>
  );

  return (
    <div data-testid="platform-row" data-platform-id={p.id} data-status={status} data-selected={selected ? "true" : undefined}
      className={riseDelay != null ? "prow-c aidog-anim-rise" : "prow-c"}
      style={{
        position: "relative",
        opacity: enabled ? undefined : 0.62,
        ...(riseDelay != null ? { animationDelay: `${Math.min(riseDelay, 720)}ms` } : {}),
        ...(selected ? { background: "var(--accent-subtle)", boxShadow: "inset 2px 0 0 var(--primary)" } : {}),
      }}>
      <div
        onClick={() => { if (!selecting) onToggleExpanded?.(!expanded); }}
        className="aidog-row-hover prow-grid"
        style={{
          display: "grid", alignItems: "center", gap: STAT_GAP,
          padding: "11px 14px 11px 8px", borderBottom: "1px solid var(--border)",
          transition: "background .15s", cursor: "default",
        }}
        onMouseEnter={e => { if (!selected) (e.currentTarget as HTMLElement).style.background = "color-mix(in srgb, var(--foreground) 3%, transparent)"; }}
        onMouseLeave={e => { (e.currentTarget as HTMLElement).style.background = "transparent"; }}
      >
        {/* 列 1：把手 / 多选 checkbox */}
        <span style={{ justifySelf: "center", display: "inline-flex", alignItems: "center" }} onClick={e => e.stopPropagation()}>
          {selecting
            ? (
              <button type="button" role="checkbox" aria-checked={!!selected} data-testid="row-select" tabIndex={0}
                onClick={() => onSelect?.()}
                onKeyDown={(e) => { if (e.key === " " || e.key === "Enter") { e.preventDefault(); onSelect?.(); } }}
                style={{
                  width: 15, height: 15, borderRadius: 4.5, cursor: "pointer", padding: 0,
                  display: "inline-flex", alignItems: "center", justifyContent: "center", lineHeight: 0,
                  border: `1px solid ${selected ? "var(--primary)" : "var(--border)"}`,
                  background: selected ? "var(--primary)" : "transparent",
                  color: selected ? "#fff" : "var(--text-tertiary)",
                }}>
                {selected && (
                  <svg width="9" height="9" viewBox="0 0 10 10" fill="none">
                    <path d="M1.5 5.5L4 8l4.5-6" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
                  </svg>
                )}
              </button>
            )
            : lead}
        </span>
        {/* 列 2：logo + 状态点 */}
        <span style={{ position: "relative", width: 30, height: 30, flexShrink: 0 }}>
          <ProtocolLogo protocol={p.platform_type} size={30} />
          <span data-testid="row-status-dot" title={unavailable ? t("tools.searxFail", "Unavailable") : status}
            style={{
              position: "absolute", top: -3, right: -3, width: 9, height: 9, borderRadius: "50%",
              border: "2px solid var(--background)",
              background: unavailable ? "var(--color-warning)" : enabled ? "var(--color-success)" : status === "auto_disabled" ? "var(--color-danger)" : "var(--color-warning)",
            }} />
        </span>
        {/* 列 3：身份（名 + 徽标 / 协议 · host） */}
        <span style={{ minWidth: 0, display: "flex", flexDirection: "column", gap: 3 }}>
          <span style={{ display: "flex", alignItems: "center", gap: 7, minWidth: 0 }}>
            <span style={{ fontSize: 14, fontWeight: 600, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" }}>{p.name}</span>
            {unavailable && (
              <span data-testid="row-unavailable-badge" style={badgeStyle("var(--color-warning)", "color-mix(in srgb, var(--color-warning) 12%, transparent)", "color-mix(in srgb, var(--color-warning) 35%, transparent)")}>
                {t("tools.searxFail", "Unavailable")}
              </span>
            )}
            {(isCpProtocol || hasCodingEndpoint) && (
              <span style={badgeStyle("var(--color-success)", "color-mix(in srgb, var(--color-success) 12%, transparent)", "color-mix(in srgb, var(--color-success) 32%, transparent)")}>
                {t("platform.codingPlanBadge", "Coding Plan")}
              </span>
            )}
            {p.platform_type === "claude_code" && (
              <span style={badgeStyle("var(--primary)", "var(--accent-subtle)", "color-mix(in srgb, var(--primary) 40%, transparent)")}>
                {t("platform.subBadge", "Subscription")}
              </span>
            )}
            {showProxyBadge && (
              <span data-testid="row-proxy-badge" title={t("platform.useProxyDesc", "Outbound requests of this platform go through the proxy configured in Settings → Proxy.")} style={badgeStyle("var(--text-secondary)", "color-mix(in srgb, var(--foreground) 5%, transparent)", "var(--border)")}>
                {t("platform.proxyBadge", "Proxy")}
              </span>
            )}
            {rlCount > 0 && (
              <span style={badgeStyle("var(--text-secondary)", "color-mix(in srgb, var(--foreground) 5%, transparent)", "var(--border)")}>
                {t("platform.rateLimitBadge", "{{n}} rate windows", { n: rlCount })}
              </span>
            )}
            {disableDuringPeak && inPeak && (
              <span data-testid="row-peak-disabled-badge" style={badgeStyle("var(--color-warning)", "color-mix(in srgb, var(--color-warning) 12%, transparent)", "color-mix(in srgb, var(--color-warning) 35%, transparent)")}>
                {t("platform.peak_disabled_badge", "Peak-disabled")}
              </span>
            )}
            {!disableDuringPeak && hitWin && (
              <span style={badgeStyle("var(--primary)", "color-mix(in srgb, var(--primary) 10%, transparent)", "color-mix(in srgb, var(--primary) 30%, transparent)")}>
                {t("platform.peakX", "Peak ×{{x}}", { x: hitWin.multiplier ?? 1 })}
              </span>
            )}
            {status === "auto_disabled" && (
              <span style={badgeStyle("var(--color-warning)", "color-mix(in srgb, var(--color-warning) 12%, transparent)", "color-mix(in srgb, var(--color-warning) 35%, transparent)")}>
                {p.auto_disabled_until > nowMs
                  ? t("platform.autoDisabledRetry", "Auto-disabled · retry {{time}}", { time: hhmm(p.auto_disabled_until) })
                  : t("platform.autoDisabledBadge", "Auto-disabled")}
              </span>
            )}
            {/* per-group 候选优先级（1-10）：数字输入直改（值域真值源 RouteCandidate.level_priority） */}
            {onLevelPriorityChange && (
              <LevelPriorityInput testId="row-level" title={t("platform.levelPriority", "Candidate priority")}
                value={levelPriority ?? 5} onChange={onLevelPriorityChange} />
            )}
          </span>
          <span style={{ fontSize: 14, color: "var(--text-tertiary)", fontFamily: "var(--font-mono, monospace)", whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" }}>
            {p.platform_type} · {host}
          </span>
          {showLastOutcome && (() => {
            const failed = !!p.last_error;
            const at = failed ? formatRelativeTime(p.last_error_at) : null;
            return (
              <span data-testid="row-last-outcome" data-result={failed ? "fail" : "ok"}
                title={failed ? t("platform.lastErrorHint", "Last failure · {{time}}\n{{error}}").replace("{{time}}", at ?? "-").replace("{{error}}", p.last_error) : undefined}
                style={{ display: "flex", alignItems: "center", gap: 6, minWidth: 0, fontSize: 14, color: failed ? "var(--color-danger)" : "var(--text-tertiary)" }}>
                <span style={{ fontWeight: 600, flexShrink: 0 }}>
                  {failed ? t("platform.lastOutcomeFail", "Failed") : t("platform.lastOutcomeOk", "OK")}
                </span>
                {failed && <span data-testid="row-last-outcome-reason" style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", minWidth: 0 }}>{p.last_error}</span>}
                {at && <span data-testid="row-last-outcome-time" style={{ color: "var(--text-tertiary)", whiteSpace: "nowrap", flexShrink: 0 }}>{at}</span>}
              </span>
            );
          })()}
        </span>
        {/* 列 4：余额 / 配额（coding 档位 / 余额条 / 手动预算，口径同 computeQuotaDisplay） */}
        <span style={{ minWidth: 0, display: "flex", flexDirection: "column", gap: 5 }}>
          {quota.tiers.length > 0 ? (
            quota.tiers.map((tier, i) => {
              const tierColor = tier.level === "danger" ? "var(--color-danger)" : tier.level === "warning" ? "var(--color-warning)" : tier.level === "success" ? "var(--color-success)" : "var(--text-secondary)";
              const countdown = formatResetCountdown(tier.resetsAt);
              const resetClock = formatResetClock(tier.resetsAt);
              return (
                <span key={tier.name} data-testid="row-quota-tier" data-tier={tier.name}
                  title={`${tierLabel(tier.name)} ${t("platform.quotaRemainSuffix", "left")} ${tier.remainPct.toFixed(0)}%${countdown ? ` · ${countdown}` : ""}`}
                  style={{ display: "flex", alignItems: "center", gap: 6, fontSize: 14, color: "var(--text-tertiary)", minWidth: 0 }}>
                  <span style={{ width: 32, flexShrink: 0 }}>{tierLabel(tier.name)}</span>
                  <span style={{ flex: 1, height: 4, borderRadius: 99, background: "color-mix(in srgb, var(--foreground) 7%, transparent)", overflow: "hidden", display: "block" }}>
                    <span style={{ display: "block", height: "100%", borderRadius: 99, width: `${Math.max(0, Math.min(100, tier.remainPct))}%`, background: tierColor }} />
                  </span>
                  <span className="num" style={{ fontVariantNumeric: "tabular-nums", color: tierColor, fontWeight: 600 }}>{tier.remainPct.toFixed(0)}%</span>
                  {resetClock && <span style={{ whiteSpace: "nowrap" }} title={`${t("platform.quotaResetAt", "resets at")} ${resetClock}`}>{resetClock}</span>}
                  {i === 0 && refreshBtn}
                </span>
              );
            })
          ) : quota.balanceRemaining != null ? (
            (() => {
              const isAcu = quota.currency === "ACU";
              const pct = quota.balanceTotal != null && quota.balanceTotal > 0
                ? Math.max(0, Math.min(100, (quota.balanceRemaining / quota.balanceTotal) * 100))
                : null;
              const barColor = p.balance_level === "red" || (pct != null && pct < 15) ? "var(--color-danger)"
                : p.balance_level === "yellow" || (pct != null && pct < 30) ? "var(--color-warning)" : "var(--color-success)";
              return (
                <>
                  <span style={{ display: "flex", justifyContent: "space-between", fontSize: 14, color: "var(--text-secondary)" }}>
                    <span className="num" style={{ color: "var(--foreground)", fontWeight: 560, fontVariantNumeric: "tabular-nums" }}>
                      {isAcu ? formatAmount(quota.balanceRemaining, "") : formatMoney(quota.balanceRemaining)}
                    </span>
                    <span style={{ display: "inline-flex", alignItems: "center", gap: 4 }}>
                      <span className="num" style={{ fontVariantNumeric: "tabular-nums" }}>
                        {quota.balanceTotal != null ? `/ ${formatMoney(quota.balanceTotal)}` : isAcu ? "ACU" : t("platform.col.balance", "Balance")}
                      </span>
                      {refreshBtn}
                    </span>
                  </span>
                  <span style={{ height: 4, borderRadius: 99, background: "color-mix(in srgb, var(--foreground) 7%, transparent)", overflow: "hidden", display: "block" }}>
                    <span data-testid="row-quota-bar" className="aidog-barfill" style={{ display: "block", height: "100%", borderRadius: 99, width: `${pct ?? 0}%`, background: barColor }} />
                  </span>
                </>
              );
            })()
          ) : mb && mb.hasData ? (
            (() => {
              const isUsd = mb.unit === "usd";
              return (
                <>
                  <span style={{ display: "flex", justifyContent: "space-between", fontSize: 14, color: "var(--text-secondary)" }}>
                    <span data-testid="row-manual-remaining" className="num" style={{ color: mb.depleted ? "var(--color-danger)" : "var(--foreground)", fontWeight: 560, fontVariantNumeric: "tabular-nums" }}>
                      {isUsd ? formatMoney(Math.max(0, mb.remaining)) : formatNumber(Math.max(0, mb.remaining))}
                    </span>
                    <span className="num" style={{ fontVariantNumeric: "tabular-nums", color: "var(--text-tertiary)" }}>
                      {isUsd ? `/ ${formatMoney(mb.amount)}` : `/ ${formatNumber(mb.amount)} ${mb.unit === "count" ? t("platform.manualBudgetUnitCountShort", "req") : "tok"}`}
                    </span>
                  </span>
                  <span style={{ height: 4, borderRadius: 99, background: "color-mix(in srgb, var(--foreground) 7%, transparent)", overflow: "hidden", display: "block" }}>
                    <span data-testid="row-quota-bar" className="aidog-barfill" style={{ display: "block", height: "100%", borderRadius: 99, width: `${mb.ratio * 100}%`, background: mb.depleted ? "var(--color-danger)" : mb.ratio < 0.2 ? "var(--color-warning)" : "var(--color-success)" }} />
                  </span>
                </>
              );
            })()
          ) : (
            <span style={{ fontSize: 14, color: "var(--text-tertiary)" }}>—</span>
          )}
        </span>
        {/* 列 5-8：今日 / 成功率 / 延迟 / 模型 */}
        <StatCell testId="row-today-cost" v={u ? formatMoney(u.today_cost) : "—"} l={t("platform.col.today", "Today")} tone={u ? undefined : "dim"} />
        <StatCell v={sRate != null ? formatPercent(sRate, 1) : "—"} l={t("platform.col.successRate", "Success")}
          tone={sRate == null ? "dim" : sRate >= 98 ? "ok" : sRate >= 90 ? "warn" : undefined} />
        <StatCell v={lastTest ? formatDurationMs(lastTest.duration_ms) : "—"} l={t("platform.col.latency", "Latency")} tone={lastTest ? undefined : "dim"} />
        <StatCell testId="row-models-count" v={String(configuredModels.length)} l={t("platform.col.models", "Models")} />

        {/* 列 9：最近测速 */}
        <span data-testid="row-last-test" data-result={testOk == null ? "none" : testOk ? "ok" : "fail"}
          style={{ display: "flex", alignItems: "center", gap: 6, fontSize: 14, color: "var(--text-secondary)", minWidth: 0 }}>
          {testing ? (
            <span style={{ color: "var(--text-tertiary)" }}>{t("status.testing", "Testing…")}</span>
          ) : testOk == null ? (
            <span style={{ color: "var(--text-tertiary)" }}>—</span>
          ) : (
            <>
              <span style={{
                width: 15, height: 15, borderRadius: 5, display: "inline-flex", alignItems: "center", justifyContent: "center",
                flexShrink: 0, fontSize: 14, fontWeight: 700,
                background: testOk ? "color-mix(in srgb, var(--color-success) 15%, transparent)" : "color-mix(in srgb, var(--color-danger) 15%, transparent)",
                color: testOk ? "var(--color-success)" : "var(--color-danger)",
              }}>{testOk ? "✓" : "✕"}</span>
              <span className="num" style={{ fontVariantNumeric: "tabular-nums" }}>
                {testOk ? (lastTest ? formatDurationMs(lastTest.duration_ms) : "") : (lastTest?.status_code ?? t("platform.testFail", "Test failed"))}
              </span>
              {ago && <span style={{ color: "var(--text-tertiary)" }}>{ago}</span>}
            </>
          )}
        </span>
        {/* 列 10：操作（稿 .ops：⚡ 测速 · ✎ 编辑 · ⋯ 菜单 · 启用开关） */}
        <span style={{ display: "flex", alignItems: "center", gap: 3, justifyContent: "flex-end" }} onClick={e => e.stopPropagation()}>
          <button type="button" className="ripple" title={t("platform.quickTest", "Quick Test")} style={iconBtn({ color: "var(--color-warning)" })}
            onClick={() => onQuickTest?.(p)}>
            <svg width="13" height="13" viewBox="0 0 14 14" fill="currentColor"><path d="M8.2 1.2L3 8h3.4l-.8 4.8L11 6H7.4z" /></svg>
          </button>
          <button type="button" className="ripple" title={t("action.edit", "Edit")} style={iconBtn()} onClick={() => onEdit?.(p)}>
            <svg width="13" height="13" viewBox="0 0 14 14" fill="none"><path d="M9.8 1.8l2.4 2.4L5 11.4l-3 .6.6-3z" stroke="currentColor" strokeWidth="1.4" strokeLinejoin="round" /></svg>
          </button>
          {onDetail && <button type="button" className="ripple" data-testid="row-detail-button"
            aria-label={t("platform.detailHint", "View platform details")} title={t("platform.detailHint", "View platform details")} style={iconBtn()} onClick={() => onDetail(p)}>
            <svg width="13" height="13" viewBox="0 0 14 14" fill="none" stroke="currentColor" strokeWidth="1.3" strokeLinecap="round">
              <circle cx="7" cy="7" r="5.2" /><path d="M7 6.4v3.2M7 4.5h.01" />
            </svg>
          </button>}
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <button type="button" data-testid="row-menu" title={t("platform.more", "More")} style={iconBtn()}>
                <svg width="13" height="13" viewBox="0 0 14 14" fill="currentColor"><circle cx="3" cy="7" r="1.3" /><circle cx="7" cy="7" r="1.3" /><circle cx="11" cy="7" r="1.3" /></svg>
              </button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" style={{ minWidth: 142 }}>
              {onViewLogs && <DropdownMenuItem onSelect={() => onViewLogs(p)}>{t("platform.viewLogs", "View Logs")}</DropdownMenuItem>}
              {onCustomTest && <DropdownMenuItem data-testid="row-custom-test" onSelect={() => onCustomTest(p)}>{t("platform.customTest", "Custom Test")}</DropdownMenuItem>}
              {onShare && <DropdownMenuItem onSelect={() => onShare(p)}>{t("platform.share.button", "Share")}</DropdownMenuItem>}
              {onDuplicate && <DropdownMenuItem onSelect={() => onDuplicate(p)}>{t("platform.duplicate", "Duplicate")}</DropdownMenuItem>}
              {onDelete && <DropdownMenuItem style={{ color: "var(--color-danger)" }} onSelect={() => onDelete(p.id)}>{t("platform.deletePlatformMenu", "Delete platform…")}</DropdownMenuItem>}
            </DropdownMenuContent>
          </DropdownMenu>
          <button type="button" role="switch" aria-checked={enabled} data-testid="row-toggle" data-state={enabled ? "on" : "off"}
            title={enabled ? t("platform.disable", "Disable") : t("platform.enable", "Enable")}
            onClick={() => onToggle?.(p)}
            style={{
              width: 32, height: 19, borderRadius: 99, position: "relative", cursor: "pointer", flexShrink: 0,
              border: "none", padding: 0,
              background: enabled ? "var(--primary)" : "color-mix(in srgb, var(--foreground) 14%, transparent)",
              transition: "background .18s",
            }}>
            <span style={{
              position: "absolute", top: 2.5, left: 2.5, width: 14, height: 14, borderRadius: "50%",
              background: enabled ? "var(--primary-foreground)" : "var(--text-secondary)",
              transform: enabled ? "translateX(13px)" : undefined, transition: "transform .18s, background .18s", display: "block",
            }} />
          </button>
        </span>
      </div>
      {/* 展开明细（稿 .detail：模型 pills + 限频 / 预算 / 高峰 两栏） */}
      {expanded && (
        <div data-testid="row-detail" style={{
          padding: "14px 18px 16px 66px", borderBottom: "1px solid var(--border)",
          background: "color-mix(in srgb, var(--foreground) 1.5%, transparent)",
          display: "grid", gridTemplateColumns: "1.5fr 1fr", gap: 26,
        }}>
          <div>
            <h4 style={{ fontSize: 14, fontWeight: 600, color: "var(--text-tertiary)", letterSpacing: "0.02em", margin: "0 0 9px" }}>
              {t("platform.detail.models", "Models ({{n}})", { n: configuredModels.length })}
            </h4>
            <div style={{ display: "flex", flexWrap: "wrap", gap: 6 }}>
              {configuredModels.slice(0, 12).map((m, i) => (
                <span key={m} style={{
                  fontSize: 14, padding: "3px 9px", borderRadius: 6, color: "var(--text-secondary)",
                  background: "var(--secondary)", border: "1px solid var(--border)",
                  ...(i === 0 ? { color: "var(--primary)", borderColor: "color-mix(in srgb, var(--primary) 40%, transparent)", background: "var(--accent-subtle)" } : {}),
                }}>{m}</span>
              ))}
              {configuredModels.length > 12 && (
                <span style={{ fontSize: 14, color: "var(--text-tertiary)", alignSelf: "center" }}>+{configuredModels.length - 12}</span>
              )}
              {configuredModels.length === 0 && <span style={{ fontSize: 14, color: "var(--text-tertiary)" }}>—</span>}
            </div>
          </div>
          <div>
            <h4 style={{ fontSize: 14, fontWeight: 600, color: "var(--text-tertiary)", letterSpacing: "0.02em", margin: "0 0 9px" }}>
              {t("platform.detail.limits", "Rate limits & budgets")}
            </h4>
            {rlConfigured && (
              <table style={{ width: "100%", borderCollapse: "collapse", fontSize: 14 }}>
                <thead><tr>
                  <th style={{ textAlign: "left", color: "var(--text-tertiary)", fontWeight: 500, padding: "0 8px 6px 0" }}>{t("platform.detail.window", "Window")}</th>
                  <th style={{ textAlign: "left", color: "var(--text-tertiary)", fontWeight: 500, padding: "0 8px 6px 0" }}>RPM</th>
                  {rlBase?.rps != null && <th style={{ textAlign: "left", color: "var(--text-tertiary)", fontWeight: 500, padding: "0 8px 6px 0" }}>RPS</th>}
                  <th style={{ textAlign: "left", color: "var(--text-tertiary)", fontWeight: 500, padding: "0 8px 6px 0" }}>TPM</th>
                </tr></thead>
                <tbody>
                  <tr>
                    <td style={{ padding: "5px 8px 5px 0", borderTop: "1px solid var(--border)", color: "var(--foreground)" }}>{t("platform.detail.allDay", "All day")}</td>
                    <td className="num" style={{ padding: "5px 8px 5px 0", borderTop: "1px solid var(--border)", color: "var(--text-secondary)" }}>{rlBase?.rpm ?? "—"}</td>
                    {rlBase?.rps != null && <td className="num" style={{ padding: "5px 8px 5px 0", borderTop: "1px solid var(--border)", color: "var(--text-secondary)" }}>{rlBase.rps}</td>}
                    <td className="num" style={{ padding: "5px 8px 5px 0", borderTop: "1px solid var(--border)", color: "var(--text-secondary)" }}>{rlBase?.tpm != null ? formatNumber(rlBase.tpm) : "—"}</td>
                  </tr>
                </tbody>
              </table>
            )}
            {(rateLimitsBundle.quota_windows?.length ?? 0) > 0 && (
              <table style={{ width: "100%", borderCollapse: "collapse", fontSize: 14, marginTop: 10 }}>
                <thead><tr>
                  <th style={{ textAlign: "left", color: "var(--text-tertiary)", fontWeight: 500, padding: "0 8px 6px 0" }}>{t("platform.detail.quotaWindow", "Quota window")}</th>
                  <th style={{ textAlign: "left", color: "var(--text-tertiary)", fontWeight: 500, padding: "0 8px 6px 0" }}>{t("platform.detail.budget", "Budget")}</th>
                </tr></thead>
                <tbody>
                  {rateLimitsBundle.quota_windows!.map((w, i) => (
                    <tr key={i}>
                      <td style={{ padding: "5px 8px 5px 0", borderTop: "1px solid var(--border)", color: "var(--foreground)" }}>{formatWindowSecs(w.window)}</td>
                      <td className="num" style={{ padding: "5px 8px 5px 0", borderTop: "1px solid var(--border)", color: "var(--text-secondary)" }}>
                        {w.budget_tokens != null ? formatNumber(w.budget_tokens) + " tokens"
                          : w.budget_usd != null ? formatMoney(w.budget_usd)
                          : w.budget_count != null ? formatNumber(w.budget_count) + " " + t("platform.detail.countUnit", "reqs")
                          : w.budget_points != null ? formatNumber(w.budget_points) + " pts" : "—"}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
            {(p.manual_budgets ?? []).length > 0 && (
              <table style={{ width: "100%", borderCollapse: "collapse", fontSize: 14, marginTop: 10 }}>
                <thead><tr>
                  <th style={{ textAlign: "left", color: "var(--text-tertiary)", fontWeight: 500, padding: "0 8px 6px 0" }}>{t("platform.detail.budget", "Budget")}</th>
                  <th style={{ textAlign: "left", color: "var(--text-tertiary)", fontWeight: 500, padding: "0 8px 6px 0" }}>{t("platform.detail.used", "Used")}</th>
                </tr></thead>
                <tbody>
                  {p.manual_budgets.filter(b => b.enabled).map(b => (
                    <tr key={b.id}>
                      <td className="num" style={{ padding: "5px 8px 5px 0", borderTop: "1px solid var(--border)", color: "var(--foreground)" }}>
                        {b.unit === "usd" ? formatMoney(b.amount) : `${formatNumber(b.amount)} ${b.unit === "token" ? "tokens" : t("platform.detail.countUnit", "reqs")}`}
                      </td>
                      <td className="num" style={{ padding: "5px 8px 5px 0", borderTop: "1px solid var(--border)", color: "var(--text-secondary)" }}>
                        {b.unit === "usd" ? formatMoney(b.consumed) : formatNumber(b.consumed)}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
            {rlCount === 0 && (p.manual_budgets ?? []).length === 0 && (
              <span style={{ fontSize: 14, color: "var(--text-tertiary)" }}>—</span>
            )}
            {hitWin && (
              <div style={{ marginTop: 12, fontSize: 14, color: "var(--text-secondary)", display: "flex", alignItems: "center", gap: 7 }}>
                <span style={badgeStyle("var(--primary)", "color-mix(in srgb, var(--primary) 10%, transparent)", "color-mix(in srgb, var(--primary) 30%, transparent)")}>Peak</span>
                {peakWindows.map((w, i) => (
                  <span key={i}>{w.start_hour}–{w.end_hour}{i < peakWindows.length - 1 ? " / " : ""}</span>
                ))}
                · <span style={{ color: "var(--primary)", fontFamily: "var(--font-mono, monospace)", fontWeight: 600 }}>×{hitWin.multiplier ?? 1}</span>
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
}

/** 额度窗口秒数 → 人读（3600→1 小时 / 86400→1 天）。 */
function formatWindowSecs(secs: number): string {
  if (secs % 86400 === 0) return `${secs / 86400} ${secs / 86400 > 1 ? "days" : "day"}`;
  if (secs % 3600 === 0) return `${secs / 3600} ${secs / 3600 > 1 ? "hours" : "hour"}`;
  if (secs % 60 === 0) return `${secs / 60} min`;
  return `${secs}s`;
}
