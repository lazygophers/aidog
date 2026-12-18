// 首页（J2c / M 稿统一返工）：日期 + 着色大字标题 + 提醒胶囊 + 2×2 读数（环比小字）→ 流向图 → 额度同心环 + 今日花费预算条 → 最近请求 + 请求节律。
// 数据源（各区独立 catch）：今日统计 / 昨日同时段对比 / 平台列表 + 额度窗口水位 / 限频冷却 / 今日 hourly / 28 天 hourly / 流向 / 最近日志。
// 首字延迟中位 / 活跃客户端环比取 stats_query（ttft_p50_ms / available_clients）；后端无值时显示「—」，不拿别的数据顶替。
// 提醒 = alerts_summary；额度环 = quota_overview（每平台最紧窗口）；预算 = daily_budget_get，未设置回落平台每日美元手动预算之和。

import { useState, useEffect, useCallback, useMemo, type CSSProperties } from "react";
import { useTranslation } from "react-i18next";
import {
  trayConfigApi, platformApi, groupApi, statsApi, groupFlowApi, proxyLogApi, alertsApi, dailyBudgetApi, onProxyLogUpdated,
  type TodayStats, type Platform, type StatsBucket, type FlowRow, type ProxyLogSummary, type DimensionEntry,
  type StatsOverview, type PlatformErrorStatus, type AlertItem,
} from "../services/api";
import type { NavContext } from "../components/Sidebar";
import { formatNumber, formatInteger, formatMoney, formatPercent, formatDurationMs, formatClockTime } from "../utils/formatters";
import { useCountUp } from "../components/shared/useCountUp";
import { QuotaRings, type QuotaRingItem } from "./Home/QuotaRings";
import { BudgetBar } from "./Home/BudgetBar";
import { GettingStarted } from "./Home/GettingStarted";
import "./Home/home.css";
import { HomeFlowCard } from "./HomeFlowCard";
import { bucketMs } from "../components/charts/ticks";
import { clientLabel } from "../utils/clientLabel";
import { parseEstCodingPlan } from "../domains/platforms";
import { useDisplayCurrency } from "../utils/displayCurrency";
import { platformBalanceUsd, useBalanceCurrencies } from "../utils/balanceCurrency";

export const DIM_TOP_N = 8;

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


/** 环比增减：(cur - prev) / prev，prev 为 0 → null（无对比基准）。与统计页同口径。 */
export function deltaPct(cur: number, prev: number): number | null {
  return prev > 0 ? ((cur - prev) / prev) * 100 : null;
}

const DAY_MS = 86400000;
const GROUP_COLORS = ["var(--chart-3)", "var(--chart-1)", "var(--chart-2)", "var(--chart-4)"];
const groupColor = (key: string) => GROUP_COLORS[[...key].reduce((h, ch) => (h * 31 + ch.charCodeAt(0)) >>> 0, 7) % GROUP_COLORS.length];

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


/** 把含 \u0001[tone|]值\u0002 的译文拆成「文字 / 着色数值」片段（语序随语言，不拼接字符串）。
 *  tone：p 主色 / a 紫 / w 琥珀；缺省 p。 */
export function Hero({ text }: { text: string }) {
  const parts = text.split(/\u0001([^\u0002]*)\u0002/);
  return (
    <>{parts.map((p, i) => {
      if (i % 2 === 0) return <span key={i}>{p}</span>;
      const bar = p.indexOf("|");
      const tone = bar > 0 && bar <= 1 ? p.slice(0, bar) : "p";
      return <span key={i} className={tone}>{bar > 0 && bar <= 1 ? p.slice(bar + 1) : p}</span>;
    })}</>
  );
}

function Num({ v, fmt }: { v: number; fmt: (n: number) => string }) {
  return <>{fmt(useCountUp(v))}</>;
}

type Delta = { text: string; tone: "up" | "dn" } | null;
const mkDelta = (cur: number, prev: number, inverse = false): Delta => {
  const d = deltaPct(cur, prev);
  if (d === null || Math.abs(d) < 0.05) return null;
  const up = d > 0;
  return { text: `${up ? "↑" : "↓"} ${Math.abs(d).toFixed(1)}%`, tone: (inverse ? !up : up) ? "up" : "dn" };
};

