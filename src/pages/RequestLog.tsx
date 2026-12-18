import { useState, useEffect, useCallback, useMemo } from "react";
import { useTranslation } from "react-i18next";
import { writeText } from "../services/platform";
import {
  requestLogApi,
  platformApi,
  onProxyLogUpdated,
  type RequestLogSummary,
  type ProxyLogDetail,
  type RequestLogFilter,
  type Platform,
} from "../services/api";
import { RequestLogRow, Pagination, FilterSelect } from "./Logs/primitives";
import { DetailPanel } from "./Logs/DetailPanel";
import { timePresetToRange, type TimePreset } from "./Logs/types";
import { pickUserResponseBody } from "./Logs/userResponseBody";
import { formatDateTime, formatNumber } from "../utils/formatters";
import { InsightPage, PageHead, Seg, Readouts, SectionHead, FloatNotice, TableWrap, HeadBtn, MoreMenu, type Readout } from "../components/stats/insight";

// ponytail: RequestLog 自管 list + filter + detail state；复用 Logs/primitives (Pagination/ThCell/FilterSelect)
// + Logs/DetailPanel(slim)（详情经 requestLogApi.get 取回 — request_log_list 仅摘要行）。
// 数据来自独立表 request_log（与代理日志 proxy_log 不同表），无模型 / token。
// 详情为独立全页：detail 非空时替换列表（筛选 / 分页 state 在本组件，返回后保持）。
// 筛选维度: 类型(test/quota) / 平台 / 状态 / 时间 — 独立于 Logs 主页。

const DEFAULT_PAGE_SIZE = 20;

/** 类型筛选值 → 后端 kind；all = 不筛（test / quota / fetch-models 全部） */
type TypeFilter = "all" | "test" | "quota" | "fetch-models" | "probe";

function buildMarkdown(d: ProxyLogDetail): string {
  const fj = (s: string) => { try { return JSON.stringify(JSON.parse(s), null, 2); } catch { return s; } };
  const userRespBody = pickUserResponseBody(d.user_response_body, d.response_body);
  return [
    `# Request Log ${d.id}`,
    ``,
    `## Meta`,
    `- Group: ${d.group_key}`,
    `- Source Protocol: ${d.source_protocol || "-"}`,
    `- Target Protocol: ${d.target_protocol || "-"}`,
    `- Status: ${d.status_code}`,
    ...(d.blocked_by ? [`- Blocked: ${d.blocked_by} · ${d.blocked_reason}`] : []),
    `- Duration: ${d.duration_ms} ms`,
    `- Time: ${formatDateTime(d.created_at)}`,
    ``,
    `## User Request`,
    `- URL: ${d.request_url || "-"}`,
    `### Request Headers`, fj(d.request_headers), ``,
    `### Request Body`, fj(d.request_body), ``,
    `### Response Body`,
    // 票 06：哨兵已废，空串 = 流式中/未捕获；done 置位后必有聚合内容（或按开关清空）
    userRespBody ? fj(userRespBody) : "(streaming, not captured)",
    ``,
    `## Upstream Request`,
    `- URL: ${d.upstream_request_url || "-"}`,
    `### Request Headers`, fj(d.upstream_request_headers), ``,
    `### Request Body`, d.upstream_request_body ? fj(d.upstream_request_body) : "(not captured)", ``,
    `### Response Body`,
    d.response_body ? fj(d.response_body) : "(streaming, not captured)",
  ].join("\n");
}

