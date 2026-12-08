import { useMemo, useState } from "react";
import type { RoutingMode, PlatformModels } from "../../services/api";
import { PlatformRow, PlatformRowCols, type GroupLp } from "../platforms/PlatformRow";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import type { GroupDetail, GroupLastRequest, Platform, PlatformUsageStats } from "../../services/api";
import type { PlatformCardActions, PlatformCardService } from "../../components/platforms/usePlatformCards";
import type { usePlatformCards } from "../../components/platforms/usePlatformCards";
import { SortableList } from "../../components/SortableList";
import { CopyButton } from "../../components/shared";
import { ModelTestPanel } from "../ModelTestPanel";
import { ShareModal } from "../../components/platforms/ShareModal";
import { GroupTestPanel, type GroupRow } from "../../domains/groups";
import { GroupListItem, type CardsSnapshot } from "./GroupListItem";
import type { GroupTestState } from "./useGroupTest";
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

export interface GroupListViewProps {
  details: GroupDetail[];
  platforms: Platform[];
  t: TFunction;
  // 视图状态
  loading: boolean;
  loadingMore: boolean;
  hasMore: boolean;
  sentinelRef: React.RefObject<HTMLDivElement | null>;
  proxyBaseUrl: string;
  // 列表派生
  groupRows: GroupRow[];
  groupIndexById: Map<number, number>;
  groupStats: Record<string, PlatformUsageStats>;
  groupLast: Record<string, GroupLastRequest>;
  groupBalance: Record<number, number>;
  groupSearch: Map<number, { visibleIds: Set<number> | null }> | null;
  collapsedGroups: Set<number>;
  setCollapsedGroups: React.Dispatch<React.SetStateAction<Set<number>>>;
  toggleGroupExpanded: (id: number) => void;
  // 拖拽
  dropIndicator: { gid: number; idx: number } | null;
  dragOverGroup: number | null;
  onPlatPointerDown: (e: React.PointerEvent, pid: number, gid: number) => void;
  // 卡片系统
  cards: ReturnType<typeof usePlatformCards>;
  makeGroupCardActions: (gid: number) => PlatformCardActions;
  /** 卡片行为服务（票 12）：只吃 platform 的 7 个回调，页级一份 */
  cardService: PlatformCardService;
  // 测试
  groupTest: GroupTestState | null;
  setGroupTest: (v: GroupTestState | null) => void;
  // 稳定回调（父级 useCallback）
  onToast?: (toast: { text: string; ok: boolean } | null) => void;
  handleReorderGroups: (next: GroupRow[]) => void;
  openEdit: (detail: GroupDetail) => void;
  handleDeleteGroup: (id: number) => void;
  handleToggleDefault: (group: GroupDetail["group"]) => void;
  handleTestGroup: (group: GroupDetail["group"], gps: GroupDetail["platforms"]) => void;
  handleSetLevelPriority: (gid: number, pid: number, v: number) => void;
  handleSetPosition?: (gid: number, pid: number, pos: number) => void;
  handleSetRoutingMode?: (gid: number, mode: RoutingMode) => void;
  handleSaveModels?: (p: Platform, models: PlatformModels) => Promise<void> | void;
  handlePurgeDisabled: (gid: number) => void;
  /** 打开独立详情页（观测台三栏） */
  onOpenDetail?: (id: number) => void;
  onCreatePlatform?: (presetGroupIds?: number[], lockedGroupId?: number) => void;
  onNavigate?: (id: string, context?: { groupId?: string; groupKey?: string; platformId?: number; platformName?: string; duplicate?: boolean; logId?: string }) => void;
  // 批量操作入口（modal 由 Groups.tsx 共享弹窗段渲染，2026-11-06 对齐轮上移）
  onBatchDelete: (ids: number[], gid: number) => void;
  onBatchOverrideModels: (ids: number[], gid: number) => void;
  /** 非删除类批量完成信号（GroupListItem 监听退出多选）。 */
  batchDoneSignal?: number;
  onBatchSetStatus: (ids: number[], gid: number) => void;
  onBatchMoveGroup: (ids: number[], gid: number) => void;
}

