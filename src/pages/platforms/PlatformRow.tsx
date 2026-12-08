// PlatformRow — J2c「J2b 平台行」：序号 + L·P 芯片 | 名称与标签 | 额度 / 限频 / 高峰期三列 | 延迟 | 操作；
// 折叠态不出现模型信息，模型只在展开面板的 8 槽位网格里（点格编辑）。≤1360px 折成两行（样式见 prow.css）。
import { useMemo } from "react";
import type { TFunction } from "i18next";
import type { Platform, PlatformUsageStats, PlatformQuota, LastTestResult } from "../../services/api";
import { parseRateLimitsBundle, parseProxyEnabled, parseDisableDuringPeak } from "../../services/api";
import { useProxyConfigured } from "../../domains/platforms/proxyConfig";
import { formatNumber, formatMoney, formatPercent, formatDurationMs, formatRelativeTime, successRate as calcSuccessRate } from "../../utils/formatters";
import { isCurrentlyPeak, currentPeakMultiplier } from "../../utils/timeWindow";
import { ProtocolLogo } from "../../domains/platforms/ProtocolLogo";
import { useProtocolMeta } from "../../domains/platforms/useProtocolMeta";
import { allConfiguredModelValues, computeQuotaDisplay, computeManualBudgetDisplay, formatResetCountdown } from "../../domains/platforms/health";
import {
  DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem,
} from "@/components/ui/dropdown-menu";
import { useDisplayCurrency } from "../../utils/displayCurrency";
import { useBalanceCurrencies } from "../../utils/balanceCurrency";
import "./prow.css";
import { LpChip } from "./LpChip";
import { SlotGrid } from "./SlotGrid";
import { useRowLive } from "./rowLive";
import { QuotaCell, RateCell, PeakCell, PeakTimeline, buildQuotaItems, computePeakInfo, cooldownSecs, dimLabel, modeLabel } from "./RowMetrics";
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




/** 平台在某个分组里的位置（L / P / 路由方式），供芯片、展开面板「各组优先级」、按平台看使用。 */
export interface GroupLp {
  gid: number;
  name: string;
  mode: RoutingMode;
  level: number;
  position: number;
  total: number;
}

