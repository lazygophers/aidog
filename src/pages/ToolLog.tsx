// 工具日志页（日志统计 → 工具日志）：网关代执行 / HTTP MCP 的每次工具调用。
// 列表按 工具 / 触发方 / 分组 筛选分页；行点击展开内联详情（各引擎条数 / 耗时 / 错误 + 结果正文，按需拉取）。
// 搜索词 / 结果正文受「记录用户请求原始信息」开关控制，关时为空串，详情显占位。保留天数独立于请求日志。
// 版式：J3 观测稿（页头 + 读数条 + 筛选条 + 流水表）。
import { Fragment, useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { toolLogApi, type ToolLog as ToolLogRow, type ToolLogFilter } from "../services/api";
import { formatClockTime, formatDurationMs, formatNumber } from "../utils/formatters";
import { InsightPage, PageHead, Seg, Readouts, SectionHead, Pager, FloatNotice, TableWrap, HeadBtn, MoreMenu, type Readout } from "../components/stats/insight";

const PAGE_SIZE = 50;
const TOOLS = ["web_search", "web_fetch"] as const;
const TOOL_LABEL: Record<string, [string, string]> = { web_search: ["toolLog.statSearch", "Web search"], web_fetch: ["toolLog.statFetch", "Web fetch"] };
const TRIGGERS = ["gateway", "mcp"] as const;

interface EngineDetail { engine: string; count: number; latency_ms: number; error: string | null }

function parseEngines(s: string): EngineDetail[] {
  try {
    const v = JSON.parse(s);
    return Array.isArray(v) ? v : [];
  } catch {
    return [];
  }
}

function engineName(engine: string, tool: string, t: (k: string, d: string) => string): string {
  if (engine === "builtin") return tool === "web_fetch" ? t("toolLog.engineBuiltinFetch", "Built-in fetch") : t("toolLog.engineBuiltinSearch", "Built-in engine");
  return engine === "tavily" ? "Tavily" : engine;
}

function Detail({ row }: { row: ToolLogRow }) {
  const { t } = useTranslation();
  const engines = parseEngines(row.engines);
  return (
    <div data-testid={`tool-log-detail-${row.id}`} className="flex flex-col gap-2">
      {row.platform && (
        <div className="text-sm text-secondary">{t("toolLog.platform", "Bypassed platform")}: {row.platform}</div>
      )}
      {row.error && (
        <div className="text-sm text-destructive">{row.error}</div>
      )}
      {engines.length > 0 && (
        <table className="text-sm">
          <thead>
            <tr>
              <th className="px-2 py-0.5 text-left font-normal">{t("toolLog.engine", "Engine")}</th>
              <th className="px-2 py-0.5 text-right font-normal">{t("toolLog.count", "Results")}</th>
              <th className="px-2 py-0.5 text-right font-normal">{t("toolLog.latency", "Latency")}</th>
              <th className="px-2 py-0.5 text-left font-normal">{t("toolLog.error", "Error")}</th>
            </tr>
          </thead>
          <tbody>
            {engines.map((e) => (
              <tr key={e.engine} data-testid={`tool-log-engine-${e.engine}`}>
                <td className="px-2 py-0.5">{e.engine}</td>
                <td className="px-2 py-0.5 text-right">{e.count}</td>
                <td className="px-2 py-0.5 text-right">{formatDurationMs(e.latency_ms)}</td>
                <td className={`px-2 py-0.5 ${e.error ? "text-destructive" : ""}`}>{e.error ?? ""}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <pre
        data-testid={`tool-log-result-${row.id}`}
        className="m-0 max-h-60 overflow-auto whitespace-pre-wrap break-all rounded-md border border-border bg-card p-1.5 font-mono text-sm"
      >
        {row.result || t("toolLog.resultEmpty", "(Content not recorded: enable \"Record raw user request info\")")}
      </pre>
    </div>
  );
}

export function ToolLog() {
  const { t } = useTranslation();
  const [tool, setTool] = useState("");
  const [trigger, setTrigger] = useState("");
  const [group, setGroup] = useState("");
  const [offset, setOffset] = useState(0);
  const [page, setPage] = useState<{ total: number; rows: ToolLogRow[] } | null>(null);
  const [openId, setOpenId] = useState<number | null>(null);
  const [details, setDetails] = useState<Record<number, ToolLogRow | null>>({});
  const [days, setDays] = useState("");
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState("");
  // 读数条：各工具 / 触发方累计条数（list 接口的 total，limit 1）；今日调用 / 失败数取 tool_log_stats
  const [counts, setCounts] = useState<{ search: number; fetch: number; gateway: number; mcp: number } | null>(null);
  // 今日调用 / 失败：tool_log_stats（本地时区当日 0 点起）
  const [today, setToday] = useState<{ calls: number; failed: number } | null>(null);
  const [timeFilter, setTimeFilter] = useState<"" | "today">("");

  useEffect(() => {
    let cancelled = false;
    toolLogApi.retentionGet().then((d) => { if (!cancelled) setDays(String(d)); }).catch(() => {});
    toolLogApi.stats().then((s) => { if (!cancelled) setToday({ calls: s.today_calls, failed: s.today_failed }); }).catch(() => {});
    const f = (o: Partial<ToolLogFilter>): ToolLogFilter => ({ tool: null, trigger: null, group_name: null, ...o });
    Promise.all([
      toolLogApi.list(f({ tool: "web_search" }), 1, 0),
      toolLogApi.list(f({ tool: "web_fetch" }), 1, 0),
      toolLogApi.list(f({ trigger: "gateway" }), 1, 0),
      toolLogApi.list(f({ trigger: "mcp" }), 1, 0),
    ]).then(([s, fe, g, m]) => { if (!cancelled) setCounts({ search: s.total, fetch: fe.total, gateway: g.total, mcp: m.total }); }).catch(() => {});
    return () => { cancelled = true; };
  }, []);

  useEffect(() => {
    let cancelled = false;
    const filter: ToolLogFilter = {} as ToolLogFilter;
    if (tool) filter.tool = tool;
    if (trigger) filter.trigger = trigger;
    if (group.trim()) filter.group_name = group.trim();
    if (timeFilter === "today") { const d = new Date(); d.setHours(0, 0, 0, 0); filter.time_start = d.getTime(); }
    toolLogApi.list(filter, PAGE_SIZE, offset)
      .then((p) => { if (!cancelled) setPage(p); })
      .catch((e) => { if (!cancelled) { setPage({ total: 0, rows: [] }); setError(String(e)); } });
    return () => { cancelled = true; };
  }, [tool, trigger, group, timeFilter, offset]);

  const onFilter = (set: (v: string) => void) => (v: string) => { set(v); setOffset(0); setOpenId(null); };

  const toggle = useCallback((id: number) => {
    setOpenId((cur) => (cur === id ? null : id));
    if (!(id in details)) {
      toolLogApi.get(id)
        .then((d) => setDetails((prev) => ({ ...prev, [id]: d ?? null })))
        .catch((e) => { setDetails((prev) => ({ ...prev, [id]: null })); setError(String(e)); });
    }
  }, [details]);

  const saveRetention = async () => {
    const n = Number.parseInt(days, 10);
    if (!Number.isFinite(n) || n < 0) return;
    try {
      await toolLogApi.retentionSet(n);
      setSaved(true);
    } catch (e) { setError(String(e)); }
  };

  const total = page?.total ?? 0;
  const readouts: Readout[] = [
    { key: "today", label: t("toolLog.statToday", "Calls today"), value: today ? formatNumber(today.calls) : "—", display: true, testId: "tool-log-ro-today" },
    { key: "search", label: t("toolLog.statSearch", "Web search"), value: counts ? formatNumber(counts.search) : "—", display: true },
    { key: "fetch", label: t("toolLog.statFetch", "Web fetch"), value: counts ? formatNumber(counts.fetch) : "—", display: true },
    { key: "gateway", label: t("toolLog.trigger.gateway", "gateway"), value: counts ? formatNumber(counts.gateway) : "—", display: true },
    { key: "mcp", label: t("toolLog.trigger.mcp", "mcp"), value: counts ? formatNumber(counts.mcp) : "—", display: true },
    { key: "failed", label: t("toolLog.fail", "Failed"), value: today ? formatNumber(today.failed) : "—", display: true, tone: today && today.failed > 0 ? "er" : undefined, testId: "tool-log-ro-failed" },
  ];

  return (
    <InsightPage testId="tool-log-page" flat>
      <PageHead
        title={t("page.toolLog", "Tool Log")}
        sub={t("toolLog.desc", "Tool call history for gateway-executed and HTTP MCP calls")}
        titleTestId="tool-log-header"
        subTestId="tool-log-desc"
      >
        <span style={{ fontSize: 14, color: "var(--text-secondary)" }}>{t("toolLog.retentionDays", "Retention days (0 = forever)")}</span>
        <input data-testid="tool-log-retention-input" type="number" min={0} value={days} className="ins-in" style={{ width: 80 }}
          onChange={(e) => { setDays(e.target.value); setSaved(false); }} />
        <HeadBtn data-testid="tool-log-retention-save" onClick={saveRetention}>
          {saved ? t("toolLog.saved", "Saved") : t("toolLog.save", "Save")}
        </HeadBtn>
        <MoreMenu label={t("logs.more", "More")} testId="tool-log-more" items={[
          { key: "image", label: tool === "generate_image" ? t("toolLog.allTools", "All tools") : t("toolLog.onlyImage", "Only image generation"), onSelect: () => onFilter(setTool)(tool === "generate_image" ? "" : "generate_image"), testId: "tool-log-tool-generate_image" },
        ]} />
      </PageHead>

      <Readouts items={readouts} testId="tool-log-readouts" />

      <div className="ins-fb" data-testid="tool-log-filters">
        <Seg
          label={t("toolLog.tool", "Tool")}
          value={tool}
          onChange={onFilter(setTool)}
          options={[
            { id: "", label: t("toolLog.allTools", "All tools"), testId: "tool-log-filter-tool" },
            ...TOOLS.map((x) => ({ id: x as string, label: t(TOOL_LABEL[x]![0], TOOL_LABEL[x]![1]), testId: `tool-log-tool-${x}` })),
          ]}
        />
        <select data-testid="tool-log-filter-trigger" value={trigger} className="ins-in"
          onChange={(e) => onFilter(setTrigger)(e.target.value)}>
          <option value="">{t("toolLog.allTriggers", "All triggers")}</option>
          {TRIGGERS.map((x) => <option key={x} value={x}>{t(`toolLog.trigger.${x}`, x)}</option>)}
        </select>
        <select data-testid="tool-log-filter-time" className="ins-in" value={timeFilter}
          onChange={(e) => { setTimeFilter(e.target.value as "" | "today"); setOffset(0); setOpenId(null); }}>
          <option value="">{t("requestLog.timeAll", "Any time")}</option>
          <option value="today">{t("stats.today", "Today")}</option>
        </select>
        <input data-testid="tool-log-filter-group" value={group} className="ins-in" style={{ width: 160 }}
          placeholder={t("toolLog.groupPlaceholder", "Group name")}
          onChange={(e) => onFilter(setGroup)(e.target.value)} />
      </div>

      <div className="ins-s2" style={{ marginTop: 14 }}>
        <SectionHead
          title={t("toolLog.listTitle", "Call history")}
          hint={total > 0 ? `${total} · ${t("toolLog.clickHint", "click a row for the result text")}` : undefined}
        />
        {page === null ? (
          <div className="ins-empty">{t("status.loading", "Loading...")}</div>
        ) : page.rows.length === 0 ? (
          <div data-testid="tool-log-empty" className="ins-empty">
            {t("toolLog.empty", "(No tool calls recorded yet)")}
          </div>
        ) : (
          <>
            <TableWrap><table className="ins-lt">
              <thead>
                <tr>
                  <th>{t("toolLog.time", "Time")}</th>
                  <th>{t("toolLog.tool", "Tool")}</th>
                  <th>{t("toolLog.triggerCol", "Trigger")}</th>
                  <th className="hide2">{t("toolLog.group", "Group")}</th>
                  <th>{t("toolLog.query", "Query / URL")}</th>
                  <th className="r">{t("toolLog.count", "Results")}</th>
                  <th className="r">{t("toolLog.duration", "Duration")}</th>
                  <th>{t("toolLog.status", "Status")}</th>
                  <th className="hide2">{t("toolLog.engine", "Engine")}</th>
                  <th className="hide2">{t("toolLog.platform", "Bypassed platform")}</th>
                </tr>
              </thead>
              <tbody>
                {page.rows.map((r) => {
                  const engines = parseEngines(r.engines);
                  return (
                    <Fragment key={r.id}>
                      <tr data-testid={`tool-log-row-${r.id}`} className="row" onClick={() => toggle(r.id)} aria-expanded={openId === r.id}>
                        <td className="mono" style={{ color: "var(--ins-tx2)" }}>{formatClockTime(r.created_at)}</td>
                        <td><span className="ins-tag mo">{r.tool}</span></td>
                        <td>{t(`toolLog.trigger.${r.trigger}`, r.trigger)}</td>
                        <td className="hide2">{r.group_name || "-"}</td>
                        <td className="ell mono" style={{ maxWidth: 300 }} title={r.query || undefined}>{r.query || "-"}</td>
                        <td className="r num">{r.result_count}</td>
                        <td className="r num">{formatDurationMs(r.duration_ms)}</td>
                        <td><span className={`ins-tag ${r.success ? "ok" : "er"}`}>{r.success ? t("toolLog.ok", "OK") : t("toolLog.fail", "Failed")}</span></td>
                        <td className="hide2" data-testid="tool-log-engines">{engines.length > 0 ? engines.map((e) => engineName(e.engine, r.tool, t)).join(" → ") : "—"}</td>
                        <td className="hide2" style={{ color: "var(--muted-foreground)" }}>{r.platform || "—"}</td>
                      </tr>
                      {openId === r.id && (
                        <tr>
                          <td colSpan={10}>
                            {details[r.id] === undefined ? (
                              <div className="text-sm text-tertiary">{t("status.loading", "Loading...")}</div>
                            ) : (
                              <Detail row={details[r.id] ?? r} />
                            )}
                          </td>
                        </tr>
                      )}
                    </Fragment>
                  );
                })}
              </tbody>
            </table></TableWrap>
            <Pager
              testIds={{ prev: "tool-log-prev", next: "tool-log-next" }}
              prevDisabled={offset === 0}
              nextDisabled={offset + PAGE_SIZE >= total}
              onPrev={() => setOffset(Math.max(0, offset - PAGE_SIZE))}
              onNext={() => setOffset(offset + PAGE_SIZE)}
              prevLabel={t("stats.prevPage", "Previous Page")}
              nextLabel={t("stats.nextPage", "Next Page")}
              middle={<span className="num">{t("toolLog.pageOf", "Page {{p}} / {{n}}", { p: Math.floor(offset / PAGE_SIZE) + 1, n: Math.max(1, Math.ceil(total / PAGE_SIZE)) })}</span>}
            />
          </>
        )}
      </div>
      {error && <FloatNotice message={error} onClose={() => setError("")} testId="tool-log-notice" />}
    </InsightPage>
  );
}

export default ToolLog;
