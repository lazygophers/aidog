// 首页（J2c 重设计，批次 03）：状态大字 + 2×2 读数 → 整行流向图 → 花费条 → 最近请求 5 行 + 请求节律热力格。
// 数据源（各区独立 catch）：今日统计 / 平台列表 / 今日与 24h 与 28 天 hourly 统计 / 流向 / 最近日志。
// 缺数据源未实现：提醒条、额度同心环、预算与涨跌幅、首字延迟中位（现有 RPC 无对应聚合，见批次回报）。

import { useState, useEffect, useCallback, useMemo } from "react";
import { useTranslation } from "react-i18next";
import {
  proxyApi, trayConfigApi, platformApi, statsApi, groupFlowApi, proxyLogApi, onProxyLogUpdated,
  type TodayStats, type Platform, type StatsBucket, type FlowRow, type ProxyLogSummary, type DimensionEntry,
} from "../services/api";
import type { NavContext } from "../components/Sidebar";
import { formatNumber, formatInteger, formatMoney, formatPercent, formatDurationMs, formatClockTime } from "../utils/formatters";
import { writeText } from "../services/platform";
import { HomeFlowCard } from "./HomeFlowCard";
import { bucketMs } from "../components/charts/ticks";
import { clientLabel } from "../utils/clientLabel";
import { useDisplayCurrency } from "../utils/displayCurrency";
import { platformBalanceUsd, useBalanceCurrencies } from "../utils/balanceCurrency";

export const DIM_TOP_N = 8;
const DEFAULT_PORT = 7890;

/** 今日窗口起点（本地时区 00:00）：与 KPI 行 trayConfigApi.todayStats 同口径
 *  （Rust `stats_today.rs::local_today_hour_key` = 本地 "YYYY-MM-DD 00:00:00" 起算）。 */
export function todayStartMs(now = new Date()): number {
  const d = new Date(now);
  d.setHours(0, 0, 0, 0);
  return d.getTime();
}

// 维度行（模型 / 分组，home-model-stats spec §2）：tokens 降序前 DIM_TOP_N，
// 其余合并成一条「其它」行（分母不可加的比率在该行显 --）。
const dimTokens = (d: DimensionEntry) => d.input_tokens + d.output_tokens + d.cache_tokens;

export function buildDimRows(
  data: DimensionEntry[],
  /** 分组维度传入「未分组平台」标签：空 group_key 是真实语义，标出且不可点下钻。
   *  模型维度不传：空 model 行已被 Rust 过滤，这里再滤一道防旧内核。 */
  ungroupedLabel?: string,
): { rows: { name: string; d: DimensionEntry; other: boolean; unclickable: boolean }[]; total: number } {
  const named = ungroupedLabel
    ? data.map(d => (d.name ? d : { ...d, name: ungroupedLabel }))
    : data.filter(d => d.name !== "");
  const sorted = [...named].sort((a, b) => dimTokens(b) - dimTokens(a));
  const top = sorted.slice(0, DIM_TOP_N);
  const rest = sorted.slice(DIM_TOP_N);
  const rows = top.map(d => ({
    name: d.name,
    d,
    other: false,
    // 「未分组平台」行显示自己的名字，只是不可点（groupKey='' 到统计页等于不带筛选）。
    unclickable: d.name === ungroupedLabel,
  }));
  if (rest.length > 0) {
    rows.push({
      name: "",
      other: true,
      unclickable: true,
      d: rest.reduce((acc, d) => ({
        name: "",
        total_requests: acc.total_requests + d.total_requests,
        success_count: acc.success_count + d.success_count,
        input_tokens: acc.input_tokens + d.input_tokens,
        output_tokens: acc.output_tokens + d.output_tokens,
        cache_tokens: acc.cache_tokens + d.cache_tokens,
        cache_rate: 0,
        avg_duration_ms: 0,
        total_cost: acc.total_cost + d.total_cost,
      })),
    });
  }
  return { rows, total: sorted.reduce((s, d) => s + dimTokens(d), 0) };
}

// 面板色：直接引用主题 CSS 变量（J2c token，随浅 / 深色切换），不再持有第二份色值。
export const PANEL = {
  fg: "var(--foreground)",
  muted: "var(--muted-foreground)",
  s1: "var(--card)",
  s2: "var(--secondary)",
  line: "var(--border)",
  mono: "var(--font-mono)",
} as const;

