// ClientUsage.tsx — 日志统计 → 客户端统计（issue #65 票 02b）。
// 读取开关在 设置 › 客户端会话读取（扩展-会话页 票 01）；四家都未启用只见引导卡，部分启用顶部一行提示。

import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Switch } from "../components/ui/switch";
import { seriesColor } from "../components/charts";
import { InsightPage, PageHead, Seg, Readouts, SectionHead, ShareBar, FloatNotice, TableWrap, HeadBtn, Ico, MiniBars, compactParts, type Readout } from "../components/stats/insight";
import {
  clientUsageApi,
  type ClientUsageModelRow,
  type ClientUsageSessionRow,
  type ClientUsageStatus,
  type ClientUsageSummary,
  type ClientUsageTrendRow,
} from "../services/api/clientUsage";
import { formatNumber, formatMoney, formatRelativeTime } from "../utils/formatters";

// 客户端大类码（票 02 支持的读取器；显示名为品牌专名不译）。
const CLIENTS = [
  { code: "claude_code", name: "Claude Code" },
  { code: "codex", name: "Codex" },
  { code: "gemini_cli", name: "Gemini CLI" },
  { code: "opencode", name: "OpenCode" },
] as const;

type Preset = "today" | "7d" | "30d" | "custom";

function presetRange(preset: Preset, from: string, to: string): { fromMs: number; toMs: number } {
  const now = new Date();
  if (preset === "custom" && from && to) {
    const s = new Date(`${from}T00:00:00`);
    const e = new Date(`${to}T23:59:59.999`);
    if (!Number.isNaN(s.getTime()) && !Number.isNaN(e.getTime())) {
      return { fromMs: s.getTime(), toMs: e.getTime() };
    }
  }
  if (preset === "today") {
    const s = new Date(now);
    s.setHours(0, 0, 0, 0);
    return { fromMs: s.getTime(), toMs: now.getTime() };
  }
  const days = preset === "7d" ? 7 : 30;
  const s = new Date(now);
  s.setDate(s.getDate() - days);
  return { fromMs: s.getTime(), toMs: now.getTime() };
}

// 模型花费列近似口径：cost<=0 视为未定价（免费模型 cost=0 会误标；会话行已改用后端 unpricedCalls 真实字段）。
const isUnpriced = (cost: number) => !(cost > 0);

const CLIENT_PATHS: Record<string, string> = {
  claude_code: "~/.claude/projects",
  codex: "~/.codex/sessions",
  gemini_cli: "~/.gemini/tmp",
  opencode: "~/.local/share/opencode",
};
const CLIENT_COLORS: Record<string, string> = {
  claude_code: "var(--chart-3)",
  codex: "var(--chart-2)",
  gemini_cli: "var(--chart-1)",
  opencode: "var(--chart-7)",
};

