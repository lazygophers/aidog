import { useState, useEffect, useCallback, useMemo } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import {
  statsApi,
  groupDetailApi,
  platformApi,
  sessionApi,
  onProxyLogUpdated,
  type StatsResult,
  type StatsQuery,
  type StatsOverview,
  type StatsBucket,
  type StatsSeries,
  type GroupDetail,
  type Platform,
  type QuotaSnapshot,
  type DimensionEntry,
  type ScatterHistogram,
  type SessionStats,
} from "../services/api";
import type { NavContext } from "../components/Sidebar";
import { formatNumber, formatInteger, formatMoney, formatPercent, successRate } from "../utils/formatters";
import { InsightPage, PageHead, Seg, Readouts, SectionHead, ShareBar, Pager, FloatNotice, TableWrap, HeadBtn, MoreMenu, Ico, compactParts, type MoreItem, type Readout } from "../components/stats/insight";
import { TrendChart } from "../components/stats/TrendChart";
import { buildResumeCommand } from "../domains/groups";
import { getProtocolSearchTermsMap } from "../domains/platforms/defaults";
import { ClientFilterSelect } from "../components/stats/ClientFilterSelect";
import {
  successRateLevel,
  costLevel,
  levelColor,
  FilterDropdown,
} from "../components/shared";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { DonutChart, LineChart, HourHeatmap, DimensionHeatmap, GaugeChart, ScatterChart, bucketMs, formatTimeTick, seriesColor, type GaugeTrendPoint } from "@/components/charts";
import type { ChartConfig } from "@/components/ui/chart";
import { useDisplayCurrency } from "../utils/displayCurrency";
import { subscribeTopic, type WsStatus } from "../services/transport";
import { useWorkbenchPlugins } from "../utils/workbenchPlugins";
import { usePageTab } from "../utils/pageTabs";

// 桶解析已收编公共层（charts/ticks.ts）；re-export 维持 Stats.test.ts 既有导入路径。
export { bucketMs };

type TimePreset = "today" | "7d" | "14d" | "30d";

function getTimeRange(preset: TimePreset): { start: number; end: number } {
  const now = new Date();
  const ms = (d: Date) => d.getTime();
  switch (preset) {
    case "today": {
      const s = new Date(now); s.setHours(0, 0, 0, 0);
      return { start: ms(s), end: ms(now) };
    }
    case "7d": {
      const s = new Date(now); s.setDate(s.getDate() - 7);
      return { start: ms(s), end: ms(now) };
    }
    case "14d": {
      const s = new Date(now); s.setDate(s.getDate() - 14);
      return { start: ms(s), end: ms(now) };
    }
    case "30d": {
      const s = new Date(now); s.setDate(s.getDate() - 30);
      return { start: ms(s), end: ms(now) };
    }
  }
}

// ── 上一等长周期：把当前 [start,end] 整体往前平移一个窗口长度 ──
function previousRange(start: number, end: number): { start: number; end: number } {
  const span = end - start;
  return { start: start - span, end: start };
}

// ── 环比增减：(cur - prev) / prev，prev 为 0 时返回 null（无对比基准） ──
function delta(cur: number, prev: number): number | null {
  if (!(prev > 0)) return null;
  return ((cur - prev) / prev) * 100;
}

// ── 主图区五 tab（spec C1 + magpie 票 09）：时间序列 / 占比 / 密度 / 配额 / 会话 ──
type StatsTab = "trend" | "share" | "density" | "quota" | "sessions";
const TABS: { id: StatsTab; key: string }[] = [
  { id: "trend", key: "stats.tabTrend" },
  { id: "share", key: "stats.tabShare" },
  { id: "density", key: "stats.tabDensity" },
  { id: "quota", key: "stats.tabQuota" },
  { id: "sessions", key: "stats.tabSessions" },
];

// time_bucket 串 → ms 见公共层 bucketMs（charts/ticks.ts，本文件顶部 re-export）。

export interface TrendChartData {
  config: ChartConfig;
  rows: Record<string, unknown>[];
  multi: boolean;
}

const reqSum = (bs: StatsBucket[]) => bs.reduce((s, b) => s + b.total_requests, 0);

// ── 会话 tab 扩维（2026-11-21 日志统计-会话列表）──
// 活跃会话窗口：末条请求距今 < 5 分钟（N=5 拍板定值）
const ACTIVE_WINDOW_MS = 5 * 60_000;

// sessions topic 事件载荷（与 Rust `gateway::proxy::log::session_event_payload` 同形；
// 字段缺省兜底旧内核无事件 / 部分字段）
interface SessionsEvent {
  session_key: string;
  group_key?: string;
  client?: string;
  session_id?: string;
  input_tokens?: number;
  output_tokens?: number;
  cache_tokens?: number;
  est_cost?: number;
  ts?: number;
  request_id?: string;
}

// 会话行徽标（分组 / 客户端 / 活跃）：字号 14（check:font-size 下限），空心胶囊
function SessionChip({ children }: { children: React.ReactNode }) {
  return (
    <span style={{ fontSize: 14, lineHeight: "18px", padding: "1px 8px", borderRadius: 999, border: "1px solid var(--border)", color: "var(--text-secondary)", whiteSpace: "nowrap", display: "inline-block" }}>
      {children}
    </span>
  );
}

// 活跃会话实时 token 速度流图：LineChart mini（去轴 / 卡 / 网格），纵轴 = 窗口内累计 token
function SessionSpeedSpark({ points, label }: { points: { ts: number; tokens: number }[]; label: string }) {
  const data = useMemo(() => {
    let sum = 0;
    return points.map((p) => ({ x: p.ts, tokens: (sum += p.tokens) }));
  }, [points]);
  const config: ChartConfig = { tokens: { label } };
  return (
    <div data-testid="session-speed" style={{ width: 96 }}>
      <LineChart mini config={config} data={data} height={28} />
    </div>
  );
}

// 时间序列 tab 数据：series_by 多序列 → 合并宽表（键 s0.. 安全 CSS 变量名，按总量降序 → 主琥珀线 = 最大维度值）；
// series 空 / 单序列（未传 series_by 的旧后端、单维度）→ buckets 总量单序列。
export function buildTrendChartData(
  buckets: StatsBucket[],
  series: StatsSeries[],
  singleLabel: string,
): TrendChartData {
  if (series.length > 1) {
    const ordered = [...series].sort((a, b) => reqSum(b.buckets) - reqSum(a.buckets));
    const rowMap = new Map<string, Record<string, unknown>>();
    ordered.forEach((s, i) => {
      for (const b of s.buckets) {
        let row = rowMap.get(b.time_bucket);
        if (!row) {
          row = { x: bucketMs(b.time_bucket) };
          rowMap.set(b.time_bucket, row);
        }
        row[`s${i}`] = b.total_requests;
      }
    });
    const rows = [...rowMap.values()].sort((a, b) => (a.x as number) - (b.x as number));
    const config: ChartConfig = Object.fromEntries(ordered.map((s, i) => [`s${i}`, { label: s.name }]));
    return { config, rows, multi: true };
  }
  return {
    config: { v: { label: singleLabel } },
    rows: buckets.map((b) => ({ x: bucketMs(b.time_bucket), v: b.total_requests })),
    multi: false,
  };
}

// 密度 tab：hourly/minute 桶 → (星期 getDay 0=周日, 小时) 请求量聚合（HourHeatmap 格式）。
// daily 桶无小时信息不入格（调用方喂 hourly 粒度数据，诚实不摊假）。
export function buildHeatCells(buckets: StatsBucket[]): { day: number; hour: number; value: number }[] {
  const m = new Map<number, number>();
  for (const b of buckets) {
    if (!b.time_bucket.includes(" ")) continue;
    const d = new Date(b.time_bucket.replace(" ", "T"));
    if (Number.isNaN(d.getTime())) continue;
    const k = d.getDay() * 24 + d.getHours();
    m.set(k, (m.get(k) ?? 0) + b.total_requests);
  }
  return [...m].map(([k, value]) => ({ day: Math.floor(k / 24), hour: k % 24, value }));
}

