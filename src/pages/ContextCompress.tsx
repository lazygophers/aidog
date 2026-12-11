// ─── 扩展 → 上下文压缩（RTK / sqz）────────────────────────────
import { useCallback, useEffect, useMemo, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Bar, Cell, CartesianGrid, ComposedChart, Line, XAxis, YAxis } from "recharts";
import { Button } from "../components/ui/button";
import { Dialog, DialogContent, DialogTitle } from "../components/ui/dialog";
import { InsightPage, PageHead, Readouts, SectionHead, Seg, Tag } from "../components/stats/insight";
import { RefreshCw } from "lucide-react";
import { HBtn, MoreMenu } from "./Mcp/wb";
import { Switch } from "../components/ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { usePageTab } from "../utils/pageTabs";
import { ChartContainer, type ChartConfig } from "../components/ui/chart";
import { ChartCard, ChartsTooltip, PRIMARY_COLOR, niceTicks, useDrawIn } from "../components/charts";
import { contextCompressApi, type ContextCompressStats, type ContextCompressStatus, type ContextModeSessionRatio, type RtkSetResult } from "../services/api/contextCompress";
import { formatDateTime, formatInteger, formatMoney, formatNumber, formatPercent } from "../utils/formatters";

type Range = "30" | "90" | "all";

// 每日图悬浮提示：日期 + 已使用 / 已压缩 / 压缩比例；sqz 回退文本无每日输入（used 缺省）时只显示已压缩。
export function DailyTooltip({ active, label, payload }: {
  active?: boolean;
  label?: string;
  payload?: { payload?: { used?: number; compressed?: number; pct?: number } }[];
}) {
  const { t } = useTranslation();
  if (!active || !payload?.length) return null;
  const row = payload[0]?.payload ?? {};
  const tipRow = (key: string, labelKey: string, value: string) => <div
    className="flex w-full items-center justify-between gap-3"
    data-testid={`cc-tip-${key}`}
  >
    <span className="text-muted-foreground">{t(labelKey)}</span>
    <span className="font-mono font-medium tabular-nums">{value}</span>
  </div>;
  return <div
    dir="auto"
    className="pointer-events-none grid min-w-[8rem] items-start gap-1.5 rounded-lg border border-border/50 bg-background px-2.5 py-1.5 text-sm shadow-xl"
    data-testid="cc-tip"
  >
    <div className="font-medium">{label}</div>
    {row.used != null && tipRow("used", "contextCompress.statsColUsed", formatInteger(row.used))}
    {tipRow("compressed", "contextCompress.statsColCompressed", formatInteger(row.compressed ?? 0))}
    {row.used != null && tipRow("ratio", "contextCompress.statsColRatio", row.used > 0 && row.pct != null ? formatPercent(row.pct) : "—")}
  </div>;
}

const COLORS = { used: "var(--chart-3)", compressed: PRIMARY_COLOR, pct: "var(--chart-4)" };
const SERIES = { used: "contextCompress.statsColUsed", compressed: "contextCompress.statsColCompressed", pct: "contextCompress.statsColRatio" };

const isoDay = (d: Date) => {
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, "0");
  const day = String(d.getDate()).padStart(2, "0");
  return `${y}-${m}-${day}`;
};