export function RequestLog() {
  const { t } = useTranslation();
  const [logs, setLogs] = useState<RequestLogSummary[]>([]);
  const [total, setTotal] = useState(0);
  const [offset, setOffset] = useState(0);
  const [pageSize, setPageSize] = useState(DEFAULT_PAGE_SIZE);
  const [loading, setLoading] = useState(true);

  // ── Filter state ──
  const [platforms, setPlatforms] = useState<Platform[]>([]);
  const [filterType, setFilterType] = useState<TypeFilter>("all");
  const [filterPlatform, setFilterPlatform] = useState<string>("");
  const [filterStatus, setFilterStatus] = useState<string>("");
  const [filterTime, setFilterTime] = useState<TimePreset>("all");

  // ── Detail state ──
  const [detail, setDetail] = useState<ProxyLogDetail | null>(null);
  const [copied, setCopied] = useState(false);
  const [copiedId, setCopiedId] = useState(false);
  const [error, setError] = useState("");
  // 近 24 小时各类型记录数（读数条，来自 request_log_count_by_kind）
  const [stats, setStats] = useState<{ total: number; test: number; quota: number; fetch: number; probe: number; failed: number } | null>(null);

  useEffect(() => {
    platformApi.list().then(setPlatforms).catch(() => {});
  }, []);

  const activeFilter: RequestLogFilter = useMemo(() => {
    const f: RequestLogFilter = {};
    if (filterType !== "all") f.kind = filterType;
    if (filterPlatform) f.platform_id = Number(filterPlatform);
    if (filterStatus === "success") f.status = 200;
    else if (filterStatus === "error") f.status = -1;
    const tr = timePresetToRange(filterTime);
    if (tr.start) f.time_start = tr.start;
    if (tr.end) f.time_end = tr.end;
    return f;
  }, [filterType, filterPlatform, filterStatus, filterTime]);

  const hasFilter = !!(filterType !== "all" || filterPlatform || filterStatus || filterTime !== "all");

  const load = useCallback(async (silent = false) => {
    if (!silent) setLoading(true);
    try {
      const [items, count] = await Promise.all([
        requestLogApi.list(activeFilter, pageSize, offset),
        requestLogApi.count(activeFilter),
      ]);
      setLogs(items || []);
      setTotal(count);
    } catch (e) { console.error(e); setError(String(e)); }
    if (!silent) setLoading(false);
  }, [activeFilter, pageSize, offset]);

  const loadStats = useCallback(async () => {
    const since = Date.now() - 24 * 3600_000;
    const w: RequestLogFilter = { time_start: since };
    try {
      const [kinds, failed] = await Promise.all([
        requestLogApi.countByKind(w),
        requestLogApi.count({ ...w, status: -1 }),
      ]);
      const n = (k: string) => kinds.find((x) => x.kind === k)?.count ?? 0;
      setStats({ total: kinds.reduce((s, x) => s + x.count, 0), test: n("test"), quota: n("quota"), fetch: n("fetch-models"), probe: n("probe"), failed });
    } catch (e) { console.error(e); }
  }, []);
  useEffect(() => { void loadStats(); }, [loadStats]);

  useEffect(() => { load(); }, [load]);
  useEffect(() => { setOffset(0); }, [hasFilter, activeFilter, pageSize]);

  const refreshList = useCallback(() => { load(true); void loadStats(); }, [load, loadStats]);
  useEffect(() => onProxyLogUpdated(() => { refreshList(); }, 500), [refreshList]);

  const openDetail = useCallback(async (id: string) => {
    try {
      const d = await requestLogApi.get(id);
      if (d) setDetail(d);
    } catch (e) { console.error(e); setError(String(e)); }
  }, []);

  const copyDetail = useCallback(async (d: ProxyLogDetail) => {
    try {
      await writeText(buildMarkdown(d));
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch (e) { console.error(e); setError(String(e)); }
  }, []);

  const refreshDetail = useCallback(() => {
    if (!detail) return;
    requestLogApi.get(detail.id).then(d => { if (d) setDetail(d); }).catch(() => {});
  }, [detail]);
  useEffect(() => onProxyLogUpdated(() => { refreshDetail(); }, 1000), [refreshDetail]);

  const clearFilter = () => {
    setFilterType("all");
    setFilterPlatform("");
    setFilterStatus("");
    setFilterTime("all");
  };

  const platformMap = useMemo(() => {
    const m = new Map<number, string>();
    platforms.forEach(p => m.set(p.id, p.name));
    return m;
  }, [platforms]);

  // ponytail: RequestLog 无 group 维度（test/quota 不经 group 路由）→ groupName 直返 group_key。
  const groupName = (k: string) => k || "-";

  const totalPages = Math.max(1, Math.ceil(total / pageSize));
  const currentPage = Math.floor(offset / pageSize) + 1;

  // DetailPanel 复用：传结构兼容 LogsData 子集（DetailPanel 仅读这几个字段）
  const detailData = useMemo(() => ({
    t, detail, copied, copiedId, setCopiedId,
    openDetail, copyDetail, platformMap, groupName,
    setDetail, slim: true,
  }), [t, detail, copied, copiedId, openDetail, copyDetail, platformMap]);

  const readouts: Readout[] = [
    { key: "total", label: t("requestLog.statTotal", "Last 24 h records"), value: stats ? formatNumber(stats.total) : "—", display: true, testId: "request-log-ro-total" },
    { key: "test", label: t("requestLog.typeTest", "Test"), value: stats ? formatNumber(stats.test) : "—", display: true },
    { key: "quota", label: t("requestLog.typeQuota", "Balance"), value: stats ? formatNumber(stats.quota) : "—", display: true },
    { key: "fetch", label: t("requestLog.typeFetch", "Fetch models"), value: stats ? formatNumber(stats.fetch) : "—", display: true },
    { key: "probe", label: t("requestLog.typeProbe", "Probe"), value: stats ? formatNumber(stats.probe) : "—", display: true, testId: "request-log-ro-probe" },
    { key: "failed", label: t("requestLog.statFailed", "Failed"), value: stats ? formatNumber(stats.failed) : "—", display: true, tone: stats && stats.failed > 0 ? "er" : undefined, testId: "request-log-ro-failed" },
  ];

  return (
    <InsightPage testId="request-log-page" flat>
      <PageHead
        title={t("nav.requestLog", "Request Log")}
        sub={t("requestLog.desc", "Probe requests AiDog sends itself: connectivity tests, balance queries, model-list fetches. Not counted in statistics, no tokens or cost, not shown in the proxy log.")}
      >
        <HeadBtn icon="refresh" onClick={() => { void load(); void loadStats(); }} disabled={loading} data-testid="request-log-refresh">{t("logs.refresh", "Refresh")}</HeadBtn>
        <MoreMenu label={t("logs.more", "More")} testId="request-log-more" items={[
          { key: "failed", label: filterStatus === "error" ? t("requestLog.showAll", "Show all results") : t("requestLog.onlyFailed", "Only failed"), onSelect: () => setFilterStatus(filterStatus === "error" ? "" : "error"), testId: "request-log-only-failed" },
          ...(hasFilter ? [{ key: "clear", label: t("logs.clearFilter", "Clear"), onSelect: clearFilter }] : []),
        ]} />
      </PageHead>

      <Readouts items={readouts} testId="request-log-readouts" />

      {/* ── Filter bar ── */}
      <div className="ins-fb" data-testid="request-log-filters">
        <Seg
          label={t("requestLog.filterType", "Type")}
          value={filterType}
          onChange={setFilterType}
          options={[
            { id: "all", label: t("notif.filter.all", "All"), testId: "request-log-type-all" },
            { id: "test", label: t("requestLog.typeTest", "Test"), testId: "request-log-type-test" },
            { id: "quota", label: t("requestLog.typeQuota", "Balance"), testId: "request-log-type-quota" },
            { id: "fetch-models", label: t("requestLog.typeFetch", "Fetch models"), testId: "request-log-type-fetch" },
            { id: "probe", label: t("requestLog.typeProbe", "Probe"), testId: "request-log-type-probe" },
          ]}
        />
        <span data-testid="request-log-filter-platform" style={{ display: "contents" }}>
          <FilterSelect
            value={filterPlatform}
            onChange={setFilterPlatform}
            options={platforms.map(p => ({ value: String(p.id), label: p.name }))}
            placeholder={t("stats.allPlatforms", "All Platforms")}
          />
        </span>
        <FilterSelect
          value={filterTime === "all" ? "" : filterTime}
          onChange={v => setFilterTime((v || "all") as TimePreset)}
          options={[
            { value: "1h", label: t("logs.timeLast1h", "Last 1 hour") },
            { value: "24h", label: t("requestLog.timeLast24h", "Last 24 hours") },
            { value: "7d", label: t("stats.7d", "Last 7d") },
            { value: "30d", label: t("stats.30d", "Last 30d") },
          ]}
          placeholder={t("requestLog.timeAll", "Any time")}
        />
        {hasFilter && (
          <button type="button" className="ins-chip" onClick={clearFilter} data-testid="request-log-clear">{t("logs.clearFilter", "Clear")}</button>
        )}
        <span className="gap" />
        {filterStatus === "error" && <button type="button" className="ins-chip" aria-pressed="true" onClick={() => setFilterStatus("")}>{t("logs.statusError", "Failed")} ×</button>}
        <span className="hint">{t("requestLog.retentionHint", "Retention follows the proxy log's three-level settings")}</span>
      </div>

      <div className="ins-s2" style={{ marginTop: 14 }}>
        <SectionHead
          title={t("requestLog.listTitle", "Records")}
          hint={total > 0 ? `${total} ${t("logs.total", "records")} · ${t("requestLog.clickHint", "click a row for request and response")}` : undefined}
        />
        {loading ? (
          <div className="ins-empty">{t("status.loading")}</div>
        ) : logs.length === 0 ? (
          <div className="ins-empty" data-testid="request-log-empty">
            {hasFilter ? t("requestLog.emptyFiltered", "Nothing matches these filters.") : t("requestLog.empty", "No request logs yet")}
            {hasFilter && (<>{" "}<button type="button" className="ins-chip" data-testid="request-log-empty-clear" onClick={clearFilter}>{t("filter.clearAll", "Clear filters")}</button></>)}
          </div>
        ) : (
          <>
            <TableWrap><table className="ins-lt">
              <thead>
                <tr>
                  <th>{t("logs.time")}</th>
                  <th>{t("requestLog.filterType", "Type")}</th>
                  <th>{t("logs.platform", "Platform")}</th>
                  <th className="hide2">{t("requestLog.target", "Target")}</th>
                  <th>{t("logs.status")}</th>
                  <th className="r">{t("logs.duration")}</th>
                  <th className="hide2">{t("requestLog.result", "Result")}</th>
                </tr>
              </thead>
              <tbody>
                {logs.map((log, idx) => (
                  <RequestLogRow
                    key={log.id}
                    log={log}
                    idx={idx}
                    platformName={platformMap.get(log.platform_id)}
                    onOpen={openDetail}
                    t={t}
                  />
                ))}
              </tbody>
            </table></TableWrap>
            {total > 0 && (
              <Pagination
                currentPage={currentPage}
                hasMore={currentPage < totalPages}
                resultCount={logs.length}
                pageSize={pageSize}
                onPageChange={page => setOffset((page - 1) * pageSize)}
                onPageSizeChange={setPageSize}
                t={t}
              />
            )}
          </>
        )}
      </div>
      <DetailPanel d={detailData as any} />
      {error && <FloatNotice message={error} onClose={() => setError("")} testId="request-log-notice" />}
    </InsightPage>
  );
}