// 维度×日格子（占比 tab 维度热力，#39）：series 逐桶按本地日聚合（hourly/minute 桶摊入当日，
// daily 桶本身就是日）。行取总量降序 topN（D3 LIMIT 50 全画则行图过高，热力看头部维度）。
export function buildDimensionDayCells(
  series: StatsSeries[],
  topN = 8,
): { name: string; day: number; value: number }[] {
  const ordered = [...series].sort((a, b) => reqSum(b.buckets) - reqSum(a.buckets)).slice(0, topN);
  return ordered.flatMap((s) => {
    const perDay = new Map<number, number>();
    for (const b of s.buckets) {
      const ms = bucketMs(b.time_bucket);
      if (Number.isNaN(ms)) continue;
      const day = new Date(ms).setHours(0, 0, 0, 0);
      perDay.set(day, (perDay.get(day) ?? 0) + b.total_requests);
    }
    return [...perDay].map(([day, value]) => ({ name: s.name, day, value }));
  });
}

// ── 配额 tab：快照序列 → 每平台仪表盘数据（T10 / #40）──
// current = 该平台最新快照余额；peak = 窗口内峰值余额（快照无总量字段，仪表盘 fraction
// 语义 = 当前 / 峰值）；trend = fraction 序列（GaugeTrendPoint.at 为 Unix 秒）。
// 按当前余额降序（主平台排前）；peak ≤ 0 的组剔除（喂 GaugeChart 也是空态，不如不出卡）。
export interface QuotaGauge {
  platformId: number;
  current: number;
  peak: number;
  trend: GaugeTrendPoint[];
}

export function buildQuotaGauges(snaps: QuotaSnapshot[]): QuotaGauge[] {
  const byPlatform = new Map<number, QuotaSnapshot[]>();
  for (const s of snaps) {
    const arr = byPlatform.get(s.platform_id);
    if (arr) arr.push(s);
    else byPlatform.set(s.platform_id, [s]);
  }
  const gauges: QuotaGauge[] = [];
  for (const [platformId, arr] of byPlatform) {
    // 后端按 created_at 升序返回；仍显式排序一次，纯函数不依赖调用侧约定
    arr.sort((a, b) => a.created_at - b.created_at);
    const peak = Math.max(...arr.map((s) => s.est_balance_remaining));
    if (!(peak > 0)) continue;
    gauges.push({
      platformId,
      current: arr[arr.length - 1].est_balance_remaining,
      peak,
      trend: arr.map((s) => ({ at: Math.floor(s.created_at / 1000), fraction: s.est_balance_remaining / peak })),
    });
  }
  return gauges.sort((a, b) => b.current - a.current);
}

// ── 粒度可读标注（趋势图右上角；auto 降级时加「（自动）」后缀让用户知情） ──
function granLabel(g: StatsQuery["granularity"], auto: boolean, t: TFunction): string {
  const base =
    g === "minute" ? t("stats.granMinute", "1 min")
      : g === "5min" ? t("stats.gran5min", "5 min")
        : g === "hourly" ? t("stats.granHourly", "Hourly")
          : t("stats.granDaily", "Daily");
  return auto ? t("stats.granAuto", "{{g}} (auto)", { g: base }) : base;
}

// ── 小箭头 SVG（环比方向 / 排序指示），就地渲染避免改动 shared icons ──
function ArrowUp({ size = 11, color = "currentColor" }: { size?: number; color?: string }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke={color} strokeWidth={3}
      strokeLinecap="round" strokeLinejoin="round" style={{ flexShrink: 0 }}>
      <path d="M12 19V5M5 12l7-7 7 7" />
    </svg>
  );
}
function ArrowDown({ size = 11, color = "currentColor" }: { size?: number; color?: string }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke={color} strokeWidth={3}
      strokeLinecap="round" strokeLinejoin="round" style={{ flexShrink: 0 }}>
      <path d="M12 5v14M19 12l-7 7-7-7" />
    </svg>
  );
}

// ── 排序 ──
type SortKey =
  | "name" | "total_requests" | "success_count" | "success_rate" | "input_tokens"
  | "output_tokens" | "cache_tokens" | "total_tokens" | "cache_rate" | "avg_duration_ms" | "total_cost";
type SortDir = "asc" | "desc";

// 维度行排序取值：success_rate 为派生值（后端无此字段），其余直取列
export function dimSortValue(d: DimensionEntry, key: Exclude<SortKey, "name">): number {
  if (key === "total_tokens") return d.input_tokens + d.output_tokens + d.cache_tokens;
  return key === "success_rate" ? successRate(d.success_count, d.total_requests) : d[key];
}

const PAGE_SIZE = 50;