export function ClientUsage({ onNavigate }: { onNavigate?: (id: string) => void } = {}) {
  const { t } = useTranslation();
  const [status, setStatus] = useState<ClientUsageStatus | null>(null);
  const [error, setError] = useState("");

  const [preset, setPreset] = useState<Preset>("7d");
  const [fromDate, setFromDate] = useState("");
  const [toDate, setToDate] = useState("");

  const [summary, setSummary] = useState<ClientUsageSummary | null>(null);
  const [trend, setTrend] = useState<ClientUsageTrendRow[]>([]);
  const [byModel, setByModel] = useState<ClientUsageModelRow[]>([]);
  const [sessions, setSessions] = useState<ClientUsageSessionRow[]>([]);
  const [dataError, setDataError] = useState("");
  const [loaded, setLoaded] = useState(false);
  const [retention, setRetention] = useState<number | null>(null);

  const enabled = status?.consent.enabled ?? {};
  const anyEnabled = CLIENTS.some((c) => enabled[c.code]);
  const disabledClients = CLIENTS.filter((c) => !enabled[c.code]);
  const goSettings = () => onNavigate?.("settings/client_usage");
  const importing = status?.import.running ?? false;

  const range = useMemo(
    () => presetRange(preset, fromDate, toDate),
    [preset, fromDate, toDate],
  );

  const loadStatus = useCallback(async () => {
    try {
      const s = await clientUsageApi.status();
      setStatus(s);
    } catch (e) {
      setError(String(e));
    }
  }, []);

  const loadData = useCallback(async (r: { fromMs: number; toMs: number }) => {
    setLoaded(false);
    setDataError("");
    const [sum, tr, models, sess] = await Promise.all([
      clientUsageApi.summary(r.fromMs, r.toMs).catch((e) => { setDataError(String(e)); return null; }),
      clientUsageApi.trend(r.fromMs, r.toMs).catch(() => [] as ClientUsageTrendRow[]),
      clientUsageApi.byModel(r.fromMs, r.toMs).catch(() => [] as ClientUsageModelRow[]),
      clientUsageApi.sessions(r.fromMs, r.toMs).catch(() => [] as ClientUsageSessionRow[]),
    ]);
    if (sum) setSummary(sum);
    setTrend(tr);
    setByModel(models);
    setSessions(sess);
    setLoaded(true);
  }, []);

  useEffect(() => {
    void loadStatus();
  }, [loadStatus]);

  useEffect(() => {
    clientUsageApi.retentionGet?.().then(setRetention).catch(() => {});
  }, []);

  useEffect(() => {
    if (anyEnabled) void loadData(range);
  }, [anyEnabled, range, loadData]);

  // 导入进行中轮询 status；结束后刷一次数据。
  useEffect(() => {
    if (!importing) return;
    const timer = setTimeout(() => { void loadStatus(); }, 1500);
    return () => clearTimeout(timer);
  }, [importing, status, loadStatus]);

  const refresh = async () => {
    setError("");
    try {
      const st = await clientUsageApi.refresh();
      setStatus((s) => (s ? { ...s, import: st } : s));
    } catch (e) {
      setError(String(e));
    }
  };

  // 读取授权开关：写回整份 consent（缺省全关），成功后重读状态
  const toggleConsent = async (code: string, on: boolean) => {
    if (!status) return;
    setError("");
    try {
      await clientUsageApi.consentSet({ asked: true, enabled: { ...status.consent.enabled, [code]: on } });
      await loadStatus();
    } catch (e) {
      setError(String(e));
    }
  };

  // 趋势柱：横轴 = 本地日 MM-DD；calls 与 cost 量纲差一个数量级以上，拆两张图各一组柱。
  const dayLabel = (ms: number) => { const d = new Date(ms); return `${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`; };
  const trendCalls = useMemo(() => trend.map((r) => ({ label: dayLabel(r.dayMs), value: r.calls })), [trend]);
  const trendCost = useMemo(() => trend.map((r) => ({ label: dayLabel(r.dayMs), value: r.cost })), [trend]);
  const totalModelCalls = byModel.reduce((s, r) => s + r.calls, 0);

  const imp = status?.import;
  const empty = !summary || summary.calls === 0;

  const showImport = (importing || (imp && imp.callsImported > 0) || (imp && !!imp.error) || (status?.persistedParseErrors ?? 0) > 0 || retention != null);
  const partial = disabledClients.length > 0 && anyEnabled;
  const importSpans = (
    <>
          {importing && (
            <span data-testid="import-progress">
              {t("clientUsage.importing", "Importing: {{done}}/{{total}} files", { done: imp?.filesDone ?? 0, total: imp?.filesTotal ?? 0 })}
            </span>
          )}
          {!importing && imp && imp.callsImported > 0 && (
            <span data-testid="import-done">
              {t("clientUsage.importDone", "Last import added {{n}} calls", { n: imp.callsImported })}
            </span>
          )}
          {!!imp?.error && <span className="ins-er" data-testid="import-error">{imp.error}</span>}
          {(status?.persistedParseErrors ?? 0) > 0 && (
            <span data-testid="import-persisted-errors">
              {t("clientUsage.parseErrors", "{{n}} parse errors in total", { n: status?.persistedParseErrors })}
            </span>
          )}
          {retention != null && <span data-testid="client-usage-retention">{t("clientUsage.retentionNote", "Call details are kept for {{days}} days (0 = forever)", { days: retention })}</span>}
    </>
  );

  const consentBlock = status && (
    <div className="ins-s2" data-testid="consent-panel">
      <SectionHead
        title={t("clientUsage.consentTitle", "Read authorization")}
        hint={t("clientUsage.consentHint", "Clients that are off are never read")}
        right={<button type="button" className="ins-lnk" data-testid="client-usage-manage" onClick={goSettings}>{t("clientUsage.authHelp", "Authorization notes")}</button>}
      />
      <div className="ins-consent">
        {CLIENTS.map((c) => {
          const on = !!enabled[c.code];
          // 各客户端自己的最近一次导入（status.perClient）；旧后端无该字段时回落全局最近一次导入
          const pc = status?.perClient?.[c.code];
          const last = pc && pc.finishedAtMs > 0 ? pc : imp && imp.clientCode === c.code && imp.finishedAtMs > 0 ? imp : null;
          return (
            <div key={c.code} data-testid={`client-switch-${c.code}`} data-state={on ? "on" : "off"} >
              <div style={{ display: "flex", alignItems: "center", gap: 10 }}>
                <span aria-hidden="true" style={{ width: 28, height: 28, borderRadius: 8, background: CLIENT_COLORS[c.code], color: "var(--card)", display: "grid", placeItems: "center", fontWeight: 700, fontSize: 14 }}>{c.name.charAt(0)}</span>
                <b style={{ fontSize: 14 }}>{c.name}</b>
                <Switch checked={on} onCheckedChange={(v) => void toggleConsent(c.code, v)} aria-label={c.name} data-testid={`client-switch-toggle-${c.code}`} style={{ marginInlineStart: "auto" }} />
              </div>
              <div className="mono" style={{ fontSize: 14, color: "var(--muted-foreground)", marginTop: 6 }}><bdi>{CLIENT_PATHS[c.code]}</bdi></div>
              <div data-testid={`client-last-import-${c.code}`} data-calls={on && last ? last.callsImported : ""} style={{ fontSize: 14, color: "var(--muted-foreground)" }}>
                {!on
                  ? t("clientUsage.notEnabled", "Reading not enabled")
                  : last
                    ? t("clientUsage.lastImport", "Last import {{time}} · {{n}} added", { time: formatRelativeTime(last.finishedAtMs) ?? "—", n: last.callsImported })
                    : "—"}
              </div>
            </div>
          );
        })}
      </div>
      {disabledClients.length > 0 && anyEnabled && (
        <div className="ins-note bar" style={{ marginTop: 12, flexWrap: "wrap" }} data-testid="client-usage-partial-hint" data-disabled={disabledClients.map((c) => c.code).join(",")}>
          <Ico name="info" />
          <span>
            <b style={{ color: "var(--warn)" }}>{t("clientUsage.partialHint", "Reading not enabled: {{names}}.", { names: disabledClients.map((c) => c.name).join(", ") })}</b>{" "}
            <button type="button" className="ins-lnk" data-testid="client-usage-partial-go" onClick={goSettings}>
              {t("clientUsage.guideGo", "Enable in Settings")}
            </button>
          </span>
          {showImport && <span style={{ color: "var(--ins-tx2)", display: "inline-flex", gap: 14, flexWrap: "wrap" }} data-testid="import-state">{importSpans}</span>}
        </div>
      )}
      {showImport && !partial && (
        <div className="ins-note" style={{ marginTop: 8, flexWrap: "wrap", gap: "2px 14px" }} data-testid="import-state">{importSpans}</div>
      )}
    </div>
  );

  const headControls = (
    <>
      <Seg
        label={t("clientUsage.title", "Client Usage")}
        value={preset}
        onChange={setPreset}
        options={[
          { id: "today", label: t("stats.today", "Today"), testId: "range-today" },
          { id: "7d", label: t("stats.7d", "Last 7d"), testId: "range-7d" },
          { id: "30d", label: t("stats.30d", "Last 30d"), testId: "range-30d" },
          { id: "custom", label: t("clientUsage.rangeCustom", "Custom"), testId: "range-custom" },
        ]}
      />
      {preset === "custom" && (
        <>
          <input type="date" className="ins-in sm" value={fromDate} onChange={(e) => setFromDate(e.target.value)} aria-label={t("clientUsage.from", "Start date")} data-testid="range-from" />
          <input type="date" className="ins-in sm" value={toDate} onChange={(e) => setToDate(e.target.value)} aria-label={t("clientUsage.to", "End date")} data-testid="range-to" />
        </>
      )}
      <HeadBtn icon="refresh" data-testid="client-usage-refresh" disabled={importing} onClick={() => void refresh()}>
        {importing ? t("clientUsage.refreshing", "Importing…") : t("clientUsage.refresh", "Refresh Now")}
      </HeadBtn>
    </>
  );
  const desc = t("clientUsage.desc", "Read local AI coding client session files and convert local usage at official API prices. Data is processed and stored on this machine only.");
  const errors = (
    <>
      <FloatNotice message={error} onClose={() => setError("")} testId="page-error" />
      <FloatNotice message={dataError} onClose={() => setDataError("")} testId="data-error" />
    </>
  );

  if (status && !anyEnabled) {
    // 四家都未启用：授权块 + 引导卡跳设置子页。
    return (
      <InsightPage testId="client-usage-page" flat>
        <PageHead title={t("nav.clientUsage", "Client Usage")} sub={desc} />
        {consentBlock}
        <div className="ins-s2" data-testid="client-usage-guide">
          <SectionHead title={t("clientUsage.guideTitle", "Client reading is not enabled")} />
          <p style={{ margin: "0 0 12px", fontSize: 14, color: "var(--ins-tx2)" }}>{t("clientUsage.guideDesc", "Turn on the clients to track in Settings. AiDog records only metadata such as tokens and cost; conversation text is never stored.")}</p>
          <button type="button" className="ins-btn" data-testid="client-usage-guide-go" onClick={goSettings}>
            {t("clientUsage.guideGo", "Enable in Settings")}
          </button>
        </div>
        {errors}
      </InsightPage>
    );
  }

  const tok = (n: number) => { const p = compactParts(n); return { value: p.value, unit: p.unit }; };
  const readouts: Readout[] = summary && !empty ? [
    { key: "calls", label: t("clientUsage.calls", "Calls"), ...tok(summary.calls), display: true, testId: "summary-calls" },
    { key: "input", label: t("clientUsage.input", "Input"), ...tok(summary.inputTokens), display: true, testId: "summary-input" },
    { key: "output", label: t("clientUsage.output", "Output"), ...tok(summary.outputTokens), display: true, testId: "summary-output" },
    { key: "cacheRead", label: t("clientUsage.cacheRead", "Cache read"), ...tok(summary.cacheReadTokens), display: true, testId: "summary-cacheRead" },
    { key: "cacheWrite", label: t("clientUsage.cacheWrite", "Cache write"), ...tok(summary.cacheWriteTokens), display: true, testId: "summary-cacheWrite" },
    { key: "reasoning", label: t("clientUsage.reasoning", "Reasoning"), ...tok(summary.reasoningTokens), display: true, testId: "summary-reasoning" },
    { key: "cost", label: t("clientUsage.cost", "Converted cost"), value: formatMoney(summary.cost), display: true, testId: "summary-cost" },
    { key: "unpriced", label: t("clientUsage.unpricedCalls", "Unpriced calls"), value: formatNumber(summary.unpricedCalls), display: true, tone: summary.unpricedCalls > 0 ? "wr" : undefined, testId: "summary-unpriced" },
  ] : [];

  return (
    <InsightPage testId="client-usage-page" flat>
      <PageHead title={t("nav.clientUsage", "Client Usage")} sub={desc}>{headControls}</PageHead>
      {consentBlock}

      <div data-testid="summary-card" style={{ marginTop: 6 }}>
        {loaded && <span data-testid="data-loaded" className="hidden" aria-hidden="true" />}
        {empty ? (
          <p className="ins-empty" data-testid="summary-empty">
            {t("clientUsage.empty", "No data in the selected time range")}
          </p>
        ) : (
          <Readouts items={readouts} />
        )}
      </div>

      {!empty && (
        <>
          <div className="ins-s2">
            <div className="ins-cols" style={{ gridTemplateColumns: "minmax(0,1fr) 1px minmax(0,1fr)" }}>
              <div className="lc" data-testid="trend-calls">
                <SectionHead title={t("clientUsage.trendCallsTitle", "Call trend")} hint={t("clientUsage.trendHint", "Last {{n}} days · daily", { n: trend.length })} />
                <MiniBars data={trendCalls} color="var(--accent)" fmt={(n) => Math.round(n).toLocaleString("en-US")} />
              </div>
              <div className="vl" />
              <div className="rc" data-testid="trend-cost">
                <SectionHead title={t("clientUsage.trendCostTitle", "Converted cost trend")} hint={t("clientUsage.costTrendHint", "Converted at official prices · not actual charges")} />
                <MiniBars data={trendCost} color="var(--chart-3)" fmt={(n) => formatMoney(n)} />
              </div>
            </div>
          </div>

          <div className="ins-s2" data-testid="by-model-card">
            <SectionHead title={t("clientUsage.byModelTitle", "By model")} hint={t("clientUsage.byModelHint", "Unpriced calls are not charged; the fallback unit price is not applied")} />
            <TableWrap><table className="ins-lt">
              <thead>
                <tr>
                  <th>{t("clientUsage.model", "Model")}</th>
                  <th className="r">{t("clientUsage.calls", "Calls")}</th>
                  <th className="r">{t("clientUsage.input", "Input")}</th>
                  <th className="r">{t("clientUsage.output", "Output")}</th>
                  <th className="r hide2">{t("clientUsage.cacheRead", "Cache read")}</th>
                  <th className="r">{t("clientUsage.cost", "Converted cost")}</th>
                  <th className="r hide2">{t("clientUsage.callShare", "Call share")}</th>
                </tr>
              </thead>
              <tbody>
                {byModel.map((r, i) => (
                  <tr key={r.model} data-testid="model-row">
                    <td className="mono"><i className="ins-cdot" style={{ background: seriesColor(i) }} />{r.model || "-"}</td>
                    <td className="r num">{formatNumber(r.calls)}</td>
                    <td className="r num">{formatNumber(r.inputTokens)}</td>
                    <td className="r num">{formatNumber(r.outputTokens)}</td>
                    <td className="r num hide2" data-testid="model-cache-read" data-value={r.cacheReadTokens ?? 0}>{formatNumber(r.cacheReadTokens ?? 0)}</td>
                    <td className="r num">
                      {isUnpriced(r.cost)
                        ? <span data-testid="unpriced-mark">{t("clientUsage.unpriced", "Unpriced")}{r.unpricedCalls > 0 ? ` ×${r.unpricedCalls}` : ""}</span>
                        : formatMoney(r.cost)}
                    </td>
                    <td className="r hide2"><ShareBar pct={totalModelCalls > 0 ? (r.calls / totalModelCalls) * 100 : 0} color={seriesColor(i)} /></td>
                  </tr>
                ))}
              </tbody>
            </table></TableWrap>
          </div>

          <div className="ins-s2" data-testid="sessions-card">
            <SectionHead title={t("clientUsage.sessionTitle", "Sessions")} hint={t("clientUsage.sessionsLimit", "Only the 200 most recent sessions are shown")} />
            {sessions.length === 0 ? (
              <p className="ins-empty" data-testid="sessions-empty">{t("clientUsage.sessionEmpty", "No sessions in the selected time range")}</p>
            ) : (
              <TableWrap><table className="ins-lt">
                <thead>
                  <tr>
                    <th>{t("clientUsage.client", "Client")}</th>
                    <th>{t("clientUsage.session", "Session")}</th>
                    <th className="r">{t("clientUsage.calls", "Calls")}</th>
                    <th className="r">{t("clientUsage.tokens", "Token")}</th>
                    <th className="r">{t("clientUsage.cost", "Converted cost")}</th>
                    <th className="r">{t("clientUsage.lastCall", "Last call")}</th>
                  </tr>
                </thead>
                <tbody>
                  {sessions.map((s) => (
                    <tr key={`${s.clientCode}:${s.sessionId}`} data-testid="session-row">
                      <td>{CLIENTS.find((c) => c.code === s.clientCode)?.name ?? s.clientCode}</td>
                      <td style={{ maxWidth: 360 }} className="ell">
                        <span title={s.title}>{s.title || s.sessionId}</span>
                        {s.workdir && <span className="sub2 mono" title={s.workdir} style={{ overflow: "hidden", textOverflow: "ellipsis" }}>{s.workdir}</span>}
                      </td>
                      <td className="r num">{formatNumber(s.calls)}</td>
                      <td className="r num">{formatNumber(s.inputTokens + s.outputTokens)}</td>
                      <td className="r num">
                        {s.unpricedCalls === 0
                          ? formatMoney(s.cost)
                          : s.unpricedCalls === s.calls
                            ? <span data-testid="session-unpriced">{t("clientUsage.unpriced", "Unpriced")}</span>
                            : <span data-testid="session-mixed-cost">{formatMoney(s.cost)} <span className="ins-wr">{t("clientUsage.unpriced", "Unpriced")} ×{s.unpricedCalls}</span></span>}
                      </td>
                      <td className="r num">{new Date(s.lastCallMs).toLocaleString()}</td>
                    </tr>
                  ))}
                </tbody>
              </table></TableWrap>
            )}
          </div>
        </>
      )}
      {errors}
    </InsightPage>
  );
}