export type PanelTokens = { -readonly [K in keyof typeof PANEL]: string };

/** 面板色（保留 hook 形态供 HomeFlowCard / HomeTrendChart 调用）。 */
export function usePanel(): PanelTokens {
  return PANEL;
}

/**
 * 数值序列 → 归一化 [x,y] 点集（KPI sparkline 用）：
 * y 按 min-max 缩放进 [pad, h-pad]（平坦序列落中线，不除零）；x 均分（单点居中）。
 */
export function normPoints(
  values: number[],
  w: number,
  h: number,
  pad = 2,
): Array<[number, number]> {
  if (values.length === 0) return [];
  const min = Math.min(...values);
  const max = Math.max(...values);
  const span = max - min;
  return values.map((v, i) => [
    values.length > 1 ? (i / (values.length - 1)) * w : w / 2,
    span > 0 ? pad + (1 - (v - min) / span) * (h - 2 * pad) : h / 2,
  ]);
}

const ptsToPolyline = (pts: Array<[number, number]>) =>
  pts.map(([x, y]) => `${x.toFixed(1)},${y.toFixed(1)}`).join(" ");

/** 行内 sparkline：viewBox 无填充折线（公共层无现成组件，最小 SVG 内联）。
 *  width 缺省占满父格（KPI 用）。 */
function Sparkline({
  values,
  color,
  width,
  marginTop = 8,
  className,
}: {
  values: number[];
  color: string;
  width?: number;
  marginTop?: number;
  className?: string;
}) {
  if (values.length < 2) return null;
  return (
    <svg
      className={className}
      viewBox="0 0 100 22"
      preserveAspectRatio="none"
      style={{ display: "block", marginTop, width: width ?? "100%", height: 22, flexShrink: 0 }}
    >
      <polyline
        points={ptsToPolyline(normPoints(values, 100, 22))}
        fill="none"
        stroke={color}
        strokeWidth={1.5}
        strokeLinejoin="round"
        strokeLinecap="round"
        vectorEffect="non-scaling-stroke"
      />
    </svg>
  );
}


/** 请求节律：28 天 hourly 桶 → 星期（周一起）× 小时 的请求数矩阵 + 峰值 / 工作日均值 / 高峰窗口。 */
export function buildRhythm(buckets: StatsBucket[]) {
  const grid: number[][] = Array.from({ length: 7 }, () => Array(24).fill(0));
  const days = new Set<string>();
  for (const b of buckets) {
    const ms = bucketMs(b.time_bucket);
    if (!Number.isFinite(ms)) continue;
    const d = new Date(ms);
    const wd = (d.getDay() + 6) % 7;
    grid[wd][d.getHours()] += b.total_requests;
    days.add(d.toDateString());
  }
  let max = 0, pk = { wd: 0, hour: 0 };
  grid.forEach((row, wd) => row.forEach((v, hour) => { if (v > max) { max = v; pk = { wd, hour }; } }));
  const hourSum = Array.from({ length: 24 }, (_, h) => grid.reduce((s, r) => s + r[h], 0));
  const hmax = Math.max(0, ...hourSum);
  const hot = hourSum.map((v, h) => (hmax > 0 && v >= hmax * 0.7 ? h : -1)).filter(h => h >= 0);
  const workTotal = grid.slice(0, 5).reduce((s, r) => s + r.reduce((a, v) => a + v, 0), 0);
  const workDays = Math.max(1, Math.round(days.size * 5 / 7));
  return { grid, max, peak: pk, workdayAvg: Math.round(workTotal / workDays), window: hot.length ? [hot[0], hot[hot.length - 1] + 1] as [number, number] : null };
}

const statusChip = (code: number) =>
  code >= 200 && code < 400 ? { fg: "var(--ok)", bg: "var(--ok-bg)" }
    : code === 429 ? { fg: "var(--warn)", bg: "var(--warn-bg)" }
      : { fg: "var(--err)", bg: "var(--err-bg)" };

const CARD = { fontSize: 14, color: "var(--muted-foreground)" } as const;
const label = { fontSize: 14, color: "var(--muted-foreground)" } as const;

