// ── 浮窗卡片渲染（共享）──
// 浮窗 (src/popover.tsx) 与配置页实时预览 (src/pages/PopoverConfigTab.tsx) 共用，
// 单一事实源，避免预览与实际渲染漂移。
// 导出 renderGrid（按 row 二维网格）+ PopoverData / PopoverEntry / PopoverTrayColor 类型。

import React from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import type {
  TodayStats,
  PopoverConfig,
  PopoverItem,
  TodayPlatformStat,
  StatsOverview,
  StatsQuery,
  StatsResult,
  Group,
  GroupDetail,
} from "../services/api";
import { formatNumber, formatMoney, formatPercent } from "../utils/formatters";
import { LineChart, DonutChart, HourHeatBar, bucketMs } from "./charts";
import { useDisplayCurrency } from "../utils/displayCurrency";
import { platformBalanceUsd, useBalanceCurrencies } from "../utils/balanceCurrency";

/** 浮窗各统计卡数据：item.id → 该卡批量查询结果（一次 IPC 拉全部，见 popover.tsx）。 */
export type PopoverStatsMap = Map<string, StatsResult>;

// ─── Types ──────────────────────────────────────────────────

/** 浮窗内联颜色（兼容后端 TrayColor，mode 宽松为 string）。 */
export interface PopoverTrayColor {
  mode: string;
  value: string;
}

export interface PopoverEntry {
  name: string;
  value: string;
  color: PopoverTrayColor;
}

export interface PopoverData {
  config: PopoverConfig;
  entries: PopoverEntry[];
  today_stats: TodayStats;
  platform_today: TodayPlatformStat[];
  proxy_running: boolean;
  proxy_port: number;
}

type TFn = TFunction<"translation", undefined>;

// ─── Helpers ────────────────────────────────────────────────

