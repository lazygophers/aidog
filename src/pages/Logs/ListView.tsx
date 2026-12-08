import { useEffect, useState } from "react";
import { FilterDropdown } from "../../components/shared";
import { getProtocolSearchTermsMap } from "../../domains/platforms/defaults";
import { LogRow, Pagination, FilterSelect } from "./primitives";
import { NO_GROUP_SENTINEL, type TimePreset } from "./types";
import type { LogsFiltersData } from "./useLogsFilters";
import type { LogsListData } from "./useLogsList";
import { Input } from "@/components/ui/input";
import { InsightPage, PageHead, Seg, SectionHead, FloatNotice, TableWrap } from "../../components/stats/insight";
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
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";

/**
 * 日志列表视图（J3 观测稿）：页头 + 筛选条 + 列表 + 分页；详情由 Logs.tsx 以居中弹窗叠加（本组件恒常渲染）。
 * 设计稿没有的筛选（实际模型 / 日志类型 / 中间件观察 / 提示词 ID）与「清空全部」收进页头「…」菜单的「更多筛选」弹窗。
 */
export function ListView({ filters, list, openDetail, notice, onCloseNotice }: {
  filters: LogsFiltersData;
  list: LogsListData;
  openDetail: (id: string) => void;
  copyRow?: (id: string) => void;
  notice?: string;
  onCloseNotice?: () => void;
}) {
  // 协议搜索词（registry name 全 locale + keywords）：平台筛选下拉跨语言搜索用
  const [protocolTerms, setProtocolTerms] = useState<Partial<Record<string, string[]>>>({});
  useEffect(() => {
    let cancelled = false;
    getProtocolSearchTermsMap().then(m => { if (!cancelled) setProtocolTerms(m); }).catch(console.error);
    return () => { cancelled = true; };
  }, []);
  const [moreOpen, setMoreOpen] = useState(false);
  const {
    t, platforms, groups, filterPlatform, filterGroup, filterStatus, filterTime,
    filterModel, filterActualModel, filterPath, filterObserved, filterType, filterSession, filterPromptId, filterSessionId,
    setFilterPlatform, setFilterGroup, setFilterStatus, setFilterTime,
    setFilterModel, setFilterActualModel, setFilterPath, setFilterObserved, setFilterType, setFilterSession, setFilterPromptId, setFilterSessionId,
    modelOptions, actualModelOptions, hasFilter, clearFilter, platformMap, groupName,
  } = filters;
  const {
    logs, hasMore, offset, pageSize, loading, load, setOffset, setPageSize,
    handleClear, handleCleanupExpired, showClearConfirm, setShowClearConfirm, cleanupMessage,
  } = list;

  const currentPage = Math.floor(offset / pageSize) + 1;
  const extraChips: { key: string; label: string; clear: () => void }[] = [
    ...(filterTime === "6h" || filterTime === "30d" ? [{ key: "time", label: `${t("logs.filterTime", "Time")}: ${filterTime}`, clear: () => setFilterTime("all") }] : []),
    ...(filterActualModel ? [{ key: "actual", label: `${t("logs.actualModel", "Actual Model")}: ${filterActualModel}`, clear: () => setFilterActualModel("") }] : []),
    ...(filterType ? [{ key: "type", label: `${t("logs.filterType", "Type")}: ${filterType === "tunnel" ? t("logs.typeTunnel", "Tunnel connections") : t("logs.typeRequest", "AI requests")}`, clear: () => setFilterType("") }] : []),
    ...(filterObserved ? [{ key: "observed", label: t("logs.observedOnly", "Observe-mode hits"), clear: () => setFilterObserved("") }] : []),
    ...(filterPromptId ? [{ key: "prompt", label: `${t("logs.filterPromptId", "Filter by prompt ID")}: ${filterPromptId}`, clear: () => setFilterPromptId("") }] : []),
    ...(filterSession ? [{ key: "session", label: `${t("logs.sessionFilter", "Session")}: ${filterSession}`, clear: () => setFilterSession("") }] : []),
  ];

  return (
    <InsightPage testId="logs-page" flat>
      <PageHead
        title={t("page.logs", "Proxy Log")}
        sub={t("logs.desc", "Every AI request through the gateway: who sent it, which route it took, what it cost. Click a row for attempts, the routing snapshot and the raw request / response.")}
      >
        <span className="ins-chip static" data-testid="logs-live"><span className="ins-pulse" />{t("logs.live", "Live")}</span>
        {cleanupMessage && <span style={{ fontSize: 14, color: "var(--text-secondary)" }}>{cleanupMessage}</span>}
        <button type="button" className="ins-btn g" disabled={loading} onClick={() => load()} data-testid="logs-refresh">{t("logs.refresh", "Refresh")}</button>
        {logs.length > 0 && (
          <button type="button" className="ins-btn g" onClick={() => handleCleanupExpired()}>{t("logs.cleanupExpired", "Cleanup Expired")}</button>
        )}
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <button type="button" className="ins-btn g ic" aria-label={t("logs.more", "More")} data-testid="logs-more">…</button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" style={{ minWidth: 190 }}>
            {/* 延后切换：同步在 onSelect 里换树 / 开浮层会与菜单关闭序列冲突（先例 GroupListItem） */}
            <DropdownMenuItem onSelect={() => { setTimeout(() => setMoreOpen(true), 0); }} data-testid="logs-more-filters">{t("logs.moreFilters", "More filters…")}</DropdownMenuItem>
            {hasFilter && <DropdownMenuItem onSelect={() => clearFilter()} data-testid="logs-clear-filter">{t("logs.clearFilter", "Clear")}</DropdownMenuItem>}
            {logs.length > 0 && (
              <>
                <DropdownMenuSeparator />
                <DropdownMenuItem onSelect={() => { setTimeout(() => setShowClearConfirm(true), 0); }} data-testid="logs-clear-all" style={{ color: "var(--err)" }}>{t("logs.clear", "Clear All")}</DropdownMenuItem>
              </>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      </PageHead>

      {/* ── Filter bar ── */}
      <div className="ins-fb" data-testid="logs-filters">
        <Seg
          label={t("logs.filterTime", "Time")}
          value={filterTime}
          onChange={(v) => setFilterTime(v as TimePreset)}
          options={[
            { id: "all", label: t("logs.timeAll", "All"), testId: "logs-time-all" },
            { id: "1h", label: "1h", testId: "logs-time-1h" },
            { id: "24h", label: "24h", testId: "logs-time-24h" },
            { id: "7d", label: "7d", testId: "logs-time-7d" },
          ]}
        />
        <FilterSelect
          value={filterStatus}
          onChange={setFilterStatus}
          options={[
            { value: "success", label: t("logs.statusSuccess", "Success") },
            { value: "error", label: t("logs.statusError", "Failed") },
          ]}
          placeholder={t("logs.filterStatus", "Status")}
        />
        <FilterDropdown
          width={120}
          value={filterGroup}
          onChange={setFilterGroup}
          options={[
            ...groups.map(g => ({ value: g.group.group_key, label: g.group.name })),
            // 隧道请求无 apikey → group_key=''（sentinel 映射见 activeFilter）
            { value: NO_GROUP_SENTINEL, label: t("logs.noGroup", "No group") },
          ]}
          allLabel={t("logs.filterGroup", "Group")}
          searchPlaceholder={t("stats.searchGroup", "Search group")}
          emptyLabel={t("stats.noMatch", "No match")}
        />
        <FilterDropdown
          width={120}
          value={filterPlatform}
          onChange={setFilterPlatform}
          options={[
            ...platforms.map(p => ({ value: String(p.id), label: p.name, searchTerms: protocolTerms[p.platform_type] })),
            // 隧道请求 host 未命中任何平台 → platform_id=0
            { value: "0", label: t("logs.noPlatform", "No platform") },
          ]}
          allLabel={t("logs.filterPlatform", "Platform")}
          searchPlaceholder={t("stats.searchPlatform", "Search platform")}
          emptyLabel={t("stats.noMatch", "No match")}
        />
        {/* 请求模型：下拉（后端 DISTINCT 选项） */}
        <FilterDropdown
          width={150}
          testId="log-filter-model"
          value={filterModel}
          onChange={setFilterModel}
          options={modelOptions.map(m => ({ value: m, label: m }))}
          allLabel={t("logs.model", "Requested Model")}
          searchPlaceholder={t("stats.searchModel", "Search model")}
          emptyLabel={t("stats.noMatch", "No match")}
        />
        {/* Path search — LIKE match on request_url */}
        <Input
          type="text"
          data-testid="log-filter-path"
          value={filterPath}
          onChange={e => setFilterPath(e.target.value)}
          placeholder={t("logs.filterPath", "Search path (e.g. /v1/messages)")}
          style={{ fontSize: 14, height: 34, width: 170 }}
        />
        <Input
          type="text"
          data-testid="log-filter-session-id"
          value={filterSessionId}
          onChange={e => setFilterSessionId(e.target.value)}
          placeholder={t("logs.filterSessionId", "Filter by session ID")}
          style={{ fontSize: 14, height: 34, width: 140 }}
        />
        {extraChips.map(c => (
          <button key={c.key} type="button" className="ins-chip" aria-pressed="true" data-testid={`logs-chip-${c.key}`} onClick={c.clear} title={t("logs.clearFilter", "Clear")}>
            {c.label} ×
          </button>
        ))}
        {hasFilter && (
          <button type="button" className="ins-chip" data-testid="logs-clear-chip" onClick={clearFilter}>{t("logs.clearFilter", "Clear")}</button>
        )}
      </div>

      {/* Log Table */}
      <div className="ins-s2" style={{ marginTop: 14 }}>
        <SectionHead
          title={t("logs.listTitle", "Log list")}
          hint={logs.length > 0 ? `${t("logs.pageCount", "{{n}} on this page", { n: logs.length })} · ${t("logs.streamNote", "Streaming logs show their final state after the response ends")}` : undefined}
          right={<>
            <span className="ins-tag ok" data-testid="logs-count-ok">{t("logs.statusSuccess", "Success")} —</span>
            <span className="ins-tag er" data-testid="logs-count-err">{t("logs.statusError", "Failed")} —</span>
          </>}
        />
        {loading ? (
          <div className="ins-empty">{t("status.loading")}</div>
        ) : logs.length === 0 ? (
          <div className="ins-empty">{t("logs.empty")}</div>
        ) : (
          <>
            <TableWrap><table className="ins-lt">
              <thead>
                <tr>
                  <th>{t("logs.time")}</th>
                  <th>{t("logs.status")}</th>
                  <th>{t("logs.request", "Request")}</th>
                  <th>{t("logs.model", "Requested Model")}</th>
                  <th className="hide2">{t("logs.platform", "Platform")} / {t("logs.group")}</th>
                  <th className="r hide2">{t("logs.inputTokens")} / {t("logs.outputTokens")}</th>
                  <th className="r hide2">{t("logs.cost", "Cost")}</th>
                  <th className="r">{t("logs.duration")}</th>
                </tr>
              </thead>
              <tbody>
                {logs.map((log, idx) => (
                  <LogRow
                    key={log.id}
                    log={log}
                    idx={idx}
                    platformName={platformMap.get(log.platform_id) || "-"}
                    groupName={groupName(log.group_key)}
                    onOpen={openDetail}
                    t={t}
                  />
                ))}
              </tbody>
            </table></TableWrap>
            <Pagination
              currentPage={currentPage}
              hasMore={hasMore}
              resultCount={logs.length}
              pageSize={pageSize}
              onPageChange={page => setOffset((page - 1) * pageSize)}
              onPageSizeChange={setPageSize}
              t={t}
            />
          </>
        )}
      </div>

      {/* 更多筛选：设计稿之外的四项筛选 */}
      <Dialog open={moreOpen} onOpenChange={setMoreOpen}>
        <DialogContent style={{ maxWidth: 460 }} data-testid="logs-more-dialog">
          <DialogTitle>{t("logs.moreFilters", "More filters…")}</DialogTitle>
          <DialogDescription>{t("logs.moreFiltersDesc", "Filters that do not fit the main bar")}</DialogDescription>
          <div style={{ display: "flex", flexDirection: "column", gap: 12 }}>
            <FilterSelect
              value={filterTime === "all" ? "" : filterTime}
              onChange={(v) => setFilterTime((v || "all") as TimePreset)}
              options={["1h", "6h", "24h", "7d", "30d"].map((x) => ({ value: x, label: x }))}
              placeholder={t("logs.filterTime", "Time")}
            />
            <FilterDropdown
              width={400}
              testId="log-filter-actual-model"
              value={filterActualModel}
              onChange={setFilterActualModel}
              options={actualModelOptions.map(m => ({ value: m, label: m }))}
              allLabel={t("logs.actualModel", "Actual Model")}
              searchPlaceholder={t("stats.searchModel", "Search model")}
              emptyLabel={t("stats.noMatch", "No match")}
            />
            <FilterSelect
              value={filterType}
              onChange={setFilterType}
              options={[
                { value: "request", label: t("logs.typeRequest", "AI requests") },
                { value: "tunnel", label: t("logs.typeTunnel", "Tunnel connections") },
              ]}
              placeholder={t("logs.filterType", "Type")}
            />
            <FilterSelect
              value={filterObserved}
              onChange={setFilterObserved}
              options={[{ value: "observed", label: t("logs.observedOnly", "Observe-mode hits") }]}
              placeholder={t("logs.filterMiddleware", "Middleware")}
            />
            <Input
              type="text"
              data-testid="log-filter-prompt-id"
              value={filterPromptId}
              onChange={e => setFilterPromptId(e.target.value)}
              placeholder={t("logs.filterPromptId", "Filter by prompt ID")}
              style={{ fontSize: 14, height: 34 }}
            />
          </div>
        </DialogContent>
      </Dialog>

      {/* 清空确认弹窗 — AlertDialog（Radix Portal，替代手工 createPortal）。 */}
      <AlertDialog open={showClearConfirm} onOpenChange={setShowClearConfirm}>
        <AlertDialogContent style={{ maxWidth: 380, padding: 20 }}>
          <AlertDialogHeader>
            <AlertDialogTitle style={{ fontSize: 14, fontWeight: 600 }}>
              {t("logs.clearConfirmTitle", "Clear All Logs")}
            </AlertDialogTitle>
            <AlertDialogDescription style={{ fontSize: 14, color: "var(--text-secondary)", lineHeight: 1.6 }}>
              {t("logs.clearConfirm", "Clear all logs? This cannot be undone.")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel style={{ padding: "6px 14px", fontSize: 14 }}>
              {t("logs.cancel", "Cancel")}
            </AlertDialogCancel>
            <AlertDialogAction
              onClick={() => { handleClear(); }}
              style={{ padding: "6px 14px", fontSize: 14, background: "var(--err)" }}
            >
              {t("logs.clear", "Clear All")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      {notice && <FloatNotice message={notice} onClose={onCloseNotice ?? (() => {})} testId="logs-notice" />}
    </InsightPage>
  );
}
