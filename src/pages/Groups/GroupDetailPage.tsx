// GroupDetailPage — G3 分组详情页（设计稿「分组页终稿」1:1 独立成页）。
// 双栏观测台：中央统计带 + 桑基 flow + 成员表 + 模型映射 / 右候选序 + 最近路由 + 7 天趋势 + 组操作。
// 数据源全部复用现有 API；idiom 同 GroupEditPanel（页内独立视图态，Groups.tsx detailTarget 分支渲染）。
import { Fragment, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import type { GroupDetail, GroupLastRequest, Platform, PlatformErrorStatus, PlatformUsageStats } from "../../services/api";
import { GroupLastRequest as GroupLastRequestBadge } from "./GroupLastRequest";
import { groupFlowApi, platformApi } from "../../services/api";
import { buildStatusOptions, idsForSelection, PLATFORM_STATUS_OPTIONS } from "./statusSelect";
import { GroupSidePanels, staticOrder } from "./GroupSidePanels";
import type { CardsSnapshot } from "./GroupListItem";
import { GroupFlowPanel } from "./GroupFlowPanel";
import { PlatformRow, PlatformRowCols } from "../platforms/PlatformRow";
import { ModelTestPanel } from "../ModelTestPanel";
import { formatNumber, formatMoney, formatPercent, successRate as calcSuccessRate } from "../../utils/formatters";
import { routingModeLabel } from "../../domains/groups";
import { Button } from "@/components/ui/button";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { useDisplayCurrency } from "../../utils/displayCurrency";

// 设计稿 token 映射：pgtop / pgbody / acard / seclab / 统计带 / memrow 全部按 6-整体风格与分组页.html。
const seclabStyle: React.CSSProperties = {
  fontSize: 14, color: "var(--text-tertiary)", fontFamily: "var(--font-mono, monospace)",
  letterSpacing: "1.2px", marginBottom: 8, textTransform: "uppercase",
};
const acardStyle: React.CSSProperties = {
  background: "var(--card)", border: "1px solid var(--border)", borderRadius: 10,
  padding: 12, boxShadow: "0 1px 3px rgba(28,36,48,.05)",
};

/** 中央统计带单卡（bigstat + statlab + delt）。 */
function StatCard(props: { big: React.ReactNode; label: string; delt?: React.ReactNode; deltUp?: boolean; children?: React.ReactNode }) {
  return (
    <div style={acardStyle}>
      <div style={{ fontSize: 28, fontWeight: 600, letterSpacing: "-.5px", fontVariantNumeric: "tabular-nums" }}>{props.big}</div>
      <div style={{ fontSize: 14, color: "var(--text-tertiary)", marginTop: 2 }}>{props.label}</div>
      {props.delt != null && (
        <div style={{ fontSize: 14, marginTop: 4, color: props.deltUp ? "var(--color-success, #1F9D61)" : "var(--color-danger, #D14B4B)" }}>{props.delt}</div>
      )}
      {props.children}
    </div>
  );
}

/** 右栏 7 天趋势卡：daily API → 请求量 Top2 平台各一排柱。 */
function TrendCard(props: { groupKey: string; t: TFunction; platName: (id: number) => string }) {
  const [rows, setRows] = useState<{ day: string; platform_id: number; requests: number }[]>([]);
  useEffect(() => {
    let cancelled = false;
    groupFlowApi.daily(props.groupKey)
      .then(r => { if (!cancelled) setRows(r); })
      .catch(() => { if (!cancelled) setRows([]); });
    return () => { cancelled = true; };
  }, [props.groupKey]);
  const days = useMemo(() => [...new Set(rows.map(r => r.day))].sort(), [rows]);
  const platTotals = useMemo(() => {
    const m = new Map<number, number>();
    for (const r of rows) m.set(r.platform_id, (m.get(r.platform_id) ?? 0) + r.requests);
    return [...m.entries()].sort((a, b) => b[1] - a[1]);
  }, [rows]);
  const top = platTotals.slice(0, 2);
  const total7d = platTotals.reduce((s, [, v]) => s + v, 0);
  const maxDay = useMemo(() => {
    const m = new Map<string, number>();
    for (const r of rows) m.set(r.day, (m.get(r.day) ?? 0) + r.requests);
    return Math.max(1, ...m.values());
  }, [rows]);
  const chartColors = ["var(--chart-1)", "var(--chart-2)"];
  return (
    <div data-testid="detail-trend">
      <div style={seclabStyle}>7d</div>
      <div style={acardStyle} data-empty={rows.length === 0 ? "yes" : "no"}>
        {rows.length === 0 ? (
          <div style={{ fontSize: 14, color: "var(--text-tertiary)", padding: "10px 0" }}>{props.t("group.flow.empty", "No requests in window")}</div>
        ) : (
          <>
            {top.map(([pid], i) => (
              <div key={pid} style={{ display: "flex", gap: 4, alignItems: "flex-end", height: i === 0 ? 56 : 26, marginTop: i === 0 ? 0 : 2 }}>
                {days.map(day => {
                  const v = rows.find(r => r.day === day && r.platform_id === pid)?.requests ?? 0;
                  return (
                    <i key={day} title={props.platName(pid) + " · " + day + " · " + v}
                      style={{ flex: 1, height: Math.max(4, Math.round(v / maxDay * 100)) + "%", background: chartColors[i], borderRadius: "2px 2px 0 0", display: "block" }} />
                  );
                })}
              </div>
            ))}
            <div style={{ fontFamily: "var(--font-mono, monospace)", fontSize: 14, marginTop: 6, color: "var(--text-tertiary)" }}>
              {top.map(([pid], i) => <span key={pid}>{i > 0 ? " " : ""}<span style={{ color: chartColors[i] }}>■</span> {props.platName(pid)}</span>)}
              {" · "}{formatNumber(total7d)}
            </div>
          </>
        )}
      </div>
    </div>
  );
}


/** 中央成员表：复用列表页 PlatformRow 行卡（配额/coding plan 档位/刷新/优先级/启停/展开明细）+ 底部模型映射。 */
function MembersCard(props: {
  detail: GroupDetail;
  platforms: Platform[];
  cards: CardsSnapshot;
  cardService: import("../../components/platforms/usePlatformCards").PlatformCardService;
  lang: string;
  t: TFunction;
  onEditPlatform: (p: Platform) => void;
  onSetLevelPriority?: (pid: number, v: number) => void;
  /** 展开面板「高峰期禁用」开关（同列表页 onSetDisableDuringPeak）。 */
  onSetDisableDuringPeak?: (p: Platform, next: boolean) => Promise<void> | void;
  onDeleteMapping: (groupId: number, index: number) => void;
  onAddPlatform?: () => void;
  /** 成员行「删除平台…」→ 父级删/移出确认 modal（列表页 actions.onDelete 同语义）。 */
  onDeletePlatform?: (id: number) => void;
  /** 批量操作（对齐列表页 GroupListItem：批量条 → 父级渲染的 4 个批量 modal）。 */
  onBatchDelete: (ids: number[], gid: number) => void;
  onBatchOverrideModels: (ids: number[], gid: number) => void;
  onBatchSetStatus: (ids: number[], gid: number) => void;
  onBatchMoveGroup: (ids: number[], gid: number) => void;
  /** 批量操作完成信号（每次成功 +1）；非删除类批量靠本信号强制退出多选。 */
  batchDoneSignal?: number;
  /** 成员行拖拽（复用列表页 usePlatformDrag：组内重排 priority 序，WKWebView pointer 方案） */
  onMemberPointerDown?: (ev: React.PointerEvent, pid: number, gid: number) => void;
  memberDropIndicator?: { gid: number; idx: number } | null;
}) {
  const { detail, cards, t } = props;
  const gps = detail.platforms;
  const fullPlats = gps
    .map(gp => props.platforms.find(pp => pp.id === gp.platform.id))
    .filter((pp): pp is Platform => !!pp);
  const [memberExpanded, setMemberExpanded] = useState<Set<number>>(new Set());
  const toggleMember = (id: number, next: boolean) => {
    setMemberExpanded(prev => { const s = new Set(prev); if (next) s.add(id); else s.delete(id); return s; });
  };
  // ── 多选模式（对齐列表页 GroupListItem：批量条 + 行 checkbox + 父级批量 modal）──
  const [mode, setMode] = useState<"view" | "select">("view");
  const [selectedIds, setSelectedIds] = useState<Set<number>>(new Set());
  // 按状态选数据：下拉首次展开拉一次；null = 未拉（含拉失败后重试语义）。
  const [errStatus, setErrStatus] = useState<PlatformErrorStatus[] | null>(null);
  // 批量删除成功后：selectedIds 内平台从 gps 全消失 → 自动退出多选模式。
  useEffect(() => {
    if (mode !== "select" || selectedIds.size === 0) return;
    const currentIds = new Set(gps.map(gp => gp.platform.id));
    const anyAlive = [...selectedIds].some(id => currentIds.has(id));
    if (!anyAlive) {
      setMode("view");
      setSelectedIds(new Set());
    }
  }, [gps, mode, selectedIds]);
  // 非删除类批量成功：靠父级 batchDoneSignal 自增强制退出多选模式（初始 0 跳过）。
  const batchDoneSignalRef = useRef(0);
  useEffect(() => {
    if (props.batchDoneSignal === undefined) return;
    if (props.batchDoneSignal === batchDoneSignalRef.current) return;
    batchDoneSignalRef.current = props.batchDoneSignal;
    if (mode === "select") {
      setMode("view");
      setSelectedIds(new Set());
    }
  }, [props.batchDoneSignal, mode]);
  const statusOptions = errStatus !== null
    ? buildStatusOptions(errStatus, fullPlats)
    : [];
  const bactBtn: React.CSSProperties = { fontSize: 14, padding: "3px 9px", height: "auto", borderRadius: 6, background: "var(--secondary)", border: "1px solid var(--border)" };
  return (
    <div style={{ ...acardStyle, padding: 0, overflow: "hidden" }} data-testid="detail-members" data-group-id={detail.group.id}>
      <div style={{ display: "flex", alignItems: "center", gap: 8, padding: "10px 14px", borderBottom: "1px solid var(--border)" }}>
        <b style={{ fontSize: 14 }}>{t("group.detail.members", "Member platforms")} · {fullPlats.length}</b>
        <span style={{ fontFamily: "var(--font-mono, monospace)", fontSize: 14, color: "var(--text-tertiary)" }}>{t("group.detail.byCandidateOrder", "by candidate order")}</span>
        <div style={{ flex: 1 }} />
        {fullPlats.length > 0 && (
          <Button variant="ghost" data-testid="detail-multi-select" style={{ height: "auto", padding: "4px 10px", fontSize: 14, ...(mode === "select" ? { background: "var(--accent-subtle)", color: "var(--primary)" } : {}) }}
            onClick={() => { setMode("select"); setSelectedIds(new Set()); }}>
            {t("group.batchOps", "Multi-select")}
          </Button>
        )}
        {props.onAddPlatform && (
          <Button variant="outline" style={{ height: "auto", padding: "4px 10px", fontSize: 14 }} onClick={props.onAddPlatform}>
            {t("group.detail.addPlatform", "+ Add platform")}
          </Button>
        )}
      </div>
      {/* 批量条（对齐列表页 GroupListItem .batchbar）：多选模式下成员行上方常驻 */}
      {mode === "select" && (
        <div data-testid="detail-batchbar" style={{
          display: "flex", alignItems: "center", gap: 8, padding: "8px 14px", flexWrap: "wrap",
          background: "var(--accent-subtle)", borderBottom: "1px solid color-mix(in srgb, var(--primary) 35%, transparent)",
          fontSize: 14, color: "var(--text-secondary)",
        }}>
          <span style={{ fontWeight: 620, color: "var(--primary)" }}>{t("group.selectedCount", "{{count}} selected", { count: selectedIds.size })}</span>
          <span style={{ width: 1, height: 14, background: "color-mix(in srgb, var(--foreground) 12%, transparent)" }} />
          <Button variant="ghost" data-testid="detail-batch-delete" disabled={selectedIds.size === 0} style={{ ...bactBtn, color: "var(--color-danger)" }}
            onClick={() => props.onBatchDelete([...selectedIds], detail.group.id)}>
            {t("group.batchDelete", "Delete selected")}
          </Button>
          <Button variant="ghost" data-testid="detail-batch-move" disabled={selectedIds.size === 0} style={bactBtn}
            onClick={() => props.onBatchMoveGroup([...selectedIds], detail.group.id)}>
            {t("group.batchMoveGroup", "Move to group")}
          </Button>
          <Button variant="ghost" data-testid="detail-batch-status" disabled={selectedIds.size === 0} style={bactBtn}
            onClick={() => props.onBatchSetStatus([...selectedIds], detail.group.id)}>
            {t("group.batchSetStatus", "Change status")}
          </Button>
          <Button variant="ghost" data-testid="detail-batch-override" disabled={selectedIds.size === 0} style={bactBtn}
            onClick={() => props.onBatchOverrideModels([...selectedIds], detail.group.id)}>
            {t("group.batchOverrideModels", "Override models")}
          </Button>
          <Button variant="ghost" data-testid="detail-batch-select-all" style={bactBtn}
            onClick={() => setSelectedIds(new Set(fullPlats.map(p => p.id)))}>
            {t("group.selectAll", "Select all")}
          </Button>
          {/* 按状态选（plat-select-status）：动态错误码选项；口径同列表页。 */}
          <Select
            onOpenChange={(open) => {
              if (open) {
                platformApi.errorStatus()
                  .then(r => setErrStatus(r.filter(i => !(i.source === "cooldown" && i.until_ms !== null && i.until_ms < Date.now()))))
                  .catch(() => setErrStatus([]));
              }
            }}
            value=""
            onValueChange={(v) => {
              const ids = idsForSelection(v, errStatus ?? [], fullPlats);
              if (ids.size > 0) setSelectedIds(ids);
            }}
          >
            <SelectTrigger style={{ fontSize: 14, height: "auto", padding: "3px 9px", minHeight: 26, width: "auto", background: "var(--secondary)" }}>
              <SelectValue placeholder={t("group.selectByStatus", "Select by status")} />
            </SelectTrigger>
            <SelectContent>
              {PLATFORM_STATUS_OPTIONS.map(o => (
                <SelectItem key={o.value} value={o.value} data-testid={`group-batch-status-opt-${o.value}`} style={{ fontSize: 14 }}>
                  {`${t(o.labelKey, o.fallback)} (${fullPlats.filter(p => p.status === o.status).length})`}
                </SelectItem>
              ))}
              {statusOptions.map(o => (
                <SelectItem key={o.value} value={o.value} data-testid={`group-batch-status-opt-${o.value}`} style={{ fontSize: 14 }}>
                  {`${t(o.labelKey, o.fallback)} (${o.count})`}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <span data-testid="detail-batch-cancel" onClick={() => { setMode("view"); setSelectedIds(new Set()); }}
            style={{ marginLeft: "auto", fontSize: 14, color: "var(--text-tertiary)", cursor: "pointer" }}>
            {t("group.cancelMultiSelect", "Cancel multi-select")}
          </span>
        </div>
      )}
      {fullPlats.length > 0 && <PlatformRowCols t={t} />}
      {fullPlats.length === 0 ? (
        <div style={{ fontSize: 14, color: "var(--text-tertiary)", padding: "18px 14px" }}>{t("group.detailEmpty", "This group has no platforms yet. Drag ungrouped platforms here so requests have somewhere to go.")}</div>
      ) : fullPlats.map((p, idx) => {
        const gp = gps.find(g => g.platform.id === p.id);
        return (
          <Fragment key={p.id}>
            {props.memberDropIndicator?.gid === detail.group.id && props.memberDropIndicator.idx === idx && (
              <div style={{ height: 2, background: "var(--accent)", borderRadius: 1, margin: "-1px 0", opacity: 0.7 }} />
            )}
            <div data-plat-id={p.id} data-gp-id={p.id}>
              <PlatformRow
                platform={p}
                showLastOutcome
                usage={cards.usageMap[p.id]}
                quotaRaw={cards.quotaMap[p.id]}
                quotaPreferReal={!!cards.quotaRealIds[p.id]}
                onRefreshQuota={cards.refreshQuota ? (pp) => { void cards.refreshQuota!(pp); } : undefined}
                refreshing={!!cards.quotaRefreshing[p.id]}
                lastTest={cards.lastTestMap[p.id]}
                manualResult={cards.testResults[p.id]}
                testing={cards.testingId === p.id}
                expanded={memberExpanded.has(p.id)}
                selecting={mode === "select"}
                selected={selectedIds.has(p.id)}
                onSelect={() => setSelectedIds(prev => {
                  const s = new Set(prev);
                  s.has(p.id) ? s.delete(p.id) : s.add(p.id);
                  return s;
                })}
                onToggleExpanded={(next) => toggleMember(p.id, next)}
                onToggle={(pp) => props.cardService.onToggleEnabled(pp)}
                onEdit={props.onEditPlatform}
                onDetail={(pp) => props.cardService.onDetail(pp)}
                onShare={(pp) => props.cardService.onShare(pp)}
                onDuplicate={(pp) => props.cardService.onDuplicate(pp)}
                onViewLogs={(pp) => props.cardService.onViewLogs(pp)}
                onQuickTest={(pp) => props.cardService.onQuickTest(pp)}
                onCustomTest={(pp) => props.cardService.onCustomTest(pp)}
                onDelete={(id) => props.onDeletePlatform?.(id)}
                onSetDisableDuringPeak={props.onSetDisableDuringPeak}
                levelPriority={gp?.level_priority}
                onLevelPriorityChange={gp != null && props.onSetLevelPriority ? (v) => props.onSetLevelPriority!(p.id, v) : undefined}
                t={t}
                lang={props.lang}
                lead={
                  <span style={{ display: "inline-flex", alignItems: "center", gap: 3 }}>
                    {props.onMemberPointerDown && (
                      <span data-testid="detail-drag-handle" onPointerDown={(e) => props.onMemberPointerDown!(e, p.id, detail.group.id)}
                        style={{ cursor: "grab", display: "inline-flex", alignItems: "center", touchAction: "none", color: "var(--text-tertiary)", opacity: 0.85 }}
                        title={t("group.dragPlatform", "Drag to reorder / move to another group")}>
                        <svg width="9" height="14" viewBox="0 0 10 16" fill="currentColor"><circle cx="3" cy="3" r="1.4" /><circle cx="7" cy="3" r="1.4" /><circle cx="3" cy="8" r="1.4" /><circle cx="7" cy="8" r="1.4" /><circle cx="3" cy="13" r="1.4" /><circle cx="7" cy="13" r="1.4" /></svg>
                      </span>
                    )}
                    <span title={t("group.candidates.posReason", "Priority {{level}} / order {{prio}}", { level: gp?.level_priority, prio: gp?.priority })} style={{ fontFamily: "var(--font-mono, monospace)", fontSize: 14, color: "var(--text-tertiary)" }}>#{idx + 1}</span>
                  </span>
                }
              />
            </div>
          </Fragment>
        );
      })}
      {/* 模型映射（设计稿 mp 行：source chip → 平台 chip → 目标模型 chip） */}
      {detail.model_mappings.length > 0 && (
        <div style={{ borderTop: "1px solid var(--border)" }} data-testid="detail-mappings">
          <div style={{ padding: "8px 14px 4px", display: "flex", alignItems: "center", gap: 6 }}>
            <span style={{ ...seclabStyle, display: "inline", marginBottom: 0 }}>{t("group.detail.mappings", "Model mappings")} · {detail.model_mappings.length}</span>
          </div>
          {detail.model_mappings.map((m, mi) => {
            const gp = gps.find(g => g.platform.id === m.target_platform_id);
            return (
              <div key={mi} style={{ display: "flex", alignItems: "center", gap: 8, padding: "7px 14px", fontSize: 14 }}>
                <span className="chip" style={{ fontFamily: "var(--font-mono, monospace)", fontSize: 14, border: "1px solid color-mix(in srgb, var(--primary) 35%, transparent)", color: "var(--primary)", borderRadius: 6, padding: "2px 8px", background: "var(--accent-subtle, #FAFBFC)" }}>{m.source_model}</span>
                <span style={{ color: "var(--chart-2, #A377E8)" }}>⟶</span>
                {gp && <span className="chip" style={{ fontFamily: "var(--font-mono, monospace)", fontSize: 14, border: "1px solid var(--border)", borderRadius: 6, padding: "2px 8px", background: "var(--secondary, #FAFBFC)" }}>{gp.platform.platform_type}</span>}
                {gp && <span style={{ color: "var(--chart-2, #A377E8)" }}>⟶</span>}
                <span className="chip" style={{ fontFamily: "var(--font-mono, monospace)", fontSize: 14, border: "1px solid var(--border)", borderRadius: 6, padding: "2px 8px", background: "var(--secondary, #FAFBFC)", minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{m.target_model}</span>
                <div style={{ flex: 1 }} />
                <Button variant="ghost" size="icon" style={{ width: 22, height: 22, minWidth: 22 }} onClick={() => props.onDeleteMapping(detail.group.id, mi)} title={t("group.deleteMapping", "Delete mapping")}>
                  <svg width="10" height="10" viewBox="0 0 10 10" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round"><path d="M2 2l6 6M8 2l-6 6" /></svg>
                </Button>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}


/** 分组详情页（G3 设计稿「分组页终稿」1:1 三栏）。由 Groups.tsx detailTarget 分支渲染。 */
export function GroupDetailPage(props: {
  detail: GroupDetail;
  details?: GroupDetail[]; // 兼容旧调用方；详情页不再消费（全局统计属列表页信息）
  platforms: Platform[];
  t: TFunction;
  groupStats: Record<string, PlatformUsageStats>;
  groupLast: Record<string, GroupLastRequest>;
  onNavigate?: (id: string, context?: { groupKey?: string; logId?: string }) => void;
  cards: CardsSnapshot;
  cardService: import("../../components/platforms/usePlatformCards").PlatformCardService;
  groupTestRunning: boolean;
  onSelectGroup: (id: number) => void;
  onClose: () => void;
  onEditGroup: (detail: GroupDetail) => void;
  onTestGroup: (group: GroupDetail["group"], gps: GroupDetail["platforms"]) => void;
  onEditPlatform: (p: Platform) => void;
  onSetLevelPriority: (groupId: number, pid: number, v: number) => void;
  onSetDisableDuringPeak?: (p: Platform, next: boolean) => Promise<void> | void;
  onDeleteMapping: (groupId: number, index: number) => void;
  onAddPlatform?: () => void;
  /** 成员行「删除平台…」→ 父级删/移出确认 modal（列表页 actions.onDelete 同语义）。 */
  onDeletePlatform?: (id: number) => void;
  /** 批量操作（对齐列表页；modal 由 Groups.tsx 共享弹窗段渲染）。 */
  onBatchDelete: (ids: number[], gid: number) => void;
  onBatchOverrideModels: (ids: number[], gid: number) => void;
  onBatchSetStatus: (ids: number[], gid: number) => void;
  onBatchMoveGroup: (ids: number[], gid: number) => void;
  /** 批量操作完成信号（每次成功 +1）→ MembersCard 自动退出多选。 */
  batchDoneSignal?: number;
  /** 成员行拖拽（Groups.tsx 注入 usePlatformDrag 句柄） */
  onMemberPointerDown?: (ev: React.PointerEvent, pid: number, gid: number) => void;
  memberDropIndicator?: { gid: number; idx: number } | null;
}) {
  useDisplayCurrency();
  const { detail, platforms, t, groupStats, cards, cardService } = props;
  const { i18n } = useTranslation();
  const { group } = detail;
  const gps = detail.platforms;
  const u = groupStats[group.group_key];
  const sRate = u ? calcSuccessRate(u.success_count, u.total_requests) : 0;
  const ordered = staticOrder(gps);
  const isLB = group.routing_mode === "load_balance";
  const platName = (id: number) => gps.find(g => g.platform.id === id)?.platform.platform_type ?? ("#" + id);
  return (
    <div data-testid="group-detail-page" style={{ display: "flex", flexDirection: "column", width: "100%", border: "1px solid var(--border)", borderRadius: 10, overflow: "hidden", background: "var(--card)", boxShadow: "0 1px 3px rgba(28,36,48,.05)" }}>
      {/* pgtop */}
      <div style={{ display: "flex", gap: 10, alignItems: "center", flexWrap: "wrap", padding: "12px 16px", borderBottom: "1px solid var(--border)", background: "var(--secondary, #FAFBFC)" }}>
        <Button variant="ghost" size="icon" style={{ height: "auto" }} onClick={props.onClose} title={t("action.back", "Back")} data-testid="detail-back">
          <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round"><path d="M19 12H5M12 19l-7-7 7-7" /></svg>
        </Button>
        <h1 style={{ fontSize: 15, fontWeight: 700, margin: 0 }}>{t("nav.groups", "Groups")}</h1>
        {/* 当前组名必须上屏：详情页全页无组名时无法辨认展示的是哪个组 */}
        <span style={{ fontSize: 14, fontWeight: 600, minWidth: 0, overflowWrap: "anywhere" }}>{group.name}</span>
        {/* 计数只显当前组自己的成员数；details.length/全量关联和是别的分组的信息，禁入详情页（2026-10-27 用户报） */}
        <span style={{ fontSize: 14, color: "var(--text-tertiary)" }}>{detail.platforms.length} {t("group.platforms", "Platforms")}</span>
        <div style={{ flex: 1 }} />
        <GroupLastRequestBadge
          last={props.groupLast[group.group_key]}
          onOpen={props.onNavigate ? (logId) => props.onNavigate!("logs", { groupKey: group.group_key, logId }) : undefined}
        />
      </div>
      {/* pgbody：1fr / 264px */}
      <div className="grid min-w-0 grid-cols-1 items-start gap-3 p-3 sm:p-4 2xl:grid-cols-[minmax(0,1fr)_264px]" style={{ background: "linear-gradient(180deg, var(--secondary, #FBFBFD), transparent)" }}>
        {/* 中央：统计带 + flow + 成员表 */}
        <div style={{ display: "flex", flexDirection: "column", gap: 12, minWidth: 0 }}>
          <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,220px),1fr))] gap-2.5" data-testid="detail-stats">
            <StatCard big={formatNumber(u?.today_tokens ?? 0)} label={t("group.detail.todayTokens", "Today's tokens")} />
            <StatCard big={formatMoney(u?.today_cost ?? 0)} label={t("group.stats.todayCost", "Today cost")} />
            <StatCard big={<>{u && u.total_requests > 0 ? formatPercent(sRate, 1) : "—"}{u && u.total_requests > 0 ? <em style={{ fontStyle: "normal", fontSize: 14, color: "var(--text-tertiary)", fontWeight: 400 }}>%</em> : null}</>}
              label={t("group.detail.successRate", "Success rate")}
              delt={u && u.total_requests > 0 ? (u.total_requests - u.success_count) + " " + t("group.detail.failedCount", "failed") : undefined}
              deltUp={false} />
            <div style={{ ...acardStyle, borderColor: "var(--primary)", background: "linear-gradient(150deg, var(--accent-subtle, #FBF9FE), var(--card))" }} data-testid="detail-next-request">
              <div style={{ fontSize: 14, letterSpacing: "1.2px", color: "var(--text-tertiary)", fontFamily: "var(--font-mono, monospace)" }}>
                {isLB ? t("group.next.lbTitle", "Next request · by weight") : t("group.next.title", "Next request")}
              </div>
              <div style={{ fontSize: 15, fontWeight: 700, marginTop: 5 }}>
                {ordered.length === 0
                  ? <span style={{ fontSize: 14, color: "var(--text-tertiary)" }}>{t("group.candidates.none", "No enabled candidate platforms")}</span>
                  : isLB
                    ? t("group.next.distributed", { defaultValue: "Weighted distribution ({{n}} candidates)", n: ordered.length })
                    : <>→ <b style={{ color: "var(--primary)" }}>{ordered[0].platform.platform_type}</b></>}
              </div>
              <div style={{ display: "flex", flexWrap: "wrap", gap: 4, marginTop: 8 }}>
                {ordered.map((g, i) => (
                  <span key={g.platform.id} style={{
                    fontSize: 14, border: "1px solid " + (i === 0 && !isLB ? "var(--primary)" : "var(--border)"), borderRadius: 99,
                    padding: "2px 9px", color: i === 0 && !isLB ? "var(--primary)" : "var(--text-tertiary)",
                    fontWeight: i === 0 && !isLB ? 600 : 400, background: i === 0 && !isLB ? "var(--accent-subtle)" : "transparent",
                  }}>
                    #{i + 1} {g.platform.platform_type}{i === 0 && !isLB ? " ✓" : ""}
                  </span>
                ))}
              </div>
              <div style={{ fontSize: 14, color: "var(--text-tertiary)", marginTop: 7 }}>{routingModeLabel(t, group.routing_mode)}</div>
            </div>
          </div>
          <div style={{ border: "1px solid var(--border)", borderRadius: 10, background: "var(--card)", minWidth: 0, overflowX: "auto" }} data-testid="detail-flow">
            <GroupFlowPanel groupKey={group.group_key} gps={gps} />
          </div>
          <MembersCard
            detail={detail} platforms={platforms} cards={cards} cardService={cardService}
            lang={i18n.language} t={t}
            onEditPlatform={props.onEditPlatform}
            onDeleteMapping={props.onDeleteMapping}
            onAddPlatform={props.onAddPlatform}
            onDeletePlatform={props.onDeletePlatform}
            onBatchDelete={props.onBatchDelete}
            onBatchOverrideModels={props.onBatchOverrideModels}
            onBatchSetStatus={props.onBatchSetStatus}
            onBatchMoveGroup={props.onBatchMoveGroup}
            batchDoneSignal={props.batchDoneSignal}
            onSetLevelPriority={(pid, v) => props.onSetLevelPriority(group.id, pid, v)}
            onSetDisableDuringPeak={props.onSetDisableDuringPeak}
            onMemberPointerDown={props.onMemberPointerDown}
            memberDropIndicator={props.memberDropIndicator}
          />
        </div>
        {/* 右：候选序 + 最近路由 + 趋势 + 组操作 */}
        <div>
          <GroupSidePanels group={group} gps={gps} />
          <TrendCard groupKey={group.group_key} t={t} platName={platName} />
          <div style={{ marginTop: 14 }}>
            <div style={seclabStyle}>{t("group.detail.groupOps", "Group actions")}</div>
            <div style={{ display: "flex", flexDirection: "column", gap: 6 }}>
              <Button variant="outline" style={{ justifyContent: "flex-start", height: "auto", padding: "6px 10px", fontSize: 14 }}
                disabled={gps.filter(gp => gp.platform.status === "enabled").length === 0 || props.groupTestRunning}
                onClick={() => props.onTestGroup(group, gps)}>
                {t("group.testAll", "Test all platforms in this group")}
              </Button>
              <Button variant="outline" style={{ justifyContent: "flex-start", height: "auto", padding: "6px 10px", fontSize: 14 }}
                onClick={() => props.onEditGroup(detail)}>
                {t("action.edit", "Edit")}
              </Button>
            </div>
          </div>
        </div>
      </div>
      {/* 自定义测试弹窗（与 GroupListView 同款；ModelTestPanel 自带 overlay 且经 createPortal 挂 body） */}
      {cards.testingPlatform != null && cards.setTestingPlatform != null && (
        <ModelTestPanel
          platform={cards.testingPlatform}
          onClose={() => cards.setTestingPlatform!(null)}
          onResult={(success) => {
            const tp = cards.testingPlatform;
            if (tp && cards.setTestResults) cards.setTestResults(prev => ({ ...prev, [tp.id]: success ? "ok" : "fail" }));
          }}
        />
      )}
    </div>
  );
}