export function resolveColor(color: PopoverTrayColor): string {
  if (color.mode === "preset") {
    const map: Record<string, string> = {
      red: "var(--color-danger)",
      green: "var(--color-success)",
      orange: "var(--color-warning)",
    };
    return map[color.value] || "var(--text-primary)";
  }
  if (color.mode === "custom" && color.value) {
    const hex = color.value.trim().replace(/^#/, "");
    if (hex.length === 6) return `#${hex}`;
  }
  return "var(--text-primary)";
}

/** 尺寸归一：缺省 / 非法 → "m"。 */
type Size = "s" | "m" | "l";
function normSize(size: PopoverItem["size"]): Size {
  return size === "s" || size === "l" ? size : "m";
}

/** item.color → 数值上色样式；follow / 缺省 → 无内联色（继承主题）。 */
function valueColorStyle(item: PopoverItem): React.CSSProperties | undefined {
  const c = item.color;
  if (!c || c.mode === "follow") return undefined;
  const col = resolveColor(c as PopoverTrayColor);
  return col === "var(--text-primary)" ? undefined : { color: col };
}

// ─── Item renderers ─────────────────────────────────────────

function ProxyStatus({ data }: { data: PopoverData }) {
  return (
    <div className="popover-header">
      <span
        className={`popover-status-dot${data.proxy_running ? " popover-status-dot--pulse" : ""}`}
        style={{
          background: data.proxy_running ? "var(--color-success)" : "var(--text-tertiary)",
          boxShadow: data.proxy_running ? "0 0 8px color-mix(in srgb, var(--color-success) 50%, transparent)" : undefined,
        }}
      />
      <span className="popover-header-text">
        {data.proxy_running ? `Running :${data.proxy_port}` : "Stopped"}
      </span>
    </div>
  );
}

function PlatformBalance({ data, size }: { data: PopoverData; size: Size }) {
  if (data.entries.length === 0) return null;
  return (
    <div className={`popover-section pc-${size}`}>
      {data.entries.map((e, i) => (
        <div className="popover-entry" key={i}>
          <span className="popover-entry-dot" style={{ background: resolveColor(e.color) }} />
          {size !== "s" && <span className="popover-entry-name">{e.name}</span>}
          <span className="popover-entry-value" style={{ color: resolveColor(e.color) }}>
            {e.value}
          </span>
        </div>
      ))}
    </div>
  );
}

function MetricRow({
  label,
  value,
  sub,
  size,
  colorStyle,
}: {
  label: string;
  value: string;
  sub?: string;
  size: Size;
  colorStyle?: React.CSSProperties;
}) {
  // s: 仅大数值（无标签）；m: 标签+值；l: 标签+值+副标。
  if (size === "s") {
    return (
      <div className="popover-section">
        <div className="popover-metric-row pc-s">
          <span className="popover-metric-value" style={colorStyle}>{value}</span>
        </div>
      </div>
    );
  }
  return (
    <div className={`popover-section pc-${size}`}>
      <div className="popover-metric-row">
        <span className="popover-metric-label">{label}</span>
        <span className="popover-metric-value" style={colorStyle}>{value}</span>
      </div>
      {size === "l" && sub && <div className="popover-metric-sub">{sub}</div>}
    </div>
  );
}

function PlatformToday({ data, size, colorStyle }: { data: PopoverData; size: Size; colorStyle?: React.CSSProperties }) {
  useDisplayCurrency();
  const { t } = useTranslation();
  return (
    <div className={`popover-section pc-${size}`}>
      <div className="popover-stats-title">{t("popover.platformToday", "Per-platform today")}</div>
      {data.platform_today.length === 0 ? (
        <div className="popover-empty">{t("popover.noUsageToday", "No usage today")}</div>
      ) : (
        data.platform_today.map((p) => (
          <div className="popover-platform-row" key={p.platform_id}>
            <span className="popover-platform-name">
              {p.platform_name || t("popover.unknownPlatform", "Unknown platform")}
            </span>
            <span className="popover-platform-value" data-testid="popover-platform-cost" style={colorStyle}>{formatMoney(p.cost)}</span>
            {/* s: 仅平台名+金额；m: +token；l: +token+请求数 */}
            {size !== "s" && <span className="popover-platform-sub">{formatNumber(p.tokens)} tok</span>}
            {size === "l" && (
              <span className="popover-platform-sub">{formatNumber(p.requests)} {t("popover.reqUnit", "req")}</span>
            )}
          </div>
        ))
      )}
    </div>
  );
}

// ─── Cost trend card ────────────────────────────────────────

const DAY_MS = 86_400_000;

/** scope/time_window → StatsQuery（overall=不传 filter；today=hourly，7d/30d=daily）。 */
export function buildTrendQuery(item: PopoverItem): StatsQuery {
  const now = Date.now();
  const window = item.time_window ?? "7d";
  let start: number;
  let granularity: StatsQuery["granularity"];
  if (window === "today") {
    const d = new Date();
    d.setHours(0, 0, 0, 0);
    start = d.getTime();
    granularity = "hourly";
  } else {
    const days = window === "30d" ? 30 : 7;
    start = now - days * DAY_MS;
    granularity = "daily";
  }
  const q: StatsQuery = { start, end: now, granularity };
  const scope = item.scope ?? "overall";
  if (scope === "group" && item.scope_ref) {
    q.filter_group = item.scope_ref;
  } else if (scope === "platform" && item.scope_ref) {
    q.filter_platform = item.scope_ref;
  }
  return q;
}

/** 需要统计查询的卡片类型（其余卡片用 popover_data / groupDetails，不发查询）。 */
const STATS_ITEM_TYPES = new Set([
  "cost_trend",
  "platform_metric",
  "platform_share",
  "hour_heatbar",
  "group_cost",
  "group_tokens",
  "group_requests",
]);

/** 单卡的查询参数（含强制今日窗）；不需查询 → null。 */
function buildItemQuery(item: PopoverItem): StatsQuery | null {
  if (!STATS_ITEM_TYPES.has(item.item_type)) return null;
  // group_tokens / group_requests / hour_heatbar 强制今日窗（hour_heatbar 固定 hourly 24 桶），与原逐卡逻辑一致。
  const eff =
    item.item_type === "group_tokens" || item.item_type === "group_requests" || item.item_type === "hour_heatbar"
      ? ({ ...item, time_window: "today" } as PopoverItem)
      : item;
  const q = buildTrendQuery(eff);
  // 环形卡：series_by=platform 拆平台序列（chart-engine D1），前端逐序列聚合成占比条目。
  if (item.item_type === "platform_share") q.series_by = "platform";
  return q;
}

/**
 * 收集浮窗一帧所需的全部统计查询，返回 { itemIds, queries } 平行数组（顺序对齐，供批量 IPC）。
 * 消费端按下标把 StatsResult 写回 item.id → StatsResult 的 map（见 popover.tsx）。
 */
export function collectStatsQueries(config: PopoverConfig): { itemIds: string[]; queries: StatsQuery[] } {
  const itemIds: string[] = [];
  const queries: StatsQuery[] = [];
  for (const item of config.items) {
    if (!item.visible) continue;
    const q = buildItemQuery(item);
    if (q) {
      itemIds.push(item.id);
      queries.push(q);
    }
  }
  return { itemIds, queries };
}

/** cost_trend 卡片标题（体现 scope）。 */
function trendTitle(item: PopoverItem, data: PopoverData, t: TFn): string {
  const scope = item.scope ?? "overall";
  if (scope === "platform" && item.scope_ref) {
    const pid = Number(item.scope_ref);
    const p = data.platform_today.find((x) => x.platform_id === pid);
    const name = p?.platform_name || item.scope_ref;
    return t("popover.trendPlatformTitle", "{{name}} Cost Trend", { name });
  }
  if (scope === "group") {
    return t("popover.trendGroupTitle", "Group Cost Trend");
  }
  return t("popover.trendOverallTitle", "Overall Cost Trend");
}

/** 重试回调由 popover.tsx 提供（重拉 popover_data + 统计批量）；没有 Provider 时只显示原因。 */
export const PopoverRetryContext = React.createContext<(() => void) | null>(null);

function LoadFailed({ t }: { t: TFn }) {
  const retry = React.useContext(PopoverRetryContext);
  return (
    <div className="popover-empty" data-testid="popover-load-failed">
      {t("popover.trendLoadError", "Couldn't load data. The kernel may not be running.")}
      {retry && (
        <>
          {" "}
          <button type="button" className="popover-retry" data-testid="popover-load-retry" onClick={retry}>{t("action.retry", "Retry")}</button>
        </>
      )}
    </div>
  );
}

export function CostTrendCard({
  item,
  data,
  size,
  colorStyle,
  t,
  stats,
  statsLoaded,
}: {
  item: PopoverItem;
  data: PopoverData;
  size: Size;
  colorStyle?: React.CSSProperties;
  t: TFn;
  stats?: StatsResult;
  statsLoaded: boolean;
}) {
  useDisplayCurrency();
  // 批量查询已全局拉取：未加载完成 → loading；加载完但本卡缺结果 → failed。
  const failed = statsLoaded && !stats;
  const buckets = stats ? stats.buckets : null;
  const total = buckets ? buckets.reduce((s, b) => s + b.total_cost, 0) : 0;

  return (
    <div className={`popover-section pc-${size}`}>
      {/* s: 无标题，仅迷你曲线；m/l: 标题；l: 额外汇总行 */}
      {size !== "s" && <div className="popover-stats-title">{trendTitle(item, data, t)}</div>}
      {failed ? (
        <LoadFailed t={t} />
      ) : buckets === null ? (
        <div className="popover-empty">{t("common.loading", "Loading...")}</div>
      ) : buckets.length === 0 ? (
        <div className="popover-empty">{t("popover.noUsageToday", "No usage today")}</div>
      ) : (
        <>
          {/* 公共层 LineChart 迷你化（T8 迁移，旧内联 SVG 曲线已删） */}
          <LineChart
            mini
            height={size === "s" ? 44 : size === "m" ? 56 : 72}
            config={{ v: { label: t("popover.trendCostSeries", "Cost") } }}
            data={buckets.map((b) => ({ x: bucketMs(b.time_bucket), v: b.total_cost }))}
            valueFormat={formatMoney}
          />
          {size === "l" && (
            <div className="popover-metric-sub">
              {t("popover.trendTotal", "Total")} <span style={colorStyle}>{formatMoney(total)}</span>
            </div>
          )}
        </>
      )}
    </div>
  );
}

// ─── Platform share card（环形，spec §C2 三件套之二）─────────

/** platform_share：窗口内各平台花费占比（series_by=platform 逐序列聚合）。 */
function PlatformShareCard({
  size,
  t,
  stats,
  statsLoaded,
}: {
  size: Size;
  t: TFn;
  stats?: StatsResult;
  statsLoaded: boolean;
}) {
  useDisplayCurrency();
  const failed = statsLoaded && !stats;
  const series = stats ? stats.series : null;
  // 逐序列聚合窗口总花费 → DonutChart 占比条目（value 0 的序列被组件自身过滤，这里先滤掉算有效数）
  const entries = series
    ? series.map((s) => ({
        name: s.name,
        value: s.buckets.reduce((sum, b) => sum + b.total_cost, 0),
      }))
    : null;
  const effective = entries ? entries.filter((e) => e.value > 0) : [];

  return (
    <div className={`popover-section pc-${size}`}>
      {size !== "s" && <div className="popover-stats-title">{t("popover.itemPlatformShare", "Platform share")}</div>}
      {failed ? (
        <LoadFailed t={t} />
      ) : entries === null ? (
        <div className="popover-empty">{t("common.loading", "Loading...")}</div>
      ) : effective.length < 2 ? (
        // 不足两个有效扇区构不成占比（与 DonutChart 空态判据一致），诚实空态不画假环
        <div className="popover-empty">{t("charts.noData", "No data available")}</div>
      ) : (
        <DonutChart
          mini
          data={effective}
          topN={size === "s" ? 3 : 4}
          size={size === "s" ? 64 : size === "m" ? 88 : 104}
          showLegend={size !== "s"}
          formatValue={formatMoney}
          centerLabel={t("popover.trendTotal", "Total")}
        />
      )}
    </div>
  );
}

// ─── Hour heat bar card（迷你热力条，spec §C2 三件套之三）────

/** hour_heatbar：今日 0-23 时请求量热力横条（固定今日窗，请求密度与 HourHeatmap 同口径）。 */
function HourHeatCard({
  size,
  t,
  stats,
  statsLoaded,
}: {
  size: Size;
  t: TFn;
  stats?: StatsResult;
  statsLoaded: boolean;
}) {
  const failed = statsLoaded && !stats;
  const buckets = stats ? stats.buckets : null;

  return (
    <div className={`popover-section pc-${size}`}>
      {size !== "s" && <div className="popover-stats-title">{t("popover.itemHourHeat", "Today's activity")}</div>}
      {failed ? (
        <LoadFailed t={t} />
      ) : buckets === null ? (
        <div className="popover-empty">{t("common.loading", "Loading...")}</div>
      ) : buckets.length === 0 ? (
        <div className="popover-empty">{t("popover.noUsageToday", "No usage today")}</div>
      ) : (
        <HourHeatBar
          data={buckets.map((b) => ({
            hour: new Date(bucketMs(b.time_bucket)).getHours(),
            value: b.total_requests,
          }))}
          formatValue={formatNumber}
          ariaLabel={t("popover.itemHourHeat", "Today's activity")}
        />
      )}
    </div>
  );
}

// ─── Platform metric card ───────────────────────────────────

/** platform_metric 卡片标题（取平台名，兜底 scope_ref）。 */
function platformMetricTitle(item: PopoverItem, data: PopoverData, t: TFn): string {
  const ref = item.scope_ref ?? "";
  const pid = Number(ref);
  const p = data.platform_today.find((x) => x.platform_id === pid);
  const name = p?.platform_name || ref || t("popover.unknownPlatform", "Unknown platform");
  return t("popover.platformMetricTitle", "{{name}} Usage", { name });
}

function PlatformMetricCard({
  item,
  data,
  size,
  colorStyle,
  t,
  stats,
  statsLoaded,
}: {
  item: PopoverItem;
  data: PopoverData;
  size: Size;
  colorStyle?: React.CSSProperties;
  t: TFn;
  stats?: StatsResult;
  statsLoaded: boolean;
}) {
  useDisplayCurrency();
  const failed = statsLoaded && !stats;
  const overview: StatsOverview | null = stats ? stats.overview : null;

  // token 口径与 today_tokens 对齐（input + output，不含 cache）。
  const tokens = overview ? overview.total_input_tokens + overview.total_output_tokens : 0;

  return (
    <div className={`popover-section pc-${size}`}>
      {size !== "s" && <div className="popover-stats-title">{platformMetricTitle(item, data, t)}</div>}
      {failed ? (
        <LoadFailed t={t} />
      ) : overview === null ? (
        <div className="popover-empty">{t("common.loading", "Loading...")}</div>
      ) : (
        <>
          <div className="popover-platform-row">
            <span className="popover-platform-value" style={colorStyle}>{formatMoney(overview.total_cost)}</span>
            {/* s: 仅金额；m: +token；l: +token in/out 拆分 */}
            {size !== "s" && <span className="popover-platform-sub">{formatNumber(tokens)} tok</span>}
          </div>
          {size === "l" && (
            <div className="popover-metric-sub">
              {t("popover.tokenIn", "in")} {formatNumber(overview.total_input_tokens)} · {t("popover.tokenOut", "out")} {formatNumber(overview.total_output_tokens)}
            </div>
          )}
        </>
      )}
    </div>
  );
}

// ─── Group metric cards ─────────────────────────────────────

/** group_* 卡片分组名（按 group_key 查 groups，兜底 scope_ref）。 */
function groupName(item: PopoverItem, groups: Group[], t: TFn): string {
  const ref = item.scope_ref ?? "";
  const g = groups.find((x) => x.group_key === ref);
  return g?.name || ref || t("popover.trendScopeGroup", "Group");
}

/** group_cost：分组金额（带时间窗，overview.total_cost）。 */
function GroupCostCard({
  item,
  groups,
  size,
  colorStyle,
  t,
  stats,
  statsLoaded,
}: {
  item: PopoverItem;
  groups: Group[];
  size: Size;
  colorStyle?: React.CSSProperties;
  t: TFn;
  stats?: StatsResult;
  statsLoaded: boolean;
}) {
  useDisplayCurrency();
  const failed = statsLoaded && !stats;
  const overview: StatsOverview | null = stats ? stats.overview : null;

  return (
    <div className={`popover-section pc-${size}`}>
      {size !== "s" && <div className="popover-stats-title">{t("popover.groupCostTitle", "{{name}} Cost", { name: groupName(item, groups, t) })}</div>}
      {failed ? (
        <LoadFailed t={t} />
      ) : overview === null ? (
        <div className="popover-empty">{t("common.loading", "Loading...")}</div>
      ) : (
        <>
          <div className="popover-metric-row">
            <span className="popover-metric-value" style={colorStyle}>{formatMoney(overview.total_cost)}</span>
          </div>
          {size === "l" && (
            <div className="popover-metric-sub">
              {formatNumber(overview.total_requests)} {t("popover.reqUnit", "req")} · {formatNumber(overview.total_input_tokens + overview.total_output_tokens)} tok
            </div>
          )}
        </>
      )}
    </div>
  );
}

/** group_tokens：分组今日 Token（input+output，固定今日窗）。 */
function GroupTokensCard({
  item,
  groups,
  size,
  colorStyle,
  t,
  stats,
  statsLoaded,
}: {
  item: PopoverItem;
  groups: Group[];
  size: Size;
  colorStyle?: React.CSSProperties;
  t: TFn;
  stats?: StatsResult;
  statsLoaded: boolean;
}) {
  // 时间窗强制今日由 buildItemQuery 处理（与原逐卡 query 一致）。
  const failed = statsLoaded && !stats;
  const overview: StatsOverview | null = stats ? stats.overview : null;

  const tokens = overview ? overview.total_input_tokens + overview.total_output_tokens : 0;

  return (
    <div className={`popover-section pc-${size}`}>
      {size !== "s" && <div className="popover-stats-title">{t("popover.groupTokensTitle", "{{name}} Tokens Today", { name: groupName(item, groups, t) })}</div>}
      {failed ? (
        <LoadFailed t={t} />
      ) : overview === null ? (
        <div className="popover-empty">{t("common.loading", "Loading...")}</div>
      ) : (
        <>
          <div className="popover-metric-row">
            <span className="popover-metric-value" style={colorStyle}>{formatNumber(tokens)} tok</span>
          </div>
          {size === "l" && (
            <div className="popover-metric-sub">
              {t("popover.tokenIn", "in")} {formatNumber(overview.total_input_tokens)} · {t("popover.tokenOut", "out")} {formatNumber(overview.total_output_tokens)}
            </div>
          )}
        </>
      )}
    </div>
  );
}

/** group_requests：分组今日请求数（固定今日窗，overview.total_requests）。 */
function GroupRequestsCard({
  item,
  groups,
  size,
  colorStyle,
  t,
  stats,
  statsLoaded,
}: {
  item: PopoverItem;
  groups: Group[];
  size: Size;
  colorStyle?: React.CSSProperties;
  t: TFn;
  stats?: StatsResult;
  statsLoaded: boolean;
}) {
  // 时间窗强制今日由 buildItemQuery 处理（与原逐卡 query 一致）。
  const failed = statsLoaded && !stats;
  const overview: StatsOverview | null = stats ? stats.overview : null;

  return (
    <div className={`popover-section pc-${size}`}>
      {size !== "s" && <div className="popover-stats-title">{t("popover.groupRequestsTitle", "{{name}} Requests Today", { name: groupName(item, groups, t) })}</div>}
      {failed ? (
        <LoadFailed t={t} />
      ) : overview === null ? (
        <div className="popover-empty">{t("common.loading", "Loading...")}</div>
      ) : (
        <>
          <div className="popover-metric-row">
            <span className="popover-metric-value" style={colorStyle}>{formatNumber(overview.total_requests)}</span>
          </div>
          {size === "l" && (
            <div className="popover-metric-sub">
              {t("popover.successRate", "Success rate")} {formatPercent(overview.success_rate, 0)}
            </div>
          )}
        </>
      )}
    </div>
  );
}

/** group_balance：分组余额（组内平台 est_balance_remaining 求和，点时值）。 */
function GroupBalanceCard({
  item,
  groups,
  groupDetails,
  size,
  colorStyle,
  t,
}: {
  item: PopoverItem;
  groups: Group[];
  groupDetails: GroupDetail[] | null;
  size: Size;
  colorStyle?: React.CSSProperties;
  t: TFn;
}) {
  useDisplayCurrency();
  useBalanceCurrencies();
  const ref = item.scope_ref ?? "";
  const detail = groupDetails?.find((d) => d.group.group_key === ref);
  // est_balance_remaining 是各平台原币种：逐平台折 USD 再求和（票 08）。
  const balance = detail
    ? detail.platforms.reduce((sum, p) => sum + platformBalanceUsd(p.platform.id, p.platform.est_balance_remaining || 0), 0)
    : 0;

  return (
    <div className={`popover-section pc-${size}`}>
      {size !== "s" && <div className="popover-stats-title">{t("popover.groupBalanceTitle", "{{name}} Balance", { name: groupName(item, groups, t) })}</div>}
      {groupDetails === null ? (
        <div className="popover-empty">{t("common.loading", "Loading...")}</div>
      ) : detail === undefined ? (
        <div className="popover-empty">{t("popover.trendNoGroup", "No groups")}</div>
      ) : (
        <>
          <div className="popover-metric-row">
            <span className="popover-metric-value" data-testid="popover-group-balance" style={colorStyle}>{formatMoney(balance)}</span>
          </div>
          {size === "l" && (
            <div className="popover-metric-sub">
              {detail.platforms.length} {t("popover.platformsUnit", "platforms")}
            </div>
          )}
        </>
      )}
    </div>
  );
}

/** 统计数据上下文：批量结果 map（item.id → StatsResult）+ 是否已完成首次批量加载。 */
export interface PopoverStatsCtx {
  map: PopoverStatsMap;
  loaded: boolean;
}

/** 单 item 渲染（按 type 分发，读 size/color）。 */
export function renderItem(
  item: PopoverItem,
  data: PopoverData,
  groups: Group[],
  groupDetails: GroupDetail[] | null,
  t: TFn,
  statsCtx: PopoverStatsCtx,
): React.ReactNode {
  const size = normSize(item.size);
  const cs = valueColorStyle(item);
  const stats = statsCtx.map.get(item.id);
  const statsLoaded = statsCtx.loaded;
  switch (item.item_type) {
    case "proxy_status":
      return <ProxyStatus key={item.id} data={data} />;
    case "platform_balance":
      return <PlatformBalance key={item.id} data={data} size={size} />;
    case "today_cost":
      return <MetricRow key={item.id} label={t("popover.todayCost", "Today's cost")} value={formatMoney(data.today_stats.cost)} sub={t("popover.todayCostSub", "Total cost today")} size={size} colorStyle={cs} />;
    case "today_cache_rate":
      return <MetricRow key={item.id} label={t("popover.todayCacheRate", "Today's cache rate")} value={formatPercent(data.today_stats.cache_rate, 0)} sub={t("popover.todayCacheRateSub", "Cache hit ratio")} size={size} colorStyle={cs} />;
    case "today_tokens":
      return <MetricRow key={item.id} label={t("popover.todayTokens", "Today's tokens")} value={formatNumber(data.today_stats.tokens)} sub={t("popover.todayTokensSub", "Total tokens today")} size={size} colorStyle={cs} />;
    case "platform_today":
      return <PlatformToday key={item.id} data={data} size={size} colorStyle={cs} />;
    case "cost_trend":
      return <CostTrendCard key={item.id} item={item} data={data} size={size} colorStyle={cs} t={t} stats={stats} statsLoaded={statsLoaded} />;
    case "platform_share":
      return <PlatformShareCard key={item.id} size={size} t={t} stats={stats} statsLoaded={statsLoaded} />;
    case "hour_heatbar":
      return <HourHeatCard key={item.id} size={size} t={t} stats={stats} statsLoaded={statsLoaded} />;
    case "platform_metric":
      return <PlatformMetricCard key={item.id} item={item} data={data} size={size} colorStyle={cs} t={t} stats={stats} statsLoaded={statsLoaded} />;
    case "group_cost":
      return <GroupCostCard key={item.id} item={item} groups={groups} size={size} colorStyle={cs} t={t} stats={stats} statsLoaded={statsLoaded} />;
    case "group_tokens":
      return <GroupTokensCard key={item.id} item={item} groups={groups} size={size} colorStyle={cs} t={t} stats={stats} statsLoaded={statsLoaded} />;
    case "group_requests":
      return <GroupRequestsCard key={item.id} item={item} groups={groups} size={size} colorStyle={cs} t={t} stats={stats} statsLoaded={statsLoaded} />;
    case "group_balance":
      return <GroupBalanceCard key={item.id} item={item} groups={groups} groupDetails={groupDetails} size={size} colorStyle={cs} t={t} />;
    default:
      return null;
  }
}

/** 按 row 分组的二维网格渲染：effectiveRow = row ?? order；每行 cols = config.rows?.[row]?.cols ?? 1。 */
export function renderGrid(
  config: PopoverConfig,
  data: PopoverData,
  groups: Group[],
  groupDetails: GroupDetail[] | null,
  t: TFn,
  statsCtx: PopoverStatsCtx,
): React.ReactNode {
  const visible = config.items.filter((i) => i.visible);
  // 行分组：缺省 row 回退 order（老配置各占一行）。
  const rowMap = new Map<number, PopoverItem[]>();
  for (const item of visible) {
    const row = item.row ?? item.order;
    const list = rowMap.get(row);
    if (list) list.push(item);
    else rowMap.set(row, [item]);
  }
  const rowNums = [...rowMap.keys()].sort((a, b) => a - b);
  return rowNums.map((row) => {
    const items = rowMap.get(row)!.sort((a, b) => a.order - b.order);
    const cols = config.rows?.[row]?.cols ?? 1;
    return (
      <div
        key={row}
        className="popover-grid-row"
        style={{ gridTemplateColumns: `repeat(${cols}, minmax(0, 1fr))` }}
      >
        {items.map((item) => (
          <div key={item.id} className="popover-grid-cell">
            {renderItem(item, data, groups, groupDetails, t, statsCtx)}
          </div>
        ))}
      </div>
    );
  });
}
