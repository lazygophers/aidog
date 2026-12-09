//! 界面数据源补齐（T0a）：提醒汇总 / 额度总览 / 代理状态明细 / 日志状态计数 / 错误按状态码分布。

use super::PlatformQuotaWindowLevel;
use serde::{Deserialize, Serialize};
use ts_rs::TS;

/// 提醒条目（`alerts_summary`）。文案不在后端拼：前端按 `kind` + `reason` 翻译。
///
/// kind：`cooldown`（冷却中，reason = rate_limit / quota_verdict / auth / balance；value = 剩余秒，until_ms = 截止）/
/// `breaker`（熔断踢出中，value = 连续失败次数，until_ms = 截止）/
/// `peak_disabled`（高峰期禁用中）/ `quota`（额度窗口将尽，reason = 窗口 key，value = 已用比例 0..1，until_ms = 窗口重置时刻）/
/// `expired`（已过期，until_ms = 过期时刻）/ `offline`（自动禁用，reason = auto_disabled，until_ms = 下次试探时刻）。
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct AlertItem {
    pub kind: String,
    pub reason: String,
    #[ts(type = "number")]
    pub platform_id: u64,
    pub platform_name: String,
    pub value: f64,
    #[ts(type = "number")]
    pub until_ms: i64,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct AlertsSummary {
    /// 条目总数（= items.len()）。
    pub count: u32,
    pub items: Vec<AlertItem>,
}

/// 单平台最紧额度窗口（`quota_overview`）：remaining_ratio 最小的窗口。无额度窗口的平台不返回。
#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct PlatformQuotaOverviewItem {
    #[ts(type = "number")]
    pub platform_id: u64,
    pub platform_name: String,
    pub tightest: PlatformQuotaWindowLevel,
}

/// 代理状态明细（`proxy_status_detail`）。旧命令 `proxy_status`（bool）保持不变。
#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct ProxyStatusDetail {
    pub running: bool,
    /// 运行中 = 实际监听端口；未运行 = 已保存的设置端口。
    pub port: u16,
    /// 本次启动时刻（unix ms）；未运行 = 0。已运行时长由前端算。
    #[ts(type = "number")]
    pub started_at_ms: i64,
}

/// 日志按状态计数（`proxy_log_count_by_status`）：忽略 filter.status，同一其余筛选下分别计数。
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct ProxyLogStatusCounts {
    pub total: u32,
    pub success: u32,
    pub failed: u32,
}

/// 错误按状态码分布的一项（`StatsResult.error_by_status`）。
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct StatusErrorCount {
    pub code: i32,
    pub count: u32,
}
