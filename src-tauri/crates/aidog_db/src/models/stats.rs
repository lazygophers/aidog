/// 单个时段窗口。serde 字段名直接对齐 JSON / TS `TimeWindow`。
///
/// 时段基准：`timezone`（IANA 名，如 `Asia/Shanghai`）；缺省 / 非法 = UTC（向后兼容）。
/// `start_hour` / `end_hour` / `days_of_week` / `days_of_month` 均按该时区的**本地时刻**解释。
///
/// 向后兼容：旧数据无 `start_minute` / `end_minute` / `days_of_month` / `timezone` → None
/// （`start_minute`/`end_minute` None=0，`days_of_month` None=不过滤，`timezone` None=UTC）。
/// `Serialize` 供 `PlatformExtra`（gateway/models/platform.rs）整体往返测试用。
#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct TimeWindow {
    pub start_hour: i32,
    pub end_hour: i32,
    pub multiplier: f64,
    /// 窗口时区（IANA 名，如 `Asia/Shanghai`）；缺省 = UTC（向后兼容）。
    /// 时段按该时区本地 xx:xx–xx:xx 解释；与 TS `TimeWindow.timezone?: string` 对称。
    #[serde(default)]
    pub timezone: Option<String>,
    #[serde(default)]
    pub days_of_week: Option<Vec<i32>>,
    /// 分钟精度起点（0-59）；缺省 = 0（仅 hour 精度，向后兼容）。
    #[serde(default)]
    pub start_minute: Option<i32>,
    /// 分钟精度终点（0-59）；缺省 = 0（仅 hour 精度，向后兼容）。
    #[serde(default)]
    pub end_minute: Option<i32>,
    /// 月内日过滤（1-31）；缺省 = 不过滤；与 `days_of_week` 在 UI 层互斥（hit 层同时 Some 时取 AND 兜底）。
    #[serde(default)]
    pub days_of_month: Option<Vec<i32>>,
    /// 节假日日历类型过滤；与 `days_of_week` 互斥。
    #[serde(default)]
    pub day_type: Option<String>,
    /// 节假日日历覆盖码；缺省时由平台选择或 registry 默认补足。
    #[serde(default)]
    pub holiday_calendar: Option<String>,
    /// model scope（model 维度过滤，PRD 07-09 D2）；缺省 / None = 全平台模型生效（向后兼容）。
    /// 元素支持 `"glm-5.2*"` 后缀通配（覆盖 `glm-5.2` / `glm-5.2-turbo`），exact-first。
    /// 与 TS `TimeWindow.models?: string[]` 对称（跨层一致，见 cross-layer-rules.md）。
    #[serde(default)]
    pub models: Option<Vec<String>>,
    /// 生效期起点（Unix 秒，PRD 07-09 D2 福利期自动切换）；缺省 / None = 立即可用。
    /// `epoch_sec < start_at` → 窗口尚未启用，跳过（first-match 继续后续窗口）。
    /// 与 TS `TimeWindow.start_at?: number` 对称。
    #[serde(default)]
    pub start_at: Option<i64>,
    /// 生效期终点（Unix 秒，PRD 07-09 D2）；缺省 / None = 永久。
    /// `epoch_sec >= end_at` → 窗口已失效，跳过。
    /// 与 TS `TimeWindow.end_at?: number` 对称。
    #[serde(default)]
    pub end_at: Option<i64>,
}

// 统计查询与聚合结果模型。

use super::StatusErrorCount;
use serde::{Deserialize, Serialize};
use ts_rs::TS;

