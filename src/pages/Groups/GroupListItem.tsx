import { Fragment, memo, useState, useEffect, useRef } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import type { GroupDetail, GroupLastRequest, GroupPlatformDetail, Platform, PlatformUsageStats, PurgeCandidate, PlatformErrorStatus } from "../../services/api";
import { buildStatusOptions, idsForSelection, PLATFORM_STATUS_OPTIONS } from "./statusSelect";
import { platformApi } from "../../services/api";
import { formatMoney, formatPercent, formatNumber, successRate as calcSuccessRate } from "../../utils/formatters";
import { makeRipple } from "../../components/shared";
import type { PlatformCardActions, PlatformCardService } from "../../components/platforms/usePlatformCards";
import { PlatformRow, PlatformRowCols, type GroupLp } from "../platforms/PlatformRow";
import { groupColor } from "../platforms/groupColor";
import type { PlatformModels, RoutingMode } from "../../services/api";
import { ROUTING_MODES, routingModeLabel, routingModeDesc } from "../../domains/groups/routing";
import { GroupLastRequest as GroupLastRequestBadge } from "./GroupLastRequest";
import type { DragHandleProps } from "../../components/SortableList";
import { buildClaudeCommand, buildCodexCommand, buildPiCommand } from "../../domains/groups";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import {
  DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem,
} from "@/components/ui/dropdown-menu";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { useDisplayCurrency } from "../../utils/displayCurrency";

/** 令牌脱敏：前 10 位 + 省略 + 后 4 位（过短原样）。 */
function maskToken(k: string): string {
  return k.length <= 16 ? k : `${k.slice(0, 10)}\u00b7\u00b7\u00b7${k.slice(-4)}`;
}

/** 「优先级如何生效」：三种主路由方式有专属说明，其余沿用路由方式说明。 */
function priorityNote(t: TFunction, mode: RoutingMode): string {
  if (mode === "failover") return t("group.priorityNote.failover", "Higher L first; within a tier, expiring sooner first, then more quota left; on failure the request falls to the next; broken or cooling platforms are skipped.");
  if (mode === "health_aware") return t("group.priorityNote.health_aware", "L always leads; within the same tier, plans with more quota left and pay-as-you-go platforms with lower unit price go first, ties split by weighted random.");
  if (mode === "load_balance") return t("group.priorityNote.load_balance", "Effective weight = weight × L.");
  return routingModeDesc(t, mode);
}

/** usePlatformCards 的卡片展示状态快照（memo 化子组件按需接收） */
export interface CardsSnapshot {
  quotaMap: Record<number, import("../../services/api").PlatformQuota>;
  quotaRealIds: Record<number, boolean>;
  quotaRefreshing: Record<number, boolean>;
  usageMap: Record<number, PlatformUsageStats>;
  expandedIds: Set<number>;
  testResults: Record<number, "ok" | "fail">;
  testingId: number | null;
  faviconFailed: Set<number>;
  lastTestMap: Record<number, import("../../services/api").LastTestResult>;
  /** 真查刷新（usePlatformCards 同款）；详情页成员行刷新按钮用，缺省不渲染按钮 */
  refreshQuota?: (p: Platform, opts?: { silent?: boolean }) => Promise<void>;
  /** 自定义测试（usePlatformCards 全量快照带；详情页 ModelTestPanel 用，缺省不渲染面板） */
  testingPlatform?: Platform | null;
  setTestingPlatform?: React.Dispatch<React.SetStateAction<Platform | null>>;
  setTestResults?: React.Dispatch<React.SetStateAction<Record<number, "ok" | "fail">>>;
}

