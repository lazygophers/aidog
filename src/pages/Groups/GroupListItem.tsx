import { Fragment, memo, useState, useEffect, useRef } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import type { GroupDetail, GroupLastRequest, GroupPlatformDetail, Platform, PlatformUsageStats, PurgeCandidate, PlatformErrorStatus } from "../../services/api";
import { buildStatusOptions, idsForSelection, PLATFORM_STATUS_OPTIONS } from "./statusSelect";
import { platformApi } from "../../services/api";
import { formatMoney, formatPercent, formatNumber, successRate as calcSuccessRate } from "../../utils/formatters";
import { makeRipple } from "../../components/shared";
import type { PlatformCardActions, PlatformCardService } from "../../components/platforms/usePlatformCards";
import { PlatformRow } from "../platforms/PlatformRow";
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
  onSetLevelPriority, onPurgeDisabled,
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

  const headBtn: React.CSSProperties = { fontSize: 14, height: 26, padding: "0 9px", borderRadius: 6 };
  // 稿 5 .batchbar .bact：批量条按钮基础款
  const bactBtn: React.CSSProperties = { fontSize: 14, padding: "3px 9px", height: "auto", borderRadius: 6, background: "var(--secondary)", border: "1px solid var(--border)" };

  const gstatStyle: React.CSSProperties = { fontSize: 14, color: "var(--text-secondary)", display: "inline-flex", gap: 18, marginLeft: 10 };

  return (
    <div
      data-group-id={group.id}
      data-testid="group-section"
      data-expanded={(forceExpanded || isExpanded || mode === "select") ? "true" : "false"}
      className="aidog-anim-rise"
      style={{
        // 稿 5 .group margin 26：父容器 gap 12 + 此处 14 = 净距 26（首组 0）
        marginTop: index === 0 ? 0 : 14,
        border: "1px solid var(--border)",
        borderRadius: 11,
        background: "var(--card)",
        overflow: "hidden",
        boxShadow: "var(--shadow-sm)",
        // 稿 5 stagger：组卡 60ms / 240ms（60 + index*180），组内行在 PlatformRow riseDelay
        animationDelay: `${60 + index * 180}ms`,
        ...(isDragOver ? { outline: "2px solid var(--accent)", outlineOffset: 2 } : {}),
        ...(handle.isDragging ? { opacity: 0.5 } : {}),
      }}
    >
      {/* ── group-head（稿 .group-head）：折叠 / 组名 / 计数 / 三统计 / 操作 ── */}
      <div
        data-testid="group-section-head"
        onClick={() => { if (handle.isDragging || mode === "select") return; onSetCollapsed(prev => {
          const s = new Set(prev); isExpanded ? s.add(group.id) : s.delete(group.id); return s;
        }); }}
        style={{
          display: "flex", alignItems: "center", gap: 12, padding: "11px 16px",
          background: "var(--bg-chrome, var(--secondary))",
          borderBottom: (forceExpanded || isExpanded || mode === "select") ? "1px solid var(--border)" : undefined,
          cursor: mode === "select" ? "default" : "pointer",
        }}
      >
        {/* 卡头左侧（箭头 + 组名 + 计数）整体是分组拖拽手柄；统计 / 操作按钮与平台行不参与分组排序。 */}
        <span
          ref={handle.ref}
          {...handle.attributes}
          {...handle.listeners}
          data-testid="group-drag-handle"
          title={t("group.dragToReorder", "Drag to reorder")}
          aria-label={`${t("group.dragToReorder", "Drag to reorder")}: ${group.name}`}
          style={{
            display: "inline-flex", alignItems: "center", gap: 8, cursor: "grab", touchAction: "none",
            userSelect: "none", WebkitUserSelect: "none",
          }}
        >
          {/* 展开箭头 */}
          <span
            data-testid="group-section-chev"
            style={{
              display: "inline-flex", width: 28, height: 28, alignItems: "center", justifyContent: "center",
              color: "var(--text-tertiary)",
              transform: (forceExpanded || isExpanded || mode === "select") ? "rotate(90deg)" : undefined,
              transition: "transform .18s", flexShrink: 0,
            }}
          >
            <svg width="12" height="12" viewBox="0 0 12 12" fill="none"><path d="M4 2.5L8 6l-4 3.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" /></svg>
          </span>
          <svg aria-hidden="true" width="10" height="16" viewBox="0 0 10 16" fill="currentColor"><circle cx="3" cy="3" r="1.4" /><circle cx="7" cy="3" r="1.4" /><circle cx="3" cy="8" r="1.4" /><circle cx="7" cy="8" r="1.4" /><circle cx="3" cy="13" r="1.4" /><circle cx="7" cy="13" r="1.4" /></svg>
          {/* 组名 + 默认星标 */}
          <span data-testid="group-section-name" style={{ fontSize: 14, fontWeight: 620, letterSpacing: "-0.005em", display: "inline-flex", alignItems: "center", gap: 5 }}>
            {group.name}
            {group.is_default && (
              <span title={t("group.isDefaultTitle", "Default group: config merged into ~/.claude/settings.json + ~/.codex/config.toml (Codex needs export AIDOG_KEY=<group key>)")} style={{ color: "var(--color-warning)", fontSize: 14 }}>★</span>
            )}
            {group.auto_from_platform && (
              <Badge variant="secondary" style={{ fontSize: 14, padding: "0 5px", fontWeight: 500 }}>auto</Badge>
            )}
          </span>
          {/* 计数（稿 .gcount） */}
          <span style={{
            fontSize: 14, color: "var(--text-tertiary)", background: "var(--secondary)",
            border: "1px solid var(--border)", borderRadius: 99, padding: "1px 8px", whiteSpace: "nowrap",
          }}>
            {gps.length} {t("group.platforms", "Platforms")}
          </span>
        </span>
        {/* 三统计（稿 .gstats：今日 / 请求 / 成功率） */}
        <span style={gstatStyle}>
          <span><span style={{ color: "var(--text-tertiary)", marginRight: 5 }}>{t("group.detail.todayShort", "Today")}</span><b className="num" style={{ color: "var(--foreground)", fontWeight: 560 }}>{formatMoney(u ? u.today_cost : 0)}</b></span>
          <span><span style={{ color: "var(--text-tertiary)", marginRight: 5 }}>{t("group.todayRequests", "Requests today")}</span><b className="num" style={{ color: "var(--foreground)", fontWeight: 560 }}>{u ? formatNumber(u.today_requests) : "0"}</b></span>
          <span><span style={{ color: "var(--text-tertiary)", marginRight: 5 }}>{t("group.todaySuccessRate", "Success rate today")}</span><b className="num" style={{ color: "var(--foreground)", fontWeight: 560 }}>{u && u.today_requests > 0 ? formatPercent(calcSuccessRate(u.today_success, u.today_requests), 1) : "—"}</b></span>
          {balance != null && (
            <span><span style={{ color: "var(--text-tertiary)", marginRight: 5 }}>{t("platform.col.balance", "Balance")}</span><b className="num" style={{ color: "var(--foreground)", fontWeight: 560 }}>{formatMoney(balance)}</b></span>
          )}
        </span>
        <span onClick={e => e.stopPropagation()} style={{ minWidth: 0 }}>
          <GroupLastRequestBadge
            last={lastRequest}
            onOpen={onNavigate ? (logId) => onNavigate("logs", { groupKey: group.group_key, logId }) : undefined}
          />
        </span>
        {/* 右侧操作（稿 .gactions：拖入提示 / 多选 / 设置 / ⋯） */}
        <span style={{ marginLeft: "auto", display: "inline-flex", gap: 6, alignItems: "center" }} onClick={e => e.stopPropagation()}>
          <span style={{
            marginLeft: 2, fontSize: 14, color: "var(--text-tertiary)",
            border: "1px dashed var(--input)", borderRadius: 6, padding: "2px 8px",
            display: "inline-flex", alignItems: "center", gap: 5,
          }} title={t("group.dragPlatform", "Drag to reorder / move to another group")}>⠿ {t("group.dropHint", "Drop platforms")}</span>
          {gps.length > 0 && (
            <Button variant="ghost" className="ripple" data-testid="group-batch-start" style={{ ...headBtn, ...(mode === "select" ? { background: "var(--accent-subtle)", color: "var(--primary)", border: "1px solid color-mix(in srgb, var(--primary) 45%, transparent)" } : {}) }}
              onClick={(e) => { makeRipple(e); setMode("select"); setSelectedIds(new Set()); }}>
              {t("group.batchOps", "Multi-select")}
            </Button>
          )}
          {onOpenDetail && (
            <Button variant="ghost" className="ripple" data-testid="group-section-detail" style={headBtn}
              onClick={(e) => { makeRipple(e); onOpenDetail(group.id); }}>
              {t("group.detail.openShort", "Details")}
            </Button>
          )}
          <Button variant="ghost" className="ripple" style={headBtn} onClick={(e) => { makeRipple(e); onEdit({ group, platforms: gps, model_mappings }); }}>
            {t("group.sectionSettings", "Settings")}
          </Button>
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <button type="button" data-testid="group-section-menu" className="ripple" title={t("platform.more", "More")}
                style={{ ...headBtn, display: "inline-flex", alignItems: "center", background: "transparent", border: "1px solid transparent", color: "var(--text-tertiary)", cursor: "pointer" }}
                onClick={(e) => { makeRipple(e); }}>
                ⋯
              </button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" style={{ minWidth: 170 }}>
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
                onLevelPriorityChange={(v) => onSetLevelPriority(group.id, p.id, v)}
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