#[derive(Debug, Clone, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct StatsQuery {
    #[ts(optional, type = "number | null")]
    pub start: Option<i64>,
    #[ts(optional, type = "number | null")]
    pub end: Option<i64>,
    #[ts(optional)]
    pub granularity: Option<String>,
    #[ts(optional)]
    pub group_by: Option<String>,
    #[ts(optional)]
    pub filter_group: Option<String>,
    #[ts(optional)]
    pub filter_model: Option<String>,
    #[ts(optional)]
    pub filter_platform: Option<String>,
    /// 仅统计 coding plan 平台（endpoints 任一 coding_plan=true，spec B3）。
    /// true = 过滤；false / None = 不过滤。
    #[ts(optional)]
    pub filter_coding_plan: Option<bool>,
    /// 客户端码过滤（issue #66）：列表空 / None = 全部客户端。
    #[ts(optional)]
    pub filter_clients: Option<Vec<String>>,
    /// 交叉聚合维度（chart-engine D1 / #32）：值 = `platform` / `model` / `group` / `client`。
    /// Some → `series` 按该维度拆分返回；None / 未识别值 → `series` 空数组（向后兼容）。
    /// 字段名与既有 `group_by` / `filter_*` 一致走 snake_case（前端 StatsQuery 同名）。
    #[ts(optional)]
    pub series_by: Option<String>,
    /// 维度基数上限（chart-engine D3 / #32）：约束 `dimension_data` 与 `series` 条数，
    /// 缺省 50（替换原 SQL 硬编码 LIMIT 50）。
    #[ts(optional)]
    pub limit: Option<u32>,
}

#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct StatsOverview {
    pub total_requests: i32,
    pub success_rate: f64,
    #[ts(type = "number")]
    pub total_input_tokens: i64,
    #[ts(type = "number")]
    pub total_output_tokens: i64,
    #[ts(type = "number")]
    pub total_cache_tokens: i64,
    pub cache_rate: f64,
    pub avg_duration_ms: f64,
    pub total_cost: f64,
}

#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct StatsBucket {
    pub time_bucket: String,
    pub total_requests: i32,
    pub success_count: i32,
    pub error_count: i32,
    #[ts(type = "number")]
    pub input_tokens: i64,
    #[ts(type = "number")]
    pub output_tokens: i64,
    #[ts(type = "number")]
    pub cache_tokens: i64,
    pub avg_duration_ms: f64,
    pub total_cost: f64,
    /// 桶内首字延迟（TTFT）中位数（ms）；桶内无 TTFT 样本 = None。数据源 proxy_log.attempts 末项 ttfb_ms。
    #[serde(default)]
    #[ts(optional, type = "number | null")]
    pub ttft_p50_ms: Option<f64>,
}

#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct DimensionEntry {
    pub name: String,
    pub total_requests: i32,
    pub success_count: i32,
    #[ts(type = "number")]
    pub input_tokens: i64,
    #[ts(type = "number")]
    pub output_tokens: i64,
    #[ts(type = "number")]
    pub cache_tokens: i64,
    pub cache_rate: f64,
    pub avg_duration_ms: f64,
    pub total_cost: f64,
}

#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct StatsSeries {
    /// 维度值（platform 维度 = 平台名；model / group 维度 = 列值）。
    pub name: String,
    pub buckets: Vec<StatsBucket>,
}

#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct StatsResult {
    pub overview: StatsOverview,
    pub buckets: Vec<StatsBucket>,
    pub dimension_data: Vec<DimensionEntry>,
    /// 当前筛选范围（日期 + 分组 + 平台，不含 filter_model）内实际有记录的模型名，
    /// 供前端模型筛选下拉使用（避免列出配置过但无请求的模型）。
    pub available_models: Vec<String>,
    /// 交叉聚合序列（chart-engine D1 / #32）：`series_by` 有值时按维度拆分的逐桶序列；
    /// 未传 → 空数组（向后兼容）。serde default 容忍旧 JSON 无该键。
    #[serde(default)]
    pub series: Vec<StatsSeries>,
    /// 窗口内实际出现的客户端码（issue #66）：受时间 / 分组 / 平台过滤、不受客户端过滤，
    /// 供前端客户端筛选下拉（与 available_models 同口径）。serde default 容忍旧 JSON。
    #[serde(default)]
    pub available_clients: Vec<String>,
    /// 窗口内首字延迟（TTFT）p50 / p95（ms）；无样本 = None。
    #[serde(default)]
    #[ts(optional, type = "number | null")]
    pub ttft_p50_ms: Option<f64>,
    #[serde(default)]
    #[ts(optional, type = "number | null")]
    pub ttft_p95_ms: Option<f64>,
    /// 窗口内失败请求（status_code >= 400）按状态码分布，次数降序。
    #[serde(default)]
    pub error_by_status: Vec<StatusErrorCount>,
}