/** 未分组段列头，与行 grid 同列宽（≤1360px 折成两行时隐藏，由各列自带小标题代替）。 */
export function PlatformRowCols({ t, riseDelay, byPlatform }: { t: TFunction; riseDelay?: number; byPlatform?: boolean }) {
  return (
    <div className="prow2-c"><div data-testid="platform-row-cols" className={`prow2-grid prow2-cols${byPlatform ? " prow2-byplat" : ""}${riseDelay != null ? " aidog-anim-rise" : ""}`}
      style={{ ...(riseDelay != null ? { animationDelay: `${riseDelay}ms` } : {}) }}>
      <span /><span>{byPlatform ? t("group.col.groupLp", "Group · L · P") : t("group.col.orderLp", "Order · L · P")}</span>
      <span>{t("platform.col.name", "Platform")}</span>
      <span className="prow2-metrics">
        <span>{t("platform.col.quota", "Quota")}</span>
        <span>{t("platform.col.rate", "Rate limit · used / cap")}</span>
        <span>{t("platform.col.peak", "Peak · 24 h")}</span>
      </span>
      <span style={{ textAlign: "right" }}>{t("platform.col.latency", "Latency")}</span>
      <span style={{ textAlign: "right" }}>{t("platform.col.ops", "Actions")}</span>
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
  /** 当前分组上下文（组内视图）：序号 + L·P 芯片 + 角色文字。 */
  currentGid?: number;
  /** 平台所属全部分组（L / P / 路由方式）：芯片、「各组优先级」、按平台看列表。 */
  groupsOf?: GroupLp[];
  /** 序号下方的角色文字（首选 / 备选 / 分流占比），由分组头按路由方式算好。 */
  roleText?: string;
  /** 按平台看：用「所属分组 · 档位 L · 优先 P」列替代序号。 */
  byPlatform?: boolean;
  onGroupLevelChange?: (gid: number, v: number) => void;
  onGroupPositionChange?: (gid: number, v: number) => void;
  /** 展开面板槽位格保存（整体覆盖 models）；不传则槽位格只读。 */
  onSaveModels?: (p: Platform, models: PlatformModels) => Promise<void> | void;
  onSelect?: () => void;
  onToggleExpanded?: (next: boolean) => void;
  onToggle?: (p: Platform) => void;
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

function Card({ title, hint, children, testId }: { title: string; hint?: string; children: React.ReactNode; testId?: string }) {
  return (
    <div data-testid={testId} style={{ border: "1px solid var(--border)", borderRadius: 14, background: "var(--card)", padding: "12px 14px", minWidth: 0 }}>
      <div style={{ display: "flex", justifyContent: "space-between", gap: 8, marginBottom: 10, fontSize: 14 }}>
        <b style={{ fontWeight: 650 }}>{title}</b>
        {hint && <span style={{ color: "var(--text-tertiary)" }}>{hint}</span>}
      </div>
      {children}
    </div>
  );
}

const thStyle: React.CSSProperties = { textAlign: "left", color: "var(--text-tertiary)", fontWeight: 500, padding: "0 8px 6px 0" };
const tdStyle: React.CSSProperties = { padding: "5px 8px 5px 0", borderTop: "1px solid var(--border)" };

export function PlatformRow({
  platform: p, usage: u, quotaRaw, quotaPreferReal, lastTest, manualResult, testing, onRefreshQuota, refreshing,
  riseDelay, expanded, selecting, selected, levelPriority, showLastOutcome,
  t, lang, lead, currentGid, groupsOf, roleText, byPlatform, onGroupLevelChange, onGroupPositionChange, onSaveModels,
  onSelect, onToggleExpanded, onToggle,
  onEdit, onDetail, onShare, onDuplicate, onViewLogs, onQuickTest, onCustomTest, onDelete, onLevelPriorityChange,
}: PlatformRowProps) {
  const dispCur = useDisplayCurrency();
  const { isCpProtocol, defaultModels, peakWindows, holidayCalendar, protocolLabel } = useProtocolMeta(p.platform_type, p.extra ?? "", lang);
  const rateLimitsBundle = useMemo(() => parseRateLimitsBundle(p.extra ?? ""), [p.extra]);
  const rlBase = rateLimitsBundle.rate_limits;
  const rlConfigured = !!(rlBase && ((rlBase.rpm ?? 0) > 0 || (rlBase.rps ?? 0) > 0 || (rlBase.tpm ?? 0) > 0 || (rlBase.concurrency ?? 0) > 0 || !!rlBase.rules?.some(r => r.enabled !== false)));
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
  const live = useRowLive(p.id, qwCount > 0, rlConfigured);
  const balCcys = useBalanceCurrencies();
  const quota = useMemo(() => computeQuotaDisplay(p, quotaRaw, !!quotaPreferReal, balCcys[String(p.id)]), [p, quotaRaw, quotaPreferReal, balCcys, dispCur]);
  const mb = useMemo(() => computeManualBudgetDisplay(p.manual_budgets), [p.manual_budgets]);
  const quotaItems = useMemo(
    () => buildQuotaItems({ t, quota, mb, windows: live.windows, currencySymbolMoney: formatMoney }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [quota, mb, live.windows, dispCur],
  );
  const sRate = u && u.today_requests > 0 ? calcSuccessRate(u.today_success, u.today_requests) : null;
  const host = hostOf(p.base_url);
  const hasCodingEndpoint = (p.endpoints ?? []).some(ep => ep.coding_plan);
  const status = p.status;
  const enabled = status === "enabled";
  const testOk = manualResult ? manualResult === "ok" : lastTest ? lastTest.success : null;
  const ago = lastTest ? formatRelativeTime(lastTest.created_at) : null;
  const configuredModels = useMemo(() => {
    const explicit = allConfiguredModelValues(p);
    return explicit.length > 0 ? explicit : defaultModels;
  }, [p.models, p.extra, defaultModels]);
  const cdSecs = cooldownSecs(live.health);

  const iconBtn = (extra?: React.CSSProperties): React.CSSProperties => ({
    width: 28, height: 28, borderRadius: 9, display: "inline-flex", alignItems: "center", justifyContent: "center",
    color: "var(--text-tertiary)", cursor: "pointer", border: "1px solid transparent", background: "transparent",
    transition: "background .15s, color .15s, border-color .15s", ...extra,
  });

  const refreshBtn = onRefreshQuota && (
    <button type="button" data-testid="row-refresh-quota" title={t("platform.quotaRefresh", "Refresh quota")}
      disabled={refreshing} onClick={(e) => { e.stopPropagation(); onRefreshQuota(p); }}
      style={{ border: "none", background: "transparent", padding: 0, cursor: "pointer", color: "var(--text-tertiary)", display: "inline-flex", lineHeight: 0 }}>
      <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor"
        strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round"
        className={refreshing ? "spin" : undefined}>
        <path d="M21 12a9 9 0 1 1-2.64-6.36" />
        <polyline points="21 3 21 9 15 9" />
      </svg>
    </button>
  );

  const cur = groupsOf?.find(g => g.gid === currentGid);
  const effectText = (g: GroupLp) =>
    `${t("group.lp.effectPos", "Now #{{pos}} of {{total}} in this group.", { pos: g.position, total: g.total })} ${routingModeDesc(t, g.mode)}`;
  const chipFor = (g: GroupLp) => (
    <LpChip key={g.gid} level={g.level} position={g.position} total={g.total} effect={effectText(g)} t={t}
      onLevel={(v) => onGroupLevelChange?.(g.gid, v)} onPosition={(v) => onGroupPositionChange?.(g.gid, v)} />
  );
  const otherGroups = (groupsOf ?? []).filter(g => g.gid !== currentGid);

  const manualRemainingMain = quotaItems.length > 0 && quotaItems[0].id === "manual";

  return (
    <div data-testid="platform-row" data-platform-id={p.id} data-status={status} data-selected={selected ? "true" : undefined}
      className={riseDelay != null ? "prow2-c aidog-anim-rise" : "prow2-c"}
      style={{
        position: "relative",
        opacity: enabled ? undefined : 0.62,
        ...(riseDelay != null ? { animationDelay: `${Math.min(riseDelay, 720)}ms` } : {}),
        ...(selected ? { background: "var(--accent-subtle)", boxShadow: "inset 2px 0 0 var(--primary)" } : {}),
      }}>
      <div
        onClick={() => { if (!selecting) onToggleExpanded?.(!expanded); }}
        className={`aidog-row-hover prow2-grid${byPlatform ? " prow2-byplat" : ""}`}
        style={{ borderBottom: "1px solid var(--border)", transition: "background .15s", cursor: "default" }}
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
                  width: 16, height: 16, borderRadius: 5, cursor: "pointer", padding: 0,
                  display: "inline-flex", alignItems: "center", justifyContent: "center", lineHeight: 0,
                  border: `1px solid ${selected ? "var(--primary)" : "var(--border)"}`,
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
        {/* 列 2：序号 + L·P 芯片（组内视图）/ 所属分组芯片列表（按平台看） */}
        <span className="prow2-order" data-testid="row-order" onClick={e => e.stopPropagation()}>
          {byPlatform ? (
            <span style={{ display: "flex", flexDirection: "column", gap: 3, minWidth: 0 }}>
              {(groupsOf ?? []).length === 0 && <span style={{ fontSize: 14, color: "var(--text-tertiary)" }}>{t("platform.ungrouped", "Ungrouped platforms")}</span>}
              {(groupsOf ?? []).map(g => (
                <span key={g.gid} data-testid="row-group-lp" style={{ display: "flex", alignItems: "center", gap: 6, minWidth: 0, fontSize: 14 }}>
                  <span style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", minWidth: 0 }}>{g.name}</span>
                  {chipFor(g)}
                </span>
              ))}
            </span>
          ) : cur ? (
            <span style={{ display: "inline-flex", alignItems: "center", gap: 4 }}>
              <span style={{ display: "flex", flexDirection: "column", alignItems: "center", gap: 1, width: 36, flexShrink: 0 }}>
                <span data-testid="row-order-num" className="num" style={{
                  width: 26, height: 26, borderRadius: "50%", display: "inline-flex", alignItems: "center", justifyContent: "center",
                  fontSize: 14, fontWeight: 650, fontVariantNumeric: "tabular-nums",
                  background: cur.position === 1 ? "var(--primary)" : "var(--secondary)",
                  color: cur.position === 1 ? "var(--primary-foreground)" : "var(--foreground)",
                }}>{cur.position}</span>
                {roleText && <span data-testid="row-role" title={roleText} style={{ fontSize: 14, color: "var(--text-tertiary)", whiteSpace: "nowrap", maxWidth: 36, overflow: "hidden", textOverflow: "ellipsis" }}>{roleText}</span>}
              </span>
              {chipFor(cur)}
            </span>
          ) : onLevelPriorityChange ? (
            <LevelPriorityInput testId="row-level" title={t("platform.levelPriority", "Candidate priority")}
              value={levelPriority ?? 5} onChange={onLevelPriorityChange} />
          ) : null}
        </span>
        {/* 列 3：logo + 状态点 + 身份（名 + 标签 / 协议 · host）；折叠态不出现模型信息 */}
        <span style={{ minWidth: 0, display: "flex", alignItems: "flex-start", gap: 9, overflow: "hidden" }}>
        <span style={{ position: "relative", width: 30, height: 30, flexShrink: 0, marginTop: 2 }}>
          <ProtocolLogo protocol={p.platform_type} size={30} />
          <span data-testid="row-status-dot" title={status}
            style={{
              position: "absolute", top: -3, right: -3, width: 10, height: 10, borderRadius: "50%",
              border: "2px solid var(--background)",
              background: enabled ? "var(--color-success)" : status === "auto_disabled" ? "var(--color-danger)" : "var(--color-warning)",
            }} />
        </span>
        <span style={{ minWidth: 0, flex: 1, display: "flex", flexDirection: "column", gap: 2, overflow: "hidden" }}>
          <span style={{ display: "flex", alignItems: "center", gap: 6, minWidth: 0 }}>
            <span style={{ fontSize: 14, fontWeight: 650, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" }}>{p.name}</span>
          </span>
          <span style={{ display: "flex", alignItems: "center", gap: 5, flexWrap: "wrap", minWidth: 0 }}>
            {status === "auto_disabled" && (
              <span style={badgeStyle("var(--color-warning)", "color-mix(in srgb, var(--color-warning) 12%, transparent)", "color-mix(in srgb, var(--color-warning) 35%, transparent)")}>
                {p.auto_disabled_until > nowMs
                  ? t("platform.autoDisabledRetry", "Auto-disabled · retry {{time}}", { time: hhmm(p.auto_disabled_until) })
                  : t("platform.autoDisabledBadge", "Auto-disabled")}
              </span>
            )}
            {status === "disabled" && (
              <span style={badgeStyle("var(--text-secondary)", "var(--secondary)", "var(--border)")}>{t("platform.disable", "Disabled")}</span>
            )}
            {cdSecs > 0 && status === "enabled" && (
              <span data-testid="row-cooldown-badge" style={badgeStyle("var(--color-warning)", "color-mix(in srgb, var(--color-warning) 12%, transparent)", "color-mix(in srgb, var(--color-warning) 35%, transparent)")}>
                {t("platform.rateCooldown", "Rate-limit cooldown")}
              </span>
            )}
            {(isCpProtocol || hasCodingEndpoint) && (
              <span style={badgeStyle("var(--color-success)", "color-mix(in srgb, var(--color-success) 12%, transparent)", "color-mix(in srgb, var(--color-success) 32%, transparent)")}>
                {t("platform.codingPlanBadge", "Coding Plan")}
              </span>
            )}
            {showProxyBadge && (
              <span data-testid="row-proxy-badge" title={t("platform.useProxyDesc", "Outbound requests of this platform go through the proxy configured in Settings → Proxy.")} style={badgeStyle("var(--text-secondary)", "color-mix(in srgb, var(--foreground) 5%, transparent)", "var(--border)")}>
                {t("platform.proxyBadge", "Proxy")}
              </span>
            )}
            {disableDuringPeak && inPeak && (
              <span data-testid="row-peak-disabled-badge" style={badgeStyle("var(--color-warning)", "color-mix(in srgb, var(--color-warning) 12%, transparent)", "color-mix(in srgb, var(--color-warning) 35%, transparent)")}>
                {t("platform.peak_disabled_badge", "Peak-disabled")}
              </span>
            )}
            {!byPlatform && otherGroups.map(g => (
              <span key={g.gid} data-testid="row-other-group" style={{ ...badgeStyle("var(--text-secondary)", "var(--secondary)", "var(--border)"), flexShrink: 1, minWidth: 0, maxWidth: "100%", overflow: "hidden", textOverflow: "ellipsis" }}>
                {t("group.alsoIn", "also in {{name}} #{{n}}", { name: g.name, n: g.position })}
              </span>
            ))}
          </span>
          <span style={{ display: "flex", gap: 8, minWidth: 0, fontSize: 14, color: "var(--text-tertiary)" }}>
            <span style={{ fontFamily: "var(--font-mono, monospace)", whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis", minWidth: 0 }}>
              {p.platform_type === "unknown" ? (protocolLabel || t("plugins.pluginProtocol", "Plugin protocol")) : p.platform_type} · {host}
            </span>
            <span data-testid="row-today-cost" className="num" style={{ fontVariantNumeric: "tabular-nums", whiteSpace: "nowrap", flexShrink: 0 }}>{u ? formatMoney(u.today_cost) : "—"}</span>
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
        </span>
        {/* 列 4：额度 / 限频 / 高峰期（≤1360px 折到第二行，自带小标题） */}
        <span className="prow2-metrics">
          <span className="prow2-m"><span className="prow2-cap">{t("platform.col.quota", "Quota")}</span>
            <QuotaCell items={quotaItems} t={t} refreshBtn={refreshBtn} manualRemainingTestId={manualRemainingMain} /></span>
          <span className="prow2-m"><span className="prow2-cap">{t("platform.col.rate", "Rate limit · used / cap")}</span>
            <RateCell limits={rlBase} occ={live.occ} health={live.health} t={t} /></span>
          <span className="prow2-m"><span className="prow2-cap">{t("platform.col.peak", "Peak · 24 h")}</span>
            <PeakCell info={peakInfo} disableDuringPeak={disableDuringPeak} t={t} /></span>
        </span>
        {/* 列 8：延迟 + 今日失败率 */}
        <span data-testid="row-last-test" data-result={testOk == null ? "none" : testOk ? "ok" : "fail"}
          style={{ display: "flex", flexDirection: "column", alignItems: "flex-end", gap: 1, fontSize: 14, minWidth: 0 }}>
          {testing ? (
            <span style={{ color: "var(--text-tertiary)" }}>{t("status.testing", "Testing…")}</span>
          ) : (
            <>
              <span className="num" style={{ fontWeight: 650, fontVariantNumeric: "tabular-nums", color: testOk === false ? "var(--color-danger)" : "var(--foreground)", whiteSpace: "nowrap" }}>
                {lastTest ? (testOk ? formatDurationMs(lastTest.duration_ms) : String(lastTest.status_code ?? t("platform.testFail", "Test failed"))) : testOk === false ? t("platform.testFail", "Test failed") : "—"}
              </span>
              <span className="num" style={{ fontVariantNumeric: "tabular-nums", color: "var(--text-tertiary)", whiteSpace: "nowrap" }}>
                {sRate != null ? t("platform.failRate", "fail {{v}}", { v: formatPercent(100 - sRate, 1) }) : ago ?? ""}
              </span>
            </>
          )}
        </span>
        {/* 列 9：操作 */}
        <span style={{ display: "flex", alignItems: "center", gap: 2, justifyContent: "flex-end" }} onClick={e => e.stopPropagation()}>
          <button type="button" className="ripple" title={t("action.edit", "Edit")} style={iconBtn()} onClick={() => onEdit?.(p)}>
            <svg width="14" height="14" viewBox="0 0 14 14" fill="none"><path d="M9.8 1.8l2.4 2.4L5 11.4l-3 .6.6-3z" stroke="currentColor" strokeWidth="1.4" strokeLinejoin="round" /></svg>
          </button>
          {onDetail && <button type="button" className="ripple" data-testid="row-detail-button"
            aria-label={t("platform.detailHint", "View platform details")} title={t("platform.detailHint", "View platform details")} style={iconBtn()} onClick={() => onDetail(p)}>
            <svg width="14" height="14" viewBox="0 0 14 14" fill="none" stroke="currentColor" strokeWidth="1.3" strokeLinecap="round">
              <circle cx="7" cy="7" r="5.2" /><path d="M7 6.4v3.2M7 4.5h.01" />
            </svg>
          </button>}
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <button type="button" data-testid="row-menu" title={t("platform.more", "More")} style={iconBtn()}>
                <svg width="14" height="14" viewBox="0 0 14 14" fill="currentColor"><circle cx="3" cy="7" r="1.3" /><circle cx="7" cy="7" r="1.3" /><circle cx="11" cy="7" r="1.3" /></svg>
              </button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" style={{ minWidth: 142 }}>
              {onQuickTest && <DropdownMenuItem data-testid="row-quick-test" onSelect={() => onQuickTest(p)}>{t("platform.quickTest", "Quick Test")}</DropdownMenuItem>}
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
              width: 34, height: 20, borderRadius: 99, position: "relative", cursor: "pointer", flexShrink: 0, margin: "0 4px",
              border: "none", padding: 0,
              background: enabled ? "var(--primary)" : "color-mix(in srgb, var(--foreground) 14%, transparent)",
              transition: "background .18s",
            }}>
            <span style={{
              position: "absolute", top: 3, left: 3, width: 14, height: 14, borderRadius: "50%",
              background: enabled ? "var(--primary-foreground)" : "var(--text-secondary)",
              transform: enabled ? "translateX(14px)" : undefined, transition: "transform .18s, background .18s", display: "block",
            }} />
          </button>
          <button type="button" data-testid="row-chevron" aria-expanded={!!expanded} title={t("platform.expand", "Expand")} style={iconBtn()}
            onClick={() => { if (!selecting) onToggleExpanded?.(!expanded); }}>
            <svg width="14" height="14" viewBox="0 0 12 12" fill="none" style={{ transform: expanded ? "rotate(180deg)" : undefined, transition: "transform .18s" }}>
              <path d="M2.5 4.5L6 8l3.5-3.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
            </svg>
          </button>
        </span>
      </div>
      {/* 展开明细：额度窗口 / 限频策略 / 高峰时段 三卡 + 各组优先级 + 8 槽位网格 */}
      {expanded && (
        <div data-testid="row-detail" className="prow2-detail" onClick={e => e.stopPropagation()}>
          <div className="prow2-cards">
            <Card title={t("platform.detail.quotaWindowTitle", "Quota windows")} hint={t("platform.detail.windowsCount", "{{n}} windows", { n: Math.max(quotaItems.length, qwCount) })} testId="row-detail-quota">
              {live.windows.map((w) => {
                const pct = w.budget > 0 ? (w.used / w.budget) * 100 : 0;
                const col = pct >= 85 ? "var(--color-danger)" : pct >= 60 ? "var(--color-warning)" : "var(--color-success)";
                const fmt = (v: number) => (w.dimension === "usd" ? formatMoney(v) : formatNumber(v));
                return (
                  <div key={w.key} data-testid="row-detail-window" style={{ marginBottom: 10 }}>
                    <div style={{ display: "flex", justifyContent: "space-between", fontSize: 14 }}>
                      <span style={{ color: "var(--text-secondary)" }}>{dimLabel(t, w.dimension)} · {modeLabel(t, w.reset_mode)}</span>
                      <span className="num" style={{ color: col, fontWeight: 650, fontVariantNumeric: "tabular-nums" }}>{pct.toFixed(0)}%</span>
                    </div>
                    <span style={{ display: "block", height: 5, borderRadius: 99, background: "color-mix(in srgb, var(--foreground) 8%, transparent)", overflow: "hidden", margin: "4px 0" }}>
                      <span style={{ display: "block", height: "100%", width: `${Math.min(100, pct)}%`, background: col, borderRadius: 99 }} />
                    </span>
                    <div className="num" style={{ fontSize: 14, color: "var(--text-tertiary)", fontVariantNumeric: "tabular-nums" }}>
                      {fmt(w.used)} / {fmt(w.budget)}{w.resets_at_ms > 0 ? ` · ${formatResetCountdown(new Date(w.resets_at_ms).toISOString())}` : ""}
                    </div>
                  </div>
                );
              })}
              {(rateLimitsBundle.quota_windows?.length ?? 0) > 0 && (
                <table style={{ width: "100%", borderCollapse: "collapse", fontSize: 14 }}>
                  <thead><tr>
                    <th style={thStyle}>{t("platform.detail.quotaWindow", "Quota window")}</th>
                    <th style={thStyle}>{t("platform.detail.budget", "Budget")}</th>
                  </tr></thead>
                  <tbody>
                    {rateLimitsBundle.quota_windows!.map((w, i) => (
                      <tr key={i}>
                        <td style={{ ...tdStyle, color: "var(--foreground)" }}>{formatWindowSecs(w.window)}</td>
                        <td className="num" style={{ ...tdStyle, color: "var(--text-secondary)" }}>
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
                    <th style={thStyle}>{t("platform.detail.budget", "Budget")}</th>
                    <th style={thStyle}>{t("platform.detail.used", "Used")}</th>
                  </tr></thead>
                  <tbody>
                    {p.manual_budgets.filter(b => b.enabled).map(b => (
                      <tr key={b.id}>
                        <td className="num" style={{ ...tdStyle, color: "var(--foreground)" }}>
                          {b.unit === "usd" ? formatMoney(b.amount) : `${formatNumber(b.amount)} ${b.unit === "token" ? "tokens" : t("platform.detail.countUnit", "reqs")}`}
                        </td>
                        <td className="num" style={{ ...tdStyle, color: "var(--text-secondary)" }}>
                          {b.unit === "usd" ? formatMoney(b.consumed) : formatNumber(b.consumed)}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
              {live.windows.length === 0 && qwCount === 0 && (p.manual_budgets ?? []).length === 0 && quotaItems.length === 0 && (
                <span style={{ fontSize: 14, color: "var(--text-tertiary)" }}>—</span>
              )}
              {quotaItems.length > 0 && live.windows.length === 0 && qwCount === 0 && (p.manual_budgets ?? []).length === 0 && quotaItems.map((it) => (
                <div key={it.id} style={{ display: "flex", justifyContent: "space-between", fontSize: 14, padding: "3px 0" }}>
                  <span style={{ color: "var(--text-secondary)" }}>{it.label}</span>
                  <span className="num">{it.remainText}{it.usedPct != null ? ` · ${it.usedPct.toFixed(0)}%` : ""}</span>
                </div>
              ))}
            </Card>
            <Card title={t("platform.detail.rateTitle", "Rate limits")} hint={t("platform.detail.rateUsedCap", "used / cap")} testId="row-detail-rate">
              <RateCell limits={rlBase} occ={live.occ} health={live.health} t={t} />
              {rlConfigured && (
                <table style={{ width: "100%", borderCollapse: "collapse", fontSize: 14, marginTop: 10 }}>
                  <thead><tr>
                    <th style={thStyle}>{t("platform.detail.window", "Window")}</th>
                    <th style={thStyle}>RPM</th>
                    {rlBase?.rps != null && <th style={thStyle}>RPS</th>}
                    <th style={thStyle}>TPM</th>
                  </tr></thead>
                  <tbody>
                    <tr>
                      <td style={{ ...tdStyle, color: "var(--foreground)" }}>{t("platform.detail.allDay", "All day")}</td>
                      <td className="num" style={{ ...tdStyle, color: "var(--text-secondary)" }}>{rlBase?.rpm ?? "—"}</td>
                      {rlBase?.rps != null && <td className="num" style={{ ...tdStyle, color: "var(--text-secondary)" }}>{rlBase.rps}</td>}
                      <td className="num" style={{ ...tdStyle, color: "var(--text-secondary)" }}>{rlBase?.tpm != null ? formatNumber(rlBase.tpm) : "—"}</td>
                    </tr>
                  </tbody>
                </table>
              )}
              {cdSecs > 0 && (
                <div style={{ marginTop: 10, fontSize: 14, color: "var(--text-secondary)" }}>{t("platform.detail.cooldownNote", "While cooling down the platform is skipped; requests move to the next platform in the group.")}</div>
              )}
            </Card>
            <Card title={t("platform.detail.peakTitle", "Peak hours")} hint={disableDuringPeak ? t("platform.peakDisableOn", "Disable on") : t("platform.peakDisableOff", "Disable off")} testId="row-detail-peak">
              {peakInfo.state === "none" ? (
                <div style={{ fontSize: 14, color: "var(--text-tertiary)" }}>{t("platform.peakNone", "No peak window")}</div>
              ) : (
                <>
                  <PeakTimeline info={peakInfo} height={10} ticks />
                  {hitWin && (
                    <div style={{ marginTop: 12, fontSize: 14, color: "var(--text-secondary)", display: "flex", alignItems: "center", gap: 7 }}>
                      <span style={badgeStyle("var(--primary)", "color-mix(in srgb, var(--primary) 10%, transparent)", "color-mix(in srgb, var(--primary) 30%, transparent)")}>Peak</span>
                      {peakWindows.map((w, i) => (
                        <span key={i}>{w.start_hour}–{w.end_hour}{i < peakWindows.length - 1 ? " / " : ""}</span>
                      ))}
                      · <span style={{ color: "var(--primary)", fontFamily: "var(--font-mono, monospace)", fontWeight: 600 }}>×{hitWin.multiplier ?? 1}</span>
                    </div>
                  )}
                  {!hitWin && (
                    <div style={{ marginTop: 10, fontSize: 14, color: "var(--text-secondary)" }}>
                      {peakWindows.map((w, i) => (
                        <span key={i}>{w.start_hour}–{w.end_hour} ×{w.multiplier ?? 1}{i < peakWindows.length - 1 ? " / " : ""}</span>
                      ))}
                    </div>
                  )}
                </>
              )}
            </Card>
          </div>
          {(groupsOf ?? []).length > 0 && (
            <div data-testid="row-detail-groups" style={{ marginTop: 14 }}>
              <div style={{ fontSize: 14, marginBottom: 6 }}>
                <b style={{ fontWeight: 650 }}>{t("group.lp.sectionTitle", "Priority in each group")}</b>
                <span style={{ color: "var(--text-tertiary)", marginLeft: 8 }}>{t("group.lp.sectionHint", "Tier L descending, then P ascending; click L · P to edit")}</span>
              </div>
              <div style={{ display: "flex", flexDirection: "column", gap: 6 }}>
                {(groupsOf ?? []).map(g => (
                  <div key={g.gid} style={{ display: "grid", gridTemplateColumns: "minmax(120px,1fr) 120px 110px minmax(0,3fr)", gap: 10, alignItems: "center", border: "1px solid var(--border)", borderRadius: 10, padding: "6px 12px", fontSize: 14 }}>
                    <span style={{ fontWeight: 600, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{g.name}</span>
                    <span style={badgeStyle("var(--primary)", "color-mix(in srgb, var(--primary) 10%, transparent)", "color-mix(in srgb, var(--primary) 30%, transparent)")}>{routingModeLabel(t, g.mode)}</span>
                    <span>{chipFor(g)}</span>
                    <span style={{ color: "var(--text-secondary)" }}>{effectText(g)}</span>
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

/** 额度窗口秒数 → 人读（3600→1 小时 / 86400→1 天）。 */
function formatWindowSecs(secs: number): string {
  if (secs % 86400 === 0) return `${secs / 86400} ${secs / 86400 > 1 ? "days" : "day"}`;
  if (secs % 3600 === 0) return `${secs / 3600} ${secs / 3600 > 1 ? "hours" : "hour"}`;
  if (secs % 60 === 0) return `${secs / 60} min`;
  return `${secs}s`;
}