/** GroupListItem props：每个分组行的全部渲染依赖，显式化为 props 以支持 React.memo 细粒度更新。 */
export interface GroupListItemProps {
  // 数据
  detail: GroupDetail;
  index: number;
  usageStat: PlatformUsageStats | undefined;
  lastRequest: GroupLastRequest | undefined;
  balance: number | undefined;
  platforms: Platform[];
  // 折叠 / 拖拽 UI 状态
  isExpanded: boolean;
  isDragOver: boolean;
  dropIndicatorIdx: number | null; // 当前 gid 的 dropIndicator.idx，null = 无
  dropIndicatorTotal: number;      // fullPlats.length，计算末尾指示线用
  /** 搜索命中过滤：null/undefined = 不过滤（原行为），Set = 仅渲染 id 命中的平台卡 */
  visiblePlatformIds: Set<number> | null;
  /** 搜索态下强制展开（无视 collapsedGroups），让用户直接看到命中平台 */
  forceExpanded: boolean;
  // 测试状态（一键测试按钮 disabled）
  groupTestRunning: boolean;
  // cards 快照
  cards: CardsSnapshot;
  actions: PlatformCardActions;
  /** 卡片行为服务（票 12）：只吃 platform 的 7 个回调，页级一份 */
  cardService: PlatformCardService;
  // 稳定回调（父级 useCallback）
  t: TFunction;
  onToggleExpanded: (id: number) => void;
  onSetCollapsed: (updater: (prev: Set<number>) => Set<number>) => void;
  /** 打开独立详情页（观测台三栏） */
  onOpenDetail?: (id: number) => void;
  onEdit: (detail: GroupDetail) => void;
  onDelete: (id: number) => void;
  onToggleDefault: (group: GroupDetail["group"]) => void;
  onTestGroup: (group: GroupDetail["group"], gps: GroupPlatformDetail[]) => void;
  onCreatePlatform?: (presetGroupIds?: number[], lockedGroupId?: number) => void;
  onNavigate?: (id: string, context?: { groupId?: string; groupKey?: string; platformId?: number; platformName?: string; duplicate?: boolean; logId?: string }) => void;
  onPlatPointerDown: (e: React.PointerEvent, pid: number, gid: number) => void;
  onSetLevelPriority: (gid: number, pid: number, v: number) => void;
  /** 路由方式下拉切换（直接保存，toast 反馈） */
  onSetRoutingMode?: (gid: number, mode: RoutingMode) => void;
  /** 展开面板槽位格保存（整体覆盖 models） */
  onSaveModels?: (p: Platform, models: PlatformModels) => Promise<void> | void;
  /** 平台所属全部分组（L / 路由方式），按平台 id 索引 */
  membership?: Map<number, GroupLp[]>;
  /** 各组今日请求之和（算「占总请求」） */
  totalTodayRequests?: number;
  onPurgeDisabled: (gid: number) => void | Promise<void>;
  /** 批量删除：收 selectedIds + gid → 开 BatchDeleteModal（父级渲染 modal）。 */
  onBatchDelete: (ids: number[], gid: number) => void;
  /** 批量覆盖模型：收 selectedIds + gid → 开 BatchOverrideModelsModal（父级渲染 modal）。 */
  onBatchOverrideModels: (ids: number[], gid: number) => void;
  /** 批量改状态：收 selectedIds + gid → 开 BatchSetStatusModal（父级渲染 modal）。 */
  onBatchSetStatus: (ids: number[], gid: number) => void;
  /** 批量移组：收 selectedIds + gid → 开 BatchMoveGroupModal（父级渲染 modal）。 */
  onBatchMoveGroup: (ids: number[], gid: number) => void;
  /** 批量操作完成信号（每次成功 +1）；非删除类批量（平台仍存活，auto-exist effect 不触发）
   *  靠本信号强制退出多选模式。删除类靠平台从 gps 消失自动退出，不依赖本信号。 */
  batchDoneSignal?: number;
  // drag handle（来自 SortableList，每次由父 renderItem 传入，非稳定）
  handle: DragHandleProps;
}


/**
 * 单个分组段组件（G3 设计稿「平台管理页」.group 段式布局），React.memo 包裹。
 * 版式：group-head（折叠箭头 + 组名 + N 平台 + 今日/请求/成功率 + 多选/设置/⋯）
 * + 批量条 + 成员 PlatformRow 行 + 模型映射 chips。原卡片式渲染已按稿重写；
 * props 接口与全部 handler 保持不变（GroupListView 管线零改动）。
 */
