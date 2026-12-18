import { useState, useEffect, useReducer, useCallback, useMemo, useRef } from "react";
import { useTranslation } from "react-i18next";
import type {
  GroupDetail, Platform, PlatformModels, RoutingMode,
} from "../services/api";
import { groupApi, groupDetailApi, platformApi, serializeDisableDuringPeak } from "../services/api";
import { setUiExtra } from "../services/api/ui_extra";
import { getProtocolSearchTermsMap } from "../domains/platforms/defaults";
import type { PlatformCardActions, PlatformCardService } from "../components/platforms/usePlatformCards";
import { usePlatformCards } from "../components/platforms/usePlatformCards";
import {
  editReducer, EMPTY_EDIT,
  platformMatchesQuery, groupMatchesQuery,
  type GroupRow,
} from "../domains/groups";
import { GroupEditPanel } from "./Groups/GroupEditPanel";
import { useBatchAction } from "./Groups/useBatchAction";
import { GroupCreateModal } from "./Groups/GroupCreateModal";
import { GroupListView } from "./Groups/GroupListView";
import { GroupDetailPage } from "./Groups/GroupDetailPage";
import { BatchDeleteModal } from "../components/platforms/BatchDeleteModal";
import { BatchOverrideModelsModal } from "../components/platforms/BatchOverrideModelsModal";
import { BatchSetStatusModal } from "../components/platforms/BatchSetStatusModal";
import { BatchMoveGroupModal } from "../components/platforms/BatchMoveGroupModal";
import { Button } from "@/components/ui/button";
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
import { routingModeLabel } from "../domains/groups/routing";
import { useGroupData } from "./Groups/useGroupData";
import { useGroupTest } from "./Groups/useGroupTest";
import { usePlatformDrag } from "./Groups/usePlatformDrag";