/** 分组列表视图：页头操作栏 + 测试面板 + SortableList + 加载哨兵 + 弹窗（自定义测试 / 分享 / 删平台确认）。 */
export function GroupListView(props: GroupListViewProps) {
  const {
    details, platforms, t, loading, loadingMore, hasMore, sentinelRef, proxyBaseUrl,
    groupRows, groupIndexById, groupStats, groupLast, groupBalance, groupSearch,
    collapsedGroups, setCollapsedGroups, toggleGroupExpanded,
    dropIndicator, dragOverGroup, onPlatPointerDown,
    cards, makeGroupCardActions, cardService,
    groupTest, setGroupTest,
    onToast,
    handleReorderGroups, openEdit, handleDeleteGroup, handleToggleDefault,
    handleTestGroup,
    handleSetLevelPriority, handleSetPosition, handleSetRoutingMode, handleSaveModels, handlePurgeDisabled, onOpenDetail,
    onCreatePlatform, onNavigate,
    onBatchDelete, onBatchOverrideModels, batchDoneSignal, onBatchSetStatus, onBatchMoveGroup,
  } = props;

  // 删分组也要先确认（2026-09-22 用户在 ask-ui 定）。
  //
  // 此前点了直接调 `groupApi.delete`，而分组一删，它的路由配置、模型映射、
  // 环境变量、优先级全部跟着没，客户端那头还在用这个 group_key 发请求。
  // Flutter 侧本来就有确认（`groups.dart:239-246`）。
  const [deleteGroupId, setDeleteGroupId] = useState<number | null>(null);
  const deleteGroupName =
    details.find((d) => d.group.id === deleteGroupId)?.group.name ?? "";

  const { i18n } = useTranslation();
  // 页内切换「按分组看（默认）/ 按平台看」
  const [viewMode, setViewMode] = useState<"group" | "platform">(() => {
    try { return localStorage.getItem("aidog.platforms.view") === "platform" ? "platform" : "group"; } catch { return "group"; }
  });
  const switchView = (m: "group" | "platform") => {
    setViewMode(m);
    try { localStorage.setItem("aidog.platforms.view", m); } catch { /* ignore */ }
  };
  // 平台 -> 所属分组（L / P / 路由方式）
  const membership = useMemo(() => {
    const m = new Map<number, GroupLp[]>();
    for (const d of details) {
      d.platforms.forEach((gp, i) => {
        const list = m.get(gp.platform.id) ?? [];
        list.push({ gid: d.group.id, name: d.group.name, mode: d.group.routing_mode, level: gp.level_priority, position: i + 1, total: d.platforms.length });
        m.set(gp.platform.id, list);
      });
    }
    return m;
  }, [details]);
  const totalTodayRequests = useMemo(
    () => details.reduce((s, d) => s + (groupStats[d.group.group_key]?.today_requests ?? 0), 0),
    [details, groupStats],
  );
  const summary = useMemo(() => {
    const ids = new Set<number>();
    let online = 0;
    let alerts = 0;
    let firstAlert = "";
    for (const d of details) for (const gp of d.platforms) {
      const p = platforms.find((x) => x.id === gp.platform.id) ?? gp.platform;
      if (ids.has(p.id)) continue;
      ids.add(p.id);
      if (p.status === "enabled") online += 1;
      if (p.status === "auto_disabled") { alerts += 1; if (!firstAlert) firstAlert = p.name; }
    }
    return { total: ids.size, online, alerts, firstAlert };
  }, [details, platforms]);
  const platformsInGroups = useMemo(
    () => platforms.filter((p) => membership.has(p.id)),
    [platforms, membership],
  );

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 20, width: "100%" }}>
      {/* 汇总行 + 视图切换（按分组看 / 按平台看） */}
      <div data-testid="groups-summary" style={{ display: "flex", alignItems: "center", gap: 18, flexWrap: "wrap", fontSize: 14, color: "var(--text-secondary)" }}>
        <span data-testid="summary-groups"><b className="num" style={{ color: "var(--foreground)" }}>{details.length}</b> {t("group.summary.groups", "groups")}</span>
        <span data-testid="summary-online"><b className="num" style={{ color: "var(--foreground)" }}>{summary.online} / {summary.total}</b> {t("group.summary.online", "platforms online")}</span>
        <span data-testid="summary-today">{t("group.summary.today", "Requests today")} <b className="num" style={{ color: "var(--foreground)" }}>{totalTodayRequests.toLocaleString()}</b></span>
        {summary.alerts > 0 && (
          <span data-testid="summary-alerts" style={{ color: "var(--color-warning)", fontWeight: 600 }}>
            {t("group.summary.alerts", "{{n}} alerts", { n: summary.alerts })}{" \u00b7 "}{summary.firstAlert}
          </span>
        )}
        <span style={{ marginLeft: "auto", display: "inline-flex", border: "1px solid var(--border)", borderRadius: 99, padding: 2, background: "var(--card)" }} role="tablist">
          {(["group", "platform"] as const).map((m) => (
            <button key={m} type="button" role="tab" aria-selected={viewMode === m} data-testid={`view-${m}`} data-state={viewMode === m ? "on" : "off"}
              onClick={() => switchView(m)}
              style={{
                border: "none", borderRadius: 99, padding: "3px 14px", fontSize: 14, cursor: "pointer", fontWeight: viewMode === m ? 650 : 500,
                background: viewMode === m ? "var(--accent-subtle)" : "transparent", color: viewMode === m ? "var(--primary)" : "var(--text-secondary)",
              }}>
              {m === "group" ? t("group.view.byGroup", "By group") : t("group.view.byPlatform", "By platform")}
            </button>
          ))}
        </span>
      </div>

      {/* 子区块标题 + 操作栏 */}
      <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 12 }}>
        <div style={{ display: "flex", alignItems: "center", gap: 10, marginLeft: "auto" }}>
          {/* 代理 base_url：只读小字 + 复制按钮 */}
          <div style={{ display: "flex", alignItems: "center", gap: 6 }}>
            <code style={{
              fontSize: 14, color: "var(--text-secondary)", background: "var(--bg-glass)",
              padding: "4px 8px", borderRadius: "var(--radius-sm)", whiteSpace: "nowrap",
            }}>{proxyBaseUrl}</code>
            <CopyButton text={proxyBaseUrl} label={t("group.copyBaseUrl", "Copy proxy URL")}
              title={t("group.copyBaseUrlTitle", "Copy proxy base_url")} />
          </div>
        </div>
      </div>

      {/* 分组一键测试结果面板（有界并发执行，实时刷新行状态；running 态可中途关闭） */}
      {groupTest && (
        <GroupTestPanel
          groupName={groupTest.groupName}
          rows={groupTest.rows}
          running={groupTest.running}
          onClose={() => setGroupTest(null)}
          t={t}
        />
      )}

      {/* Group List */}
      {loading ? (
        <div className="text-secondary" style={{ padding: 20 }}>{t("status.loading")}</div>
      ) : (
        <div style={{ display: "flex", flexDirection: "column", gap: 12 }}>
          {details.length === 0 && (
            <div className="glass-surface" style={{ padding: 40, textAlign: "center" }}>
              <div className="text-tertiary" style={{ fontSize: 14 }}>{t("group.empty")}</div>
            </div>
          )}
          {viewMode === "platform" ? (
            <div data-testid="by-platform-list" style={{ border: "1px solid var(--border)", borderRadius: 18, background: "var(--card)", overflow: "hidden" }}>
              {platformsInGroups.length > 0 && <PlatformRowCols t={t} byPlatform />}
              {platformsInGroups.map((p, i) => {
                const gl = membership.get(p.id) ?? [];
                const actions = makeGroupCardActions(gl[0]?.gid ?? 0);
                return (
                  <PlatformRow
                    key={p.id}
                    platform={p}
                    byPlatform
                    groupsOf={gl}
                    riseDelay={60 + i * 40}
                    usage={cards.usageMap[p.id]}
                    quotaRaw={cards.quotaMap[p.id]}
                    quotaPreferReal={!!cards.quotaRealIds[p.id]}
                    lastTest={cards.lastTestMap[p.id]}
                    manualResult={cards.testResults[p.id]}
                    testing={cards.testingId === p.id}
                    expanded={cards.expandedIds.has(p.id)}
                    t={t}
                    lang={i18n.language}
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
                    onGroupLevelChange={(gid, v) => handleSetLevelPriority(gid, p.id, v)}
                    onGroupPositionChange={(gid, v) => handleSetPosition?.(gid, p.id, v)}
                    onSaveModels={handleSaveModels}
                  />
                );
              })}
            </div>
          ) : (
          <SortableList<GroupRow>
            items={groupRows}
            onReorder={handleReorderGroups}
            renderItem={(row, handle) => {
            const { group } = row.detail;
            const i = groupIndexById.get(group.id) ?? 0;
            const u = groupStats[group.group_key];
            const balance = groupBalance[group.id];
            const cardsSnap: CardsSnapshot = {
              quotaMap: cards.quotaMap,
              quotaRealIds: cards.quotaRealIds,
              quotaRefreshing: cards.quotaRefreshing,
              usageMap: cards.usageMap,
              expandedIds: cards.expandedIds,
              testResults: cards.testResults,
              testingId: cards.testingId,
              faviconFailed: cards.faviconFailed,
              lastTestMap: cards.lastTestMap,
            };
            const di = dropIndicator?.gid === group.id ? dropIndicator.idx : null;
            const fullPlatsLen = row.detail.platforms
              .map(gp => platforms.find(pp => pp.id === gp.platform.id))
              .filter(Boolean).length;
            const gs = groupSearch?.get(group.id) ?? null;
            return (
              <GroupListItem
                key={group.id}
                detail={row.detail}
                index={i}
                usageStat={u}
                lastRequest={groupLast[group.group_key]}
                balance={balance}
                platforms={platforms}
                isExpanded={!collapsedGroups.has(group.id)}
                isDragOver={dragOverGroup === group.id}
                dropIndicatorIdx={di}
                dropIndicatorTotal={fullPlatsLen}
                visiblePlatformIds={gs?.visibleIds ?? null}
                forceExpanded={!!gs}
                groupTestRunning={groupTest?.running === true}
                cards={cardsSnap}
                actions={makeGroupCardActions(group.id)}
                cardService={cardService}
                t={t}
                onToggleExpanded={toggleGroupExpanded}
                onSetCollapsed={setCollapsedGroups}
                onEdit={openEdit}
                onOpenDetail={onOpenDetail}
                onDelete={setDeleteGroupId}
                onToggleDefault={handleToggleDefault}
                onTestGroup={handleTestGroup}
                onCreatePlatform={onCreatePlatform}
                onNavigate={onNavigate}
                onPlatPointerDown={onPlatPointerDown}
                onSetLevelPriority={handleSetLevelPriority}
                onSetPosition={handleSetPosition}
                onSetRoutingMode={handleSetRoutingMode}
                onSaveModels={handleSaveModels}
                membership={membership}
                totalTodayRequests={totalTodayRequests}
                onPurgeDisabled={handlePurgeDisabled}
                onBatchDelete={onBatchDelete}
                onBatchOverrideModels={onBatchOverrideModels}
                onBatchSetStatus={onBatchSetStatus}
                onBatchMoveGroup={onBatchMoveGroup}
                batchDoneSignal={batchDoneSignal}
                handle={handle}
              />
            );
            }}
          />
          )}
          {/* 触底加载哨兵：进入视口触发 loadMore 拉下一页（hasMore 时常驻）。 */}
          {hasMore && details.length > 0 && (
            <div ref={sentinelRef} style={{ height: 1 }} aria-hidden="true" />
          )}
          {loadingMore && (
            <div className="text-tertiary" style={{ padding: 12, textAlign: "center", fontSize: 14 }}>
              {t("status.loading")}
            </div>
          )}
        </div>
      )}

      {/* 自定义测试弹窗（与 Platforms 主列表同款；handleCustomTest → testingPlatform）
          ModelTestPanel 自带 overlay 且经 createPortal 挂 body, 此处不再包外层遮罩。 */}
      {cards.testingPlatform !== null && (
        <ModelTestPanel
          platform={cards.testingPlatform}
          onClose={() => cards.setTestingPlatform(null)}
          onResult={(success) => {
            const tp = cards.testingPlatform;
            if (tp) cards.setTestResults(prev => ({ ...prev, [tp.id]: success ? "ok" : "fail" }));
          }}
        />
      )}

      {/* 分享弹窗（导出可分享配置 → 含明文 api_key 警示 + 多格式复制） */}
      {cards.shareData !== null && (
        <ShareModal
          share={cards.shareData.share}
          title={cards.shareData.name}
          urlScheme="aidog://platform/import"
          onToast={(text, ok) => {
            onToast?.({ text, ok });
            setTimeout(() => onToast?.(null), 3000);
          }}
          onClose={() => cards.setShareData(null)}
        />
      )}

      {/* 删平台确认 + 4 个批量 modal：已上移为 Groups.tsx 的共享弹窗段 sharedModals
          （详情页分支与列表分支共用；2026-11-06 详情页平台功能对齐轮）。 */}

      {/* 删分组的二次确认。AlertDialog 而非 Dialog：点遮罩不许关。 */}
      <AlertDialog
        open={deleteGroupId !== null}
        onOpenChange={(next) => { if (!next) setDeleteGroupId(null); }}
      >
        <AlertDialogContent className="glass-elevated" style={{ maxWidth: 420, padding: "20px 22px" }}>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t("group.delete", "Delete group")}
              {deleteGroupName && `: ${deleteGroupName}`}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t("group.deleteConfirm", "Deleting this group also drops its routing configuration. This cannot be undone. Delete it?")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("action.cancel", "Cancel")}</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                const id = deleteGroupId;
                setDeleteGroupId(null);
                if (id !== null) handleDeleteGroup(id);
              }}
            >
              {t("action.delete", "Delete")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
