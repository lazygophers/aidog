// stats.ts — 从 services/api.ts 拆出（arch-redesign）；纯移动，零逻辑变更。

import { invoke } from "../transport";
import type { AlertsSummary, PlatformQuotaOverviewItem, QuotaSnapshot, QuotaSnapshotsQuery, ScatterHistogram, ScatterHistogramQuery, SessionStats, StatsQuery, StatsResult, StatsSettings } from "./types";

export const statsApi = {
  query: (query: StatsQuery) =>
    invoke<StatsResult>("stats_query", { query }),
  /** 会话归组聚合（magpie 票 08/09）：近 `days` 天按 session_key 聚合，缺省 7（后端 clamp 1..=90）。
   *  `clients`（issue #66）：客户端码过滤，空 / 省略 = 全部。 */
  sessionStats: (days?: number, clients?: string[]) =>
    invoke<SessionStats[]>("session_stats", { days, clients: clients?.length ? clients : undefined }),
  /** 批量查询：一次 IPC 拉多卡数据，结果顺序与 queries 一一对应。浮窗 N 卡用，消除 fan-out。 */
  queryBatch: (queries: StatsQuery[]) =>
    invoke<StatsResult[]>("stats_query_batch", { queries }),
  /** 清空聚合表并从 proxy_log 全量重建（启用日志后修复历史聚合）。 */
  rebuildFromLogs: () => invoke<void>("stats_rebuild_from_logs"),
  /** 散点直方图（#33）：服务端 bin 化的 (duration × cost) 计数矩阵，前端 ScatterChart 直接渲染。 */
  scatterHistogram: (query: ScatterHistogramQuery) =>
    invoke<ScatterHistogram>("scatter_histogram", { query }),
  /** 配额快照序列（#34）：时间窗内某平台（或全部平台）的余额历史，供配额趋势图。 */
  quotaSnapshots: (query: QuotaSnapshotsQuery) =>
    invoke<QuotaSnapshot[]>("quota_snapshots", { query }),
};

// ─── Stats Settings (聚合表 retention) ────────────────────


/** 首页预算刻度：全局日预算（美元，null = 未设置）与提醒汇总 / 额度总览（T0a）。 */
export const dailyBudgetApi = {
  get: () => invoke<number | null>("daily_budget_get"),
  /** null 清除；非有限数或 <= 0 后端报错。 */
  set: (value: number | null) => invoke<void>("daily_budget_set", { value }),
};

export const alertsApi = {
  /** 提醒汇总：只返回结构化字段（kind + reason），文案由前端翻译。 */
  summary: () => invoke<AlertsSummary>("alerts_summary"),
  /** 全部平台最紧额度窗口（无窗口平台不返回），替代逐平台调 platform_quota_window_levels。 */
  quotaOverview: () => invoke<PlatformQuotaOverviewItem[]>("quota_overview"),
};

export const statsSettingsApi = {
  get: () => invoke<StatsSettings>("stats_settings_get"),
  set: (settings: StatsSettings) =>
    invoke<void>("stats_settings_set", { settings }),
};

// ─── Model Testing Types & API ───────────────────────────

