// PlatformRow — J2c「J2b 平台行」：序号 + L 芯片 | 名称与标签 | 额度 / 限频 / 高峰期三列 | 延迟 | 操作；
// 折叠态不出现模型信息，模型只在展开面板的 8 槽位网格里（点格编辑）。≤1360px 折成两行（样式见 prow.css）。
import { useMemo, useRef, useState } from "react";
import type { TFunction } from "i18next";
import type { Platform, PlatformUsageStats, PlatformQuota, LastTestResult } from "../../services/api";
import { parseRateLimitsBundle, parseProxyEnabled, parseDisableDuringPeak } from "../../services/api";
import { useProxyConfigured } from "../../domains/platforms/proxyConfig";
import { formatNumber, formatMoney, formatPercent, formatDurationMs, formatRelativeTime, successRate as calcSuccessRate } from "../../utils/formatters";
import { isCurrentlyPeak, currentPeakMultiplier } from "../../utils/timeWindow";
import { ProtocolLogo } from "../../domains/platforms/ProtocolLogo";
import { useProtocolMeta } from "../../domains/platforms/useProtocolMeta";
import { allConfiguredModelValues, computeQuotaDisplay, computeManualBudgetDisplay } from "../../domains/platforms/health";
import {
  DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem,
} from "@/components/ui/dropdown-menu";
import { useDisplayCurrency } from "../../utils/displayCurrency";
import { withViewTransition } from "../../utils/viewTransition";
import { useBalanceCurrencies } from "../../utils/balanceCurrency";
import "./prow.css";
import { LpChip } from "./LpChip";
import { groupColor } from "./groupColor";
import { SlotGrid } from "./SlotGrid";
import { useRowLive } from "./rowLive";
import { QuotaCell, RateCell, PeakCell, PeakTimeline, buildQuotaItems, computePeakInfo, cooldownSecs, modeLabel } from "./RowMetrics";
import { routingModeDesc, routingModeLabel } from "../../domains/groups/routing";
import type { PlatformModels, RoutingMode } from "../../services/api";
import { LevelPriorityInput } from "./LevelPriorityInput";
export { LevelPriorityInput };

function hostOf(base_url: string): string {
  try { return new URL(base_url).host; } catch { return base_url; }
}

/** 毫秒戳 → HH:mm（稿 5「自动禁用 · HH:mm 重试」徽标）。 */
function hhmm(ms: number): string {
  const d = new Date(ms);
  return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}




/** 平台在某个分组里的档位 L 与路由方式，供芯片、展开面板「各组优先级」、按平台看使用。 */
export interface GroupLp {
  gid: number;
  name: string;
  mode: RoutingMode;
  level: number;
  /** 列表里的显示序号（行首序号、「也在 X #n」），不参与调度。 */
  position: number;
}

/** 分组 / 未分组段列头，与行 grid 同列宽（≤1360px 折成两行时隐藏，由各列自带小标题代替）。 */
export function PlatformRowCols({ t, riseDelay, byPlatform }: { t: TFunction; riseDelay?: number; byPlatform?: boolean }) {
  return (
    <div className="prow2-c"><div data-testid="platform-row-cols" className={`prow2-grid prow2-cols${byPlatform ? " prow2-byplat" : ""}${riseDelay != null ? " aidog-anim-rise" : ""}`}
      style={{ ...(riseDelay != null ? { animationDelay: `${riseDelay}ms` } : {}) }}>
      <span /><span title={t("group.col.lpHint", "Order: the platform's position in the group. L: tier 1–10; higher tiers are used first, same tier follows the order")} style={{ cursor: "help" }}>{byPlatform ? t("group.col.groupLp", "Group · L") : t("group.col.orderLp", "Order · L")}</span>
      <span>{t("platform.col.name", "Platform")}</span>
      <span className="prow2-metrics">
        <span>{t("platform.col.quota", "Quota")}</span>
        <span data-col="rate">{t("platform.col.rate", "Rate limit · used / cap")}</span>
        <span data-col="peak">{t("platform.col.peak", "Peak · 24 h")}</span>
      </span>
      <span style={{ textAlign: "right" }}>{t("platform.col.latency", "Latency")}</span>
      <span />
    </div>
      <div className="prow2-lhint" data-testid="platform-row-lhint" style={{ fontSize: 14, color: "var(--text-tertiary)", padding: "2px 6px 6px 4px" }}>
        {t("group.lp.legend", "L = priority tier (1–10). Higher tiers are tried first; platforms in the same tier follow the list order.")}
      </div></div>
  );
}