export function Stats({ initialFilter, onNavigate }: { initialFilter?: { platformId?: number; platformName?: string; groupId?: string; groupKey?: string; model?: string }; onNavigate?: (id: string, context?: NavContext) => void }) {
  useDisplayCurrency();
  const { t } = useTranslation();
  const [data, setData] = useState<StatsResult | null>(null);
  const [prevOverview, setPrevOverview] = useState<StatsOverview | null>(null);
  const [prevTtft, setPrevTtft] = useState<number | null>(null);
  // 上一周期逐桶请求量（趋势图虚线）：today 取昨日全天，其余取上一等长窗口
  const [prevBuckets, setPrevBuckets] = useState<StatsBucket[]>([]);
  const [loading, setLoading] = useState(true);
  const [preset, setPreset] = useState<TimePreset>("today");
  const [granularity, setGranularity] = useState<"daily" | "hourly">("hourly");
  // 自动降级实际生效的粒度（auto 时 ≠ 用户所选 granularity），用于趋势图渲染 + UI 标注
  const [effectiveGran, setEffectiveGran] = useState<StatsQuery["granularity"]>("hourly");
  // 切 preset 联动粒度：today→hourly（24 点），7d/30d→daily；手动 select 仍可覆盖
  const changePreset = (p: TimePreset) => {
    setPreset(p);
    setGranularity(p === "today" ? "hourly" : "daily");
  };
  const [groupBy, setGroupBy] = useState<"platform" | "model" | "group" | "client">("platform");
  // 时间序列拆分维度：独立于全页 groupBy（占比/排行/热力仍跟 groupBy）；「总计」不传 series_by，
  // 后端返空 series → buildTrendChartData 回落 buckets 总量单线。默认总计，不持久化（2026-09-27 拍板）。
  const [trendBy, setTrendBy] = useState<"total" | "platform" | "model" | "group">("platform");
  const [filterGroup, setFilterGroup] = useState(initialFilter?.groupKey ?? "");
  // 模型筛选也吃导航上下文（首页「按模型」行下钻，home-model-stats spec §3）。
  const [filterModel, setFilterModel] = useState(initialFilter?.model ?? "");
  const [filterPlatform, setFilterPlatform] = useState(initialFilter?.platformId ? String(initialFilter.platformId) : "");
  // 仅 Coding Plan 平台筛选（spec B3）：true → 后端 filter_coding_plan=true
  const [filterCodingPlan, setFilterCodingPlan] = useState(false);
  // 客户端筛选（issue #66）：多选，空数组 = 全部；选项来自后端窗口内实际出现的客户端码
  const [filterClients, setFilterClients] = useState<string[]>([]);
  // 空态区分「从没有数据」与「被筛选掉」：任一筛选生效时给「清除筛选」。
  const statsFiltered = !!(filterGroup || filterModel || filterPlatform || filterCodingPlan || filterClients.length > 0);
  const clearStatsFilters = () => { setFilterGroup(""); setFilterModel(""); setFilterPlatform(""); setFilterCodingPlan(false); setFilterClients([]); };
  const [groups, setGroups] = useState<GroupDetail[]>([]);
  const [platforms, setPlatforms] = useState<Platform[]>([]);
  // 协议搜索词（registry name 全 locale + keywords）：平台筛选下拉跨语言搜索用
  const [protocolTerms, setProtocolTerms] = useState<Partial<Record<string, string[]>>>({});
  useEffect(() => {
    let cancelled = false;
    getProtocolSearchTermsMap().then(m => { if (!cancelled) setProtocolTerms(m); }).catch(console.error);
    return () => { cancelled = true; };
  }, []);

  // 维度表排序 / 分页
  const [sortKey, setSortKey] = useState<SortKey>("total_requests");
  const [sortDir, setSortDir] = useState<SortDir>("desc");
  const [page, setPage] = useState(0);

  // 四 tab（spec C1）：本地 state 切主图区，筛选条/Overview 卡/维度表不受影响
  const pageTab = usePageTab("stats");
  const activeTab = pageTab.tab as StatsTab;
  const setActiveTab = (id: StatsTab) => pageTab.setTab(id);
  const [{ sessions: sessionsPlugin }] = useWorkbenchPlugins("sessions");
  const tabs = TABS.filter(({ id }) => id !== "sessions" || sessionsPlugin !== false);
  // 停用时落在 sessions 深链 → 回默认 tab。
  useEffect(() => {
    if (sessionsPlugin === false && activeTab === "sessions") setActiveTab("trend");
  }, [sessionsPlugin, activeTab, setActiveTab]);
  // 时间序列 tab 视图切换（#39 批次二）：多序列时折线 / 堆叠面积两态
  const [trendStacked, setTrendStacked] = useState(true);
  // 密度 tab 按需 hourly 桶（主查询粒度可能是 daily，无小时信息可用）
  const [heatBuckets, setHeatBuckets] = useState<StatsBucket[] | null>(null);
  // 密度 tab 第二视图（T10）：时刻热力 ⇄ 请求散点（spec C1 四 tab 结构不动，视图切主图区内容）
  const [densityView, setDensityView] = useState<"heat" | "scatter">("heat");
  // 散点矩阵（D2 bin 化）与配额快照序列（D4）均按需拉取
  const [scatterHist, setScatterHist] = useState<ScatterHistogram | null>(null);
  const [quotaSnaps, setQuotaSnaps] = useState<QuotaSnapshot[] | null>(null);
  // 会话 tab（magpie 票 09）：天数 7/14/30（对齐后端 clamp 1..=90）+ 按需拉聚合行
  const [sessionDays, setSessionDays] = useState(7);
  const [sessions, setSessions] = useState<SessionStats[] | null>(null);
  useEffect(() => {
    if (activeTab !== "sessions") return;
    let cancelled = false;
    statsApi
      .sessionStats(sessionDays, filterClients)
      .then((rows) => { if (!cancelled) setSessions(rows); })
      .catch(console.error);
    return () => { cancelled = true; };
  }, [activeTab, sessionDays, filterClients]);

  // 统一 WS 通道 sessions topic（2026-11-21 日志统计-会话列表）：转发终态事件累积
  // 会话 token 流，活跃会话行内画实时 token 速度流图。WS 不可用（down）时降级不画。
  const [liveTokens, setLiveTokens] = useState<Record<string, { ts: number; tokens: number }[]>>({});
  const [wsStatus, setWsStatus] = useState<WsStatus>("down");
  useEffect(() => {
    if (activeTab !== "sessions") return;
    const un = subscribeTopic<SessionsEvent>("sessions", (ev) => {
      const tokens = (ev.input_tokens ?? 0) + (ev.output_tokens ?? 0) + (ev.cache_tokens ?? 0);
      const ts = ev.ts || Date.now();
      setLiveTokens((prev) => {
        const arr = [...(prev[ev.session_key] ?? []), { ts, tokens }];
        const cutoff = Date.now() - ACTIVE_WINDOW_MS;
        return { ...prev, [ev.session_key]: arr.filter((p) => p.ts >= cutoff) };
      });
    }, setWsStatus);
    return un;
  }, [activeTab]);
  // 活跃判定 / 流图窗口按墙钟推进（30s 一跳，避免逐秒重渲染整表）；隐藏时暂停，恢复可见立即推进再续
  const [nowTick, setNowTick] = useState(() => Date.now());
  useEffect(() => {
    if (activeTab !== "sessions") return;
    let id: ReturnType<typeof setInterval> | undefined;
    const start = () => {
      if (!id) id = setInterval(() => setNowTick(Date.now()), 30_000);
    };
    const onVisibility = () => {
      if (document.hidden) {
        if (id) { clearInterval(id); id = undefined; }
      } else {
        setNowTick(Date.now());
        start();
      }
    };
    document.addEventListener("visibilitychange", onVisibility);
    if (!document.hidden) start();
    return () => {
      document.removeEventListener("visibilitychange", onVisibility);
      if (id) clearInterval(id);
    };
  }, [activeTab]);

  // 「无分组」sentinel 映射：下拉选「无分组」→ filter_group=''（隧道请求 group_key 空）。
  // "0" 在平台筛选 truthy，直接透传后端 CAST AS INTEGER = 0（无平台）。
  const NO_GROUP_SENTINEL = "__none__";
  // 筛选条公共查询体：主查询 / 环比查询 / 密度 hourly 查询共用
  const baseQuery = useCallback(
    (): Omit<StatsQuery, "start" | "end"> => ({
      granularity,
      group_by: groupBy,
      filter_group: filterGroup
        ? (filterGroup === NO_GROUP_SENTINEL ? "" : filterGroup)
        : undefined,
      filter_model: filterModel || undefined,
      filter_platform: filterPlatform || undefined,
      filter_coding_plan: filterCodingPlan || undefined,
      filter_clients: filterClients.length ? filterClients : undefined,
    }),
    [granularity, groupBy, filterGroup, filterModel, filterPlatform, filterCodingPlan, filterClients],
  );

  // silent=true：后台刷新（代理事件触发），不掀 loading。掀了就会把整页内容换成「加载中...」，
  // 图表 / 卡片全部卸载再挂载 —— 每次代理跑完一个请求，4 张图就从零重播一遍生长动画
  // （每帧一次 React 提交），实测一次刷新 55 次提交里 ~40 次出自这一次重挂载（票 11 病灶 A）。
  // silent 分支的写法对齐 RequestLog.tsx 的 load(silent)。
  const load = useCallback(async (silent = false) => {
    if (!silent) setLoading(true);
    try {
      const range = getTimeRange(preset);
      const base = baseQuery();
      const prevR = previousRange(range.start, range.end);
      // 当前周期 + 上一等长周期并行查询（上一周期仅用 overview 做环比）
      const [result, prev] = await Promise.all([
        // series_by=拆分维度：非总计时按维度拆多序列（chart-engine D1 / #32）；总计不传 → 总量单线
        statsApi.query({ ...base, series_by: trendBy === "total" ? undefined : trendBy, start: range.start, end: range.end }),
        statsApi.query({ ...base, start: prevR.start, end: prevR.end }).catch(() => null),
      ]);
      setPrevOverview(prev?.overview ?? null);
      setPrevTtft(prev?.ttft_p50_ms ?? null);
      if (preset === "today") {
        const full = await statsApi.query({ ...base, start: range.start - 24 * 3600_000, end: range.start }).catch(() => null);
        setPrevBuckets(full?.buckets ?? []);
      } else {
        setPrevBuckets(prev?.buckets ?? []);
      }

      // ── 自动降级粒度 ──
      // hourly/daily 走聚合表（agg）；minute/5min 走 proxy_log。聚合表稀疏（hourly 非空桶 < 4）时
      // 降级到 proxy_log 的 minute 查询，让短范围走势可读（不再降到 5min，与后端 agg 边界对齐）。
      // 仅在用户选「按小时」且短范围（≤24h，即 today preset）时生效；7d/30d 长范围绝不降到 minute（防桶爆炸）。
      const spanMs = range.end - range.start;
      const H24 = 24 * 60 * 60 * 1000;
      const nonEmpty = result.buckets.filter(b => b.total_requests > 0).length;
      let finalResult = result;
      let finalGran: StatsQuery["granularity"] = granularity;
      if (granularity === "hourly" && spanMs <= H24 && nonEmpty < 4) {
        const r = await statsApi.query({ ...base, granularity: "minute", start: range.start, end: range.end }).catch(() => null);
        if (r) { finalResult = r; finalGran = "minute"; }
      }
      setData(finalResult);
      setEffectiveGran(finalGran);
    } catch (e) {
      console.error(e);
    }
    if (!silent) setLoading(false);
  }, [baseQuery, preset, granularity, groupBy, trendBy, filterGroup, filterModel, filterPlatform, filterCodingPlan]);

  useEffect(() => { load(); }, [load]);

  // 密度 tab 按需拉 hourly 桶：粒度选择是主查询概念，热力图需要小时信息，固定 hourly（走聚合表）
  useEffect(() => {
    if (activeTab !== "density") return;
    let cancelled = false;
    const range = getTimeRange(preset);
    statsApi
      .query({ ...baseQuery(), granularity: "hourly", start: range.start, end: range.end })
      .then((r) => { if (!cancelled) setHeatBuckets(r.buckets); })
      .catch(console.error);
    return () => { cancelled = true; };
  }, [activeTab, preset, baseQuery]);

  // 密度 tab 散点视图按需拉 bin 化矩阵（D2）：filter 语义同主查询（granularity/group_by 不适用）
  useEffect(() => {
    if (activeTab !== "density" || densityView !== "scatter") return;
    let cancelled = false;
    const range = getTimeRange(preset);
    const f = baseQuery();
    statsApi
      .scatterHistogram({
        start: range.start,
        end: range.end,
        filter_group: f.filter_group,
        filter_model: f.filter_model,
        filter_platform: f.filter_platform,
        filter_coding_plan: f.filter_coding_plan,
      })
      .then((h) => { if (!cancelled) setScatterHist(h); })
      .catch(console.error);
    return () => { cancelled = true; };
  }, [activeTab, densityView, preset, baseQuery]);

  // 配额 tab 按需拉快照序列（D4）：时间窗沿用页面 preset；平台筛选沿用筛选条
  // （「无平台」sentinel 0：quota_snapshot 只记真实平台，直接置空走诚实空态）
  useEffect(() => {
    if (activeTab !== "quota") return;
    if (filterPlatform === "0") { setQuotaSnaps([]); return; }
    let cancelled = false;
    const range = getTimeRange(preset);
    const pid = filterPlatform ? Number(filterPlatform) : null;
    statsApi
      .quotaSnapshots({ start: range.start, end: range.end, platform_id: pid })
      .then((s) => { if (!cancelled) setQuotaSnaps(s); })
      .catch(console.error);
    return () => { cancelled = true; };
  }, [activeTab, preset, filterPlatform]);

  // 请求完成后后端 emit "proxy-log-updated" → debounce 重载（依赖 load，刷新尊重当前时间范围/筛选）。
  // 走 silent 分支：后台刷新不掀 loading，页面内容原地更新而不是卸载重挂。
  useEffect(() => onProxyLogUpdated(() => { load(true); }), [load]);

  // Load filter options
  const loadFilterOptions = useCallback(() => {
    groupDetailApi.list().then(setGroups).catch(() => {});
    platformApi.list().then(setPlatforms).catch(() => {});
  }, []);

  useEffect(() => { loadFilterOptions(); }, [loadFilterOptions]);

  // 注意：筛选选项（分组 / 平台列表）**不订阅** proxy-log-updated。代理跑完一个请求不会
  // 改变分组或平台列表，那两条查询是纯浪费；而独立订阅还会带来第二条 500 ms 防抖，
  // 让一次代理事件触发两轮重查（票 11 病灶 B）。列表变更走用户编辑路径，挂载时拉一次即可。

  // 维度 / 筛选变化时重置分页
  useEffect(() => { setPage(0); }, [groupBy, filterGroup, filterModel, filterPlatform, filterCodingPlan, filterClients, preset]);

  // 模型筛选项来自实际 proxy_log 记录（后端 available_models），非配置列表
  const allModels = useMemo(
    () => (data?.available_models ?? []).slice().sort(),
    [data],
  );
  const allPlatforms = useMemo(
    () => platforms.map(p => ({ value: String(p.id), label: p.name, searchTerms: protocolTerms[p.platform_type] })),
    [platforms, protocolTerms],
  );

  const overview = data?.overview;
  const buckets = data?.buckets ?? [];
  // 维度名回溯失败兜底：Rust 返空串（与 stats_today 口径一致）。
  // 单点归一化，donut / 维度表 / 趋势图例 / 维度热力四消费点全覆盖。
  // 按维度取名：platform 回溯失败 =「未知平台」；group 维度空串是真实语义
  // （未分组请求）=「未分组平台」；model 空串已被 Rust 侧过滤（无模型请求
  // 不构成一个模型），落到这里只可能是旧内核，仍归「未知平台」。
  const fallbackName = groupBy === "group"
    ? t("platform.ungrouped", "Ungrouped platforms")
    : t("popover.unknownPlatform", "Unknown platform");
  const dims = (data?.dimension_data ?? []).map(d => (d.name ? d : { ...d, name: fallbackName }));
  const series = useMemo(
    () => (data?.series ?? []).map(s => (s.name ? s : { ...s, name: fallbackName })),
    [data, fallbackName],
  );

  // 时间序列 tab：series_by 多序列（无 series 回落 buckets 单序列）
  const trend = useMemo(
    () => buildTrendChartData(buckets, series, t("stats.requests", "Requests")),
    [buckets, series, t],
  );

  // 占比 tab 维度热力（#39）：维度 × 日活跃格子（series 空 → DimensionHeatmap 诚实空态）
  const dimHeat = useMemo(() => buildDimensionDayCells(series), [series]);

  // 维度表排序结果
  const sortedDims = useMemo(() => {
    const arr = [...dims];
    arr.sort((a, b) => {
      let av: number | string;
      let bv: number | string;
      if (sortKey === "name") { av = a.name; bv = b.name; }
      else { av = dimSortValue(a, sortKey); bv = dimSortValue(b, sortKey); }
      let cmp: number;
      if (typeof av === "string" && typeof bv === "string") cmp = av.localeCompare(bv);
      else cmp = (av as number) - (bv as number);
      return sortDir === "asc" ? cmp : -cmp;
    });
    return arr;
  }, [dims, sortKey, sortDir]);

  const pageCount = Math.max(1, Math.ceil(sortedDims.length / PAGE_SIZE));
  const safePage = Math.min(page, pageCount - 1);
  const pagedDims = sortedDims.slice(safePage * PAGE_SIZE, safePage * PAGE_SIZE + PAGE_SIZE);

  const toggleSort = (key: SortKey) => {
    if (sortKey === key) {
      setSortDir(d => (d === "asc" ? "desc" : "asc"));
    } else {
      setSortKey(key);
      setSortDir(key === "name" ? "asc" : "desc");
    }
    setPage(0);
  };

  const curSuccessRate = overview
    ? (overview.success_rate ?? 0)
    : 0;

  const [notice, setNotice] = useState<{ text: string; tone: "err" | "ok" } | null>(null);
  const closeNotice = useCallback(() => setNotice(null), []);
  const [rebuilding, setRebuilding] = useState(false);
  const rebuild = async () => {
    setRebuilding(true);
    try {
      await statsApi.rebuildFromLogs();
      setNotice({ text: t("stats.rebuildDone", "Aggregated stats rebuilt from logs"), tone: "ok" });
      await load(true);
    } catch (e) {
      setNotice({ text: String(e), tone: "err" });
    }
    setRebuilding(false);
  };

  // 趋势柱：横轴类目 = 桶起点的本地时刻文案；系列键沿用 buildTrendChartData（s0.. / v）
  const trendSpanMs = (() => { const r = getTimeRange(preset); return r.end - r.start; })();
  const trendRows = useMemo(
    () => trend.rows.map((r) => ({
      ...r,
      // 小时桶只标小时（24 个类目挤不下 HH:MM）；其余粒度沿用公共层刻度文案
      name: effectiveGran === "hourly" && trendSpanMs <= 48 * 3600_000
        ? String(new Date(r.x as number).getHours()).padStart(2, "0")
        : formatTimeTick(r.x as number, trendSpanMs),
    })),
    [trend, trendSpanMs, effectiveGran],
  );
  const totalDimRequests = dims.reduce((s, d) => s + d.total_requests, 0);
  const totalDimCost = dims.reduce((s, d) => s + d.total_cost, 0);
  const errorCount = buckets.reduce((s, b) => s + b.error_count, 0);
  const ttftP50 = data?.ttft_p50_ms ?? null;
  const ttftP95 = data?.ttft_p95_ms ?? null;
  // 错误状态码四行：429 / 5xx（≥500 合并）/ 499 / 其它（含 4xx 其余）
  const errGroups = useMemo(() => {
    const o: Record<string, number> = { "429": 0, "5xx": 0, "499": 0, etc: 0 };
    for (const e of data?.error_by_status ?? []) {
      const k = e.code === 429 ? "429" : e.code === 499 ? "499" : e.code >= 500 ? "5xx" : "etc";
      o[k] += e.count;
    }
    return o;
  }, [data]);
  const errTotal = Object.values(errGroups).reduce((a, b) => a + b, 0);
  // 走势小图：有任一桶带 TTFT 中位时画首字延迟（无样本桶为 0），否则回落平均耗时
  const hasBucketTtft = buckets.some((b) => b.ttft_p50_ms != null);
  const latencySeries = useMemo(
    () => buckets.map((b) => ({ x: bucketMs(b.time_bucket), ms: hasBucketTtft ? (b.ttft_p50_ms ?? 0) : b.avg_duration_ms })),
    [buckets, hasBucketTtft],
  );
  const latencyConfig: ChartConfig = { ms: { label: hasBucketTtft ? t("stats.avgTtft", "Avg first-token latency") : t("stats.avgLatency", "Avg Latency") } };

  const deltaProps = (cur: number, prev: number, inverse = false): Pick<Readout, "delta" | "deltaTone" | "deltaTitle"> => {
    const d = delta(cur, prev);
    if (d === null || Math.abs(d) < 0.05) return {};
    const up = d > 0;
    const good = inverse ? !up : up;
    return { delta: `${up ? "↑" : "↓"} ${Math.abs(d).toFixed(1)}%`, deltaTone: good ? "up" : "dn", deltaTitle: t("stats.vsPrevPeriod", "vs previous period") };
  };
  const tokenTotal = overview ? overview.total_input_tokens + overview.total_output_tokens + overview.total_cache_tokens : 0;
  const prevTokenTotal = prevOverview ? prevOverview.total_input_tokens + prevOverview.total_output_tokens + prevOverview.total_cache_tokens : 0;
  const ptDelta = (cur: number, prev: number): Pick<Readout, "delta" | "deltaTone" | "deltaTitle"> => {
    if (!prevOverview) return {};
    const d = cur - prev;
    if (Math.abs(d) < 0.05) return {};
    return { delta: `${d > 0 ? "↑" : "↓"} ${Math.abs(d).toFixed(1)} pt`, deltaTone: d > 0 ? "up" : "dn", deltaTitle: t("stats.vsPrevPeriod", "vs previous period") };
  };
  const tokParts = compactParts(tokenTotal);
  const readouts: Readout[] = overview ? [
    { key: "req", label: t("stats.totalRequests", "Total Requests"), value: overview.total_requests.toLocaleString("en-US"), display: true, testId: "stats-ro-requests", ...deltaProps(overview.total_requests, prevOverview?.total_requests ?? 0) },
    {
      key: "tok", label: t("stats.totalTokens", "Total Tokens"), value: tokParts.value, unit: tokParts.unit, display: true, testId: "stats-ro-tokens",
      title: `${t("stats.inputTokens", "Input Tokens")} ${formatNumber(overview.total_input_tokens)} · ${t("stats.outputTokens", "Output Tokens")} ${formatNumber(overview.total_output_tokens)} · ${t("stats.cacheTokens", "Cache Tokens")} ${formatNumber(overview.total_cache_tokens)}`,
      ...deltaProps(tokenTotal, prevTokenTotal),
    },
    { key: "cost", label: `${t("stats.totalCost", "Total Cost")} · ${t("stats.costRefShort", "reference")}`, value: formatMoney(overview.total_cost), display: true, title: t("stats.costNote", "Reference cost, not actual charges"), testId: "stats-ro-cost", ...deltaProps(overview.total_cost, prevOverview?.total_cost ?? 0, true) },
    { key: "sr", label: t("stats.successRate", "Success Rate"), value: curSuccessRate.toFixed(1), unit: "%", display: true, tone: successRateLevel(curSuccessRate, overview.total_requests) === "danger" ? "er" : undefined, testId: "stats-ro-success", ...ptDelta(curSuccessRate, prevOverview?.success_rate ?? 0) },
    // 首字延迟 = stats_query 的 ttft_p50_ms（窗口内中位数，数据源 proxy_log.attempts 末项 ttfb_ms）；无样本显示「—」，不拿平均耗时顶替
    { key: "lat", label: t("stats.avgTtft", "Avg first-token latency"), value: ttftP50 != null ? formatInteger(Math.round(ttftP50)) : "—", unit: "ms", display: true, testId: "stats-ro-latency", ...(ttftP50 != null && prevTtft != null ? deltaProps(ttftP50, prevTtft, true) : {}) },
    { key: "cr", label: t("stats.cacheRate", "Cache Rate"), value: overview.cache_rate.toFixed(1), unit: "%", display: true, testId: "stats-ro-cache", ...ptDelta(overview.cache_rate, prevOverview?.cache_rate ?? 0) },
  ] : [];

  // 趋势图输入：序列（按总量降序）+ 上一周期折线 + 横轴窗口
  const trendRange = getTimeRange(preset);
  const midnight = new Date(trendRange.end).setHours(0, 0, 0, 0);
  const trendDomain: [number, number] = preset === "today" ? [midnight, midnight + 24 * 3600_000] : [trendRange.start, trendRange.end];
  const trendBucketMs = effectiveGran === "minute" ? 60_000 : effectiveGran === "5min" ? 300_000 : effectiveGran === "hourly" ? 3600_000 : 86_400_000;
  const trendSeries = trend.multi ? Object.entries(trend.config).map(([key, v]) => ({ key, label: String(v.label) })) : [{ key: "v", label: String(trend.config.v?.label ?? "") }];
  const prevShift = preset === "today" ? 24 * 3600_000 : trendRange.end - trendRange.start;
  const prevLine = prevBuckets.map((b) => ({ x: bucketMs(b.time_bucket) + prevShift, v: b.total_requests }));
  const moreItems: MoreItem[] = [
    { key: "total", label: t("stats.trendTotal", "Total"), onSelect: () => setTrendBy("total"), testId: "stats-trend-total" },
    { key: "view", label: trendStacked ? t("stats.viewLine", "Lines") : t("stats.viewStacked", "Stacked"), onSelect: () => setTrendStacked((v) => !v), testId: "stats-view-toggle" },
  ];

  return (
    <InsightPage testId="stats-page" flat>
      <PageHead title={t("nav.stats", "Statistics")} sub={t("stats.descFull", "View request volume and token usage by platform, group, model and client; stats accumulate independently of the request log switch.")}>
        <Seg
          label={t("page.stats", "Usage Statistics")}
          value={preset}
          onChange={changePreset}
          options={(["today", "7d", "14d", "30d"] as TimePreset[]).map((p) => ({ id: p, label: t(`stats.${p}`, p === "today" ? "Today" : p === "7d" ? "Last 7d" : p === "14d" ? "Last 14d" : "Last 30d"), testId: `stats-range-${p}` }))}
        />
        <HeadBtn icon="refresh" data-testid="stats-rebuild" disabled={rebuilding} title={t("stats.rebuildHint", "Rebuild aggregated stats from request logs")} onClick={() => void rebuild()}>
          {t("stats.rebuild", "Rebuild stats from logs")}
        </HeadBtn>
        <MoreMenu label={t("logs.more", "More")} testId="stats-more" items={moreItems} />
      </PageHead>

      {/* Filters */}
      <div className="ins-fb" data-testid="stats-filters">
        <Select value={granularity} onValueChange={v => setGranularity(v as "daily" | "hourly")}>
          <SelectTrigger style={{ fontSize: 14, width: 168, height: 34 }} aria-label={t("stats.granularityLabel", "Granularity")}>
            <SelectValue>{t("stats.granularityLabel", "Granularity")}: {granLabel(effectiveGran, effectiveGran !== granularity, t)}</SelectValue>
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="daily">{t("stats.daily", "Daily")}</SelectItem>
            <SelectItem value="hourly">{t("stats.hourly", "Hourly")}</SelectItem>
          </SelectContent>
        </Select>
        {/* Filter: client（多选，issue #66）：趋势/占比/密度/会话 tab 共享；选项来自窗口内实际客户端码 */}
        <ClientFilterSelect
          clients={data?.available_clients ?? []}
          selected={filterClients}
          onChange={setFilterClients}
        />
        <FilterDropdown
          width={112}
          value={filterGroup}
          onChange={setFilterGroup}
          allLabel={t("stats.allGroups", "All Groups")}
          searchPlaceholder={t("stats.searchGroup", "Search group")}
          options={[
            ...groups.map(g => ({ value: g.group.group_key, label: g.group.name })),
            // 隧道请求无 apikey → group_key=''（sentinel 映射见 load）
            { value: NO_GROUP_SENTINEL, label: t("stats.noGroup", "No group") },
          ]}
          emptyLabel={t("stats.noMatch", "No match")}
        />
        <FilterDropdown
          width={112}
          value={filterPlatform}
          onChange={setFilterPlatform}
          allLabel={t("stats.allPlatforms", "All Platforms")}
          searchPlaceholder={t("stats.searchPlatform", "Search platform")}
          // 追加「无平台」(platform_id=0，隧道请求 host 未命中)
          options={[...allPlatforms, { value: "0", label: t("stats.noPlatform", "No platform") }]}
          emptyLabel={t("stats.noMatch", "No match")}
        />
        <FilterDropdown
          width={130}
          value={filterModel}
          onChange={setFilterModel}
          allLabel={t("stats.allModels", "All Models")}
          searchPlaceholder={t("stats.searchModel", "Search model")}
          options={allModels.map(m => ({ value: m, label: m }))}
          emptyLabel={t("stats.noMatch", "No match")}
        />
        <button type="button" className="ins-chip" aria-pressed={filterCodingPlan} data-testid="stats-filter-coding" onClick={() => setFilterCodingPlan(v => !v)}>
          <Ico name="bolt" size={14} />{t("stats.codingPlanOnly", "Coding Plan only")}
        </button>
        <span className="gap" />
        <span className="hint">{t("stats.fineGranShort", "Minute-level data comes from request logs; short-term only")}</span>
      </div>

      {loading ? (
        <div className="ins-empty">{t("stats.loading", "Loading...")}</div>
      ) : overview ? (
        <>
          <Readouts items={readouts} testId="stats-readouts" />

          {/* 主图区五 tab（spec C1）：tab 本地 state 切换，筛选条作用于所有 tab */}
          <div style={{ marginTop: 14 }}>
            <Seg
              tabs
              label={t("page.stats", "Usage Statistics")}
              value={activeTab}
              onChange={setActiveTab}
              options={tabs.map(({ id, key }) => ({ id, label: t(key) }))}
            />
          </div>

          {/* 时间序列 tab：左 请求趋势（拆分维度 / 柱线视图），右 延迟 + 错误 */}
          {activeTab === "trend" && (
            <div className="ins-s2">
              <div className="ins-cols">
                <div className="lc ins-trend">
                  <SectionHead
                    title={t("stats.requestTrend", "Request Trend")}
                    hint={<>
                      {t("stats.granularityLabel", "Granularity")}: {granLabel(effectiveGran, effectiveGran !== granularity, t)}
                      {(effectiveGran === "minute" || effectiveGran === "5min") && (
                        <span title={t("stats.fineGranHint", "Minute-level data comes from request logs and is only available short-term (limited by log retention)")} style={{ marginInlineStart: 6, color: "var(--warn)", cursor: "help" }}>
                          {t("stats.fineGranBadge", "· short-term only")}
                        </span>
                      )}
                    </>}
                    right={
                      <Seg
                        label={t("stats.trendSplit", "Split by")}
                        value={trendBy === "total" ? "platform" : trendBy}
                        onChange={setTrendBy}
                        options={[
                          { id: "platform", label: t("stats.byPlatform", "By Platform"), testId: "stats-trend-platform" },
                          { id: "group", label: t("stats.byGroup", "By Group"), testId: "stats-trend-group" },
                          { id: "model", label: t("stats.byModel", "By Model"), testId: "stats-trend-model" },
                        ]}
                      />
                    }
                  />
                  {trendStacked ? (
                    <TrendChart
                      testId="stats-trend-chart"
                      rows={trendRows as never}
                      series={trendSeries}
                      prev={prevLine}
                      domain={trendDomain}
                      bucketMs={trendBucketMs}
                      nowMs={preset === "today" ? Date.now() : undefined}
                      nowLabel={preset === "today" ? `${t("stats.nowMark", "Now")} ${new Date().toTimeString().slice(0, 5)}` : undefined}
                      prevLabel={preset === "today" ? t("stats.yesterdayAll", "Yesterday") : t("stats.prevPeriod", "Previous period")}
                      otherLabel={(n) => t("stats.otherN", "Other {{n}}", { n })}
                      tickLabel={(x) => (trendBucketMs === 3600_000 && trendSpanMs <= 48 * 3600_000 ? String(new Date(x).getHours()).padStart(2, "0") : formatTimeTick(x, trendSpanMs))}
                      valueFormat={formatNumber}
                    />
                  ) : (
                    <>
                      <LineChart config={trend.config} data={trend.rows} valueFormat={formatNumber} height={260} />
                      {trend.multi && (
                        <div className="ins-leg">
                          {Object.entries(trend.config).map(([k, v], i) => (
                            <span key={k}><i style={{ background: seriesColor(i) }} />{String(v.label)}</span>
                          ))}
                        </div>
                      )}
                    </>
                  )}
                </div>
                <div className="vl" />
                <div className="rc" data-testid="stats-side">
                  <SectionHead title={t("stats.latencyTitle", "Latency")} hint={t("stats.ttftNote", "First-token latency")} />
                  <div style={{ display: "flex", gap: 22, alignItems: "baseline" }}>
                    <div>
                      <small className="hint" title={t("stats.p50Hint", "Half of requests got their first token faster than this")} style={{ fontSize: 14, color: "var(--muted-foreground)", cursor: "help" }}>{t("stats.p50", "P50 · median")}</small>
                      <div className="num" data-testid="stats-latency-p50" style={{ fontFamily: "var(--font-display)", fontSize: 30, fontWeight: 600 }}><span data-testid="stats-latency-p50-value">{ttftP50 != null ? formatInteger(Math.round(ttftP50)) : "—"}</span><span style={{ fontSize: 14, color: "var(--muted-foreground)", marginInlineStart: 3 }}>ms</span></div>
                    </div>
                    <div>
                      <small className="hint" title={t("stats.p95Hint", "95% of requests got their first token faster than this; only the slowest 5% were slower")} style={{ fontSize: 14, color: "var(--muted-foreground)", cursor: "help" }}>{t("stats.p95", "P95 · slow end")}</small>
                      <div className="num" data-testid="stats-latency-p95" style={{ fontFamily: "var(--font-display)", fontSize: 30, fontWeight: 600 }}><span data-testid="stats-latency-p95-value">{ttftP95 != null ? formatInteger(Math.round(ttftP95)) : "—"}</span><span style={{ fontSize: 14, color: "var(--muted-foreground)", marginInlineStart: 3 }}>ms</span></div>
                    </div>
                  </div>
                  <div style={{ marginTop: 8 }}>
                    <LineChart mini config={latencyConfig} data={latencySeries} height={44} />
                    <small className="hint" style={{ fontSize: 14, color: "var(--muted-foreground)" }}><span>{t("stats.avgLatency", "Avg Latency")}</span> {overview.avg_duration_ms.toFixed(0)} ms</small>
                  </div>
                  <div style={{ marginTop: 22 }}>
                    <SectionHead
                      title={t("stats.errors", "Errors")}
                      hint={t("stats.errorsSummary", "{{count}} in total · {{pct}}% of requests", { count: errorCount, pct: overview.total_requests > 0 ? ((errorCount / overview.total_requests) * 100).toFixed(1) : "0.0" })}
                    />
                    {/* 状态码分布 = error_by_status 归并为 429 / 5xx / 499 / 其它四行 */}
                    <div data-testid="stats-error-breakdown">
                      {[["429", t("stats.err429", "429 Rate limited"), "var(--warn)"], ["5xx", t("stats.err5xx", "502 / 503 Upstream errors"), "var(--err)"], ["499", t("stats.err499", "499 Client aborted"), "var(--accent)"], ["etc", t("stats.errOther", "Other"), "var(--muted-foreground)"]].map(([k, label, color]) => (
                        <div className="ins-eb" key={k} data-testid={`stats-err-${k}`} data-count={errGroups[k] ?? 0}>
                          <span>{label}</span>
                          <span className="ins-bar" style={{ width: 110, minWidth: 0 }}><i style={{ width: errTotal > 0 ? `${Math.round(((errGroups[k] ?? 0) / errTotal) * 100)}%` : 0, background: color }} /></span>
                          <span className="num n">{(errGroups[k] ?? 0) > 0 ? formatNumber(errGroups[k]) : "—"}</span>
                        </div>
                      ))}
                    </div>
                  </div>
                </div>
              </div>
            </div>
          )}

          {/* 占比 tab：成本占比环形（#35 收编进图表引擎 DonutChart），维度切换沿用 groupBy；
              维度×日活跃热力（#39 批次二 DimensionHeatmap 消费落点——密度 tab 已被 HourHeatmap 占据） */}
          {activeTab === "share" && (
            <div className="ins-s2">
              <DonutChart
                title={
                  <>
                    {t("stats.costShare", "Cost share")} — {t(`stats.by${groupBy.charAt(0).toUpperCase() + groupBy.slice(1)}`, groupBy)}
                  </>
                }
                data={dims.filter(e => e.total_cost > 0).map(e => ({ name: e.name, value: e.total_cost }))}
                formatValue={formatMoney}
                centerLabel={t("stats.totalCost", "Total Cost")}
              />
              <DimensionHeatmap
                title={t("stats.dimHeatTitle", "Activity Heatmap (Dimension × Day)")}
                data={dimHeat}
                formatValue={formatNumber}
              />
            </div>
          )}

          {/* 密度 tab（T10 起双视图）：时刻热力 ⇄ 请求散点（延迟 × 成本，D2 服务端 bin 化）。 */}
          {activeTab === "density" && (
            <div className="ins-s2">
              <div style={{ marginBottom: 10 }}>
                <Seg
                  label={t("stats.tabDensity", "Density")}
                  value={densityView}
                  onChange={setDensityView}
                  options={[
                    { id: "heat", label: t("stats.densityViewHeat", "Hour heatmap") },
                    { id: "scatter", label: t("stats.densityViewScatter", "Distribution") },
                  ]}
                />
              </div>
              {densityView === "heat" ? (
                <HourHeatmap
                  title={t("stats.heatTitle", "Request Density (Weekday × Hour)")}
                  data={buildHeatCells(heatBuckets ?? [])}
                  formatValue={formatNumber}
                />
              ) : (
                <ScatterChart
                  title={t("stats.scatterTitle", "Request Distribution (Latency × Cost)")}
                  histogram={scatterHist ?? { duration_bins: [], cost_bins: [], counts: [] }}
                />
              )}
            </div>
          )}

          {/* 配额 tab（T10 接通 D4）：每平台 GaugeChart 快照 + 趋势 sparkline；
              无快照 → 诚实空态（快照仅在真实余额查询成功时产生） */}
          {activeTab === "quota" && (() => {
            const gauges = buildQuotaGauges(quotaSnaps ?? []);
            if (gauges.length === 0) {
              return (
                <div className="ins-s2">
                  <GaugeChart
                    value={0}
                    max={0}
                    title={t("stats.quotaTitle", "Quota Snapshot")}
                    emptyHint={t("stats.quotaEmptyHint", "No quota snapshots yet; they are recorded automatically after a successful real balance query")}
                  />
                </div>
              );
            }
            return (
              <div className="ins-s2">
                <div style={{ fontSize: 14, color: "var(--muted-foreground)", marginBottom: 8 }}>
                  {t("stats.quotaPeakNote", "Ratio = current balance / peak balance within the window")}
                  {filterClients.length > 0 && (
                    <span style={{ marginInlineStart: 8 }}>
                      {t("stats.quotaClientNote", "Quota is platform-level; the client filter does not apply to this tab")}
                    </span>
                  )}
                </div>
                <div style={{ display: "flex", gap: 12, flexWrap: "wrap" }}>
                  {gauges.map((g) => (
                    <GaugeChart
                      key={g.platformId}
                      value={g.current}
                      max={g.peak}
                      title={platforms.find(p => p.id === g.platformId)?.name ?? `#${g.platformId}`}
                      formatValue={(n) => formatMoney(n)}
                      trend={g.trend}
                    />
                  ))}
                </div>
              </div>
            );
          })()}

          {/* 会话 tab（magpie 票 09）：session_key 聚合行；行点击跳请求日志页按 session_key 过滤 */}
          {activeTab === "sessions" && (() => {
            const rows = sessions ?? [];
            return (
              <div className="ins-s2">
                <SectionHead
                  title={t("stats.tabSessions", "Sessions")}
                  hint={rows.length > 0 ? t("stats.totalRows", "{{count}} records", { count: rows.length }) : undefined}
                  right={
                    <Seg
                      label={t("stats.tabSessions", "Sessions")}
                      value={String(sessionDays)}
                      onChange={(v) => setSessionDays(Number(v))}
                      options={[
                        { id: "7", label: t("stats.7d", "Last 7d") },
                        { id: "14", label: t("stats.14d", "Last 14d") },
                        { id: "30", label: t("stats.30d", "Last 30d") },
                      ]}
                    />
                  }
                />
                {rows.length === 0 ? (
                  <div className="ins-empty">{t("stats.sessionEmpty", "No session data")}</div>
                ) : (
                  <>
                    {rows.length >= 200 && (
                      <div style={{ fontSize: 14, color: "var(--muted-foreground)", marginBottom: 8 }}>
                        {t("stats.sessionLimitNote", "Showing the latest 200 sessions only")}
                      </div>
                    )}
                    <TableWrap><table className="ins-lt">
                      <thead>
                        <tr>
                          <th>{t("stats.tabSessions", "Sessions")}</th>
                          <th>{t("stats.sessionMeta", "Group / Client")}</th>
                          <th className="r">{t("stats.requests", "Requests")}</th>
                          <th className="r">{t("stats.totalTokens", "Total Tokens")}</th>
                          <th className="r">{t("stats.totalCost", "Total Cost")}</th>
                          <th className="r">{t("stats.sessionSpeedCol", "Live speed")}</th>
                          <th className="r">{t("stats.sessionActions", "Actions")}</th>
                        </tr>
                      </thead>
                      <tbody>
                        {rows.map((s) => {
                          const isActive = nowTick - s.last_created_at < ACTIVE_WINDOW_MS;
                          const live = liveTokens[s.session_key] ?? [];
                          return (
                            <tr
                              key={s.session_key}
                              className="row"
                              data-testid="session-row"
                              onClick={() => onNavigate?.("logs", { sessionKey: s.session_key, clients: filterClients.length ? filterClients : undefined })}
                            >
                              <td data-testid="session-title" title={s.title || undefined} className="ell" style={{ fontWeight: 500, maxWidth: 320 }}>
                                {s.title || t("stats.sessionUntitled", "Untitled session")}
                              </td>
                              <td data-testid="session-badges">
                                <span style={{ display: "inline-flex", gap: 4, alignItems: "center" }}>
                                  {isActive && <SessionChip>{t("stats.sessionLive", "Live")}</SessionChip>}
                                  {s.group_key ? <SessionChip>{s.group_key}</SessionChip> : null}
                                  {s.client ? <SessionChip>{s.client}</SessionChip> : null}
                                  {!isActive && !s.group_key && !s.client ? "—" : null}
                                </span>
                              </td>
                              <td className="r num">{formatNumber(s.requests)}</td>
                              <td className="r num">{formatNumber(s.input_tokens + s.output_tokens + s.cache_tokens)}</td>
                              <td className="r num" style={{ color: levelColor(costLevel(s.est_cost)) }}>{formatMoney(s.est_cost)}</td>
                              <td className="r" data-testid="session-speed-cell">
                                {/* 降级口径：WS 不可用（down）/ 无事件时不画流图，列表照常 */}
                                {isActive && wsStatus === "open" && live.length > 0 && (
                                  <span onClick={(e) => e.stopPropagation()} style={{ display: "inline-flex" }}>
                                    <SessionSpeedSpark points={live} label={t("stats.sessionSpeed", "cumulative tokens")} />
                                  </span>
                                )}
                              </td>
                              <td className="r" data-testid="session-actions">
                                {/* 复制 / 一键继续：仅 claude_code 会话（session_id 非空）；按钮阻冒泡，行点击跳日志不变 */}
                                {s.session_id ? (
                                  <span style={{ display: "inline-flex", gap: 4 }} onClick={(e) => e.stopPropagation()}>
                                    <button
                                      type="button"
                                      className="ins-btn g"
                                      data-testid="session-copy-resume"
                                      style={{ height: 26, padding: "0 8px" }}
                                      onClick={() => { void navigator.clipboard?.writeText(buildResumeCommand(s.session_id, s.group_key)); }}
                                    >
                                      {t("stats.sessionCopyResume", "Copy resume command")}
                                    </button>
                                    <button
                                      type="button"
                                      className="ins-btn g"
                                      data-testid="session-resume-terminal"
                                      style={{ height: 26, padding: "0 8px" }}
                                      onClick={() => { sessionApi.openTerminal(s.session_id, s.group_key).catch((e) => setNotice({ text: String(e), tone: "err" })); }}
                                    >
                                      {t("stats.sessionResume", "Resume in terminal")}
                                    </button>
                                  </span>
                                ) : null}
                              </td>
                            </tr>
                          );
                        })}
                      </tbody>
                    </table></TableWrap>
                  </>
                )}
              </div>
            );
          })()}

          {/* 维度排行（列排序 + 分页）：维度切换 = groupBy */}
          {dims.length > 0 ? (
            <div className="ins-s2" data-testid="stats-dim-rank">
              <SectionHead
                title={t("stats.dimensionRank", "Dimension Ranking")}
                hint={<>
                  {t("stats.totalRows", "{{count}} records", { count: sortedDims.length })} · {t("stats.costNote", "Reference cost, not actual charges")}
                </>}
                right={
                  <Seg
                    label={t("stats.dimensionRank", "Dimension Ranking")}
                    value={groupBy}
                    onChange={setGroupBy}
                    options={[
                      { id: "platform", label: t("stats.byPlatform", "By Platform"), testId: "stats-dim-platform" },
                      { id: "group", label: t("stats.byGroup", "By Group"), testId: "stats-dim-group" },
                      { id: "model", label: t("stats.byModel", "By Model"), testId: "stats-dim-model" },
                      { id: "client", label: t("stats.byClient", "By Client"), testId: "stats-dim-client" },
                    ]}
                  />
                }
              />
              <TableWrap><table className="ins-lt">
                <thead>
                  <tr>
                    <SortableTh label={t("stats.dimName", "Name")} col="name" align="left" sortKey={sortKey} sortDir={sortDir} onSort={toggleSort} />
                    <SortableTh label={t("stats.requests", "Requests")} col="total_requests" sortKey={sortKey} sortDir={sortDir} onSort={toggleSort} />
                    <th className="r hide2">{t("stats.requestShare", "Request share")}</th>
                    <SortableTh label={t("stats.tokenCol", "Token")} col="total_tokens" sortKey={sortKey} sortDir={sortDir} onSort={toggleSort} />
                    <SortableTh label={t("stats.successRate", "Success Rate")} col="success_rate" sortKey={sortKey} sortDir={sortDir} onSort={toggleSort} />
                    <th className="r hide2">{t("stats.avgTtftShort", "Avg first token")}</th>
                    <SortableTh label={t("stats.cacheRateShort", "Cache hit")} col="cache_rate" className="hide2" sortKey={sortKey} sortDir={sortDir} onSort={toggleSort} />
                    <SortableTh label={t("stats.totalCost", "Total Cost")} col="total_cost" sortKey={sortKey} sortDir={sortDir} onSort={toggleSort} />
                    <th className="r">{t("stats.costShare", "Cost share")}</th>
                  </tr>
                </thead>
                <tbody>
                  {pagedDims.map((d, i) => {
                    const rate = successRate(d.success_count, d.total_requests);
                    const rateColor = levelColor(successRateLevel(rate, d.total_requests));
                    const idx = safePage * PAGE_SIZE + i;
                    const reqShare = totalDimRequests > 0 ? (d.total_requests / totalDimRequests) * 100 : 0;
                    const costShare = totalDimCost > 0 ? (d.total_cost / totalDimCost) * 100 : 0;
                    return (
                      <tr key={idx} data-testid="dim-row">
                        <td className="ell" style={{ fontWeight: 500, maxWidth: 220 }}><i className="ins-cdot" style={{ background: seriesColor(idx) }} />{d.name}</td>
                        <td className="r num">{formatNumber(d.total_requests)}</td>
                        <td className="r num hide2">{reqShare.toFixed(1)}%</td>
                        <td className="r num" title={`${t("stats.inputTokens", "Input Tokens")} ${formatNumber(d.input_tokens)} · ${t("stats.outputTokens", "Output Tokens")} ${formatNumber(d.output_tokens)} · ${t("stats.cacheTokens", "Cache Tokens")} ${formatNumber(d.cache_tokens)}`}>{formatNumber(d.input_tokens + d.output_tokens + d.cache_tokens)}</td>
                        <td className="r num" data-testid="dim-success-rate" style={{ color: rateColor }} title={`${t("stats.success", "Success")} ${formatNumber(d.success_count)}`}>{formatPercent(rate)}</td>
                        <td className="r num hide2" style={{ color: "var(--muted-foreground)" }}>—</td>
                        <td className="r num hide2">{d.cache_rate.toFixed(1)}%</td>
                        <td className="r num" style={{ color: levelColor(costLevel(d.total_cost)) }}>{formatMoney(d.total_cost)}</td>
                        <td className="r"><ShareBar pct={costShare} color={seriesColor(idx)} /></td>
                      </tr>
                    );
                  })}
                </tbody>
              </table></TableWrap>
              {pageCount > 1 && (
                <Pager
                  onPrev={() => setPage(p => Math.max(0, p - 1))}
                  onNext={() => setPage(p => Math.min(pageCount - 1, p + 1))}
                  prevDisabled={safePage <= 0}
                  nextDisabled={safePage >= pageCount - 1}
                  prevLabel={t("stats.prevPage", "Previous Page")}
                  nextLabel={t("stats.nextPage", "Next Page")}
                  middle={<span>{t("stats.pageOf", "{{current}} / {{total}}", { current: safePage + 1, total: pageCount })}</span>}
                />
              )}
            </div>
          ) : null}
        </>
      ) : (
        <div className="ins-empty" data-testid="stats-empty">
          {statsFiltered ? t("stats.noDataFiltered", "Nothing matches these filters.") : t("stats.noData", "No data available")}
          {statsFiltered && (<>{" "}<button type="button" className="ins-chip" data-testid="stats-empty-clear" onClick={clearStatsFilters}>{t("filter.clearAll", "Clear filters")}</button></>)}
        </div>
      )}
      {notice && <FloatNotice message={notice.text} tone={notice.tone} onClose={closeNotice} />}
    </InsightPage>
  );
}

// ── 可排序表头 ──
interface SortableThProps {
  label: string;
  col: SortKey;
  align?: "left" | "right";
  className?: string;
  sortKey: SortKey;
  sortDir: SortDir;
  onSort: (k: SortKey) => void;
}

function SortableTh({ label, col, align = "right", className, sortKey, sortDir, onSort }: SortableThProps) {
  const active = sortKey === col;
  return (
    <th
      className={`sortable ${align === "right" ? "r" : ""} ${className ?? ""}`}
      aria-sort={active ? (sortDir === "asc" ? "ascending" : "descending") : undefined}
      onClick={() => onSort(col)}
    >
      <span style={{ display: "inline-flex", alignItems: "center", gap: 3, flexDirection: align === "left" ? "row" : "row-reverse" }}>
        {label}
        {active && (sortDir === "asc" ? <ArrowUp color="var(--accent)" /> : <ArrowDown color="var(--accent)" />)}
      </span>
    </th>
  );
}