/** 分组内嵌组件（供 Platforms 页使用） */
export function GroupsEmbedded({ onNavigate, onGroupsChanged, onPlatformDeleted, onCreatePlatform, onEditPlatform, onDuplicatePlatform, onToast, onViewModeChange, openCreateGroupRef, onCountChange, searchQuery, viewMode }: {
  onNavigate?: (id: string, context?: { groupId?: string; groupKey?: string; platformId?: number; platformName?: string; duplicate?: boolean; detail?: boolean; logId?: string }) => void;
  onGroupsChanged?: () => void;
  /** 平台被删后触发父级（Platforms 页 usePlatformsState.removePlatformsByIds）局部移除 platforms state。
   *  独立信号不复用 onGroupsChanged：后者语义是「分组结构变更 → 刷 groupDetails」，扩它刷 platforms 会污染
   *  其他调用点（group 增删 / 拖拽 / 映射）。本回调语义专一「platform 被删 → 局部移除 platforms state」。
   *  触发点仅 confirmDeletePlatform（删平台入口之一）；removePlatformFromGroup 不触发（仅移组不删平台）。
   *  调用方传入被删 platform id[]，父级按 id filter 移除（不调 API，不整页 refetch）。 */
  onPlatformDeleted?: (ids: number[]) => void;
  /** 打开平台创建表单；提供 lockedGroupId = 从某分组 ➕ 触发，预绑该分组且锁定归属。 */
  onCreatePlatform?: (presetGroupIds?: number[], lockedGroupId?: number) => void;
  /** 编辑分组展开区平台卡片：父级(Platforms)直接打开同页编辑表单，避免经 onNavigate 往返导航
   *  （navContext.platformId 不变 + 一次性消费 ref 不复位 → 第二次编辑无反应）。 */
  onEditPlatform?: (p: Platform) => void;
  /** 复制分组展开区平台卡片：父级(Platforms)直接打开同页新建表单（灌入源平台配置），同 onEditPlatform 走直调避免 nav 往返。 */
  onDuplicatePlatform?: (p: Platform) => void;
  /** 透传父级 toast setter（快速测试/额度刷新结果反馈）；不传则 usePlatformCards 兜底空函数。 */
  onToast?: (toast: { text: string; ok: boolean } | null) => void;
  /** 进入/退出全屏视图态（创建/编辑分组）时通知父级，供 Platforms 页隐藏下方未分组平台列表。 */
  onViewModeChange?: (fullscreen: boolean) => void;
  /** 父级(Platforms)页头「添加分组」按钮经此 ref 触发本组件创建弹窗（按钮已上移到 Platforms 页头）。
   *  结构型 { current: fn | null } 免 import，与 useRef<fn|null> 兼容。 */
  openCreateGroupRef?: { current: (() => void) | null };
  /** 渐进加载计数回传：随各组平台逐组流入而递增/校正（{total, active}），供父级页头
   *  「N / M active」徽章增量更新。null = 尚未开始/重置回退父级自身列表。 */
  onCountChange?: (counts: { total: number; active: number } | null) => void;
  /** 平台搜索关键词（来自 Platforms 页头搜索框）：命中平台只展示命中项（同组其他折叠），
   *  命中分组名整组展开；空串 = 不过滤（原行为）。 */
  searchQuery?: string;
  /** 页头分段由 Platforms 页持有时传入（按分组看 / 按平台看）；缺省由列表自管。 */
  viewMode?: "group" | "platform";
}) {
  const { t } = useTranslation();

  // ── 数据加载（分页 / 统计 / 余额聚合）──
  const {
    details, platforms, setDetails, groupStats, groupBalance, groupLast,
    loading, loadingMore, hasMore, sentinelRef, proxyBaseUrl,
    silentReload, patchPlatform, refreshSingleGroup,
  } = useGroupData({ onCountChange });
  // 写操作后一律走 silentReload（不清空列表、不回第一页、不闪 loading）；load() 只留给 mount。

  // Edit mode（8 字段合并为单 reducer）
  const [edit, dispatchEdit] = useReducer(editReducer, EMPTY_EDIT);
  const { target: editTarget } = edit;

  // Create mode
  const [showCreate, setShowCreate] = useState(false);
  // G3 详情页（观测台三栏）：独立视图态，idiom 同 editTarget/showCreate。null = 列表。
  const [detailTarget, setDetailTarget] = useState<number | null>(null);
  // 侧栏点当前菜单（AI 平台）= 收起分组详情回到列表（App.handleNavigate 同页早退路径派发）。
  useEffect(() => {
    const onReset = (e: Event) => {
      if ((e as CustomEvent).detail?.id === "platforms") setDetailTarget(null);
    };
    window.addEventListener("aidog:nav-reset", onReset);
    return () => window.removeEventListener("aidog:nav-reset", onReset);
  }, []);
  useEffect(() => {
    if (!openCreateGroupRef) return;
    openCreateGroupRef.current = () => setShowCreate(true);
    return () => { openCreateGroupRef.current = null; };
  }, [openCreateGroupRef]);
  const [cName, setCName] = useState("");
  const [cGroupKey, setCGroupKey] = useState("");
  const [cMode, setCMode] = useState<RoutingMode>("health_aware");
  const [cPlatformIds, setCPlatformIds] = useState<number[]>([]);

  // 全屏视图态（创建/编辑/详情分组）：通知父级隐藏页头与下方未分组平台列表，独立成页。
  const fullscreenView = editTarget !== null || showCreate || detailTarget !== null;
  useEffect(() => {
    onViewModeChange?.(fullscreenView);
  }, [fullscreenView, onViewModeChange]);

  // 平台成员变更单一入口（票 09）：写路径广播一次 aidog-groups-changed，本监听端统一执行
  // 行重载（silentReload）+ groupDetails 重建（onGroupsChanged）；rowsChanged=false（拖入特例）
  // 平台行不变，跳过行重载。
  useEffect(() => {
    const h = (e: Event) => {
      const rowsChanged = (e as CustomEvent).detail?.rowsChanged !== false;
      if (rowsChanged) void silentReload();
      onGroupsChanged?.();
    };
    window.addEventListener("aidog-groups-changed", h);
    return () => window.removeEventListener("aidog-groups-changed", h);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // ── 分组展开区平台卡片：复用 PlatformRow + usePlatformCards（与 Platforms 主列表同款） ──
  const cards = usePlatformCards({ onNavigate, onEdit: onEditPlatform, setToast: onToast });
  // quota 自动初拉：行式列表无手动刷新入口，挂载后对有 key 且未拉过的平台静默拉一次余额，
  // 否则余额列永远是 est_balance_remaining 回落值（coding 套餐真实余额不上屏）。
  const quotaBootRef = useRef<Set<number>>(new Set());
  useEffect(() => {
    for (const p of platforms) {
      if (p.api_key && !quotaBootRef.current.has(p.id)) {
        quotaBootRef.current.add(p.id);
        void cards.refreshQuota(p, { silent: true });
      }
    }
  }, [platforms, cards.refreshQuota]);
  const cardsSetUsageMap = cards.setUsageMap;
  const usageReqRef = useRef<Set<number>>(new Set());
  useEffect(() => {
    if (platforms.length === 0) { usageReqRef.current = new Set(); return; }
    // 用量响应按 pid 写入 map（幂等）：不因 platforms 引用变化 / StrictMode 重跑丢弃迟到响应——
    // 已请求集合 usageReqRef 不会再发第二次，丢弃即永久缺失（分组行延迟 / 今日花费恒为「—」）。
    for (const p of platforms) {
      if (usageReqRef.current.has(p.id)) continue;
      usageReqRef.current.add(p.id);
      const pid = p.id;
      platformApi.usageStats(pid)
        .then(s => { if (s) cardsSetUsageMap(prev => ({ ...prev, [pid]: s })); })
        .catch(() => { /* ignore：该卡 usage 缺失不影响其它卡 */ });
    }
  }, [platforms, cardsSetUsageMap, usageReqRef]);

  // 分组展开态：默认全展开。追踪「已折叠」集（默认空 = 全展开）。
  // ponytail: 折叠态从 group.extra._ui_collapsed 跨会话持久化；toggle 乐观更新本地 state + 300ms debounce 写 DB
  //   （连续 toggle 仅末次落盘）。idiom 对齐 usePlatformsState.toggleExpanded（s4）。
  const [collapsedGroups, setCollapsedGroups] = useState<Set<number>>(new Set());
  const collapseDebounceRef = useRef<Record<number, ReturnType<typeof setTimeout>>>({});
  const collapseInitRef = useRef(false);
  // mount 首次拿到 details 后从 extra 回灌折叠态（仅一次，避免后续刷新覆盖用户 toggle）。
  useEffect(() => {
    if (collapseInitRef.current || details.length === 0) return;
    collapseInitRef.current = true;
    const ids: number[] = [];
    for (const d of details) {
      try {
        if (JSON.parse(d.group.extra || "{}")._ui_collapsed === true) ids.push(d.group.id);
      } catch { /* extra 非法 JSON → 视作未折叠 */ }
    }
    if (ids.length > 0) setCollapsedGroups(new Set(ids));
  }, [details]);
  const toggleGroupExpanded = useCallback((id: number) => {
    let nextCollapsed = false;
    setCollapsedGroups(prev => {
      const s = new Set(prev);
      if (s.has(id)) { s.delete(id); nextCollapsed = false; } else { s.add(id); nextCollapsed = true; }
      return s;
    });
    const timers = collapseDebounceRef.current;
    if (timers[id]) clearTimeout(timers[id]);
    timers[id] = setTimeout(() => {
      delete timers[id];
      setUiExtra("group", id, "_ui_collapsed", nextCollapsed).catch(console.error);
    }, 300);
  }, []);

  // 分组内行（PlatformRow）展开态：默认收起。从 platform.extra._ui_expand_grp 跨会话回灌（仅一次）。
  // ponytail: 键 _ui_expand_grp 独立于 Platforms 页的 _ui_expand_plat（s4）—— 同一 platform 两键并存，
  //   Groups 内卡展开与 Platforms 主列表展开分别持久化。idiom 对齐 collapseInitRef（s3）。
  const expandInitRef = useRef(false);
  const cardsSetExpandedIds = cards.setExpandedIds;
  useEffect(() => {
    if (expandInitRef.current || platforms.length === 0) return;
    expandInitRef.current = true;
    const ids: number[] = [];
    for (const p of platforms) {
      try {
        if (JSON.parse(p.extra || "{}")._ui_expand_grp === true) ids.push(p.id);
      } catch { /* extra 非法 JSON → 视作未展开 */ }
    }
    if (ids.length > 0) cardsSetExpandedIds(new Set(ids));
  }, [platforms, cardsSetExpandedIds]);

  // 分组卡片「移除平台」确认态：总弹 modal 让用户选（单组→删平台；多组→移出本组 or 删全部）。
  // 根因旁路：去掉 count 决定行为，避免 groupCountOf stale 走错分支。
  const [removeTarget, setRemoveTarget] = useState<
    { platform: Platform; gid: number; groupCount: number; groupNames: string[] } | null
  >(null);

  // 平台所属分组数（按 platform_id 跨 details 计数），用于判定删除 vs 仅移出。
  const groupCountOf = useCallback((pid: number): number =>
    details.reduce((n, d) => n + (d.platforms.some(gp => gp.platform.id === pid) ? 1 : 0), 0),
  [details]);

  // 仅从当前分组移出该平台（不删平台、不动其他组）：用 group_set_platforms 重设本组平台集（去掉该平台）。
  const removePlatformFromGroup = useCallback(async (pid: number, gid: number) => {
    const detail = details.find(d => d.group.id === gid);
    if (!detail) return;
    const remaining = detail.platforms
      .filter(gp => gp.platform.id !== pid)
      .map((gp, i) => ({ platform_id: gp.platform.id, priority: i + 1, weight: gp.weight ?? 1 }));
    try {
      await groupApi.setPlatforms(gid, remaining);
      silentReload(); onGroupsChanged?.();
    } catch (e) {
      console.error(e);
      onToast?.({ text: `${t("group.removeFromGroupFailed", "Failed to remove from group")}: ${e}`, ok: false });
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [details, silentReload, t]);

  // 分组上下文「移除」语义：总弹 modal，让用户明确选（单组→删平台；多组→移出本组 or 删全部）。
  // groupCount/groupNames 必须实时拉后端（groupDetailApi.list 走后端缓存，写时 invalidate），
  // 不能用前端 details（分页 / 乐观更新未刷新）——stale 致 overcount 时 modal 误显「移出本组」，
  // 单组平台被移出变未分组而非删除（07-08 回归根因）。
  const handleGroupRemovePlatform = useCallback(async (p: Platform, gid: number) => {
    let groupCount: number;
    let groupNames: string[];
    try {
      const fresh = await groupDetailApi.list();
      groupCount = fresh.filter(d => d.platforms.some(gp => gp.platform.id === p.id)).length;
      groupNames = fresh
        .filter(d => d.platforms.some(gp => gp.platform.id === p.id))
        .map(d => d.group.name);
    } catch {
      // 后端拉取失败 → 回退到前端 details（可能 stale，但保证 modal 仍能弹出）
      groupCount = groupCountOf(p.id);
      groupNames = details
        .filter(d => d.platforms.some(gp => gp.platform.id === p.id))
        .map(d => d.group.name);
    }
    setRemoveTarget({ platform: p, gid, groupCount, groupNames });
  }, [groupCountOf, details]);

  // 确认删除（仅属本组的平台）：走 delete_platform（连带清关联，后端 026289e 已处理）。
  // 失败时 toast 报错 + 不刷新本地状态（保持弹窗上下文，对齐 usePlatformsState.handleDelete 行为）。
  const confirmDeletePlatform = useCallback(async () => {
    if (!removeTarget) return;
    const target = removeTarget;
    try {
      await cards.handleDelete(target.platform.id);
      setRemoveTarget(null);
      silentReload(); onGroupsChanged?.();
      // 触发父级 platforms state 局部移除（独立信号）：被删平台须从 usePlatformsState.platforms 移除，
      // 否则 stale platforms 内被删平台在 membership effect 清理后归 standalonePlatforms「未分组」段，
      // 用户体感「只移除分组未彻底销毁」（07-10 回归根因）。局部移除替代全量 refetch，消除整页刷新体感。
      onPlatformDeleted?.([target.platform.id]);
    } catch (e) {
      console.error(e);
      onToast?.({ text: `${t("platform.deleteFail", "Delete failed")}: ${e}`, ok: false });
      setTimeout(() => onToast?.(null), 3000);
      setRemoveTarget(null);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [removeTarget, cards, silentReload, onToast, t, onPlatformDeleted]);

  // ── 批量操作四流程（group-batch-ops s3-s5，票 08 收口）──
  // 共用执行样板收在 useBatchAction（target/busy/toast/刷新）；「开 modal」前置逻辑与
  // 移组独占校验分支留在下方 handler。JSX 沿用 batchXxxTarget/Batch 名（解构别名）。
  const batchDelete = useBatchAction<{ platforms: Platform[]; groupNamesByPlatform: Record<number, string[]> }>({ silentReload, onGroupsChanged, onToast });
  const batchOverride = useBatchAction<{ platforms: Platform[] }>({ silentReload, onGroupsChanged, onToast });
  const batchSetStatus = useBatchAction<{ platforms: Platform[]; groupEnabledIds: number[] }>({ silentReload, onGroupsChanged, onToast });
  const batchMoveGroup = useBatchAction<{ platforms: Platform[]; gid: number }>({ silentReload, onGroupsChanged, onToast });
  const batchDeleteTarget = batchDelete.target;
  const setBatchDeleteTarget = batchDelete.setTarget;
  const batchDeleteBusy = batchDelete.busy;
  const batchOverrideTarget = batchOverride.target;
  const setBatchOverrideTarget = batchOverride.setTarget;
  const batchOverrideBusy = batchOverride.busy;
  const batchSetStatusTarget = batchSetStatus.target;
  const setBatchSetStatusTarget = batchSetStatus.setTarget;
  const batchSetStatusBusy = batchSetStatus.busy;
  const batchMoveGroupTarget = batchMoveGroup.target;
  const setBatchMoveGroupTarget = batchMoveGroup.setTarget;
  const batchMoveGroupBusy = batchMoveGroup.busy;

  /** 工具栏「删除」按钮：收 selectedIds → 拉 fresh details → 算跨组成员关系 → 开 modal。 */
  const handleBatchDelete = useCallback(async (ids: number[], _gid: number) => {
    // 解析选中平台全量信息（platforms 来自 useGroupData，含全库平台）
    const selectedPlatforms = ids
      .map(id => platforms.find(p => p.id === id))
      .filter((p): p is Platform => !!p);
    if (selectedPlatforms.length === 0) return;

    // 实时拉 fresh details 算跨组成员关系（防分页 stale 致跨组警告缺显）
    let groupNamesByPlatform: Record<number, string[]> = {};
    try {
      const fresh = await groupDetailApi.list();
      for (const p of selectedPlatforms) {
        groupNamesByPlatform[p.id] = fresh
          .filter(d => d.platforms.some(gp => gp.platform.id === p.id))
          .map(d => d.group.name);
      }
    } catch {
      // 回退到前端 details（可能 stale，但保证 modal 仍能弹）
      for (const p of selectedPlatforms) {
        groupNamesByPlatform[p.id] = details
          .filter(d => d.platforms.some(gp => gp.platform.id === p.id))
          .map(d => d.group.name);
      }
    }

    setBatchDeleteTarget({ platforms: selectedPlatforms, groupNamesByPlatform });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [platforms, details]);

  /** BatchDeleteModal 确认：调 batch_delete_platforms 原子事务 → toast → 刷新 → 关 modal。 */
  const confirmBatchDelete = useCallback(async () => {
    if (!batchDeleteTarget) return;
    const ids = batchDeleteTarget.platforms.map(p => p.id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
    batchDelete.runBatch({
      api: () => platformApi.batchDelete(ids),
      doneText: (n) => t("group.batchDeleteDone", "Deleted {{count}} platforms", { count: n }),
      failPrefix: t("group.batchDeleteFailed", "Batch delete failed"),
      onSuccess: () => onPlatformDeleted?.(ids),
    });
  }, [batchDeleteTarget, batchDelete, t, onPlatformDeleted]);

  // ── 批量覆盖平台模型（group-batch-ops s4）──
  // 工具栏「覆盖模型」→ 开 BatchOverrideModelsModal（三来源 radio + 全 diff）→
  // 确认调 batch_override_models 原子事务（PlatformModels 整体覆盖 5 槽）。
  // 非删除类批量完成信号（+1 触发 GroupListItem 退出多选；删除类靠平台消失 auto-exit，不走此信号）
  const [batchDoneSignal, setBatchDoneSignal] = useState(0);

  /** 工具栏「覆盖模型」按钮：收 selectedIds → 解析选中平台全量信息 → 开 modal。 */
  const handleBatchOverrideModels = useCallback(async (ids: number[], _gid: number) => {
    const selectedPlatforms = ids
      .map(id => platforms.find(p => p.id === id))
      .filter((p): p is Platform => !!p);
    if (selectedPlatforms.length === 0) return;
    setBatchOverrideTarget({ platforms: selectedPlatforms });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [platforms]);

  /** BatchOverrideModelsModal 确认：调 batch_override_models 原子事务 → toast → 刷新 → 关 modal。 */
  const confirmBatchOverrideModels = useCallback(async (models: PlatformModels) => {
    if (!batchOverrideTarget) return;
    const ids = batchOverrideTarget.platforms.map(p => p.id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
    batchOverride.runBatch({
      api: () => platformApi.batchOverrideModels(ids, models),
      doneText: (n) => t("group.batchOverrideModelsDone", "Overrode models on {{count}} platforms", { count: n }),
      failPrefix: t("group.batchOverrideModelsFailed", "Batch override models failed"),
      onSuccess: () => setBatchDoneSignal(n => n + 1),
    });
  }, [batchOverrideTarget, batchOverride, t]);

  // ── 批量改状态（group-batch-ops s5）──
  // 工具栏「改状态」→ 开 BatchSetStatusModal（启用/禁用 radio + 无候选警告）→
  // 确认调 batch_set_status 原子事务。
  /** 工具栏「改状态」按钮：收 selectedIds + gid → 解析选中平台 + 当前组 enabled 候选 → 开 modal。 */
  const handleBatchSetStatus = useCallback(async (ids: number[], gid: number) => {
    const selectedPlatforms = ids
      .map(id => platforms.find(p => p.id === id))
      .filter((p): p is Platform => !!p);
    if (selectedPlatforms.length === 0) return;
    // 当前组内所有 enabled 平台 id（无候选警告数据源）
    const detail = details.find(d => d.group.id === gid);
    const groupEnabledIds = (detail?.platforms ?? [])
      .filter(gp => gp.platform.status === "enabled")
      .map(gp => gp.platform.id);
    setBatchSetStatusTarget({ platforms: selectedPlatforms, groupEnabledIds });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [platforms, details]);

  /** BatchSetStatusModal 确认：调 batch_set_status → toast → 刷新 → 关 modal → batchDoneSignal。 */
  const confirmBatchSetStatus = useCallback(async (status: "enabled" | "disabled") => {
    if (!batchSetStatusTarget) return;
    const ids = batchSetStatusTarget.platforms.map(p => p.id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
    batchSetStatus.runBatch({
      api: () => platformApi.batchSetStatus(ids, status),
      doneText: (n) => t("group.batchSetStatusDone", "Changed status of {{count}} platforms", { count: n }),
      failPrefix: t("group.batchSetStatusFailed", "Batch status change failed"),
      onSuccess: () => setBatchDoneSignal(n => n + 1),
    });
  }, [batchSetStatusTarget, batchSetStatus, t]);

  // ── 批量移组（group-batch-ops s5）──
  // 工具栏「移组」→ 开 BatchMoveGroupModal（目标组下拉 + move/add radio）→
  // 确认调 batch_move_group 原子事务。
  /** 工具栏「移组」按钮：收 selectedIds + gid → 解析选中平台 → 开 modal。 */
  const handleBatchMoveGroup = useCallback(async (ids: number[], gid: number) => {
    const selectedPlatforms = ids
      .map(id => platforms.find(p => p.id === id))
      .filter((p): p is Platform => !!p);
    if (selectedPlatforms.length === 0) return;
    setBatchMoveGroupTarget({ platforms: selectedPlatforms, gid });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [platforms]);

  /** BatchMoveGroupModal 确认：调 batch_move_group → toast → 刷新 → 关 modal → batchDoneSignal。 */
  const confirmBatchMoveGroup = useCallback(async (targetGroupId: number, mode: "move" | "add") => {
    if (!batchMoveGroupTarget) return;
    const ids = batchMoveGroupTarget.platforms.map(p => p.id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
    batchMoveGroup.runBatch({
      api: () => platformApi.batchMoveGroup(ids, targetGroupId, mode),
      doneText: (n) => t("group.batchMoveGroupDone", "{{mode}}d {{count}} platforms", {
        count: n,
        mode: mode === "move" ? t("group.batchMoveGroupModeMoveShort", "Move") : t("group.batchMoveGroupModeAddShort", "Add"),
      }),
      failPrefix: t("group.batchMoveGroupFailed", "Batch move failed"),
      onSuccess: () => setBatchDoneSignal(n => n + 1),
    });
  }, [batchMoveGroupTarget, batchMoveGroup, t]);

  // 分组上下文 card actions（按 gid 派生）：onDelete 改为「移除」语义（删 vs 移出二分）。
  // 拖拽 no-op（分组内禁拖拽）。
  const makeGroupCardActions = useCallback((gid: number): PlatformCardActions => ({
    onPointerDown: () => {}, onPointerMove: () => {}, onPointerUp: () => {},
    onToggleExpanded: cards.toggleExpanded,
    onRefreshQuota: cards.refreshQuota,
    onDelete: (id) => {
      const p = platforms.find(pp => pp.id === id);
      if (p) { handleGroupRemovePlatform(p, gid); return; }
      onToast?.({ text: t("group.platformNotFound", "Platform data not loaded, refresh and retry"), ok: false });
      setTimeout(() => onToast?.(null), 3000);
    },
    onFaviconFailed: (id) => cards.onFaviconFailed(prev => new Set(prev).add(id)),
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }), [cards, platforms, handleGroupRemovePlatform]);
  // 卡片行为服务（票 12）：只吃 platform 的 7 个回调，页级一份、与 gid 无关。
  // 启停乐观更新后只给那一行打补丁，不重拉列表。
  const cardService = useMemo((): PlatformCardService => ({
    onToggleEnabled: async (p) => {
      // 乐观：先本地翻转那一行，界面立刻响应；后端回来再用写回值校正，失败则回滚。
      const nextStatus = p.status === "enabled" ? "disabled" : "enabled";
      patchPlatform({ ...p, status: nextStatus, enabled: nextStatus === "enabled" });
      let updated: Awaited<ReturnType<typeof platformApi.update>> | null = null;
      try {
        updated = await platformApi.update({ id: p.id, status: nextStatus });
      } catch (e) {
        console.error(e);
        // 失败：下面 patchPlatform(p) 回滚，并把原因告诉用户
        onToast?.({ text: t("platform.toggleFail", { name: p.name, err: String(e), defaultValue: "Couldn't change {{name}}: {{err}}. It was set back." }), ok: false });
        setTimeout(() => onToast?.(null), 3000);
      }
      patchPlatform(updated ?? p);
    },
    onEdit: cards.handleEdit,
    onShare: cards.handleShare,
    onDuplicate: (p) => {
      if (onDuplicatePlatform) onDuplicatePlatform(p);
      else onNavigate?.("platforms", { platformId: p.id, platformName: p.name, duplicate: true });
    },
    onViewLogs: cards.handleViewLogs,
    onQuickTest: cards.handleQuickTest,
    onCustomTest: cards.handleCustomTest,
    // 分组页进详情：跳平台页并带 detail 上下文（平台页列表加载后打开详情全页）。
    onDetail: (p) => onNavigate?.("platforms", { platformId: p.id, platformName: p.name, detail: true }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }), [cards, onDuplicatePlatform, onNavigate, onToast, t]);

  // ── per-group 优先级（level_priority）就地编辑：乐观更新 + 失败回滚 + toast ──
  const handleSetLevelPriority = useCallback((gid: number, pid: number, next: number) => {
    let prevValue: number | undefined;
    setDetails(prev => prev.map(d => {
      if (d.group.id !== gid) return d;
      return {
        ...d,
        platforms: d.platforms.map(gp => {
          if (gp.platform.id !== pid) return gp;
          prevValue = gp.level_priority;
          return { ...gp, level_priority: next };
        }),
      };
    }));
    groupDetailApi.setPlatformLevelPriority(gid, pid, next).catch((err: unknown) => {
      console.error("[aidog] setPlatformLevelPriority failed", err);
      onToast?.({ text: t("group.levelPriorityFailed", "Failed to save priority: {{err}}", { err: String(err) }), ok: false });
      setDetails(prev => prev.map(d => {
        if (d.group.id !== gid) return d;
        return {
          ...d,
          platforms: d.platforms.map(gp =>
            gp.platform.id === pid ? { ...gp, level_priority: prevValue ?? 5 } : gp),
        };
      }));
    });
  }, [onToast, t, setDetails]);

  // ── 路由方式下拉：直接保存 + toast 反馈（失败回滚到服务端值）──
  const handleSetRoutingMode = useCallback((gid: number, mode: RoutingMode) => {
    const d = details.find(x => x.group.id === gid);
    if (!d || d.group.routing_mode === mode) return;
    setDetails(prev => prev.map(x => x.group.id !== gid ? x : { ...x, group: { ...x.group, routing_mode: mode } }));
    groupApi.update({ id: gid, routing_mode: mode }).then(() => {
      onToast?.({ text: t("group.routingSwitched", "{{name}} now uses {{mode}}", { name: d.group.name, mode: routingModeLabel(t, mode) }), ok: true });
      setTimeout(() => onToast?.(null), 3000);
    }).catch((err: unknown) => {
      console.error("[aidog] group routing_mode update failed", err);
      onToast?.({ text: String(err), ok: false });
      void silentReload();
    });
  }, [details, setDetails, onToast, t, silentReload]);

  // ── 展开面板槽位格保存：整体覆盖该平台 models（batch_override_models 单平台）──
  const handleSaveModels = useCallback(async (p: Platform, models: PlatformModels) => {
    try {
      await platformApi.batchOverrideModels([p.id], models);
      patchPlatform({ ...p, models });
    } catch (err) {
      console.error("[aidog] save slot models failed", err);
      onToast?.({ text: String(err), ok: false });
    }
  }, [patchPlatform, onToast]);

  // ── 展开面板「高峰期禁用」开关：只改 extra.disable_during_peak ──
  const handleSetDisableDuringPeak = useCallback(async (p: Platform, next: boolean) => {
    try {
      const extra = serializeDisableDuringPeak(p.extra ?? "", next);
      const updated = await platformApi.update({ id: p.id, extra });
      patchPlatform(updated ?? { ...p, extra });
    } catch (err) {
      console.error("[aidog] save disable_during_peak failed", err);
      onToast?.({ text: String(err), ok: false });
    }
  }, [patchPlatform, onToast]);

  // ── 一键测试本组全部平台 ──
  const { groupTest, setGroupTest, handleTestGroup } = useGroupTest();

  // ── 分组展开区平台拖拽（pointer 事件驱动） ──
  const { dropIndicator, dragOverGroup, onPlatPointerDown } = usePlatformDrag({
    details, platforms, setDetails, load: silentReload, onToast, onGroupsChanged,
  });

  // ── 列表排序（dnd-kit）：搜索结果只替换完整顺序中命中的槽位，避免丢失未命中分组。──
  const sq = (searchQuery ?? "").trim();
  const handleReorderGroups = useCallback(async (next: GroupRow[]) => {
    try {
      const all = await groupDetailApi.list();
      let nextVisible = 0;
      const reorderedIds = new Set(next.map(r => r.detail.group.id));
      const reordered = all.map(d => reorderedIds.has(d.group.id) ? next[nextVisible++].detail : d);
      await groupApi.reorder(reordered.map(d => d.group.id));
      await silentReload();
    } catch (e) {
      console.error(e);
      onToast?.({ text: t("group.saveFailed", { err: String(e), defaultValue: "Couldn't save the group: {{err}}. Check the fields and try again" }), ok: false });
      setTimeout(() => onToast?.(null), 3000);
    }
  }, [silentReload, onToast, t]);

  // ── Edit handlers ──
  const openEdit = useCallback((detail: GroupDetail) => {
    dispatchEdit({ type: "open", detail });
  }, []);

  const cancelEdit = useCallback(() => {
    dispatchEdit({ type: "reset" });
  }, []);

  const saveEdit = async () => {
    if (!editTarget) return;
    try {
      // Update group basic info + inline model mappings
      await groupApi.update({
        id: editTarget.group.id,
        name: edit.name,
        routing_mode: edit.mode,
        request_timeout_secs: edit.reqTimeout,
        connect_timeout_secs: edit.connTimeout,
        max_retries: edit.maxRetries,
        model_mappings: edit.mappings,
      });
      // 用途单独命令写入；只在改动时调用
      const purposeNext = edit.purpose.trim();
      if (purposeNext !== (editTarget.group.purpose ?? "")) await groupApi.setPurpose(editTarget.group.id, purposeNext);
      // Update platforms
      await groupApi.setPlatforms(
        editTarget.group.id,
        edit.platformIds.map((pid, i) => ({ platform_id: pid, priority: i + 1, weight: 1 })),
      );
      const savedGid = editTarget.group.id;
      cancelEdit();
      // 编辑保存只动单组 → 单组就地刷新，不整列表重载（消除保存闪烁/卡顿）。
      refreshSingleGroup(savedGid);
      onGroupsChanged?.();
    } catch (e) {
      console.error(e);
      onToast?.({ text: t("group.saveFailed", { err: String(e), defaultValue: "Couldn't save the group: {{err}}. Check the fields and try again" }), ok: false });
      setTimeout(() => onToast?.(null), 3000);
    }
  };

  // ── Create handler ──
  const handleCreateGroup = async () => {
    try {
      const group = await groupApi.create({ name: cName, group_key: cGroupKey.trim() || undefined, routing_mode: cMode });
      if (cPlatformIds.length > 0) {
        await groupApi.setPlatforms(
          group.id,
          cPlatformIds.map((pid, i) => ({ platform_id: pid, priority: i + 1, weight: 1 })),
        );
      }
      setCName(""); setCGroupKey(""); setCMode("failover"); setCPlatformIds([]); setShowCreate(false);
      silentReload();
      onGroupsChanged?.();
    } catch (e) {
      console.error(e);
      onToast?.({ text: t("group.createFailed", { err: String(e), defaultValue: "Couldn't create the group: {{err}}. Check the name and key, then try again" }), ok: false });
    }
  };

  const handleDeleteGroup = useCallback(async (id: number) => {
    try {
      await groupApi.delete(id);
      silentReload();
      onGroupsChanged?.();
    } catch (e) {
      console.error(e);
      onToast?.({ text: `${t("group.deleteFailed", "Failed to delete group")}: ${e}`, ok: false });
      setTimeout(() => onToast?.(null), 3000);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [silentReload, onGroupsChanged]);

  const handleToggleDefault = useCallback(async (group: GroupDetail["group"]) => {
    try {
      const nextId = group.is_default ? null : group.id;
      await groupApi.setDefault(nextId);
      silentReload();
      onGroupsChanged?.();
    } catch (e) {
      console.error(e);
      onToast?.({ text: `${t("group.setDefaultFailed", "Failed to set default group")}: ${e}`, ok: false });
      setTimeout(() => onToast?.(null), 3000);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [silentReload, onGroupsChanged]);

  const handlePurgeDisabled = useCallback(async (gid: number) => {
    try {
      const r = await platformApi.purgeDisabled(gid);
      if (r.deletedIds.length === 0 && r.unassignedIds.length === 0) {
        onToast?.({ text: t("platform.purgeDisabledNone", "No disabled platforms"), ok: true });
      } else {
        onToast?.({ text: t("group.purgeDisabledDone", "Cleaned up: deleted {{deleted}}, unassigned {{unassigned}}", { deleted: r.deletedIds.length, unassigned: r.unassignedIds.length }), ok: true });
      }
      silentReload();
      onGroupsChanged?.();
    } catch (err) {
      onToast?.({ text: `${t("group.purgeDisabled", "Purge disabled")}: ${err}`, ok: false });
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [t, onToast, onGroupsChanged, silentReload]);

  const handleDeleteMapping = useCallback(async (groupId: number, index: number) => {
    const detail = details.find(d => d.group.id === groupId);
    if (!detail) return;
    try {
      const next = detail.model_mappings.filter((_, i) => i !== index);
      await groupApi.update({ id: groupId, model_mappings: next });
      refreshSingleGroup(groupId); // 单组映射删除 → 就地刷新
      onGroupsChanged?.();
    } catch (e) {
      console.error(e);
      onToast?.({ text: `${t("group.deleteMappingFailed", "Failed to delete mapping")}: ${e}`, ok: false });
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [details, onGroupsChanged, onToast, t]);

  // 协议搜索词（registry name 全 locale + keywords）：挂载时拉一次，平台搜索跨语言匹配用
  const [protocolTerms, setProtocolTerms] = useState<Partial<Record<string, string[]>>>({});
  useEffect(() => {
    let cancelled = false;
    getProtocolSearchTermsMap().then(m => { if (!cancelled) setProtocolTerms(m); }).catch(console.error);
    return () => { cancelled = true; };
  }, []);

  // per-group 搜索结果：命中分组名 → 整组（visibleIds=null 信号）；否则 → 命中平台 id 集（可能空）。
  const groupSearch = useMemo(() => {
    if (!sq) return null;
    const map = new Map<number, { visibleIds: Set<number> | null }>();
    for (const d of details) {
      if (groupMatchesQuery(d.group, sq)) {
        map.set(d.group.id, { visibleIds: null });
        continue;
      }
      const matched = new Set<number>();
      for (const gp of d.platforms) {
        const pp = platforms.find(p => p.id === gp.platform.id);
        if (pp && platformMatchesQuery(pp, sq, protocolTerms)) matched.add(pp.id);
      }
      if (matched.size > 0) map.set(d.group.id, { visibleIds: matched });
    }
    return map;
  }, [sq, details, platforms, protocolTerms]);

  // SortableList items + group→index 映射：搜索态下过滤掉无命中的组。
  const groupRows = useMemo<GroupRow[]>(
    () => details
      .filter(d => !groupSearch || groupSearch.has(d.group.id))
      .map(d => ({ id: String(d.group.id), detail: d })),
    [details, groupSearch],
  );
  const groupIndexById = useMemo(() => {
    const m = new Map<number, number>();
    details.forEach((d, i) => m.set(d.group.id, i));
    return m;
  }, [details]);

  // ── 共享弹窗段（2026-11-06 详情页平台功能对齐轮上移）：删平台确认 + 4 个批量 modal。
  //  detailTarget 详情分支与列表分支（GroupListView）共用同一份 state，任何分支都能弹。──
  const sharedModals = (
    <>
      {/* 删平台确认弹窗：总弹（根因旁路，去 count 决定行为）。
          单组 → 单按钮「删除平台」（销毁平台）；多组 → 双按钮「移出本组」+「删除平台（全部组）」。
          AlertDialog 走 Radix Portal（脱离 transform 祖先，参考 BatchDeleteModal）。 */}
      <AlertDialog open={removeTarget !== null} onOpenChange={(next) => { if (!next) setRemoveTarget(null); }}>
        <AlertDialogContent className="glass-elevated" style={{ maxWidth: 420, padding: "20px 22px" }}>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {removeTarget?.groupCount && removeTarget.groupCount > 1
                ? t("group.deletePlatformMultiTitle", "Remove or Delete Platform")
                : t("group.deletePlatformTitle", "Delete Platform")}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {removeTarget?.groupCount && removeTarget.groupCount > 1
                ? t("group.deletePlatformMultiDesc",
                    "\"{{name}}\" belongs to {{count}} groups: {{groups}}. Choose an action:",
                    { name: removeTarget.platform.name, count: removeTarget.groupCount, groups: removeTarget.groupNames.join(t("common.listSeparator", ", ")) })
                : t("group.deletePlatformConfirm",
                    "\"{{name}}\" belongs only to this group. Removing it will permanently delete the platform and all its associations. This cannot be undone. Delete it?",
                    { name: removeTarget?.platform.name ?? "" })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("action.cancel", "Cancel")}</AlertDialogCancel>
            {removeTarget?.groupCount && removeTarget.groupCount > 1 && (
              <Button variant="outline" onClick={() => {
                removePlatformFromGroup(removeTarget.platform.id, removeTarget.gid);
                setRemoveTarget(null);
              }}>
                {t("group.removeFromGroupAction", "Remove from this group")}
              </Button>
            )}
            <AlertDialogAction
              style={{ backgroundColor: "var(--color-danger)", color: "var(--destructive-foreground)" }}
              onClick={() => { void confirmDeletePlatform(); }}>
              {removeTarget?.groupCount && removeTarget.groupCount > 1
                ? t("group.deleteFromAllGroupsAction", "Delete Platform (all groups)")
                : t("group.deletePlatformAction", "Delete Platform")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* 批量删除平台确认弹窗（group-batch-ops s3）：全列可滚 + 跨组警告 + 原子事务物理删。 */}
      <BatchDeleteModal
        open={batchDeleteTarget !== null}
        platforms={batchDeleteTarget?.platforms ?? []}
        groupNamesByPlatform={batchDeleteTarget?.groupNamesByPlatform ?? {}}
        onConfirm={() => void confirmBatchDelete()}
        onClose={() => { if (!batchDeleteBusy) setBatchDeleteTarget(null); }}
        busy={batchDeleteBusy}
        t={t}
      />

      {/* 批量覆盖平台模型弹窗（group-batch-ops s4）：三来源 radio + 全 diff + 原子事务整体覆盖。 */}
      <BatchOverrideModelsModal
        open={batchOverrideTarget !== null}
        platforms={batchOverrideTarget?.platforms ?? []}
        allPlatforms={platforms}
        onConfirm={(m) => void confirmBatchOverrideModels(m)}
        onClose={() => { if (!batchOverrideBusy) setBatchOverrideTarget(null); }}
        busy={batchOverrideBusy}
        t={t}
      />

      {/* 批量改状态弹窗（group-batch-ops s5）：启用/禁用 radio + 无候选警告 + 原子事务。 */}
      <BatchSetStatusModal
        open={batchSetStatusTarget !== null}
        platforms={batchSetStatusTarget?.platforms ?? []}
        groupEnabledIds={batchSetStatusTarget?.groupEnabledIds ?? []}
        onConfirm={(s) => void confirmBatchSetStatus(s)}
        onClose={() => { if (!batchSetStatusBusy) setBatchSetStatusTarget(null); }}
        busy={batchSetStatusBusy}
        t={t}
      />

      {/* 批量移组弹窗（group-batch-ops s5）：目标组下拉 + move/add radio + 原子事务。 */}
      <BatchMoveGroupModal
        open={batchMoveGroupTarget !== null}
        platforms={batchMoveGroupTarget?.platforms ?? []}
        groups={details.map(d => ({ id: d.group.id, name: d.group.name }))}
        currentGroupId={batchMoveGroupTarget?.gid ?? 0}
        onConfirm={(gid, mode) => void confirmBatchMoveGroup(gid, mode)}
        onClose={() => { if (!batchMoveGroupBusy) setBatchMoveGroupTarget(null); }}
        busy={batchMoveGroupBusy}
        t={t}
      />
    </>
  );

  // ── Edit page ──
  if (editTarget) {
    return (
      <GroupEditPanel
        edit={edit}
        dispatchEdit={dispatchEdit}
        platforms={platforms}
        t={t}
        onCancel={cancelEdit}
        onSave={saveEdit}
      />
    );
  }

  // ── Create page（独立视图态，复用编辑视图的全屏 + 返回箭头 Header 模式）──
  if (showCreate) {
    const closeCreate = () => { setCName(""); setCGroupKey(""); setCMode("failover"); setCPlatformIds([]); setShowCreate(false); };
    return (
      <GroupCreateModal
        cName={cName}
        cGroupKey={cGroupKey}
        cMode={cMode}
        cPlatformIds={cPlatformIds}
        platforms={platforms}
        t={t}
        onCName={setCName}
        onCGroupKey={setCGroupKey}
        onCMode={setCMode}
        onCPlatformIds={setCPlatformIds}
        onClose={closeCreate}
        onCreate={handleCreateGroup}
      />
    );
  }

  // ── Detail page（观测台三栏，G3 设计稿「分组页终稿」独立成页）──
  if (detailTarget != null) {
    const detail = details.find(d => d.group.id === detailTarget);
    if (detail) {
      return (
        <>
          {sharedModals}
          <GroupDetailPage
            detail={detail}
            details={details}
            platforms={platforms}
            t={t}
            groupStats={groupStats}
            groupLast={groupLast}
            onNavigate={onNavigate}
            cards={cards}
            cardService={cardService}
            groupTestRunning={groupTest?.running ?? false}
            onSelectGroup={setDetailTarget}
            onClose={() => setDetailTarget(null)}
            onEditGroup={openEdit}
            onTestGroup={handleTestGroup}
            onEditPlatform={p => cardService.onEdit(p)}
            onDeleteMapping={handleDeleteMapping}
            onSetLevelPriority={handleSetLevelPriority}
            onSetDisableDuringPeak={handleSetDisableDuringPeak}
            onMemberPointerDown={onPlatPointerDown}
            memberDropIndicator={dropIndicator}
            onAddPlatform={onCreatePlatform ? () => onCreatePlatform([detail.group.id], detail.group.id) : undefined}
            onDeletePlatform={(id) => makeGroupCardActions(detail.group.id).onDelete(id)}
            onBatchDelete={handleBatchDelete}
            onBatchOverrideModels={handleBatchOverrideModels}
            onBatchSetStatus={handleBatchSetStatus}
            onBatchMoveGroup={handleBatchMoveGroup}
            batchDoneSignal={batchDoneSignal}
          />
        </>
      );
    }
  }

  // ── List view ──
  return (
    <>
    {sharedModals}
    <GroupListView
      details={details}
      platforms={platforms}
      t={t}
      loading={loading}
      loadingMore={loadingMore}
      hasMore={hasMore}
      sentinelRef={sentinelRef}
      proxyBaseUrl={proxyBaseUrl}
      viewMode={viewMode}
      groupRows={groupRows}
      groupIndexById={groupIndexById}
      groupStats={groupStats}
      groupLast={groupLast}
      groupBalance={groupBalance}
      groupSearch={groupSearch}
      collapsedGroups={collapsedGroups}
      setCollapsedGroups={setCollapsedGroups}
      toggleGroupExpanded={toggleGroupExpanded}
      dropIndicator={dropIndicator}
      dragOverGroup={dragOverGroup}
      onPlatPointerDown={onPlatPointerDown}
      cards={cards}
      makeGroupCardActions={makeGroupCardActions}
      cardService={cardService}
      groupTest={groupTest}
      setGroupTest={setGroupTest}
      onToast={onToast}
      handleReorderGroups={handleReorderGroups}
      openEdit={openEdit}
      handleDeleteGroup={handleDeleteGroup}
      handleToggleDefault={handleToggleDefault}
      handleTestGroup={handleTestGroup}
      handleSetLevelPriority={handleSetLevelPriority}
      handleSetRoutingMode={handleSetRoutingMode}
      handleSaveModels={handleSaveModels}
      handleSetDisableDuringPeak={handleSetDisableDuringPeak}
      handlePurgeDisabled={handlePurgeDisabled}
      onOpenDetail={setDetailTarget}
      onCreatePlatform={onCreatePlatform}
      onNavigate={onNavigate}
      onBatchDelete={handleBatchDelete}
      onBatchOverrideModels={handleBatchOverrideModels}
      batchDoneSignal={batchDoneSignal}
      onBatchSetStatus={handleBatchSetStatus}
      onBatchMoveGroup={handleBatchMoveGroup}
    />
    </>
  );
}