export interface PlatformRowProps {
  platform: Platform;
  usage?: PlatformUsageStats;
  quotaRaw?: PlatformQuota;
  quotaPreferReal?: boolean;
  lastTest?: LastTestResult;
  manualResult?: "ok" | "fail";
  testing?: boolean;
  riseDelay?: number;
  expanded?: boolean;
  selecting?: boolean;
  selected?: boolean;
  /** 旧版单一 L 输入（分组详情成员表用）；未传 groupsOf 时退回该输入框。 */
  levelPriority?: number;
  showLastOutcome?: boolean;
  t: TFunction;
  lang: string;
  lead?: React.ReactNode;
  /** 当前分组上下文（组内视图）：序号 + L 芯片 + 角色文字。 */
  currentGid?: number;
  /** 平台所属全部分组（L / 路由方式）：芯片、「各组优先级」、按平台看列表。 */
  groupsOf?: GroupLp[];
  /** 序号下方的角色文字（首选 / 备选 / 分流占比），由分组头按路由方式算好。 */
  roleText?: string;
  /** 按平台看：用「所属分组 · 档位 L」列替代序号。 */
  byPlatform?: boolean;
  onGroupLevelChange?: (gid: number, v: number) => void;
  /** 展开面板槽位格保存（整体覆盖 models）；不传则槽位格只读。 */
  onSaveModels?: (p: Platform, models: PlatformModels) => Promise<void> | void;
  /** 展开面板「高峰期禁用」开关；不传则开关只读（改走平台编辑页）。 */
  onSetDisableDuringPeak?: (p: Platform, next: boolean) => Promise<void> | void;
  onSelect?: () => void;
  onToggleExpanded?: (next: boolean) => void;
  /** 返回 Promise 时，行在其完成前忽略重复点击并标 aria-busy。 */
  onToggle?: (p: Platform) => void | Promise<void>;
  onEdit?: (p: Platform) => void;
  onDetail?: (p: Platform) => void;
  onShare?: (p: Platform) => void;
  onDuplicate?: (p: Platform) => void;
  onViewLogs?: (p: Platform) => void;
  onQuickTest?: (p: Platform) => void;
  onCustomTest?: (p: Platform) => void;
  onDelete?: (id: number) => void;
  onLevelPriorityChange?: (v: number) => void;
  onRefreshQuota?: (p: Platform) => void;
  refreshing?: boolean;
}

const badgeStyle = (fg: string, bg: string, bd: string): React.CSSProperties => ({
  fontSize: 14, fontWeight: 600, borderRadius: 6, padding: "0 6px", whiteSpace: "nowrap", flexShrink: 0,
  color: fg, background: bg, border: `1px solid ${bd}`,
});

function Card({ icon, title, hint, children, testId }: { icon?: React.ReactNode; title: string; hint?: string; children: React.ReactNode; testId?: string }) {
  return (
    <div data-testid={testId} className="prow2-card">
      <div className="prow2-card-h">
        <b style={{ fontWeight: 650, display: "inline-flex", alignItems: "center", gap: 6, minWidth: 0 }}>{icon}<span style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{title}</span></b>
        {hint && <span style={{ color: "var(--text-tertiary)", whiteSpace: "nowrap" }}>{hint}</span>}
      </div>
      {children}
    </div>
  );
}