/// 散点直方图查询（chart-engine D2 / #33）：时间窗 + 可选 filter，
/// filter 语义对齐 `StatsQuery` 的同名 `filter_*` 字段（不含粒度/分组/序列维度——
/// 散点矩阵本身即结果形态，无桶粒度与维度拆分概念）。
#[derive(Debug, Clone, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct ScatterHistogramQuery {
    #[ts(optional, type = "number | null")]
    pub start: Option<i64>,
    #[ts(optional, type = "number | null")]
    pub end: Option<i64>,
    #[ts(optional)]
    pub filter_group: Option<String>,
    #[ts(optional)]
    pub filter_model: Option<String>,
    #[ts(optional)]
    pub filter_platform: Option<String>,
    /// 仅统计 coding plan 平台（语义同 `StatsQuery.filter_coding_plan`）。
    #[ts(optional)]
    pub filter_coding_plan: Option<bool>,
    /// 客户端码过滤（issue #66）：列表空 / None = 全部客户端。
    #[ts(optional)]
    pub filter_clients: Option<Vec<String>>,
}

/// 散点直方图（chart-engine D2 / #33）：服务端 bin 化的 `(duration_bin × cost_bin)` 矩阵。
/// `counts[i][j]` = duration 落第 i 个 bin 且 est_cost 落第 j 个 bin 的请求数；
/// 边界数组长度 = bin 数 + 1（`[start, start+step, ..., start+n*step]`）。
/// 空窗口 / 全过滤掉 → 三个数组全空（不报错）。
#[derive(Debug, Clone, Serialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct ScatterHistogram {
    /// duration bin 边界（ms）。
    pub duration_bins: Vec<f64>,
    /// est_cost bin 边界（$）。
    pub cost_bins: Vec<f64>,
    /// u64 越过 JS 安全整数区间的概率可忽略（单 bin 请求数 < 2^53），按 number 导出。
    #[ts(type = "Array<Array<number>>")]
    pub counts: Vec<Vec<u64>>,
}

/// 配额快照查询（chart-engine D4 / #34）：时间窗 + 可选平台过滤，
/// 返回快照序列（`QuotaSnapshot` 按 created_at 升序），供 C4 仪表盘趋势与 Stats 配额 tab。
#[derive(Debug, Clone, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct QuotaSnapshotsQuery {
    #[ts(optional, type = "number | null")]
    pub start: Option<i64>,
    #[ts(optional, type = "number | null")]
    pub end: Option<i64>,
    /// 限定平台；None = 全部平台。
    #[ts(optional, type = "number | null")]
    pub platform_id: Option<u64>,
}

/// 单条配额快照（chart-engine D4 / #34）：真实余额查询成功时的 `est_balance_remaining` 落库值。
#[derive(Debug, Clone, Serialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct QuotaSnapshot {
    #[ts(type = "number")]
    pub platform_id: i64,
    pub est_balance_remaining: f64,
    /// 毫秒 Unix 时间戳。
    #[ts(type = "number")]
    pub created_at: i64,
}

/// 单档配额快照（订阅消耗曲线分档改版）：某平台某档位一次 quota 查询的解析值。
/// `platform_quota_tier_snapshots` 返回 queried_at 升序序列，前端按 tier_name 分组画剩余%轨迹。
#[derive(Debug, Clone, Serialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct QuotaTierSnapshot {
    /// 档位名（five_hour / weekly_limit / mcp_monthly …）。
    pub tier_name: String,
    /// 计费单位（tokens / prompt_count / mcp_time）。
    pub unit: String,
    /// 已用百分比（0-100）。
    pub utilization: f64,
    #[ts(type = "number | null")]
    pub limit_value: Option<f64>,
    #[ts(type = "number | null")]
    pub remaining: Option<f64>,
    /// 重置时间 ISO 8601；空串 = 未知。
    pub resets_at: String,
    /// 毫秒 Unix 时间戳（= 查询时刻 PlatformQuota.queried_at）。
    #[ts(type = "number")]
    pub queried_at: i64,
}