function Reading({ id, name, children, unit, delta, deltaNone, title }: {
  id: string; name: string; children: React.ReactNode; unit?: string; delta?: Delta; deltaNone?: boolean; title?: string;
}) {
  return (
    <div data-testid={`home-read-${id}`}>
      <small>{name}</small>
      <div className="v">
        <span className="n">{children}</span>
        {unit && <u>{unit}</u>}
        {delta && <i className={delta.tone === "dn" ? "dn" : ""} data-testid={`home-delta-${id}`} title={title}>{delta.text}</i>}
        {!delta && deltaNone && <i className="nt" data-testid={`home-delta-${id}`}>—</i>}
      </div>
    </div>
  );
}

export function Home({ onNavigate }: { onNavigate: (id: string, context?: NavContext) => void }) {
  useDisplayCurrency();
  useBalanceCurrencies();
  const { t, i18n } = useTranslation();
  const [today, setToday] = useState<TodayStats | null>(null);
  const [, setPrev] = useState<StatsOverview | null>(null);
  const [todayBuckets, setTodayBuckets] = useState<StatsBucket[]>([]);
  const [platforms, setPlatforms] = useState<Platform[]>([]);
  const [groupCount, setGroupCount] = useState(0);
  const [cooling, setCooling] = useState<PlatformErrorStatus[]>([]);
  const [rhythmBuckets, setRhythmBuckets] = useState<StatsBucket[]>([]);
  const [flowRows, setFlowRows] = useState<FlowRow[]>([]);
  const [recent, setRecent] = useState<ProxyLogSummary[]>([]);
  const [alerts, setAlerts] = useState<AlertItem[]>([]);
  const [dailyBudgetSetting, setDailyBudgetSetting] = useState<number | null>(null);
  const [ttft, setTtft] = useState<number | null>(null);
  const [perMin, setPerMin] = useState<{ rpm: number; tpm: number }>({ rpm: 0, tpm: 0 });
  const [clientCounts, setClientCounts] = useState<{ cur: number; prev: number }>({ cur: 0, prev: 0 });
  const [loading, setLoading] = useState(true);
  const [updatedAt, setUpdatedAt] = useState(() => Date.now());

  const load = useCallback(async () => {
    const now = new Date();
    const todayStart = todayStartMs(now);
    await Promise.all([
      trayConfigApi.todayStats().then(setToday).catch(() => setToday(null)),
      platformApi.list().then(async ps => {
        setPlatforms(ps);
      }).catch(() => setPlatforms([])),
      groupApi.list().then(gs => setGroupCount(gs.length)).catch(() => setGroupCount(0)),
      alertsApi.summary().then(r => setAlerts(r.items)).catch(() => setAlerts([])),
      dailyBudgetApi.get().then(setDailyBudgetSetting).catch(() => setDailyBudgetSetting(null)),
      platformApi.errorStatus().then(setCooling).catch(() => setCooling([])),
      statsApi.query({ start: todayStart, end: now.getTime(), granularity: "hourly" })
        .then(r => {
          setTodayBuckets(r.buckets);
          setTtft(r.ttft_p50_ms ?? null);
          setClientCounts(c => ({ ...c, cur: r.available_clients?.length ?? 0 }));
        }).catch(() => { setTodayBuckets([]); setTtft(null); }),
      // RPM / TPM：最近 60 分钟 minute 桶求和 ÷ 60
      statsApi.query({ start: now.getTime() - 60 * 60 * 1000, end: now.getTime(), granularity: "minute" })
        .then(r => {
          const reqs = r.buckets.reduce((s, b) => s + b.total_requests, 0);
          const toks = r.buckets.reduce((s, b) => s + b.input_tokens + b.output_tokens + b.cache_tokens, 0);
          setPerMin({ rpm: reqs / 60, tpm: toks / 60 });
        }).catch(() => setPerMin({ rpm: 0, tpm: 0 })),
      // 昨日同时段（00:00 → 当前时刻 - 24h）：环比基准，与统计页上一周期同口径
      statsApi.query({ start: todayStart - DAY_MS, end: now.getTime() - DAY_MS, granularity: "hourly" })
        .then(r => { setPrev(r.overview ?? null); setClientCounts(c => ({ ...c, prev: r.available_clients?.length ?? 0 })); }).catch(() => setPrev(null)),
      proxyLogApi.listFiltered({}, 5, 0).then(p => setRecent(p.items.slice(0, 5))).catch(() => setRecent([])),
    ]);
    setUpdatedAt(Date.now());
    setLoading(false);
  }, []);
  const loadFlow = useCallback(() => groupFlowApi.flow("24h").then(setFlowRows).catch(() => setFlowRows([])), []);

  useEffect(() => {
    const now = Date.now();
    statsApi.query({ start: now - 28 * DAY_MS, end: now, granularity: "hourly" })
      .then(r => setRhythmBuckets(r.buckets)).catch(() => setRhythmBuckets([]));
  }, []);
  useEffect(() => { load(); }, [load]);
  useEffect(() => { loadFlow(); }, [loadFlow]);
  useEffect(() => onProxyLogUpdated(() => { load(); loadFlow(); }, 2000), [load, loadFlow]);

  const ungroupedLabel = t("platform.ungrouped", "Ungrouped platforms");
  const totalBalance = platforms.reduce((acc, p) => acc + platformBalanceUsd(p.id, p.est_balance_remaining || 0), 0);
  const platName = useMemo(() => new Map(platforms.map(p => [p.id, p.name])), [platforms]);

  const reqToday = today?.total_requests ?? 0;
  const okToday = todayBuckets.reduce((s, b) => s + b.success_count, 0);
  const totToday = todayBuckets.reduce((s, b) => s + b.total_requests, 0);
  const rate = totToday > 0 ? (okToday / totToday) * 100 : 0;
  const clients = new Set(flowRows.map(r => r.client).filter(Boolean)).size;
  const hasToday = !!today && (today.total_requests > 0 || today.cost > 0 || today.tokens > 0);
  const nowMs = updatedAt;

  // 限频冷却：429 且冷却未结束的平台（按平台去重，取最晚结束时刻）
  const limited = useMemo(() => {
    const m = new Map<number, number>();
    for (const e of cooling) {
      if (e.source !== "cooldown" || e.code !== 429 || !(e.until_ms && e.until_ms > nowMs)) continue;
      m.set(e.platform_id, Math.max(m.get(e.platform_id) ?? 0, e.until_ms));
    }
    return [...m.entries()].map(([id, until]) => ({ id, until, name: platName.get(id) ?? `#${id}` }));
  }, [cooling, nowMs, platName]);
  const enabledCount = platforms.filter(p => p.status === "enabled").length;
  const online = Math.max(0, enabledCount - limited.filter(l => platforms.find(p => p.id === l.id)?.status === "enabled").length);

  // 额度：coding plan 平台（est_coding_plan 由系统随用量维护，无需用户配置），取已用比例最高的档
  const quotaItems: (QuotaRingItem & { winKey: string })[] = useMemo(() => platforms.flatMap(p => {
    const tiers = (parseEstCodingPlan(p.est_coding_plan ?? "")?.tiers ?? [])
      .filter(tr => typeof tr.est_utilization === "number");
    if (tiers.length === 0) return [];
    const tier = tiers.reduce((a, b) => (b.est_utilization > a.est_utilization ? b : a));
    return [{
      id: `${p.id}:${tier.name}`, winKey: tier.name, name: p.name, window: tier.name,
      pct: Math.min(100, tier.est_utilization),
    }];
  }).sort((a, b) => b.pct - a.pct), [platforms]);

  // 每日预算 = 启用平台的「每日 · 美元」手动预算之和
  const manualBudget = useMemo(() => platforms.filter(p => p.status === "enabled")
    .reduce((s, p) => s + (p.manual_budgets ?? []).filter(b => b.enabled && b.unit === "usd" && b.kind === "daily").reduce((a, b) => a + b.amount, 0), 0), [platforms]);
  const dailyBudget = dailyBudgetSetting != null && dailyBudgetSetting > 0 ? dailyBudgetSetting : manualBudget;
  // 非「限频冷却」的其余提醒（熔断 / 额度窗口耗尽冷却 / 过期 / 自动禁用 / 高峰禁用）：限频冷却由 limited 胶囊、额度将尽由 home-alert-quota 胶囊表达，这里不重复。
  const otherAlerts = useMemo(() => alerts.filter(a => !(a.kind === "cooldown" && a.reason === "rate_limit") && a.kind !== "quota"), [alerts]);
  const cost = today?.cost ?? 0;
  const elapsedFrac = Math.max(0, Math.min(1, (nowMs - todayStartMs(new Date(nowMs))) / DAY_MS));
  const projected = elapsedFrac >= 1 / 24 && cost > 0 ? cost / elapsedFrac : null;

  const reqAnim = Math.round(useCountUp(reqToday));
  const mark = (tone: string, v: string) => `\u0001${tone}|${v}\u0002`;
  const heroText = (() => {
    const vals: Record<string, string> = {
      requests: mark("p", formatInteger(reqAnim)), rate: mark("p", formatPercent(rate)),
      online: mark("a", `${online}/${platforms.length}`), limited: mark("w", limited.slice(0, 2).map(l => l.name).join(" · ")),
    };
    return limited.length > 0 ? t("home.heroLimited", vals) : t("home.hero", vals);
  })();

  const lang = i18n.language || "en";
  const dateText = useMemo(() => new Intl.DateTimeFormat(lang, { month: "long", day: "numeric", weekday: "long" }).format(new Date(updatedAt)), [lang, updatedAt]);
  const clockText = useMemo(() => new Intl.DateTimeFormat(lang, { hour: "2-digit", minute: "2-digit", hour12: false }).format(new Date(updatedAt)), [lang, updatedAt]);

  const rhythm = useMemo(() => buildRhythm(rhythmBuckets), [rhythmBuckets]);
  const wdName = useMemo(() => {
    const f = new Intl.DateTimeFormat(lang, { weekday: /^(zh|ja)/.test(lang) ? "narrow" : "short" });
    return Array.from({ length: 7 }, (_, i) => f.format(new Date(2024, 0, 1 + i)));
  }, [lang]);
  const wdLong = useMemo(() => {
    const f = new Intl.DateTimeFormat(lang, { weekday: "short" });
    return Array.from({ length: 7 }, (_, i) => f.format(new Date(2024, 0, 1 + i)));
  }, [lang]);
  const maxLat = Math.max(1, ...recent.map(r => r.duration_ms));
  const rise = (i: number): CSSProperties => ({ ["--i" as string]: i });
  const topQuota = quotaItems[0];

  return (
    <div className="hm" data-testid="home-root">
      <div className="hm-hero hm-rise" style={rise(0)} data-testid="home-hero">
        <div style={{ minWidth: 0 }}>
          <div className="hm-date" data-testid="home-date">
            <span className="hm-dot pulse" />
            <span>{dateText} · {t("home.updated", { time: clockText })}</span>
          </div>
          <h1 className="hm-title" data-testid="home-hero-text">
            {loading ? "" : platforms.length === 0 ? t("home.noPlatforms", "No platform yet. Add one and AiDog can start forwarding requests.") : hasToday ? <Hero text={heroText} /> : t("home.noToday", "No requests today")}
          </h1>
          <div className="hm-alerts" data-testid="home-alerts">
            {limited.slice(0, 2).map(l => (
              <span key={l.id} className="hm-pill" data-testid="home-alert-limited">
                <i className="hm-dot warn" />
                <b>{t("home.alertLimited", { name: l.name })}</b>
                <span>{t("home.alertUntil", { time: formatClockTime(l.until).slice(0, 5) })}</span>
              </span>
            ))}
            {topQuota && topQuota.pct >= 50 && (
              <span className="hm-pill" data-testid="home-alert-quota">
                <i className="hm-dot warn" />
                <b>{t("home.alertQuota", { name: topQuota.name, window: topQuota.window, pct: `${Math.round(topQuota.pct)}%` })}</b>
              </span>
            )}
            {otherAlerts.slice(0, 2).map(a => (
              <span key={`${a.kind}:${a.platform_id}:${a.reason}`} className="hm-pill" data-testid="home-alert-other">
                <i className="hm-dot warn" />
                <b>{t(`home.alertKind.${a.kind}`, { name: a.platform_name })}</b>
                {a.until_ms > 0 && <span>{t("home.alertUntil", { time: formatClockTime(a.until_ms).slice(0, 5) })}</span>}
              </span>
            ))}
            {limited.length === 0 && otherAlerts.length === 0 && !(topQuota && topQuota.pct >= 50) && (
              <span className="hm-pill" data-testid="home-alert-empty"><span>—</span></span>
            )}
          </div>
        </div>
        <div className="hm-ro" data-testid="home-readings">
          <Reading id="rpm" name={t("home.rpm", "RPM")}>
            <Num v={perMin.rpm} fmt={n => formatNumber(Math.round(n))} />
          </Reading>
          <Reading id="tpm" name={t("home.tpm", "TPM")}>
            <Num v={perMin.tpm} fmt={n => formatNumber(Math.round(n))} />
          </Reading>
          <Reading id="clients" name={t("home.activeClients", "Active clients")} delta={mkDelta(clientCounts.cur, clientCounts.prev)} deltaNone title={t("home.vsYesterday", "vs same time yesterday")}>
            <Num v={clients} fmt={n => String(Math.round(n))} />
          </Reading>
          <Reading id="latency" name={t("home.ttft", "TTFT median")} unit="ms"><span data-testid="home-latency-value">{ttft != null ? Math.round(ttft) : "—"}</span></Reading>
        </div>
      </div>

      {!loading && <GettingStarted hasPlatform={platforms.length > 0} hasGroup={groupCount > 0} hasRequest={recent.length > 0} onNavigate={onNavigate} />}

      <div className="hm-sec hm-rise" style={rise(1)} data-testid="home-flow-row">
        <div className="hm-two flow">
          <div>
            <HomeFlowCard rows={flowRows} platforms={platforms} ungroupedLabel={ungroupedLabel} loading={loading} innerH={110} fit />
          </div>
          <div className="hm-side">
            <div data-testid="home-quota-card">
              <div className="hm-sec-h"><b>{t("home.quota", "Quota")}</b><span className="sub">{t("home.quotaSub", "Used share")}</span></div>
              <QuotaRings items={quotaItems} />
            </div>
            <div className="hm-spend" data-testid="home-strip">
              <div className="hm-sec-h"><b>{t("home.spend", "Spend")}</b><span className="sub" data-testid="home-budget-label">{t("home.budget", "Budget")} {dailyBudget > 0 ? formatMoney(dailyBudget) : "—"}</span></div>
              <div className="big">{hasToday ? <Num v={cost} fmt={formatMoney} /> : "--"}</div>
              <div className="sb">{hasToday ? `${t("home.tokens", "Token")} ${formatNumber(Math.round(today.tokens))}` : "--"}</div>
              <div className="sb">
                {[
                  dailyBudget > 0 ? t("home.budgetUsed", { pct: formatPercent(Math.min(999, (cost / dailyBudget) * 100)) }) : null,
                  projected != null ? t("home.budgetProjected", { v: formatMoney(projected) }) : null,
                  totalBalance > 0 ? `${t("home.totalBalance", "Total Balance")} ${formatMoney(totalBalance)}` : null,
                ].filter(Boolean).join(" · ") || "—"}
              </div>
              <BudgetBar cost={cost} budget={dailyBudget} />
            </div>
          </div>
        </div>
      </div>

      <div className="hm-sec hm-rise" style={{ ...rise(3), paddingBottom: 6 }}>
        <div className="hm-two recent">
          <div className="hm-tw" data-testid="home-recent">
            <div className="hm-sec-h">
              <b>{t("home.recent", "Recent requests")}</b>
              <span className="sub" style={{ display: "inline-flex", alignItems: "center", gap: 6 }}><i className="hm-dot pulse" />{t("home.recentLive", "Live")}</span>
              <span className="end"><button type="button" className="hm-link" onClick={() => onNavigate("logs")}>{t("home.recentAll", "All logs")} →</button></span>
            </div>
            {recent.length === 0 ? (
              <div className="hm-empty">{loading ? "" : t("home.recentEmpty", "No requests yet. Once a client sends a request through AiDog, it appears here with the platform it went to and what it cost.")}</div>
            ) : (
              <table className="hm-tbl" data-testid="home-recent-table">
                <thead>
                  <tr>
                    <th className="c-time">{t("home.recent.time", "Time")}</th>
                    <th className="c-cl">{t("home.recent.client", "Client")}</th>
                    <th className="c-gr">{t("home.recent.group", "Group")}</th>
                    <th>{t("home.recent.platform", "Platform")}</th>
                    <th>{t("home.recent.model", "Model")}</th>
                    <th className="c-st">{t("home.recent.status", "Status")}</th>
                    <th className="c-lat">{t("home.recent.latency", "Latency")}</th>
                  </tr>
                </thead>
                <tbody>
                  {recent.map(r => {
                    const chip = statusChip(r.status_code);
                    const ms = r.created_at < 1e12 ? r.created_at * 1000 : r.created_at;
                    const gk = r.group_key || ungroupedLabel;
                    const model = r.actual_model || r.model;
                    return (
                      <tr key={r.id} data-testid="home-recent-row" tabIndex={0} title={t("home.recentOpenHint", "Click to see this request in the logs")}
                        onClick={() => onNavigate("logs", { logId: r.id })}
                        onKeyDown={e => { if (e.key === "Enter") onNavigate("logs", { logId: r.id }); }}>
                        <td className="c-time mono">{formatClockTime(ms)}</td>
                        <td className="c-cl">{r.client ? clientLabel(t, r.client) : "-"}</td>
                        <td className="c-gr" data-testid="home-recent-group" title={gk}><i className="gs" style={{ background: groupColor(r.group_key) }} />{gk}</td>
                        <td title={platName.get(r.platform_id) ?? `#${r.platform_id}`}>{platName.get(r.platform_id) ?? `#${r.platform_id}`}</td>
                        <td className="mono" title={model}>{model}</td>
                        <td className="c-st"><span className="chip" data-testid="home-recent-status" title={r.status_code === 429 ? t("logs.blockedRateLimit", "Rate limited") : r.status_code === 499 ? t("logs.statusInterrupted", "Interrupted") : undefined} style={{ color: chip.fg, background: chip.bg }}>{r.status_code}</span></td>
                        <td className="c-lat mono"><span className="lat"><s data-testid="home-lat-bar" style={{ width: Math.max(3, Math.round((r.duration_ms / maxLat) * 36)) }} />{formatDurationMs(r.duration_ms)}</span></td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            )}
          </div>

          <div data-testid="home-rhythm">
            <div className="hm-sec-h"><b>{t("home.rhythm", "Request rhythm")}</b><span className="sub">{t("home.rhythmSub", "Hour × weekday · last 4 weeks")}</span></div>
            <div className="hm-heat" style={{ direction: "ltr" }}>
              {rhythm.grid.map((row, wd) => (
                <div key={wd} style={{ display: "contents" }}>
                  <span className="wd">{wdName[wd]}</span>
                  {row.map((v, h) => (
                    <span key={h} className="c" data-testid="home-rhythm-cell" data-value={v} title={`${wdLong[wd]} ${h}:00 · ${formatNumber(v)}`}
                      style={{ background: v > 0 && rhythm.max > 0 ? `color-mix(in srgb, var(--primary) ${Math.round(15 + 85 * (v / rhythm.max))}%, transparent)` : "var(--secondary)" }} />
                  ))}
                </div>
              ))}
              {[0, 6, 12, 18].map(h => <span key={h} className="hr" data-testid="home-rhythm-tick" style={{ gridColumn: `${h + 2} / span 6`, gridRow: 8 }}>{String(h).padStart(2, "0")}</span>)}
              {rhythm.window && <span className="win" data-testid="home-rhythm-window" style={{ gridColumn: `${rhythm.window[0] + 2} / ${rhythm.window[1] + 2}` }} />}
            </div>
            <div className="hm-trio">
              <div><small>{t("home.rhythmPeak", "Peak")}</small><b>{rhythm.max > 0 ? `${wdLong[rhythm.peak.wd]} ${String(rhythm.peak.hour).padStart(2, "0")}:00` : "--"}</b></div>
              <div><small>{t("home.rhythmWorkday", "Workday avg")}</small><b>{rhythm.max > 0 ? `${formatNumber(rhythm.workdayAvg)} / ${t("home.rhythmDay", "day")}` : "--"}</b></div>
              <div><small>{t("home.rhythmWindow", "Peak window")}</small><b>{rhythm.window ? `${rhythm.window[0]}–${rhythm.window[1]}` : "--"}</b></div>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