export function PlatformRow({
  platform: p, usage: u, quotaRaw, quotaPreferReal, lastTest, manualResult, testing, onRefreshQuota, refreshing,
  riseDelay, expanded, selecting, selected, levelPriority, showLastOutcome,
  t, lang, lead, currentGid, groupsOf, roleText, byPlatform, onGroupLevelChange, onSaveModels, onSetDisableDuringPeak,
  onSelect, onToggleExpanded, onToggle,
  onEdit, onDetail, onShare, onDuplicate, onViewLogs, onQuickTest, onCustomTest, onDelete, onLevelPriorityChange,
}: PlatformRowProps) {
  const dispCur = useDisplayCurrency();
  const { isCpProtocol, defaultModels, peakWindows, holidayCalendar, protocolLabel } = useProtocolMeta(p.platform_type, p.extra ?? "", lang);
  const rateLimitsBundle = useMemo(() => parseRateLimitsBundle(p.extra ?? ""), [p.extra]);
  const rlBase = rateLimitsBundle.rate_limits;
  const qwCount = rateLimitsBundle.quota_windows?.length ?? 0;
  const disableDuringPeak = useMemo(() => parseDisableDuringPeak(p.extra ?? ""), [p.extra]);
  const proxyConfigured = useProxyConfigured();
  const showProxyBadge = useMemo(() => parseProxyEnabled(p.extra ?? "") && proxyConfigured, [p.extra, proxyConfigured]);
  const nowMs = Date.now();
  const inPeak = isCurrentlyPeak(peakWindows, nowMs, "", holidayCalendar);
  const hitWin = inPeak ? peakWindows.find(w => isCurrentlyPeak([w], nowMs, "", holidayCalendar)) : undefined;
  const peakInfo = useMemo(
    () => computePeakInfo(peakWindows, inPeak, hitWin?.multiplier ?? currentPeakMultiplier(peakWindows, nowMs, "", holidayCalendar), nowMs),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [peakWindows, inPeak, hitWin, holidayCalendar, Math.floor(nowMs / 60000)],
  );
  const live = useRowLive(p.id);
  // 限频 / 高峰期没有内容时整格不渲染，空出的列宽并给左侧相邻格（data-span 由 prow.css 换成跨列）
  const showRate = cooldownSecs(live.health) > 0 || !!(rlBase?.rpm || rlBase?.tpm || rlBase?.concurrency);
  const showPeak = peakInfo.state !== "none";
  const quotaSpan = showRate ? 1 : showPeak ? 2 : 3;
  const balCcys = useBalanceCurrencies();
  const quota = useMemo(() => computeQuotaDisplay(p, quotaRaw, !!quotaPreferReal, balCcys[String(p.id)]), [p, quotaRaw, quotaPreferReal, balCcys, dispCur]);
  const mb = useMemo(() => computeManualBudgetDisplay(p.manual_budgets), [p.manual_budgets]);
  const quotaItems = useMemo(
    () => buildQuotaItems({ t, quota, mb, windows: live.windows, currencySymbolMoney: formatMoney }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [quota, mb, live.windows, dispCur],
  );
  const sRate = u && u.today_requests > 0 ? calcSuccessRate(u.today_success, u.today_requests) : null;
  // 延迟列：近 50 条 2xx 耗时中位（后端 latency_p50_ms）优先，无样本回落最近一次测试；失败率今日无请求 = 不显示。
  const p50 = u?.latency_p50_ms ?? null;
  const latencyMs = p50 ?? (lastTest && (manualResult ? manualResult === "ok" : lastTest.success) ? lastTest.duration_ms : null);
  const failRate = u && u.today_requests > 0 ? (u.today_fail_rate ?? (sRate != null ? 100 - sRate : null)) : null;
  const host = hostOf(p.base_url);
  const hasCodingEndpoint = (p.endpoints ?? []).some(ep => ep.coding_plan);
  const status = p.status;
  const enabled = status === "enabled";
  const testOk = manualResult ? manualResult === "ok" : lastTest ? lastTest.success : null;
  const ago = lastTest ? formatRelativeTime(lastTest.created_at) : null;
  const latencyText = p50 != null ? formatDurationMs(p50)
    : lastTest ? (testOk ? formatDurationMs(lastTest.duration_ms) : String(lastTest.status_code ?? t("platform.testFail", "Test failed")))
    : testOk === false ? t("platform.testFail", "Test failed") : null;
  const configuredModels = useMemo(() => {
    const explicit = allConfiguredModelValues(p);
    return explicit.length > 0 ? explicit : defaultModels;
  }, [p.models, p.extra, defaultModels]);
  const cdSecs = cooldownSecs(live.health);

  // 启停：进行中忽略重复点击（父级乐观更新 + 失败回滚由 handleToggle 负责，行只负责防抖与忙态）
  const [toggling, setToggling] = useState(false);
  const togglingRef = useRef(false);
  const handleSwitch = () => {
    if (togglingRef.current) return;
    togglingRef.current = true;
    setToggling(true);
    void Promise.resolve(onToggle?.(p)).catch(() => {}).finally(() => { togglingRef.current = false; setToggling(false); });
  };
  const rowRef = useRef<HTMLDivElement>(null);

  const cur = groupsOf?.find(g => g.gid === currentGid);
  const effectText = (g: GroupLp) => routingModeDesc(t, g.mode);
  const chipFor = (g: GroupLp) => (
    <LpChip key={g.gid} level={g.level} effect={effectText(g)} t={t}
      onLevel={(v) => onGroupLevelChange?.(g.gid, v)} />
  );
  const otherGroups = (groupsOf ?? []).filter(g => g.gid !== currentGid);

  const manualRemainingMain = quotaItems.length > 0 && quotaItems[0].id === "manual";

  const hovBg = "color-mix(in srgb, var(--foreground) 3%, transparent)";
  const warnBg = "color-mix(in srgb, var(--color-warning) 12%, transparent)";
  const warnBd = "color-mix(in srgb, var(--color-warning) 35%, transparent)";

  const outcomeEl = (failed: boolean) => {
    const at = failed ? formatRelativeTime(p.last_error_at) : null;
    return (
      <span data-testid="row-last-outcome" data-result={failed ? "fail" : "ok"}
        title={failed ? t("platform.lastErrorHint", "Last failure · {{time}}\n{{error}}").replace("{{time}}", at ?? "-").replace("{{error}}", p.last_error) : undefined}
        style={{ display: "inline-flex", alignItems: "center", gap: 6, minWidth: 0, fontSize: 14, color: failed ? "var(--color-danger)" : "var(--text-tertiary)" }}>
        <span style={{ fontWeight: 600, flexShrink: 0 }}>
          {failed ? t("platform.lastOutcomeFail", "Failed") : t("platform.lastOutcomeOk", "OK")}
        </span>
        {failed && <span data-testid="row-last-outcome-reason" style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", minWidth: 0 }}>{p.last_error}</span>}
        {at && <span data-testid="row-last-outcome-time" style={{ color: "var(--text-tertiary)", whiteSpace: "nowrap", flexShrink: 0 }}>{at}</span>}
      </span>
    );
  };

  const refreshBtn = onRefreshQuota ? (
    <button
      type="button"
      data-testid="row-refresh-quota-inline"
      aria-label={t("platform.quotaRefresh", "Refresh quota")}
      title={t("platform.quotaRefresh", "Refresh quota")}
      disabled={refreshing}
      onClick={(e) => { e.stopPropagation(); void onRefreshQuota(p); }}
      style={{
        display: "inline-flex", alignItems: "center", justifyContent: "center", width: 20, height: 20,
        padding: 0, border: 0, borderRadius: 5, background: "transparent", color: "inherit",
        cursor: refreshing ? "progress" : "pointer", opacity: refreshing ? 0.55 : 1,
      }}
    >
      <svg aria-hidden="true" width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round">
        <path d="M13.5 5.5A5.5 5.5 0 1 0 14 9" />
        <path d="M13.5 2.5v3h-3" />
      </svg>
    </button>
  ) : undefined;

  const menuNode = (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button type="button" data-testid="row-menu" className="prow2-ib hit24" aria-label={t("platform.more", "More")} title={t("platform.more", "More")}>
          <svg width="14" height="14" viewBox="0 0 14 14" fill="currentColor"><circle cx="3" cy="7" r="1.3" /><circle cx="7" cy="7" r="1.3" /><circle cx="11" cy="7" r="1.3" /></svg>
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" style={{ minWidth: 142 }}>
        {onDetail && <DropdownMenuItem data-testid="row-detail-item" onSelect={() => onDetail(p)}>{t("platform.detailHint", "View platform details")}</DropdownMenuItem>}
        {onRefreshQuota && <DropdownMenuItem data-testid="row-refresh-quota" disabled={refreshing} onSelect={() => onRefreshQuota(p)}>{t("platform.quotaRefresh", "Refresh quota")}</DropdownMenuItem>}
        {onQuickTest && <DropdownMenuItem data-testid="row-quick-test" onSelect={() => onQuickTest(p)}>{t("platform.quickTest", "Quick Test")}</DropdownMenuItem>}
        {onViewLogs && <DropdownMenuItem onSelect={() => onViewLogs(p)}>{t("platform.viewLogs", "View Logs")}</DropdownMenuItem>}
        {onCustomTest && <DropdownMenuItem data-testid="row-custom-test" onSelect={() => onCustomTest(p)}>{t("platform.customTest", "Custom Test")}</DropdownMenuItem>}
        {onShare && <DropdownMenuItem onSelect={() => onShare(p)}>{t("platform.share.button", "Share")}</DropdownMenuItem>}
        {onDuplicate && <DropdownMenuItem onSelect={() => onDuplicate(p)}>{t("platform.duplicate", "Duplicate")}</DropdownMenuItem>}
        {onDelete && <DropdownMenuItem style={{ color: "var(--color-danger)" }} onSelect={() => onDelete(p.id)}>{t("platform.deletePlatformMenu", "Delete platform…")}</DropdownMenuItem>}
      </DropdownMenuContent>
    </DropdownMenu>
  );

  const detailQuotaRows = quotaItems.filter((it) => it.id !== "manual").map((it) => {
    const w = it.id.startsWith("w:") ? live.windows.find((x) => "w:" + x.key === it.id) : undefined;
    const col = levelColorOf(it.usedPct);
    const fmt = (v: number) => (w?.dimension === "usd" ? formatMoney(v) : formatNumber(v));
    const note = w
      ? modeLabel(t, w.reset_mode) + " · " + fmt(w.used) + " / " + fmt(w.budget) + (it.resetText ? " · " + t("platform.quotaResetIn", "resets in {{v}}", { v: it.resetText }) : "")
      : t("platform.quotaRemainShort", "left") + " " + it.remainText + (it.totalText ? " / " + it.totalText : "") + " · " + (it.resetText ? t("platform.quotaResetIn", "resets in {{v}}", { v: it.resetText }) : t("platform.quotaNoReset", "no reset"));
    return (
      <div key={it.id} data-testid="row-detail-window" className="prow2-qrow">
        <span className="prow2-qlabel">{it.label}</span>
        <span className="prow2-qbar"><span className="aidog-barfill" style={{ width: Math.max(0, Math.min(100, it.usedPct ?? 0)) + "%", background: col }} /></span>
        <span className="num prow2-qpct" style={{ color: col }}>{it.usedPct != null ? it.usedPct.toFixed(0) + "%" : "—"}</span>
        <span className="prow2-qnote">{note}</span>
      </div>
    );
  });
  const unitOf = (w: { budget_tokens?: number | null; budget_usd?: number | null; budget_count?: number | null; budget_points?: number | null }) =>
    w.budget_tokens != null ? formatNumber(w.budget_tokens) + " " + t("platform.detail.qwTokens", "tokens")
      : w.budget_usd != null ? formatMoney(w.budget_usd)
      : w.budget_count != null ? formatNumber(w.budget_count) + " " + t("platform.detail.countUnit", "reqs")
      : w.budget_points != null ? formatNumber(w.budget_points) + " " + t("platform.detail.pointsUnit", "pts") : "—";

  const nowLabel = hhmm(nowMs);

  return (
    <div ref={rowRef} data-testid="platform-row" data-platform-id={p.id} data-status={status} data-selected={selected ? "true" : undefined}
      className={riseDelay != null ? "prow2-c aidog-anim-rise" : "prow2-c"}
      style={{
        position: "relative",
        opacity: enabled ? undefined : 0.62,
        ...(riseDelay != null ? { animationDelay: Math.min(riseDelay, 720) + "ms" } : {}),
        ...(selected ? { background: "var(--accent-subtle)", boxShadow: "inset 2px 0 0 var(--primary)" } : {}),
      }}>
      <div
        onClick={() => { if (!selecting) onToggleExpanded?.(!expanded); }}
        className={"aidog-row-hover prow2-grid" + (byPlatform ? " prow2-byplat" : "")}
        style={{ transition: "background .15s", cursor: "default" }}
        onMouseEnter={e => { if (!selected && !expanded) (e.currentTarget as HTMLElement).style.background = hovBg; }}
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
                  width: 16, height: 16, borderRadius: 5, cursor: "pointer", padding: 0,
                  display: "inline-flex", alignItems: "center", justifyContent: "center", lineHeight: 0,
                  border: "1px solid " + (selected ? "var(--primary)" : "var(--border)"),
                  background: selected ? "var(--primary)" : "transparent",
                  color: selected ? "#fff" : "var(--text-tertiary)",
                }}>
                {selected && (
                  <svg width="10" height="10" viewBox="0 0 10 10" fill="none">
                    <path d="M1.5 5.5L4 8l4.5-6" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
                  </svg>
                )}
              </button>
            )
            : lead}
        </span>
        {/* 列 2：序号 + L 芯片（组内视图）/ 所属分组芯片列表（按平台看） */}
        <span className="prow2-order" data-testid="row-order" onClick={e => e.stopPropagation()}>
          {byPlatform ? (
            <span style={{ display: "flex", flexDirection: "column", gap: 3, minWidth: 0 }}>
              {(groupsOf ?? []).length === 0 && <span style={{ fontSize: 14, color: "var(--text-tertiary)" }}>{t("platform.ungrouped", "Ungrouped platforms")}</span>}
              {(groupsOf ?? []).map(g => (
                <span key={g.gid} data-testid="row-group-lp" style={{ display: "flex", alignItems: "center", gap: 6, minWidth: 0, fontSize: 14 }}>
                  <span style={{ width: 4, alignSelf: "stretch", borderRadius: 2, background: groupColor(g.gid), flexShrink: 0 }} />
                  <span style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", minWidth: 0 }}>{g.name}</span>
                  {chipFor(g)}
                </span>
              ))}
            </span>
          ) : cur ? (
            <span style={{ display: "inline-flex", alignItems: "flex-start", gap: 6 }}>
              <span style={{ display: "flex", flexDirection: "column", alignItems: "center", gap: 0, width: 34, flexShrink: 0 }}>
                {roleText && <span data-testid="row-role" title={roleText} style={{ fontSize: 14, color: "var(--text-tertiary)", whiteSpace: "nowrap", maxWidth: 40, overflow: "hidden", textOverflow: "ellipsis" }}>{roleText}</span>}
              </span>
              <span style={{ marginTop: 1 }}>{chipFor(cur)}</span>
            </span>
          ) : onLevelPriorityChange ? (
            <LevelPriorityInput testId="row-level" title={t("platform.levelPriority", "Candidate priority")}
              value={levelPriority ?? 5} onChange={onLevelPriorityChange} />
          ) : null}
        </span>
        {/* 列 3：头像 + 状态点 / 名称 / 标签行；协议 · host 与今日花费在展开面板里 */}
        <span style={{ minWidth: 0, display: "flex", alignItems: "center", gap: 10, overflow: "hidden" }}>
          <ProtocolLogo protocol={p.platform_type} size={32} />
          <span style={{ minWidth: 0, flex: 1, display: "flex", flexDirection: "column", gap: 2, overflow: "hidden" }}>
            <span style={{ display: "flex", alignItems: "center", gap: 6, minWidth: 0 }}>
              <span data-testid="row-status-dot" title={status} className={enabled ? "prow2-dot prow2-dot-live" : "prow2-dot"}
                style={{ background: enabled ? "var(--color-success)" : status === "auto_disabled" ? "var(--color-danger)" : "var(--color-warning)" }} />
              <span style={{ fontSize: 14, fontWeight: 650, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" }}>{p.name}</span>
            </span>
            <span className="prow2-tags">
              {status === "auto_disabled" && (
                <span style={badgeStyle("var(--color-warning)", warnBg, warnBd)}>
                  {p.auto_disabled_until > nowMs
                    ? t("platform.autoDisabledRetry", "Auto-disabled · retry {{time}}", { time: hhmm(p.auto_disabled_until) })
                    : t("platform.autoDisabledBadge", "Auto-disabled")}
                </span>
              )}
              {status === "disabled" && (
                <span style={badgeStyle("var(--text-secondary)", "var(--secondary)", "var(--border)")}>{t("platform.disable", "Disabled")}</span>
              )}
              {cdSecs > 0 && status === "enabled" && (
                <span data-testid="row-cooldown-badge" style={badgeStyle("var(--color-warning)", warnBg, warnBd)}>
                  {t("platform.rateCooldown", "Rate-limit cooldown")}
                </span>
              )}
              {(isCpProtocol || hasCodingEndpoint) && (
                <span style={badgeStyle("var(--primary)", "color-mix(in srgb, var(--primary) 10%, transparent)", "color-mix(in srgb, var(--primary) 26%, transparent)")}>
                  {t("platform.codingPlanBadge", "Coding Plan")}
                </span>
              )}
              {showProxyBadge && (
                <span data-testid="row-proxy-badge" title={t("platform.useProxyDesc", "Outbound requests of this platform go through the proxy configured in Settings → Proxy.")} style={badgeStyle("var(--text-secondary)", "color-mix(in srgb, var(--foreground) 5%, transparent)", "var(--border)")}>
                  {t("platform.proxyBadge", "Proxy")}
                </span>
              )}
              {disableDuringPeak && inPeak && (
                <span data-testid="row-peak-disabled-badge" style={badgeStyle("var(--color-warning)", warnBg, warnBd)}>
                  {t("platform.peak_disabled_badge", "Peak-disabled")}
                </span>
              )}
              {!byPlatform && otherGroups.map(g => (
                <span key={g.gid} data-testid="row-other-group"
                  title={t("group.alsoIn", "also in {{name}} #{{n}}", { name: g.name, n: g.position })}
                  style={{ ...badgeStyle("var(--text-secondary)", "var(--secondary)", "var(--border)"), flexShrink: 1, minWidth: 0, maxWidth: 150, overflow: "hidden", textOverflow: "ellipsis", display: "inline-flex", alignItems: "center", gap: 5 }}>
                  <span style={{ width: 6, height: 6, borderRadius: 2, background: groupColor(g.gid), flexShrink: 0 }} />
                  <span style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{g.name} L{g.level}</span>
                </span>
              ))}
            </span>
            {showLastOutcome && !!p.last_error && (
              <span className="prow2-errline">{outcomeEl(true)}</span>
            )}
          </span>
        </span>
        {/* 列 4：额度 / 限频 / 高峰期（≤1360px 折到第二行，自带小标题） */}
        <span className="prow2-metrics">
          <span className="prow2-m" data-testid="row-m-quota" data-span={quotaSpan}>
            {/* 有额度条目时值自带「余额 / 剩 / 窗口」前缀，不再叠小标题（F3）；无条目时小标题给「—」命名 */}
            {quotaItems.length === 0 && <span className="prow2-cap" data-testid="row-m-quota-cap" style={{ display: "inline-flex", alignItems: "center", gap: 4 }}>{t("platform.col.quota", "Quota")}{refreshBtn}</span>}
            <QuotaCell items={quotaItems} t={t} manualRemainingTestId={manualRemainingMain} refreshBtn={quotaItems.length > 0 ? refreshBtn : undefined} /></span>
          {showRate && <span className="prow2-m" data-col="rate" data-testid="row-m-rate" data-span={showPeak ? 1 : 2}><span className="prow2-cap">{t("platform.col.rate", "Rate limit · used / cap")}</span>
            <RateCell limits={rlBase} occ={live.occ} health={live.health} t={t} /></span>}
          {showPeak && <span className="prow2-m" data-col="peak" data-testid="row-m-peak"><span className="prow2-cap">{t("platform.col.peak", "Peak · 24 h")}</span>
            <PeakCell info={peakInfo} disableDuringPeak={disableDuringPeak} t={t} /></span>}
        </span>
        {/* 列 5：延迟 + 今日失败率；没有延迟样本时「—」带说明，且有失败率时不再叠一个无标签的「—」（F4） */}
        <span className="prow2-latency" data-testid="row-last-test" data-result={testOk == null ? "none" : testOk ? "ok" : "fail"}
          style={{ display: "flex", flexDirection: "column", alignItems: "flex-end", gap: 0, fontSize: 14, minWidth: 0 }}>
          {testing ? (
            <span style={{ color: "var(--text-tertiary)" }}>{t("status.testing", "Testing…")}</span>
          ) : (
            <>
              {(latencyText != null || failRate == null) && (
                <span data-testid="row-latency" data-ms={latencyMs ?? ""} className="num"
                  title={latencyText == null ? t("platform.latencyNone", "No latency sample yet") : undefined}
                  aria-label={latencyText == null ? t("platform.latencyNone", "No latency sample yet") : undefined}
                  style={{ fontWeight: 650, fontVariantNumeric: "tabular-nums", color: testOk === false ? "var(--color-danger)" : lastTest ? "var(--foreground)" : "var(--text-tertiary)", whiteSpace: "nowrap" }}>
                  {latencyText ?? "—"}
                </span>
              )}
              <span data-testid="row-fail-rate" data-value={failRate ?? ""} className="num"
                title={failRate != null ? t("platform.failRateHint", "Failure rate today") : undefined}
                style={{ fontVariantNumeric: "tabular-nums", color: "var(--text-tertiary)", whiteSpace: "nowrap" }}>
                {failRate != null ? t("platform.failRate", "fail {{v}}", { v: formatPercent(failRate, 1) }) : ago ?? ""}
              </span>
            </>
          )}
        </span>
        {/* 列 6：开关 + 编辑 + 更多（详情 / 刷新额度 / 测试 / 日志 / 分享 / 复制 / 删除）+ 展开 */}
        <span className="prow2-actions" style={{ display: "flex", alignItems: "center", gap: 6, justifyContent: "flex-end" }} onClick={e => e.stopPropagation()}>
          <button type="button" role="switch" aria-checked={enabled} aria-busy={toggling} data-testid="row-toggle" data-state={enabled ? "on" : "off"} className="hit24"
            title={enabled ? t("platform.disable", "Disable") : t("platform.enable", "Enable")}
            onClick={handleSwitch}
            style={{
              width: 34, height: 20, borderRadius: 99, position: "relative", cursor: toggling ? "progress" : "pointer", flexShrink: 0, marginInlineEnd: 4,
              border: "none", padding: 0, opacity: toggling ? 0.7 : undefined,
              background: enabled ? "var(--color-success)" : "color-mix(in srgb, var(--foreground) 14%, transparent)",
              transition: "background .18s",
            }}>
            <span style={{
              position: "absolute", top: 3, left: 3, width: 14, height: 14, borderRadius: "50%",
              background: enabled ? "var(--primary-foreground)" : "var(--text-secondary)",
              transform: enabled ? "translateX(14px)" : undefined, transition: "transform .18s, background .18s", display: "block",
            }} />
          </button>
          <button type="button" className="ripple prow2-ib hit24" data-testid="row-edit" title={t("action.edit", "Edit")} aria-label={t("action.edit", "Edit")}
            onClick={() => withViewTransition(() => onEdit?.(p), rowRef.current)}>
            <svg width="14" height="14" viewBox="0 0 14 14" fill="none"><path d="M9.8 1.8l2.4 2.4L5 11.4l-3 .6.6-3z" stroke="currentColor" strokeWidth="1.4" strokeLinejoin="round" /></svg>
          </button>
          {menuNode}
          <button type="button" data-testid="row-chevron" className="prow2-ib hit24" aria-expanded={!!expanded} title={t("platform.expand", "Expand")} aria-label={t("platform.expand", "Expand")}
            style={expanded ? { background: "var(--accent-subtle)", color: "var(--primary)" } : undefined}
            onClick={() => { if (!selecting) onToggleExpanded?.(!expanded); }}>
            <svg width="14" height="14" viewBox="0 0 12 12" fill="none" style={{ transform: expanded ? "rotate(180deg)" : undefined, transition: "transform .18s" }}>
              <path d="M2.5 4.5L6 8l3.5-3.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
            </svg>
          </button>
        </span>
      </div>
      {/* 展开明细：额度窗口 / 限频策略 / 高峰时段 三卡 + 各组优先级 + 8 槽位网格 */}
      {expanded && (
        <div data-testid="row-detail" className="prow2-detail aidog-anim-rise" onClick={e => e.stopPropagation()}>
          <div className="prow2-dhead">
            <span className="prow2-dmeta">
              {showLastOutcome && !p.last_error && outcomeEl(false)}
              <span style={{ fontFamily: "var(--font-mono, monospace)", whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis", minWidth: 0 }}>
                {p.platform_type === "unknown" ? (protocolLabel || t("plugins.pluginProtocol", "Plugin protocol")) : p.platform_type} · {host}
              </span>
              <span style={{ color: "var(--text-tertiary)", whiteSpace: "nowrap" }}>{t("platform.detail.todayCost", "Spend today")}</span>
              <span data-testid="row-today-cost" className="num" style={{ fontVariantNumeric: "tabular-nums", whiteSpace: "nowrap", flexShrink: 0 }}>{u ? formatMoney(u.today_cost) : "—"}</span>
            </span>
          </div>
          <div className="prow2-cards">
            <Card icon={ICON_BOLT} title={t("platform.detail.quotaWindowTitle", "Quota windows")} hint={t("platform.detail.windowsCount", "{{n}} windows", { n: Math.max(quotaItems.length, qwCount) })} testId="row-detail-quota">
              {detailQuotaRows}
              {live.windows.length === 0 && qwCount > 0 && rateLimitsBundle.quota_windows!.map((w, i) => (
                <div key={i} className="prow2-qrow prow2-qplain">
                  <span className="prow2-qlabel" style={{ width: "auto" }}>{formatWindowSecs(w.window, t)}</span>
                  <span className="num" style={{ marginLeft: "auto", color: "var(--text-secondary)" }}>{unitOf(w)}</span>
                </div>
              ))}
              {(p.manual_budgets ?? []).filter(b => b.enabled).map(b => (
                <div key={b.id} className="prow2-qrow prow2-qplain">
                  <span className="prow2-qlabel" style={{ width: "auto" }}>{t("platform.detail.budget", "Budget")}</span>
                  <span className="num" style={{ marginLeft: "auto", color: "var(--text-secondary)" }}>
                    {(b.unit === "usd" ? formatMoney(b.consumed) : formatNumber(b.consumed)) + " / " + (b.unit === "usd" ? formatMoney(b.amount) : formatNumber(b.amount) + " " + (b.unit === "token" ? t("platform.detail.qwTokens", "tokens") : t("platform.detail.countUnit", "reqs")))}
                  </span>
                </div>
              ))}
              {live.windows.length === 0 && qwCount === 0 && (p.manual_budgets ?? []).filter(b => b.enabled).length === 0 && detailQuotaRows.length === 0 && (
                <span style={{ fontSize: 14, color: "var(--text-tertiary)" }}>—</span>
              )}
            </Card>
            <Card icon={ICON_SHIELD} title={t("platform.detail.rateTitle", "Rate limits")} hint={t("platform.detail.rateUsedCap", "used / cap")} testId="row-detail-rate">
              <RateCell limits={rlBase} occ={live.occ} health={live.health} t={t} />
              {cdSecs > 0 && (
                <div style={{ marginTop: 8, fontSize: 14, color: "var(--text-secondary)" }}>{t("platform.detail.cooldownNote", "While cooling down the platform is skipped; requests move to the next platform in the group.")}</div>
              )}
            </Card>
            <Card icon={ICON_CHART} title={t("platform.detail.peakTitle", "Peak hours")} hint={peakInfo.state === "none" ? t("platform.peakNone", "No peak window") : peakInfo.state === "peak" ? t("platform.peakX", "Peak ×{{x}}", { x: peakInfo.multiplier }) : t("platform.peakOff", "Off-peak")} testId="row-detail-peak">
              <PeakTimeline info={peakInfo} height={8} ticks nowLabel={nowLabel} />
              <div style={{ marginTop: 6, fontSize: 14, color: "var(--text-secondary)" }}>
                {peakInfo.state === "none"
                  ? t("platform.peak_empty", "Not configured → preset default or 1.0 (no change)")
                  : peakWindows.map((w, i) => (
                    <span key={i}>{w.start_hour ?? 0}–{w.end_hour ?? 24} ×{w.multiplier ?? 1}{i < peakWindows.length - 1 ? " / " : ""}</span>
                  ))}
              </div>
              <button type="button" role="switch" aria-checked={disableDuringPeak} className="prow2-peaksw" data-testid="row-detail-peak-switch" data-state={disableDuringPeak ? "on" : "off"}
                disabled={!onSetDisableDuringPeak}
                onClick={() => { void onSetDisableDuringPeak?.(p, !disableDuringPeak); }}
                title={onSetDisableDuringPeak ? undefined : t("platform.detail.peakSwitchHint", "Change this in the platform edit page, Peak hours section")}>
                <span aria-hidden="true" className="prow2-miniswitch" style={{ background: disableDuringPeak ? "var(--primary)" : "color-mix(in srgb, var(--foreground) 14%, transparent)" }}>
                  <span style={{ transform: disableDuringPeak ? "translateX(12px)" : undefined }} />
                </span>
                <b style={{ fontWeight: 650 }}>{t("platform.disable_during_peak", "Disable during peak")}</b>
                <span style={{ color: "var(--text-tertiary)", minWidth: 0 }}>{t("platform.detail.peakSwitchDesc", "Exclude from routing while a window hits")}</span>
              </button>
            </Card>
          </div>
          {(groupsOf ?? []).length > 0 && (
            <div data-testid="row-detail-groups" style={{ marginTop: 14 }}>
              <div style={{ fontSize: 14, marginBottom: 6, display: "flex", alignItems: "baseline", gap: 8 }}>
                <b style={{ fontWeight: 650 }}>{t("group.lp.sectionTitle", "Priority in each group")}</b>
                <span style={{ color: "var(--text-tertiary)" }}>{t("group.lp.sectionHint", "Tier L descending; click L to edit")}</span>
              </div>
              <div style={{ display: "flex", flexDirection: "column", gap: 6 }}>
                {(groupsOf ?? []).map(g => (
                  <div key={g.gid} className="prow2-grow">
                    <span style={{ display: "flex", alignItems: "center", gap: 8, minWidth: 0 }}>
                      <span style={{ width: 5, height: 18, borderRadius: 2, background: groupColor(g.gid), flexShrink: 0 }} />
                      <span style={{ fontWeight: 650, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{g.name}</span>
                    </span>
                    <span><span style={{ ...badgeStyle("var(--primary)", "color-mix(in srgb, var(--primary) 10%, transparent)", "color-mix(in srgb, var(--primary) 26%, transparent)"), display: "inline-block", fontWeight: 600 }}>{routingModeLabel(t, g.mode)}</span></span>
                    <span>{chipFor(g)}</span>
                    <span style={{ color: "var(--text-secondary)", minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }} title={effectText(g)}>{effectText(g)}</span>
                  </div>
                ))}
              </div>
            </div>
          )}
          <div style={{ marginTop: 14 }}>
            <SlotGrid platform={p} t={t} onSave={onSaveModels} fallbackModels={configuredModels} />
          </div>
        </div>
      )}
    </div>
  );
}

const ICON_BOLT = <svg aria-hidden="true" width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round"><path d="M9 1.8L3.5 9h4l-.5 5.2L12.5 7h-4z" /></svg>;
const ICON_SHIELD = <svg aria-hidden="true" width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round"><path d="M8 1.8l5 1.8v4c0 3-2.1 5.2-5 6.4-2.9-1.2-5-3.4-5-6.4v-4z" /></svg>;
const ICON_CHART = <svg aria-hidden="true" width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round"><path d="M2 13.5h12M4 11V7M8 11V3.5M12 11V8.5" /></svg>;

function levelColorOf(usedPct: number | null): string {
  if (usedPct == null) return "var(--color-success)";
  if (usedPct >= 85) return "var(--color-danger)";
  if (usedPct >= 60) return "var(--color-warning)";
  return "var(--color-success)";
}

/** 额度窗口秒数 → 人读（3600→1 小时 / 86400→1 天），走 i18n。 */
function formatWindowSecs(secs: number, t: TFunction): string {
  if (secs % 86400 === 0) return t("platform.window.days", "{{n}} d", { n: secs / 86400 });
  if (secs % 3600 === 0) return t("platform.window.hours", "{{n}} h", { n: secs / 3600 });
  if (secs % 60 === 0) return t("platform.window.minutes", "{{n}} min", { n: secs / 60 });
  return t("platform.window.seconds", "{{n}} s", { n: secs });
}