export function ContextCompress() {
  const pageTab = usePageTab("context-compress");
  const { t } = useTranslation();
  const [status, setStatus] = useState<ContextCompressStatus | null>(null);
  const [stats, setStats] = useState<ContextCompressStats | null>(null);
  const [contextSessions, setContextSessions] = useState<ContextModeSessionRatio[]>([]);
  const [statsState, setStatsState] = useState<"loading" | "ok" | "error">("loading");
  const [statsError, setStatsError] = useState("");
  const [error, setError] = useState("");
  const [sideErrors, setSideErrors] = useState<{ claude?: string | null; codex?: string | null }>({});
  const [busy, setBusy] = useState(false);
  const [range, setRange] = useState<Range>("30");
  const [detailOpen, setDetailOpen] = useState(false);
  const drawIn = useDrawIn();

  const [fetchedAt, setFetchedAt] = useState<number | null>(null);
  const [refreshing, setRefreshing] = useState(false);

  // stats 跑 rtk gain / sqz stats 要数秒，与 status 分开加载，不拖住开关区。
  // 已有数据（缓存或上次结果）时刷新期间照常显示，失败也保留。
  const loadStats = useCallback(async () => {
    setRefreshing(true);
    setStatsError("");
    try {
      const [nextStats, sessions] = await Promise.all([
        contextCompressApi.stats(),
        contextCompressApi.contextModeSessions().catch(() => []),
      ]);
      setStats(nextStats);
      setContextSessions(sessions);
      setFetchedAt(Date.now());
      setStatsState("ok");
    } catch (e) {
      setStatsError(String(e));
      setStatsState(s => s === "ok" ? "ok" : "error");
    } finally {
      setRefreshing(false);
    }
  }, []);

  useEffect(() => {
    contextCompressApi.status().then(setStatus, e => setError(String(e)));
    void (async () => {
      // 先显示上次结果（读库，毫秒级），再后台跑命令拉新
      const cached = await contextCompressApi.statsCached().catch(() => null);
      if (cached) {
        setStats(cached.stats);
        setFetchedAt(cached.fetched_at);
        setStatsState("ok");
      }
      await loadStats();
    })();
  }, [loadStats]);

  const run = async (action: () => Promise<ContextCompressStatus | RtkSetResult>) => {
    setBusy(true);
    setError("");
    try {
      const res = await action();
      if ("status" in res) {
        setStatus(res.status);
        setSideErrors({ claude: res.claude_error, codex: res.codex_error });
      } else {
        setStatus(res);
      }
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  };

  const install = (tool: "rtk" | "sqz" | "context-mode") => run(() => contextCompressApi.install(tool));
  const label = (version: string | null) => !status
    ? t("contextCompress.checking")
    : version
    ? t("contextCompress.installed", { version: version.startsWith("v") ? version : `v${version}` })
    : t("contextCompress.notInstalled");

  const rangeHeader = <div className="flex items-center justify-between gap-4">
    <h2 className="text-base font-semibold">{t("contextCompress.statsTitle")}</h2>
    <div className="flex items-center gap-2">
      <span className="text-sm text-muted-foreground" data-testid="cc-stats-updated" data-refreshing={String(refreshing)} data-fetched-at={fetchedAt ?? ""}>
        {refreshing ? t("contextCompress.statsRefreshing")
          : fetchedAt ? t("contextCompress.statsUpdatedAt", { time: formatDateTime(fetchedAt) }) : null}
        {!refreshing && statsState === "ok" && statsError && <span className="ml-2 text-destructive">{t("contextCompress.statsError")} {statsError}</span>}
      </span>
      <div role="radiogroup" aria-label={t("contextCompress.statsRange")} className="flex items-center rounded-md border p-0.5 text-sm">
        {(["30", "90", "all"] as const).map(r => <button key={r} role="radio" aria-checked={range === r} type="button"
          className={`rounded px-2 py-1 ${range === r ? "bg-secondary text-secondary-foreground" : "text-muted-foreground"}`}
          data-testid={`cc-range-${r}`} onClick={() => setRange(r)}>
          {t(`contextCompress.statsRange${r === "all" ? "All" : r}`)}
        </button>)}
      </div>
      <Button variant="outline" size="sm" disabled={refreshing} onClick={() => void loadStats()} data-testid="cc-stats-refresh">{t("contextCompress.statsRefresh")}</Button>
    </div>
  </div>;

  const card = (tool: "rtk" | "sqz" | "ctxmode", tiles: [string, string, string, "range" | "total"][] | null, chart: ReactNode) => {
    const state = statsState !== "ok" ? statsState
      : tiles ? "ok"
      : tool !== "ctxmode" && status && !version(tool) ? "not-installed"
      : "empty";
    return <div className="space-y-3 rounded-lg border p-4" data-testid={`cc-stats-${tool}`} data-state={state}>
      {rangeHeader}
      {state === "ok" && tiles
        ? <>
          <dl className="grid grid-cols-2 gap-3 sm:grid-cols-3">
            {tiles.map(([key, labelKey, value, scope]) => <div key={key}>
              <dt className="text-sm text-muted-foreground">{t(labelKey)}{scope === "total" && <span className="ml-1 text-sm">({t("contextCompress.statsTotalScope")})</span>}</dt>
              <dd className="text-lg font-semibold tabular-nums" data-testid={`cc-stat-${tool}-${key}`}>{value}</dd>
            </div>)}
          </dl>
          {chart}
        </>
        : <p className={`text-sm ${state === "error" ? "text-destructive" : "text-muted-foreground"}`} data-testid={`cc-stats-${tool}-msg`}>
          {state === "loading" ? t("contextCompress.statsLoading")
            : state === "error" ? `${t("contextCompress.statsError")} ${statsError}`
            : state === "not-installed" ? t("contextCompress.statsNotInstalled")
            : t("contextCompress.statsEmpty")}
        </p>}
    </div>;
  };
  const version = (tool: "rtk" | "sqz") => tool === "rtk" ? status?.rtk_version : status?.sqz_version;

  // 区间过滤：30/90 天按本地日期算；"all" 不过滤。sqz 每日读自 compression_log 时与 rtk 同口径；
  // 回退 `sqz gain` 文本（无 used）时 rate / count / in / out 只能是累计口径，tile 标注累计。
  const inRange = <T extends { date: string }>(rows: T[] | undefined): T[] => {
    if (!rows) return [];
    if (range === "all") return rows;
    const d = new Date();
    d.setDate(d.getDate() - (Number(range) - 1));
    const cutoff = isoDay(d);
    return rows.filter(r => r.date >= cutoff);
  };
  const rtkRange = useMemo(() => inRange(stats?.rtk_daily), [stats, range]);
  const sqzRange = useMemo(() => inRange(stats?.sqz_daily), [stats, range]);
  const sum = (rows: { saved_tokens: number }[]) => rows.reduce((a, r) => a + r.saved_tokens, 0);
  // 每日图：已使用 = 压缩前 tokens（rtk input_tokens），已压缩 = 节省 tokens，比例 = 当日 savings_pct（右轴）。
  // sqz 回退文本（无 used）时只画已压缩柱。横轴按日期升序。
  const chartConfig = useMemo<ChartConfig>(() => Object.fromEntries(
    (Object.keys(COLORS) as (keyof typeof COLORS)[]).map(k => [k, { label: t(SERIES[k]), color: COLORS[k] }])), [t]);
  type DayPoint = { date: string; used?: number; compressed: number; pct?: number };
  const sqzHasUsed = !(stats?.sqz_daily ?? []).some(r => r.used_tokens == null);
  const dailyChart = (tool: "rtk" | "sqz", rows: DayPoint[], withRatio: boolean) => {
    const data = [...rows].sort((a, b) => a.date.localeCompare(b.date));
    const keys: (keyof typeof COLORS)[] = withRatio ? ["used", "compressed", "pct"] : ["compressed"];
    const yTicks = niceTicks(0, Math.max(0, ...data.map(r => Math.max(r.used ?? 0, r.compressed))), 5);
    return <div className="mt-3 space-y-2" data-testid={`cc-chart-${tool}`}>
      <h3 className="text-sm font-medium">{t("contextCompress.statsDaily")}</h3>
      <div className="flex flex-wrap items-center gap-4 text-sm text-muted-foreground" data-testid={`cc-legend-${tool}`}>
        {keys.map(k => <span key={k} className="flex items-center gap-1.5">
          <span className={k === "pct" ? "h-0.5 w-3" : "size-2.5 rounded-sm"} style={{ background: COLORS[k] }} />
          {t(SERIES[k])}
        </span>)}
      </div>
      <ChartCard empty={data.length === 0}>
        <ChartContainer config={chartConfig} className="w-full" style={{ height: 220 }}>
          <ComposedChart data={data} margin={{ top: 8, right: 4, bottom: 0, left: 0 }}>
            <CartesianGrid vertical={false} strokeDasharray="3 3" />
            <XAxis dataKey="date" tickFormatter={(d: string) => d.slice(5)} tickLine={false} axisLine={false} tickMargin={8}
              interval={data.length > 15 ? Math.ceil(data.length / 12) : 0} />
            <YAxis yAxisId="tokens" width={56} tickLine={false} axisLine={false} tickFormatter={(v: number) => formatNumber(v)}
              {...(yTicks.length > 0 && { ticks: yTicks, domain: [yTicks[0], yTicks[yTicks.length - 1]] as [number, number] })} />
            {withRatio && <YAxis yAxisId="pct" orientation="right" width={44} domain={[0, 100]} ticks={[0, 25, 50, 75, 100]}
              tickLine={false} axisLine={false} tickFormatter={(v: number) => `${v}%`} />}
            <ChartsTooltip content={<DailyTooltip />} />
            {keys.filter(k => k !== "pct").map(k => <Bar key={k} yAxisId="tokens" dataKey={k} fill={`var(--color-${k})`} radius={[4, 4, 0, 0]} {...drawIn} />)}
            {withRatio && <Line yAxisId="pct" type="monotone" dataKey="pct" stroke="var(--color-pct)" strokeWidth={2} dot={data.length <= 60} {...drawIn} />}
          </ComposedChart>
        </ChartContainer>
      </ChartCard>
    </div>;
  };
  const rtkChart = dailyChart("rtk", rtkRange.map(r => ({ date: r.date, used: r.input_tokens, compressed: r.saved_tokens, pct: r.savings_pct })), true);
  const sqzChart = dailyChart("sqz", sqzRange.map(r => ({
    date: r.date, compressed: r.saved_tokens, used: r.used_tokens ?? undefined,
    pct: r.used_tokens ? r.saved_tokens / r.used_tokens * 100 : undefined,
  })), sqzHasUsed);

  const rtkIn = rtkRange.reduce((a, r) => a + r.input_tokens, 0);
  const rtkSaved = sum(rtkRange);
  const rtkTiles: [string, string, string, "range" | "total"][] | null = statsState === "ok" && stats?.rtk ? [
    ["saved", "contextCompress.statsSaved", formatInteger(rtkSaved), "range"],
    ["pct", "contextCompress.statsPct", rtkIn > 0 ? formatPercent(rtkSaved / rtkIn * 100) : "—", "range"],
    ["count", "contextCompress.statsCommands", formatInteger(rtkRange.reduce((a, r) => a + r.commands, 0)), "range"],
    ["in", "contextCompress.statsIn", formatInteger(rtkIn), "range"],
    ["out", "contextCompress.statsOut", formatInteger(rtkRange.reduce((a, r) => a + r.output_tokens, 0)), "range"],
  ] : null;
  const sqz = stats?.sqz;
  const sqzIn = sqzRange.reduce((a, r) => a + (r.used_tokens ?? 0), 0);
  const sqzSaved = sum(sqzRange);
  const sqzTiles: [string, string, string, "range" | "total"][] | null = statsState !== "ok" || !sqz ? null : sqzHasUsed ? [
    ["saved", "contextCompress.statsSaved", formatInteger(sqzSaved), "range"],
    ["pct", "contextCompress.statsPct", sqzIn > 0 ? formatPercent(sqzSaved / sqzIn * 100) : "—", "range"],
    ["count", "contextCompress.statsCompressions", formatInteger(sqzRange.reduce((a, r) => a + (r.compressions ?? 0), 0)), "range"],
    ["in", "contextCompress.statsIn", formatInteger(sqzIn), "range"],
    ["out", "contextCompress.statsOut", formatInteger(sqzIn - sqzSaved), "range"],
  ] : [
    ["saved", "contextCompress.statsSaved", formatInteger(sum(sqzRange)), "range"],
    ["pct", "contextCompress.statsPct", formatPercent(sqz.avgReduction), "total"],
    ["count", "contextCompress.statsCompressions", formatInteger(sqz.totalCompressions), "total"],
    ["in", "contextCompress.statsIn", formatInteger(sqz.tokensIn), "total"],
    ["out", "contextCompress.statsOut", formatInteger(sqz.tokensOut), "total"],
  ];

  // context-mode：无按日数据，聚合卡全为累计口径；图表用每会话压缩比（sessions API，与 Claude Code 会话 UUID 一致）。
  const cm = stats?.context_mode;
  const ctxTiles: [string, string, string, "range" | "total"][] | null = statsState === "ok" && cm ? [
    ["pct", "contextCompress.statsPct", cm.total_processed > 0 ? formatPercent(cm.kept_out / cm.total_processed * 100) : "—", "total"],
    ["savedTotal", "contextCompress.statsSavedLifetime", formatInteger(cm.tokens_saved_lifetime), "total"],
    ["dollarsTotal", "contextCompress.statsDollarsLifetime", formatNumber(cm.dollars_saved_lifetime), "total"],
    ["calls", "contextCompress.statsCalls", formatInteger(cm.total_calls), "total"],
  ] : null;
  const contextSessionChart = (() => {
    const data = contextSessions.map(session => ({
      date: session.session_id,
      compressed: session.tokens_saved,
      pct: session.reduction_pct,
    }));
    const yTicks = niceTicks(0, Math.max(0, ...data.map(row => row.compressed)), 5);
    return <div className="mt-3 space-y-2" data-testid="cc-chart-ctxmode">
      <h3 className="text-sm font-medium">{t("sessions.ctxTitle")}</h3>
      <div className="flex flex-wrap items-center gap-4 text-sm text-muted-foreground" data-testid="cc-legend-ctxmode">
        <span className="flex items-center gap-1.5"><span className="size-2.5 rounded-sm" style={{ background: COLORS.compressed }} />{t("contextCompress.statsSaved")}</span>
        <span className="flex items-center gap-1.5"><span className="h-0.5 w-3" style={{ background: COLORS.pct }} />{t(SERIES.pct)}</span>
      </div>
      <ChartCard empty={data.length === 0}>
        <ChartContainer config={chartConfig} className="w-full" style={{ height: 220 }}>
          <ComposedChart data={data} margin={{ top: 8, right: 4, bottom: 0, left: 0 }}>
            <CartesianGrid vertical={false} strokeDasharray="3 3" />
            <XAxis dataKey="date" tickFormatter={(id: string) => id.slice(0, 8)} tickLine={false} axisLine={false} tickMargin={8}
              interval={data.length > 15 ? Math.ceil(data.length / 12) : 0} />
            <YAxis yAxisId="tokens" width={56} tickLine={false} axisLine={false} tickFormatter={(v: number) => formatNumber(v)}
              {...(yTicks.length > 0 && { ticks: yTicks, domain: [yTicks[0], yTicks[yTicks.length - 1]] as [number, number] })} />
            <YAxis yAxisId="pct" orientation="right" width={44} domain={[0, 100]} ticks={[0, 25, 50, 75, 100]}
              tickLine={false} axisLine={false} tickFormatter={(v: number) => `${v}%`} />
            <ChartsTooltip content={<DailyTooltip />} />
            <Bar yAxisId="tokens" dataKey="compressed" fill={`var(--color-compressed)`} radius={[4, 4, 0, 0]} {...drawIn} />
            <Line yAxisId="pct" type="monotone" dataKey="pct" stroke="var(--color-pct)" strokeWidth={2} dot={data.length <= 60} {...drawIn} />
          </ComposedChart>
        </ChartContainer>
      </ChartCard>
    </div>;
  })();

  const rtkOn = !!status && (status.rtk_claude || status.rtk_codex);
  const enabledTools = (rtkOn ? 1 : 0) + (status?.sqz_enabled ? 1 : 0) + (status?.context_mode_version ? 1 : 0);
  const allIn = rtkIn + sqzIn;
  const allSaved = rtkSaved + sqzSaved;
  const ratioOf = (inn: number, saved: number) => (inn > saved && inn > 0 ? `${(inn / (inn - saved)).toFixed(1)}×` : "—");
  const dayMap = new Map<string, number>();
  for (const r of rtkRange) dayMap.set(r.date, (dayMap.get(r.date) ?? 0) + r.saved_tokens);
  for (const r of sqzRange) dayMap.set(r.date, (dayMap.get(r.date) ?? 0) + r.saved_tokens);
  const overviewDaily = [...dayMap].sort((a, b) => a[0].localeCompare(b[0])).map(([date, compressed]) => ({ date, compressed }));
  const ovTicks = niceTicks(0, Math.max(0, ...overviewDaily.map(r => r.compressed)), 4);
  const byTool: { key: string; name: string; saved: number; ratio: string; color: string }[] = [
    { key: "rtk", name: t("contextCompress.byToolRtk", "RTK command output"), saved: rtkSaved, ratio: ratioOf(rtkIn, rtkSaved), color: "var(--chart-1, #5566EE)" },
    { key: "sqz", name: t("contextCompress.byToolSqz", "sqz tool and MCP results"), saved: sqzSaved, ratio: sqzHasUsed ? ratioOf(sqzIn, sqzSaved) : "—", color: "var(--chart-2, #16A99A)" },
    { key: "ctx", name: t("contextCompress.byToolCtx", "context-mode knowledge base"), saved: cm?.tokens_saved_lifetime ?? 0, ratio: cm && cm.total_processed > 0 ? ratioOf(cm.total_processed, cm.kept_out) : "—", color: "var(--chart-3, #EE8460)" },
  ];
  const maxSaved = Math.max(1, ...byTool.map(b => b.saved));
  const rangeLabel = t(`contextCompress.statsRange${range === "all" ? "All" : range}`);
  const sideTxt = (on: boolean) => on ? t("plugins.enabled") : t("plugins.disabled");

  return (
    <InsightPage testId="context-compress-page" flat>
      <PageHead title={t("contextCompress.title")} sub={t("contextCompress.desc")}>
        <HBtn icon={RefreshCw} disabled={refreshing} onClick={() => { void contextCompressApi.status().then(setStatus, e => setError(String(e))); void loadStats(); }} data-testid="cc-recheck">{t("contextCompress.recheck", "Re-detect")}</HBtn>
        <MoreMenu testId="cc-more" items={[{ key: "detail", label: t("contextCompress.detail", "Per-tool details…"), onSelect: () => setDetailOpen(true) }]} />
      </PageHead>
      {error && <div className="wb-msg err" role="alert">{error}</div>}

      <Readouts
        testId="cc-readouts"
        items={[
          { key: "saved", label: t("contextCompress.ro.saved", "Tokens saved"), value: statsState === "ok" ? formatNumber(allSaved) : "—", sub: rangeLabel },
          { key: "pct", label: t("contextCompress.ro.ratio", "Avg compression ratio"), value: statsState === "ok" && allIn > allSaved ? (allIn / (allIn - allSaved)).toFixed(1) : "—", unit: statsState === "ok" && allIn > allSaved ? "×" : undefined, sub: t("contextCompress.ro.ratioSub", "before / after") },
          { key: "money", label: t("contextCompress.ro.money", "Estimated savings"), value: cm ? formatMoney(cm.dollars_saved_lifetime) : "—", sub: t("contextCompress.ro.moneySub", "context-mode lifetime amount") },
          { key: "tools", label: t("contextCompress.ro.tools", "Tools enabled"), value: `${enabledTools} / 3`, display: true, sub: "RTK · sqz" },
        ]}
      />

      <div className="ins-s2 ins-tw">
        <table className="ins-lt" data-testid="cc-tools-table">
          <thead>
            <tr>
              <th>{t("contextCompress.col.tool", "Tool")}</th>
              <th>{t("contextCompress.col.status", "Status")}</th>
              <th>Claude Code</th>
              <th>Codex</th>
              <th>{t("contextCompress.col.mount", "Mount point")}</th>
            </tr>
          </thead>
          <tbody>
            <tr style={{ height: 64 }}>
              <td style={{ whiteSpace: "normal", maxWidth: 360 }}>
                <b>RTK</b>
                <span className="sub2">{t("contextCompress.rtkDesc")}</span>
                {status?.rtk_version && <span className="sub2 sr-only" data-testid="rtk-sides">
                  <span data-testid="rtk-side-claude-code">Claude Code: {sideTxt(status.rtk_claude)}</span>{" · "}
                  <span data-testid="rtk-side-codex">Codex: {sideTxt(status.rtk_codex)}{!status.codex_present && ` · ${t("contextCompress.codexMissing")}`}</span>
                </span>}
                {sideErrors.claude && <span className="sub2" style={{ color: "var(--err)" }} data-testid="rtk-error-claude-code">{sideErrors.claude}</span>}
                {sideErrors.codex && <span className="sub2" style={{ color: "var(--err)" }} data-testid="rtk-error-codex">{sideErrors.codex}</span>}
              </td>
              <td>
                <Tag tone={status?.rtk_version ? "ok" : undefined}><span data-testid="rtk-version" data-version={status?.rtk_version ?? ""} data-state={!status ? "loading" : status.rtk_version ? "installed" : "missing"}>{label(status?.rtk_version ?? null)}</span></Tag>
                {status && !status.rtk_version && <div style={{ marginTop: 6 }}><button type="button" className="ins-btn" style={{ height: 28 }} disabled={busy} onClick={() => void install("rtk")} data-testid="rtk-install">{t("contextCompress.install")}</button></div>}
              </td>
              <td>{status?.rtk_version ? <Switch checked={status.rtk_claude} disabled={busy} onCheckedChange={on => void run(() => contextCompressApi.setRtkClient("claude_code", on))} aria-label="RTK" data-testid="rtk-toggle" /> : <Switch checked={false} disabled aria-label="RTK" />}</td>
              <td>{status?.rtk_version ? <Switch checked={status.rtk_codex} disabled={busy || !status.codex_present} onCheckedChange={on => void run(() => contextCompressApi.setRtkClient("codex", on))} aria-label="RTK Codex" data-testid="rtk-toggle-codex" /> : <Switch checked={false} disabled aria-label="RTK Codex" />}</td>
              <td className="wb-mono" style={{ color: "var(--muted-foreground)" }}>{t("contextCompress.rtkMount", "PreToolUse hook")}</td>
            </tr>
            <tr style={{ height: 64 }}>
              <td style={{ whiteSpace: "normal", maxWidth: 360 }}>
                <b>sqz</b>
                <span className="sub2">{t("contextCompress.sqzDesc")}</span>
                {!!status?.sqz_missing.length && <span className="sub2" data-testid="sqz-missing">
                  {t("contextCompress.sqzMissing")}
                  <ul style={{ listStyle: "disc", paddingInlineStart: 18 }}>{status.sqz_missing.map(item => <li key={item}>{item}</li>)}</ul>
                </span>}
              </td>
              <td>
                <Tag tone={status?.sqz_version ? "ok" : undefined}><span data-testid="sqz-version">{label(status?.sqz_version ?? null)}</span></Tag>
                <span className="sub2">sqz-mcp: {label(status?.sqz_mcp_version ?? null)}</span>
                {status && (!status.sqz_version || !status.sqz_mcp_version) && <div style={{ marginTop: 6 }}><button type="button" className="ins-btn" style={{ height: 28 }} disabled={busy} onClick={() => void install("sqz")} data-testid="sqz-install">{t("contextCompress.install")}</button></div>}
              </td>
              <td>
                {status?.sqz_version && status.sqz_mcp_version ? <Switch checked={status.sqz_enabled} disabled={busy} onCheckedChange={on => void run(() => contextCompressApi.setSqz(on))} aria-label={t("contextCompress.sqzSwitch")} data-testid="sqz-toggle" /> : <Switch checked={false} disabled aria-label={t("contextCompress.sqzSwitch")} />}
                {status && <span className="sub2" data-testid="sqz-side-claude" data-state={status.sqz_claude ? "on" : "off"}>{sideTxt(status.sqz_claude)}</span>}
              </td>
              <td>{status ? <Tag tone={status.sqz_codex ? "ok" : undefined}><span data-testid="sqz-side-codex" data-state={status.sqz_codex ? "on" : "off"}>{sideTxt(status.sqz_codex)}</span></Tag> : "—"}</td>
              <td className="wb-mono" style={{ color: "var(--muted-foreground)" }}>{t("contextCompress.sqzMount", "PostToolUse · PreCompact")}</td>
            </tr>
            <tr style={{ height: 64 }}>
              <td style={{ whiteSpace: "normal", maxWidth: 360 }}>
                <b>context-mode</b>
                <span className="sub2">{t("contextCompress.ctxDescShort", "The plugin intercepts tool output in-session, stores large results in a local knowledge base and sends only a summary to the model.")}</span>
              </td>
              <td>
                <Tag tone={status?.context_mode_version ? "ok" : undefined}><span data-testid="ctxmode-version" data-version={status?.context_mode_version ?? ""} data-state={!status ? "loading" : status.context_mode_version ? "installed" : "missing"}>{label(status?.context_mode_version ?? null)}</span></Tag>
                {status && !status.context_mode_version && <div style={{ marginTop: 6 }}><button type="button" className="ins-btn" style={{ height: 28 }} disabled={busy} onClick={() => void install("context-mode")} data-testid="ctxmode-install">{t("contextCompress.install")}</button></div>}
              </td>
              <td><Switch checked={!!status?.context_mode_version} disabled aria-label="context-mode" /></td>
              <td><Switch checked={false} disabled aria-label="context-mode Codex" /></td>
              <td className="wb-mono" style={{ color: "var(--muted-foreground)" }}>{t("contextCompress.ctxMount", "Claude Code plugin")}</td>
            </tr>
          </tbody>
        </table>
      </div>

      <div className="ins-s2" data-testid="cc-overview-stats">
        <SectionHead
          title={t("contextCompress.statsTitle")}
          hint={fetchedAt ? t("contextCompress.statsUpdatedAt", { time: formatDateTime(fetchedAt) }) : undefined}
          right={<>
            <Seg value={range} onChange={setRange} label={t("contextCompress.statsRange")} options={[
              { id: "30", label: t("contextCompress.statsRange30"), testId: "cc-ov-range-30" },
              { id: "90", label: t("contextCompress.statsRange90"), testId: "cc-ov-range-90" },
              { id: "all", label: t("contextCompress.statsRangeAll"), testId: "cc-ov-range-all" },
            ]} />
            <button type="button" className="ins-btn g" style={{ height: 28 }} disabled={refreshing} onClick={() => void loadStats()} data-testid="cc-ov-refresh">{t("contextCompress.statsRefresh")}</button>
          </>}
        />
        <div className="ins-cols" style={{ marginTop: 6 }}>
          <div className="lc">
            <div className="hint" style={{ marginBottom: 6 }}>{t("contextCompress.dailySaved", "Tokens saved per day")}</div>
            <ChartCard empty={overviewDaily.length === 0}>
              <ChartContainer config={chartConfig} className="w-full" style={{ height: 200 }}>
                <ComposedChart data={overviewDaily} margin={{ top: 8, right: 4, bottom: 0, left: 0 }}>
                  <CartesianGrid vertical={false} strokeDasharray="3 3" />
                  <XAxis dataKey="date" tickFormatter={(d: string) => d.slice(5)} tickLine={false} axisLine={false} tickMargin={8} interval={overviewDaily.length > 15 ? Math.ceil(overviewDaily.length / 12) : 0} />
                  <YAxis width={56} tickLine={false} axisLine={false} tickFormatter={(v: number) => formatNumber(v)}
                    {...(ovTicks.length > 0 && { ticks: ovTicks, domain: [ovTicks[0], ovTicks[ovTicks.length - 1]] as [number, number] })} />
                  <ChartsTooltip content={<DailyTooltip />} />
                  <Bar dataKey="compressed" fill="var(--color-compressed)" radius={[4, 4, 0, 0]} {...drawIn}>
                    {overviewDaily.map((d, i) => <Cell key={d.date} fill={i === overviewDaily.length - 1 ? "#14A08F" : "#5CC2B3"} />)}
                  </Bar>
                </ComposedChart>
              </ChartContainer>
            </ChartCard>
          </div>
          <div className="vl" />
          <div className="rc" data-testid="cc-by-tool">
            <div className="hint" style={{ marginBottom: 8 }}>{t("contextCompress.byTool", "By tool")}</div>
            {byTool.map(b => (
              <div key={b.key} style={{ marginBottom: 12 }}>
                <div style={{ display: "flex", alignItems: "baseline", gap: 8, fontSize: 14 }}>
                  <i aria-hidden style={{ width: 7, height: 7, borderRadius: "50%", background: b.color, alignSelf: "center", flex: "none" }} />
                  <span style={{ flex: 1, minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{b.name}</span>
                  <b className="num">{formatNumber(b.saved)}</b>
                  <span className="num hint">{b.ratio}</span>
                </div>
                <div className="ins-bar" style={{ marginTop: 4 }}><i style={{ width: `${Math.round(b.saved / maxSaved * 100)}%`, background: b.color }} /></div>
              </div>
            ))}
            <div className="hint">{t("contextCompress.byToolNote", "The context-mode ratio comes from its own statistics; RTK and sqz are summed from hook logs.")}</div>
          </div>
        </div>
      </div>

      <Dialog open={detailOpen} onOpenChange={setDetailOpen}>
        <DialogContent className="ins-dlg" data-testid="cc-detail-dialog" aria-describedby={undefined}>
          <div className="ins-dh"><DialogTitle asChild><h3>{t("contextCompress.statsTitle")}</h3></DialogTitle></div>
          <div className="ins-db">
            <Tabs value={pageTab.tab} onValueChange={(v) => pageTab.setTab(v)}>
              <TabsList>
                <TabsTrigger value="rtk" data-testid="cc-tab-rtk">RTK</TabsTrigger>
                <TabsTrigger value="sqz" data-testid="cc-tab-sqz">sqz</TabsTrigger>
                <TabsTrigger value="ctxmode" data-testid="cc-tab-ctxmode">context-mode</TabsTrigger>
              </TabsList>
              <TabsContent value="rtk" className="space-y-4">{card("rtk", rtkTiles, rtkChart)}</TabsContent>
              <TabsContent value="sqz" className="space-y-4">{card("sqz", sqzTiles, sqzChart)}</TabsContent>
              <TabsContent value="ctxmode" className="space-y-4">
                <p className="text-sm text-muted-foreground">{t("contextCompress.ctxDesc")}</p>
                {card("ctxmode", ctxTiles, contextSessionChart)}
              </TabsContent>
            </Tabs>
          </div>
        </DialogContent>
      </Dialog>
    </InsightPage>
  );
}