function Reading({ id, name, value, unit }: { id: string; name: string; value: string; unit?: string }) {
  return (
    <div data-testid={`home-read-${id}`} style={{ padding: "6px 16px", minWidth: 0 }}>
      <div style={label}>{name}</div>
      <div style={{ fontFamily: "var(--font-display)", fontSize: 26, fontWeight: 600, lineHeight: 1.25, fontVariantNumeric: "tabular-nums", whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" }}>
        {value}{unit && <span style={{ ...CARD, marginInlineStart: 4 }}>{unit}</span>}
      </div>
    </div>
  );
}

/** 把含 {{x}} 的译文按占位符拆成「文字 / 高亮数值」片段（语序随语言，不拼接字符串）。 */
export function Hero({ text }: { text: string }) {
  const parts = text.split(/\u0001([^\u0002]*)\u0002/);
  return (
    <>{parts.map((p, i) => (i % 2 === 1
      ? <span key={i} style={{ color: "var(--primary)" }}>{p}</span>
      : <span key={i}>{p}</span>))}</>
  );
}

export function Home({ onNavigate }: { onNavigate: (id: string, context?: NavContext) => void }) {
  useDisplayCurrency();
  useBalanceCurrencies();
  const { t, i18n } = useTranslation();
  const [running, setRunning] = useState<boolean | null>(null);
  const [port, setPort] = useState<number>(DEFAULT_PORT);
  const [today, setToday] = useState<TodayStats | null>(null);
  const [todayBuckets, setTodayBuckets] = useState<StatsBucket[]>([]);
  const [platforms, setPlatforms] = useState<Platform[]>([]);
  const [trendBuckets, setTrendBuckets] = useState<StatsBucket[]>([]);
  const [rhythmBuckets, setRhythmBuckets] = useState<StatsBucket[]>([]);
  const [flowRows, setFlowRows] = useState<FlowRow[]>([]);
  const [recent, setRecent] = useState<ProxyLogSummary[]>([]);
  const [loading, setLoading] = useState(true);
  const [copied, setCopied] = useState(false);

  const load = useCallback(async () => {
    const now = new Date();
    const todayStart = todayStartMs(now);
    await Promise.all([
      trayConfigApi.todayStats().then(setToday).catch(() => setToday(null)),
      platformApi.list().then(setPlatforms).catch(() => setPlatforms([])),
      statsApi.query({ start: todayStart, end: now.getTime(), granularity: "hourly" })
        .then(r => setTodayBuckets(r.buckets)).catch(() => setTodayBuckets([])),
      statsApi.query({ start: now.getTime() - 24 * 3600 * 1000, end: now.getTime(), granularity: "hourly" })
        .then(r => setTrendBuckets(r.buckets)).catch(() => setTrendBuckets([])),
      proxyLogApi.listFiltered({}, 5, 0).then(p => setRecent(p.items.slice(0, 5))).catch(() => setRecent([])),
    ]);
    setLoading(false);
  }, []);
  const loadFlow = useCallback(() => groupFlowApi.flow("24h").then(setFlowRows).catch(() => setFlowRows([])), []);

  useEffect(() => {
    proxyApi.status().then(setRunning).catch(() => setRunning(null));
    proxyApi.getSettings().then(s => setPort(s.port)).catch(() => {});
    const now = Date.now();
    statsApi.query({ start: now - 28 * 24 * 3600 * 1000, end: now, granularity: "hourly" })
      .then(r => setRhythmBuckets(r.buckets)).catch(() => setRhythmBuckets([]));
  }, []);
  useEffect(() => { load(); }, [load]);
  useEffect(() => { loadFlow(); }, [loadFlow]);
  useEffect(() => onProxyLogUpdated(() => { load(); loadFlow(); }), [load, loadFlow]);

  const proxyBaseUrl = `http://127.0.0.1:${port}/proxy`;
  const copyUrl = useCallback(() => {
    writeText(proxyBaseUrl).then(() => { setCopied(true); window.setTimeout(() => setCopied(false), 1500); }).catch(() => {});
  }, [proxyBaseUrl]);

  const ungroupedLabel = t("platform.ungrouped", "Ungrouped platforms");
  const totalBalance = platforms.reduce((acc, p) => acc + platformBalanceUsd(p.id, p.est_balance_remaining || 0), 0);
  const costSeries = trendBuckets.map(b => b.total_cost);
  const platName = useMemo(() => new Map(platforms.map(p => [p.id, p.name])), [platforms]);
  const enabled = platforms.filter(p => p.status === "enabled").length;

  const reqToday = today?.total_requests ?? 0;
  const okToday = todayBuckets.reduce((s, b) => s + b.success_count, 0);
  const totToday = todayBuckets.reduce((s, b) => s + b.total_requests, 0);
  const rate = totToday > 0 ? (okToday / totToday) * 100 : 0;
  const avgMs = totToday > 0 ? todayBuckets.reduce((s, b) => s + b.avg_duration_ms * b.total_requests, 0) / totToday : 0;
  const clients = new Set(flowRows.map(r => r.client).filter(Boolean)).size;
  const hasToday = !!today && (today.total_requests > 0 || today.cost > 0 || today.tokens > 0);

  const statusText = running == null ? t("home.statusUnknown", "Unknown") : running ? t("home.statusRunning", "Running") : t("home.statusStopped", "Stopped");
  const mark = (k: string) => `\u0001${k}\u0002`;
  const heroParts = (() => {
    const raw = t("home.hero", "Forwarded {{requests}} requests today, success rate {{rate}}, {{online}} of {{total}} platforms enabled.", {
      requests: mark("1"), rate: mark("2"), online: mark("3"), total: mark("4"),
    });
    const vals: Record<string, string> = { "1": formatInteger(reqToday), "2": formatPercent(rate), "3": String(enabled), "4": String(platforms.length) };
    return raw.replace(/\u0001(\w+)\u0002/g, (_m, k) => `\u0001${vals[k] ?? ""}\u0002`);
  })();

  const footChips = useMemo(
    () => [
      { label: t("home.addPlatform", "Add Platform"), kbd: "⌘N", key: "n", run: () => onNavigate("platforms") },
      { label: t("home.viewStats", "View Stats"), kbd: "⌘S", key: "s", run: () => onNavigate("stats") },
      { label: t("home.viewLogs", "View Logs"), kbd: "⌘L", key: "l", run: () => onNavigate("logs") },
      { label: t("home.copyBaseUrl", "Copy Proxy URL"), kbd: "⌘C", key: "c", run: copyUrl },
    ],
    [t, onNavigate, copyUrl],
  );
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.altKey || !(e.metaKey || e.ctrlKey)) return;
      const k = e.key.toLowerCase();
      if (!/^[a-z]$/.test(k)) return;
      const el = e.target as HTMLElement | null;
      if (el && (el.tagName === "INPUT" || el.tagName === "TEXTAREA" || el.tagName === "SELECT" || el.isContentEditable)) return;
      const chip = footChips.find(c => c.key === k);
      if (!chip) return;
      e.preventDefault();
      chip.run();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [footChips]);

  const rhythm = useMemo(() => buildRhythm(rhythmBuckets), [rhythmBuckets]);
  const wdName = useMemo(() => {
    const f = new Intl.DateTimeFormat(i18n.language || "en", { weekday: "short" });
    return Array.from({ length: 7 }, (_, i) => f.format(new Date(2024, 0, 1 + i)));
  }, [i18n.language]);

  const section = { padding: "14px 20px", borderTop: "1px solid var(--border)" } as const;

  return (
    <div data-testid="home-root" style={{ display: "flex", flexDirection: "column", width: "100%" }}>
      <div style={{ background: "var(--card)", border: "1px solid var(--border)", borderRadius: "var(--radius-lg)", overflow: "hidden", boxShadow: "var(--shadow-sm)" }}>
        {/* 首屏：渐变只铺顶部 */}
        <div data-testid="home-hero" style={{ padding: "12px 20px 10px", background: "linear-gradient(135deg, color-mix(in srgb, var(--hero-1) 45%, transparent), color-mix(in srgb, var(--hero-2) 45%, transparent) 55%, color-mix(in srgb, var(--hero-3) 45%, transparent))" }}>
          <div style={{ display: "flex", alignItems: "center", gap: 10, flexWrap: "wrap", marginBottom: 4 }}>
            <span data-testid="home-status-dot" style={{ width: 10, height: 10, borderRadius: "50%", flexShrink: 0, background: running ? "var(--ok)" : "var(--muted-foreground)", boxShadow: running ? "0 0 0 4px color-mix(in srgb, var(--ok) 20%, transparent)" : "none" }} />
            <span style={{ fontWeight: 600, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis", minWidth: 0 }}>
              {t("home.proxyStatus", "Proxy Service")} {statusText} · {t("home.port", "Port")} {port}
            </span>
            <span style={{ marginInlineStart: "auto", display: "flex", gap: 6, flexWrap: "wrap" }}>
              <button type="button" className="cmd-kb" title={t("home.copyBaseUrlTitle", "Copy proxy base_url")} onClick={copyUrl}>
                <span className="k">⌘C</span>{copied ? "✓" : t("home.copyBaseUrl", "Copy Proxy URL")}
              </button>
              {footChips.filter(c => c.key !== "c").map(c => (
                <button key={c.kbd} type="button" className="cmd-kb" onClick={c.run}>{c.label} <span className="k">{c.kbd}</span></button>
              ))}
            </span>
          </div>
          <div style={{ display: "flex", gap: 20, flexWrap: "wrap", alignItems: "stretch" }}>
            <h1 data-testid="home-hero-text" style={{ flex: "1 1 420px", minWidth: 0, margin: 0, alignSelf: "center", fontFamily: "var(--font-display)", fontSize: "clamp(24px, 2.4vw, 34px)", lineHeight: 1.2, fontWeight: 600 }}>
              {hasToday ? <Hero text={heroParts} /> : (loading ? "" : t("home.noToday", "No requests today"))}
            </h1>
            <div data-testid="home-readings" style={{ flex: "0 1 400px", display: "grid", gridTemplateColumns: "1fr 1fr", background: "color-mix(in srgb, var(--card) 70%, transparent)", border: "1px solid var(--border)", borderRadius: 14 }}>
              <Reading id="tokens" name={t("home.tokens", "Token")} value={hasToday ? formatNumber(today!.tokens) : "--"} />
              <Reading id="cost" name={t("home.cost", "Cost")} value={hasToday ? formatMoney(today!.cost) : "--"} />
              <Reading id="clients" name={t("home.activeClients", "Active clients")} value={String(clients)} />
              <Reading id="latency" name={t("home.avgLatency", "Avg latency")} value={totToday > 0 ? formatDurationMs(avgMs) : "--"} />
            </div>
          </div>
        </div>

        {/* 整行流向图 */}
        <div data-testid="home-flow-row" style={{ ...section, paddingInline: 12, overflowX: "auto" }}>
          <HomeFlowCard rows={flowRows} platforms={platforms} ungroupedLabel={ungroupedLabel} loading={loading} innerH={140} />
        </div>

        {/* 图下一条：花费 + 总余额 + 24h 花费走势 */}
        <div data-testid="home-strip" style={{ ...section, display: "flex", alignItems: "center", gap: 24, flexWrap: "wrap", paddingBlock: 6 }}>
          <span style={{ fontWeight: 600 }}>{t("home.spend", "Spend")}</span>
          <span style={label}>{t("home.spendToday", "Today")}</span>
          <b style={{ fontFamily: "var(--font-display)", fontSize: 22, fontVariantNumeric: "tabular-nums" }}>{hasToday ? formatMoney(today!.cost) : "--"}</b>
          {totalBalance > 0 && (
            <>
              <span style={label}>{t("home.totalBalance", "Total Balance")}</span>
              <b style={{ fontFamily: "var(--font-mono)", fontVariantNumeric: "tabular-nums" }}>{formatMoney(totalBalance)}</b>
            </>
          )}
          <span style={{ flex: "1 1 160px", minWidth: 120, maxWidth: 420, marginInlineStart: "auto" }}>
            <Sparkline values={costSeries} color="var(--chart-1)" marginTop={0} />
          </span>
          <span style={label}>{t("home.spendTrend", "Last 24 h")}</span>
        </div>

        {/* 最近请求 + 节律 */}
        <div style={{ ...section, display: "flex", gap: 20, flexWrap: "wrap", paddingBlock: 8 }}>
          <div data-testid="home-recent" style={{ flex: "3 1 560px", minWidth: 0, overflowX: "auto" }}>
            <div style={{ display: "flex", alignItems: "baseline", gap: 10, marginBottom: 4 }}>
              <b>{t("home.recent", "Recent requests")}</b>
              <button type="button" onClick={() => onNavigate("logs")} style={{ all: "unset", cursor: "pointer", marginInlineStart: "auto", color: "var(--primary)", fontSize: 14 }}>
                {t("home.recentAll", "All logs")} →
              </button>
            </div>
            {recent.length === 0 ? (
              <div style={label}>{loading ? "" : t("home.noToday", "No requests today")}</div>
            ) : (
              <table style={{ width: "100%", borderCollapse: "collapse", fontSize: 14 }}>
                <thead>
                  <tr style={{ color: "var(--muted-foreground)", textAlign: "start" }}>
                    {["time", "client", "group", "platform", "model", "status", "latency"].map(c => (
                      <th key={c} style={{ fontWeight: 400, textAlign: "start", padding: "2px 8px 2px 0", whiteSpace: "nowrap" }}>{t(`home.recent.${c}`, c)}</th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {recent.map(r => {
                    const chip = statusChip(r.status_code);
                    const ms = r.created_at < 1e12 ? r.created_at * 1000 : r.created_at;
                    return (
                      <tr key={r.id} data-testid="home-recent-row" style={{ borderTop: "1px solid var(--border)" }}>
                        <td style={{ fontFamily: "var(--font-mono)", padding: "3px 8px 3px 0", whiteSpace: "nowrap" }}>{formatClockTime(ms)}</td>
                        <td style={{ padding: "3px 8px 3px 0", whiteSpace: "nowrap" }}>{r.client ? clientLabel(t, r.client) : "-"}</td>
                        <td style={{ padding: "3px 8px 3px 0", whiteSpace: "nowrap", maxWidth: 110, overflow: "hidden", textOverflow: "ellipsis" }}>{r.group_key || ungroupedLabel}</td>
                        <td style={{ padding: "3px 8px 3px 0", whiteSpace: "nowrap", maxWidth: 120, overflow: "hidden", textOverflow: "ellipsis" }}>{platName.get(r.platform_id) ?? `#${r.platform_id}`}</td>
                        <td style={{ fontFamily: "var(--font-mono)", padding: "3px 8px 3px 0", whiteSpace: "nowrap", maxWidth: 160, overflow: "hidden", textOverflow: "ellipsis" }} title={r.actual_model || r.model}>{r.actual_model || r.model}</td>
                        <td style={{ padding: "3px 8px 3px 0" }}>
                          <span style={{ fontFamily: "var(--font-mono)", padding: "1px 7px", borderRadius: 6, color: chip.fg, background: chip.bg }}>{r.status_code}</span>
                        </td>
                        <td style={{ fontFamily: "var(--font-mono)", whiteSpace: "nowrap", textAlign: "end" }}>{formatDurationMs(r.duration_ms)}</td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            )}
          </div>

          <div data-testid="home-rhythm" style={{ flex: "2 1 300px", minWidth: 0 }}>
            <div style={{ display: "flex", alignItems: "baseline", gap: 10, marginBottom: 6, flexWrap: "wrap" }}>
              <b>{t("home.rhythm", "Request rhythm")}</b>
              <span style={label}>{t("home.rhythmSub", "Hour × weekday · last 4 weeks")}</span>
            </div>
            <div style={{ display: "grid", gridTemplateColumns: "auto repeat(24, minmax(0, 1fr))", gap: 2, alignItems: "center" }}>
              {rhythm.grid.map((row, wd) => (
                <div key={wd} style={{ display: "contents" }}>
                  <span style={{ ...label, paddingInlineEnd: 4 }}>{wdName[wd]}</span>
                  {row.map((v, h) => (
                    <span key={h} data-testid="home-rhythm-cell" data-value={v} title={`${wdName[wd]} ${h}:00 · ${formatNumber(v)}`}
                      style={{ height: 12, borderRadius: 3, background: v > 0 && rhythm.max > 0 ? `color-mix(in srgb, var(--chart-1) ${Math.round(15 + 85 * (v / rhythm.max))}%, transparent)` : "var(--secondary)" }} />
                  ))}
                </div>
              ))}
            </div>
            <div style={{ display: "flex", gap: 20, marginTop: 8, flexWrap: "wrap" }}>
              <div><div style={label}>{t("home.rhythmPeak", "Peak")}</div><b>{rhythm.max > 0 ? `${wdName[rhythm.peak.wd]} ${String(rhythm.peak.hour).padStart(2, "0")}:00` : "--"}</b></div>
              <div><div style={label}>{t("home.rhythmWorkday", "Workday avg")}</div><b>{rhythm.max > 0 ? `${formatNumber(rhythm.workdayAvg)} / ${t("home.rhythmDay", "day")}` : "--"}</b></div>
              <div><div style={label}>{t("home.rhythmWindow", "Peak window")}</div><b>{rhythm.window ? `${rhythm.window[0]}–${rhythm.window[1]}` : "--"}</b></div>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