export const GroupListItem = memo(function GroupListItem({
  detail, index, usageStat: u, lastRequest, balance, platforms,
  isExpanded, isDragOver, dropIndicatorIdx, dropIndicatorTotal,
  visiblePlatformIds, forceExpanded,
  groupTestRunning,
  cards, actions, cardService, t,
  onToggleExpanded: _onToggleExpanded, onSetCollapsed, onOpenDetail, onEdit, onDelete, onToggleDefault,
  onTestGroup, onCreatePlatform, onNavigate,
  onPlatPointerDown,
  onSetLevelPriority, onSetRoutingMode, onSaveModels, membership, totalTodayRequests, onPurgeDisabled,
  onBatchDelete,
  onBatchOverrideModels,
  onBatchSetStatus,
  onBatchMoveGroup,
  batchDoneSignal,
  handle,
}: GroupListItemProps) {
  useDisplayCurrency();
  const { group, platforms: gps, model_mappings } = detail;
  const { i18n } = useTranslation();

  // ── per-group 多选模式（本地 state, 不持久化）──
  const [mode, setMode] = useState<"view" | "select">("view");
  const [selectedIds, setSelectedIds] = useState<Set<number>>(new Set());
  // 按状态选数据（plat-select-status）：下拉首次展开拉一次；null = 未拉（含拉失败后重试语义）。
  const [errStatus, setErrStatus] = useState<PlatformErrorStatus[] | null>(null);

  // purge 确认走 AlertDialog（禁原生 confirm，CLAUDE.md 硬规）。
  const [purgeConfirmOpen, setPurgeConfirmOpen] = useState(false);
  const [purging, setPurging] = useState(false);
  // 弹窗打开时拉一次 preview（非常驻轮询），按 action 分「永久删除」「移出本分组」两段。
  const [previewList, setPreviewList] = useState<PurgeCandidate[] | null>(null);
  const [previewLoading, setPreviewLoading] = useState(false);
  useEffect(() => {
    if (!purgeConfirmOpen) { setPreviewList(null); return; }
    let cancelled = false;
    setPreviewLoading(true);
    platformApi.purgeDisabledPreview(group.id).then((r) => { if (!cancelled) setPreviewList(r); })
      .catch(() => { if (!cancelled) setPreviewList([]); })
      .finally(() => { if (!cancelled) setPreviewLoading(false); });
    return () => { cancelled = true; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [purgeConfirmOpen, group.id]);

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
    if (batchDoneSignal === undefined) return;
    if (batchDoneSignal === batchDoneSignalRef.current) return;
    batchDoneSignalRef.current = batchDoneSignal;
    if (mode === "select") {
      setMode("view");
      setSelectedIds(new Set());
    }
  }, [batchDoneSignal, mode]);

  const fullPlats = gps
    .map(gp => platforms.find(pp => pp.id === gp.platform.id))
    .filter((pp): pp is Platform => !!pp)
    .filter(pp => !visiblePlatformIds || visiblePlatformIds.has(pp.id));

  // 按状态选选项（plat-select-status）。
  const statusOptions = errStatus !== null
    ? buildStatusOptions(errStatus, fullPlats)
    : [];

  // 序号下方角色：负载均衡 = 按 权重 × L 的分流占比；其余 = 首选 / 备选（启用平台中的第一个为首选）
  const enabledGps = gps.filter(gp => gp.platform.status === "enabled");
  const weightSum = enabledGps.reduce((s, gp) => s + Math.max(1, gp.level_priority) * Math.max(1, gp.weight ?? 1), 0);
  const roleTextOf = (pid: number): string => {
    const gp = gps.find(x => x.platform.id === pid);
    if (!gp || gp.platform.status !== "enabled") return "";
    if (group.routing_mode === "load_balance") {
      return weightSum > 0 ? `${Math.round((Math.max(1, gp.level_priority) * Math.max(1, gp.weight ?? 1) / weightSum) * 100)}%` : "";
    }
    return enabledGps[0]?.platform.id === pid ? t("group.role.primary", "Primary") : t("group.role.backup", "Backup");
  };

  const headBtn: React.CSSProperties = { fontSize: 14, height: 26, padding: "0 9px", borderRadius: 6 };
  // 稿 5 .batchbar .bact：批量条按钮基础款
  const bactBtn: React.CSSProperties = { fontSize: 14, padding: "3px 9px", height: "auto", borderRadius: 6, background: "var(--secondary)", border: "1px solid var(--border)" };

  const open = forceExpanded || isExpanded || mode === "select";
  const gcolor = groupColor(group.id);
  const okPct = u && u.today_requests > 0 ? formatPercent(calcSuccessRate(u.today_success, u.today_requests), 1) : "—";
  const sharePct = totalTodayRequests && totalTodayRequests > 0 && u ? (u.today_requests / totalTodayRequests) * 100 : null;
  const unitSplit = (s: string) => (s.endsWith("%") ? [s.slice(0, -1), "%"] : [s, ""]);

  return (
    <div
      data-group-id={group.id}
      data-testid="group-section"
      data-expanded={open ? "true" : "false"}
      className="aidog-anim-rise"
      style={{
        marginTop: index === 0 ? 0 : 18,
        animationDelay: (60 + index * 180) + "ms",
        ...(isDragOver ? { outline: "2px solid var(--accent)", outlineOffset: 2, borderRadius: 12 } : {}),
        ...(handle.isDragging ? { opacity: 0.5 } : {}),
      }}
    >
      {/* ── group-head：色条 + 组名 + 路由方式胶囊 + 计数 | 今日三数；令牌 / 用途 / 优先级说明 ── */}
      <div
        data-testid="group-section-head"
        onClick={() => { if (handle.isDragging || mode === "select") return; onSetCollapsed(prev => {
          const s = new Set(prev); isExpanded ? s.add(group.id) : s.delete(group.id); return s;
        }); }}
        style={{
          display: "flex", flexWrap: "wrap", alignItems: "flex-start", gap: "8px 24px", minWidth: 0, padding: "6px 0 8px",
          cursor: mode === "select" ? "default" : "pointer",
        }}
      >
        <div style={{ flex: "1 1 460px", minWidth: 0, display: "flex", flexDirection: "column", gap: 6 }}>
          <div style={{ display: "flex", alignItems: "center", gap: 12, flexWrap: "wrap", minWidth: 0 }}>
            {/* 左侧（箭头 + 色条 + 组名）整体是分组拖拽手柄；统计 / 操作按钮与平台行不参与分组排序。 */}
            <span
              ref={handle.ref}
              {...handle.attributes}
              {...handle.listeners}
              data-testid="group-drag-handle"
              title={t("group.dragToReorder", "Drag to reorder")}
              aria-label={t("group.dragToReorder", "Drag to reorder") + ": " + group.name}
              style={{ display: "inline-flex", alignItems: "center", gap: 10, cursor: "grab", touchAction: "none", userSelect: "none", WebkitUserSelect: "none", minWidth: 0 }}
            >
              <span data-testid="group-section-chev" style={{
                display: "inline-flex", width: 28, height: 28, alignItems: "center", justifyContent: "center", color: "var(--text-tertiary)",
                transform: open ? "rotate(90deg)" : undefined, transition: "transform .18s", flexShrink: 0,
              }}>
                <svg width="12" height="12" viewBox="0 0 12 12" fill="none"><path d="M4 2.5L8 6l-4 3.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" /></svg>
              </span>
              <span data-testid="group-section-name" style={{ fontSize: 22, fontWeight: 650, letterSpacing: "-0.01em", fontFamily: "var(--font-display)", display: "inline-flex", alignItems: "center", gap: 8, lineHeight: 1.2, minWidth: 0 }}>
                <span aria-hidden="true" style={{ width: 5, height: 24, borderRadius: 3, background: gcolor, flexShrink: 0 }} />
                <span style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", minWidth: 0 }}>{group.name}</span>
                {group.is_default && (
                  <span title={t("group.isDefaultTitle", "Default group: config merged into ~/.claude/settings.json + ~/.codex/config.toml (Codex needs export AIDOG_KEY=<group key>)")} style={{ color: "var(--color-warning)", fontSize: 14 }}>★</span>
                )}
                {group.auto_from_platform && (
                  <Badge variant="secondary" style={{ fontSize: 14, padding: "0 5px", fontWeight: 500 }}>auto</Badge>
                )}
              </span>
            </span>
            {/* 路由方式下拉（直接切换） */}
            <span onClick={e => e.stopPropagation()} style={{ display: "inline-flex", alignItems: "center", gap: 10 }}>
              <Select value={group.routing_mode} onValueChange={(v) => onSetRoutingMode?.(group.id, v as RoutingMode)} disabled={!onSetRoutingMode}>
                <SelectTrigger data-testid="group-routing-select" style={{ fontSize: 14, height: 26, minHeight: 26, width: "auto", padding: "0 10px", borderRadius: 99, background: "var(--accent-subtle)", color: "var(--primary)", fontWeight: 600, border: "none" }}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {ROUTING_MODES.map((m) => (
                    <SelectItem key={m} value={m} style={{ fontSize: 14 }}>{routingModeLabel(t, m)}</SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <span data-testid="group-avail" style={{ fontSize: 14, color: "var(--text-tertiary)", whiteSpace: "nowrap" }}>
                {t("group.availSummary", "{{n}} platforms · {{m}} available", { n: gps.length, m: gps.filter(gp => gp.platform.status === "enabled").length })}
              </span>
            </span>
          </div>
          {/* 令牌 + 用途 + 余额 + 最近请求 */}
          <div data-testid="group-meta" onClick={e => e.stopPropagation()} style={{ display: "flex", alignItems: "center", gap: "4px 18px", flexWrap: "wrap", fontSize: 14, color: "var(--text-secondary)" }}>
            <span style={{ display: "inline-flex", alignItems: "center", gap: 6 }}>
              <svg aria-hidden="true" width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round"><circle cx="5" cy="11" r="2.6" /><path d="M7 9l6-6M11 5l1.5 1.5" /></svg>
              {t("group.token", "Token")}
              <code data-testid="group-token" style={{ fontFamily: "var(--font-mono, monospace)", fontSize: 14, padding: "0 8px", borderRadius: 6, background: "var(--secondary)", border: "1px solid var(--border)" }}>{maskToken(group.group_key)}</code>
              <button type="button" data-testid="group-token-copy" title={t("group.copyToken", "Copy token")} aria-label={t("group.copyToken", "Copy token")}
                onClick={() => { void navigator.clipboard?.writeText(group.group_key); }}
                style={{ width: 22, height: 22, borderRadius: 6, border: "none", background: "transparent", color: "var(--text-tertiary)", cursor: "pointer", padding: 0, display: "inline-flex", alignItems: "center", justifyContent: "center" }}>
                <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5"><rect x="5.5" y="5.5" width="8" height="8" rx="1.8" /><path d="M10.5 3.5v-.2A1.8 1.8 0 0 0 8.7 1.5H3.8A1.8 1.8 0 0 0 2 3.3v4.9a1.8 1.8 0 0 0 1.8 1.8h.2" /></svg>
              </button>
            </span>
            <span data-testid="group-purpose">
              {t("group.purpose", "Purpose")} <b style={{ color: "var(--foreground)", fontWeight: 600 }}>{t("group.purposeValue", "{{proto}} clients", { proto: group.source_protocol || "anthropic" })}</b>
            </span>
            {balance != null && (
              <span data-testid="group-balance">{t("platform.col.balance", "Balance")} <b className="num" style={{ color: "var(--foreground)", fontWeight: 600, fontVariantNumeric: "tabular-nums" }}>{formatMoney(balance)}</b></span>
            )}
            {lastRequest && (
              <GroupLastRequestBadge
                last={lastRequest}
                onOpen={onNavigate ? (logId) => onNavigate("logs", { groupKey: group.group_key, logId }) : undefined}
              />
            )}
          </div>
          {/* 优先级如何生效：随路由方式切换 */}
          <div data-testid="group-priority-note" onClick={e => e.stopPropagation()} style={{ display: "flex", alignItems: "flex-start", gap: 7, fontSize: 14, color: "var(--text-secondary)" }}>
            <svg aria-hidden="true" width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="var(--primary)" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" style={{ flexShrink: 0, marginTop: 3 }}><path d="M8 1.8l5 1.8v4c0 3-2.1 5.2-5 6.4-2.9-1.2-5-3.4-5-6.4v-4z" /><path d="M5.8 8l1.6 1.6L10.4 6.6" /></svg>
            <span><b style={{ color: "var(--foreground)", fontWeight: 650 }}>{t("group.priorityNote.title", "How priority applies")}</b> {"·"} {priorityNote(t, group.routing_mode)}</span>
          </div>
        </div>
        {/* 右侧：今日三数（请求 / 成功率 / 占总请求 + 细进度条）+ 更多菜单 */}
        <div style={{ flex: "0 0 auto", display: "flex", alignItems: "flex-start", gap: 6, marginLeft: "auto" }}>
          <span data-testid="group-stats" style={{ display: "inline-flex", alignItems: "stretch", fontSize: 14 }}>
            {[
              { k: "req", label: t("group.todayRequests", "Requests today"), v: u ? formatNumber(u.today_requests) : "0", unit: "" },
              { k: "ok", label: t("group.todaySuccessRate", "Success rate today"), v: unitSplit(okPct)[0], unit: unitSplit(okPct)[1] },
              { k: "share", label: t("group.shareOfTotal", "Share of total"), v: sharePct != null ? formatPercent(sharePct, 0).replace(/%$/, "") : "—", unit: sharePct != null ? "%" : "" },
            ].map((s, i) => (
              <span key={s.k} data-testid={"group-stat-" + s.k} style={{ display: "flex", flexDirection: "column", padding: "0 16px", borderLeft: i === 0 ? undefined : "1px solid var(--border)", minWidth: 72 }}>
                <span style={{ color: "var(--text-tertiary)", whiteSpace: "nowrap" }}>{s.label}</span>
                <span className="num" style={{ fontSize: 24, fontWeight: 650, fontVariantNumeric: "tabular-nums", fontFamily: "var(--font-display, inherit)", lineHeight: 1.15 }}>
                  {s.v}{s.unit && <span style={{ fontSize: 14, color: "var(--text-tertiary)", fontWeight: 500 }}>{s.unit}</span>}
                </span>
                {s.k === "share" && (
                  <span data-testid="group-share-bar" style={{ display: "block", height: 4, borderRadius: 99, marginTop: 3, background: "color-mix(in srgb, var(--foreground) 8%, transparent)", overflow: "hidden" }}>
                    <span className="aidog-barfill" style={{ display: "block", height: "100%", borderRadius: 99, width: Math.max(0, Math.min(100, sharePct ?? 0)) + "%", background: gcolor }} />
                  </span>
                )}
              </span>
            ))}
          </span>
          <span onClick={e => e.stopPropagation()}>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <button type="button" data-testid="group-section-menu" className="ripple" title={t("platform.more", "More")}
                  style={{ ...headBtn, width: 28, display: "inline-flex", alignItems: "center", justifyContent: "center", background: "transparent", border: "1px solid var(--border)", color: "var(--text-tertiary)", cursor: "pointer", padding: 0 }}
                  onClick={(e) => { makeRipple(e); }}>
                  <svg width="14" height="14" viewBox="0 0 14 14" fill="currentColor"><circle cx="3" cy="7" r="1.3" /><circle cx="7" cy="7" r="1.3" /><circle cx="11" cy="7" r="1.3" /></svg>
                </button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" style={{ minWidth: 170 }}>
                {gps.length > 0 && (
                  <DropdownMenuItem data-testid="group-batch-start" onSelect={() => { setMode("select"); setSelectedIds(new Set()); }}>
                    {t("group.batchOps", "Multi-select")}
                  </DropdownMenuItem>
                )}
                {onOpenDetail && (
                  <DropdownMenuItem data-testid="group-section-detail" onSelect={() => { setTimeout(() => onOpenDetail(group.id), 0); }}>
                    {t("group.detail.openShort", "Details")}
                  </DropdownMenuItem>
                )}
                <DropdownMenuItem data-testid="group-section-settings" onSelect={() => { setTimeout(() => onEdit({ group, platforms: gps, model_mappings }), 0); }}>
                  {t("group.sectionSettings", "Settings")}
                </DropdownMenuItem>
                {onTestGroup && (
                  <DropdownMenuItem disabled={gps.filter(gp => gp.platform.status === "enabled").length === 0 || groupTestRunning}
                    onSelect={() => onTestGroup(group, gps)}>
                    {t("group.testAll", "Test all platforms in this group")}
                  </DropdownMenuItem>
                )}
                {onCreatePlatform && (
                  <DropdownMenuItem onSelect={() => {
                    // 根因：Radix onSelect 事件批内同步换树（平台表单顶替列表视图，菜单触发器随列表一起卸载），
                    // 与 DropdownMenu 自身的关闭序列（DismissableLayer/FocusScope 清理）冲突，
                    // React 19 passive effects 进入死循环冻结主线程——表现为点击「+ 添加平台」无任何响应。
                    // 修复：把开表单推迟到菜单关闭完成后的宏任务；页头按钮入口不经 Radix 批，不受影响。
                    setTimeout(() => onCreatePlatform([group.id], group.id), 0);
                  }}>{t("group.addPlatform", "+ Add Platform")}</DropdownMenuItem>
                )}
                <DropdownMenuItem onSelect={() => onNavigate?.("stats", { groupId: String(group.id), groupKey: group.group_key })}>
                  {t("group.viewStats", "View Stats")}
                </DropdownMenuItem>
                <DropdownMenuItem onSelect={() => setPurgeConfirmOpen(true)}>{t("group.purgeDisabled", "Purge disabled")}</DropdownMenuItem>
                <DropdownMenuItem onSelect={() => onToggleDefault(group)}>
                  {group.is_default ? t("group.unsetDefault", "Unset default group") : t("group.setAsDefault", "Set as default group")}
                </DropdownMenuItem>
                <DropdownMenuItem onSelect={() => { void navigator.clipboard?.writeText(group.group_key); }}>{t("group.menuCopyKey", "API Key")}</DropdownMenuItem>
                <DropdownMenuItem onSelect={() => { void navigator.clipboard?.writeText(buildClaudeCommand(group.group_key)); }}>{t("group.menuCopyClaude", "Claude launch command")}</DropdownMenuItem>
                <DropdownMenuItem onSelect={() => { void navigator.clipboard?.writeText(buildCodexCommand(group.group_key)); }}>{t("group.menuCopyCodex", "Codex launch command")}</DropdownMenuItem>
                <DropdownMenuItem onSelect={() => { void navigator.clipboard?.writeText(buildPiCommand(group.group_key)); }}>{t("group.menuCopyPi", "pi launch command")}</DropdownMenuItem>
                <DropdownMenuItem style={{ color: "var(--color-danger)" }} onSelect={() => onDelete(group.id)}>{t("group.delete", "Delete group")}</DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </span>
        </div>
      </div>
      {open && fullPlats.length > 0 && <PlatformRowCols t={t} />}

      {/* ── 批量条（稿 .batchbar）：多选模式下成员行上方常驻 ── */}
      {mode === "select" && (
        <div data-testid="group-batchbar" style={{
          display: "flex", alignItems: "center", gap: 8, padding: "8px 14px", flexWrap: "wrap",
          background: "var(--accent-subtle)", borderBottom: "1px solid color-mix(in srgb, var(--primary) 35%, transparent)",
          fontSize: 14, color: "var(--text-secondary)",
        }} onClick={e => e.stopPropagation()}>
          <span style={{ fontWeight: 620, color: "var(--primary)" }}>{t("group.selectedCount", "{{count}} selected", { count: selectedIds.size })}</span>
          {/* 稿 5 .batchbar .sep：竖分隔线 */}
          <span style={{ width: 1, height: 14, background: "color-mix(in srgb, var(--foreground) 12%, transparent)" }} />
          <Button variant="ghost" disabled={selectedIds.size === 0} style={{ ...bactBtn, color: "var(--color-danger)" }}
            onClick={() => onBatchDelete([...selectedIds], group.id)}>
            {t("group.batchDelete", "Delete selected")}
          </Button>
          <Button variant="ghost" disabled={selectedIds.size === 0} style={bactBtn}
            onClick={() => onBatchMoveGroup([...selectedIds], group.id)}>
            {t("group.batchMoveGroup", "Move to group")}
          </Button>
          <Button variant="ghost" disabled={selectedIds.size === 0} style={bactBtn}
            onClick={() => onBatchSetStatus([...selectedIds], group.id)}>
            {t("group.batchSetStatus", "Change status")}
          </Button>
          <Button variant="ghost" disabled={selectedIds.size === 0} style={bactBtn}
            onClick={() => onBatchOverrideModels([...selectedIds], group.id)}>
            {t("group.batchOverrideModels", "Override models")}
          </Button>
          <Button variant="ghost" style={bactBtn}
            onClick={() => setSelectedIds(new Set(fullPlats.map(p => p.id)))}>
            {t("group.selectAll", "Select all")}
          </Button>
          {/* 按状态选（plat-select-status）：动态错误码选项；口径 = 实时调度态优先回落 24h 日志最近失败码。 */}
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
            <SelectTrigger data-testid="group-batch-status-select" style={{ fontSize: 14, height: "auto", padding: "3px 9px", minHeight: 26, width: "auto", background: "var(--secondary)" }}>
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
          {/* 稿 5 .batchbar .cancel：取消多选靠右 */}
          <span data-testid="group-batch-cancel" onClick={() => { setMode("view"); setSelectedIds(new Set()); }}
            style={{ marginLeft: "auto", fontSize: 14, color: "var(--text-tertiary)", cursor: "pointer" }}>
            {t("group.cancelMultiSelect", "Cancel multi-select")}
          </span>
        </div>
      )}
      {/* ── 成员行（稿 .rows：PlatformRow 行式）+ 落点指示线 ── */}
      {(forceExpanded || isExpanded || mode === "select") && fullPlats.length > 0 && (
        <div style={{ display: "flex", flexDirection: "column" }} onClick={e => e.stopPropagation()}>
          {fullPlats.map((p, idx) => (
            <Fragment key={p.id}>
              {dropIndicatorIdx === idx && (
                <div style={{ height: 2, background: "var(--accent)", borderRadius: 1, margin: "-1px 0", opacity: 0.7 }} />
              )}
              <PlatformRow
                platform={p}
                riseDelay={120 + index * 180 + idx * 60}
                usage={cards.usageMap[p.id]}
                quotaRaw={cards.quotaMap[p.id]}
                quotaPreferReal={!!cards.quotaRealIds[p.id]}
                lastTest={cards.lastTestMap[p.id]}
                manualResult={cards.testResults[p.id]}
                testing={cards.testingId === p.id}
                showLastOutcome
                expanded={cards.expandedIds.has(p.id)}
                selecting={mode === "select"}
                selected={selectedIds.has(p.id)}
                levelPriority={gps.find(gp => gp.platform.id === p.id)?.level_priority ?? 5}
                currentGid={group.id}
                groupsOf={membership?.get(p.id)}
                roleText={roleTextOf(p.id)}
                onGroupLevelChange={(gid, v) => onSetLevelPriority(gid, p.id, v)}
                onSaveModels={onSaveModels}
                t={t}
                lang={i18n.language}
                onSelect={() => setSelectedIds(prev => {
                  const s = new Set(prev);
                  s.has(p.id) ? s.delete(p.id) : s.add(p.id);
                  return s;
                })}
                onToggleExpanded={(next) => actions.onToggleExpanded(p.id, next)}
                onToggle={(pp) => cardService.onToggleEnabled(pp)}
                onEdit={(pp) => cardService.onEdit(pp)}
                onDetail={(pp) => cardService.onDetail(pp)}
                onShare={(pp) => cardService.onShare(pp)}
                onDuplicate={(pp) => cardService.onDuplicate(pp)}
                onViewLogs={(pp) => cardService.onViewLogs(pp)}
                onQuickTest={(pp) => cardService.onQuickTest(pp)}
                onCustomTest={(pp) => cardService.onCustomTest(pp)}
                onDelete={(id) => actions.onDelete(id)}
                onRefreshQuota={(pp) => actions.onRefreshQuota(pp)}
                refreshing={!!cards.quotaRefreshing[p.id]}
                lead={
                  <span
                    onPointerDown={(e) => onPlatPointerDown(e, p.id, group.id)}
                    className="drag-handle drag-handle-inline aidog-dragfade"
                    style={{ cursor: "grab", display: "inline-flex", alignItems: "center", touchAction: "none" }}
                    title={t("group.dragPlatform", "Drag to reorder / move to another group")}
                  >
                    <svg width="10" height="16" viewBox="0 0 10 16" fill="currentColor"><circle cx="3" cy="3" r="1.4" /><circle cx="7" cy="3" r="1.4" /><circle cx="3" cy="8" r="1.4" /><circle cx="7" cy="8" r="1.4" /><circle cx="3" cy="13" r="1.4" /><circle cx="7" cy="13" r="1.4" /></svg>
                  </span>
                }
              />
            </Fragment>
          ))}
          {dropIndicatorIdx === dropIndicatorTotal && (
            <div style={{ height: 2, background: "var(--accent)", borderRadius: 1, margin: "-1px 0", opacity: 0.7 }} />
          )}
        </div>
      )}
      {(forceExpanded || isExpanded || mode === "select") && fullPlats.length === 0 && (
        <div className="text-tertiary" style={{ padding: "14px 16px", fontSize: 14 }} onClick={e => e.stopPropagation()}>
          {t("group.noPlatforms", "No platforms in this group")}
        </div>
      )}

      {/* 清理失效确认 AlertDialog（禁原生 confirm，CLAUDE.md 硬规）。 */}
      <AlertDialog open={purgeConfirmOpen} onOpenChange={(next) => { if (!next && !purging) setPurgeConfirmOpen(false); }}>
        <AlertDialogContent className="glass-elevated" style={{ maxWidth: 440, padding: "20px 22px" }}>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("group.purgeDisabled", "Purge disabled")}</AlertDialogTitle>
            <AlertDialogDescription>
              {t("group.purgeDisabledConfirm", "This will clean up disabled (auto-disabled) platforms in this group: exclusive ones are permanently deleted, shared ones are only removed from this group. Continue?")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <div style={{ maxHeight: 240, overflow: "auto", display: "flex", flexDirection: "column", gap: 10, margin: "4px 0" }}>
            {previewLoading ? (
              <div className="text-secondary" style={{ fontSize: 14, padding: "8px 0" }}>{t("status.loading", "Loading...")}</div>
            ) : !previewList || previewList.length === 0 ? (
              <div className="text-secondary" style={{ fontSize: 14, padding: "8px 0" }}>{t("platform.purgeDisabledNone", "No disabled platforms")}</div>
            ) : (
              (["delete", "unassign"] as const).map((action) => {
                const items = previewList.filter(c => c.action === action);
                if (items.length === 0) return null;
                return (
                  <div key={action} style={{ display: "flex", flexDirection: "column", gap: 6 }}>
                    <div className="text-tertiary" style={{ fontSize: 14, fontWeight: 600 }}>
                      {action === "delete" ? t("platform.purgeDisabledActionDelete", "Will be permanently deleted") : t("platform.purgeDisabledActionUnassign", "Will be removed from this group")}
                    </div>
                    {items.map((c) => (
                      <div key={c.id} style={{ display: "flex", alignItems: "center", gap: 8, fontSize: 14 }}>
                        <span style={{ flex: 1, minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{c.name}</span>
                        <Badge variant="secondary" style={{ fontSize: 14, flexShrink: 0 }}>
                          {c.reason === "auth_failed" ? t("platform.purgeDisabledReasonAuthFailed", "Auth failed (401/403)") : t("platform.purgeDisabledReasonExpired", "Expired")}
                        </Badge>
                      </div>
                    ))}
                  </div>
                );
              })
            )}
          </div>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={purging}>{t("action.cancel", "Cancel")}</AlertDialogCancel>
            <AlertDialogAction
              disabled={purging || previewLoading || !previewList || previewList.length === 0}
              onClick={async () => {
                setPurging(true);
                try { await onPurgeDisabled(group.id); } finally { setPurging(false); setPurgeConfirmOpen(false); }
              }}
            >
              {purging ? t("status.loading", "Loading...") : t("action.confirm", "Confirm")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
});
