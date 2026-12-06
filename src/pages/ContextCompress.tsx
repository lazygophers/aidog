// ─── 扩展 → 上下文压缩（RTK / sqz）────────────────────────────
import { useCallback, useEffect, useMemo, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Bar, CartesianGrid, ComposedChart, Line, XAxis, YAxis } from "recharts";
import { Button } from "../components/ui/button";
import { Switch } from "../components/ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { usePageTab } from "../utils/pageTabs";
import { ChartContainer, type ChartConfig } from "../components/ui/chart";
import { ChartCard, ChartsTooltip, PRIMARY_COLOR, niceTicks, useDrawIn } from "../components/charts";
import { contextCompressApi, type ContextCompressStats, type ContextCompressStatus, type ContextModeSessionRatio, type RtkSetResult } from "../services/api/contextCompress";
import { formatDateTime, formatInteger, formatNumber, formatPercent } from "../utils/formatters";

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

  const install = (tool: "rtk" | "sqz") => run(() => contextCompressApi.install(tool));
  const label = (version: string | null) => !status
    ? t("contextCompress.checking")
    : version
    ? t("contextCompress.installed", { version })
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

  return (
    <section className="space-y-5" data-testid="context-compress-page">
      <header>
        <h1 className="text-xl font-semibold">{t("contextCompress.title")}</h1>
        <p className="mt-1 text-sm text-muted-foreground">{t("contextCompress.desc")}</p>
      </header>
      {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
      <Tabs value={pageTab.tab} onValueChange={(v) => pageTab.setTab(v)}>
        <TabsList>
          <TabsTrigger value="rtk" data-testid="cc-tab-rtk">RTK</TabsTrigger>
          <TabsTrigger value="sqz" data-testid="cc-tab-sqz">sqz</TabsTrigger>
          <TabsTrigger value="ctxmode" data-testid="cc-tab-ctxmode">context-mode</TabsTrigger>
        </TabsList>
        <TabsContent value="rtk" className="space-y-4">
          <p className="text-sm text-muted-foreground">{t("contextCompress.rtkDesc")}</p>
          <p className="text-sm" data-testid="rtk-version" data-version={status?.rtk_version ?? ""} data-state={!status ? "loading" : status.rtk_version ? "installed" : "missing"}>{label(status?.rtk_version ?? null)}</p>
          {status && !status.rtk_version && <Button disabled={busy} onClick={() => void install("rtk")} data-testid="rtk-install">{t("contextCompress.install")}</Button>}
          {status?.rtk_version && <div className="space-y-3">
            <label className="flex items-center justify-between gap-4 rounded-lg border p-4">
              <span>RTK</span>
              <Switch checked={status.rtk_claude || status.rtk_codex} disabled={busy} onCheckedChange={on => void run(() => contextCompressApi.setRtk(on))} aria-label="RTK" data-testid="rtk-toggle" />
            </label>
            <div className="flex flex-col gap-1 px-1 text-sm text-muted-foreground">
              <span data-testid="rtk-side-claude-code">Claude Code: {status.rtk_claude ? t("plugins.enabled") : t("plugins.disabled")}</span>
              <span data-testid="rtk-side-codex">Codex: {status.rtk_codex ? t("plugins.enabled") : t("plugins.disabled")}{!status.codex_present && ` · ${t("contextCompress.codexMissing")}`}</span>
              {sideErrors.claude && <span className="text-destructive" data-testid="rtk-error-claude-code">{sideErrors.claude}</span>}
              {sideErrors.codex && <span className="text-destructive" data-testid="rtk-error-codex">{sideErrors.codex}</span>}
            </div>
          </div>}
          {card("rtk", rtkTiles, rtkChart)}
        </TabsContent>
        <TabsContent value="sqz" className="space-y-4">
          <p className="text-sm text-muted-foreground">{t("contextCompress.sqzDesc")}</p>
          <p className="text-sm" data-testid="sqz-version">sqz: {label(status?.sqz_version ?? null)} · sqz-mcp: {label(status?.sqz_mcp_version ?? null)}</p>
          {status && (!status.sqz_version || !status.sqz_mcp_version) && <Button disabled={busy} onClick={() => void install("sqz")} data-testid="sqz-install">{t("contextCompress.install")}</Button>}
          {status?.sqz_version && status.sqz_mcp_version && <label className="flex items-center justify-between gap-4 rounded-lg border p-4">
            <span>{t("contextCompress.sqzSwitch")}</span>
            <Switch checked={status.sqz_enabled} disabled={busy} onCheckedChange={on => void run(() => contextCompressApi.setSqz(on))} aria-label={t("contextCompress.sqzSwitch")} data-testid="sqz-toggle" />
          </label>}
          {!!status?.sqz_missing.length && <div className="text-sm text-muted-foreground" data-testid="sqz-missing">
            <p>{t("contextCompress.sqzMissing")}</p>
            <ul className="list-disc pl-5">{status.sqz_missing.map(item => <li key={item}>{item}</li>)}</ul>
          </div>}
          {card("sqz", sqzTiles, sqzChart)}
        </TabsContent>
        <TabsContent value="ctxmode" className="space-y-4">
          <p className="text-sm text-muted-foreground">{t("contextCompress.ctxDesc")}</p>
          {card("ctxmode", ctxTiles, contextSessionChart)}
        </TabsContent>
      </Tabs>
    </section>
  );
}
