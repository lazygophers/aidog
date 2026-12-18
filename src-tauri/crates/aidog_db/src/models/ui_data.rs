//! 界面数据源补齐（T0a）：提醒汇总 / 额度总览 / 代理状态明细 / 日志状态计数 / 错误按状态码分布。

use super::{PlatformHealthDetail, PlatformQuotaWindowLevel, PlatformRateOccupancy};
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

/// 平台行实时数据（`platform_live_all`）：一次返回全部平台的健康明细 / 额度窗口水位 / 限频占用，
/// 取代平台列表每行各调三个 RPC（N+1）。每个平台恒有一项；无额度窗口 / 无限频计数 = 空数组。
#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct PlatformLiveItem {
    #[ts(type = "number")]
    pub platform_id: u64,
    pub health: PlatformHealthDetail,
    pub windows: Vec<PlatformQuotaWindowLevel>,
    pub occupancy: Vec<PlatformRateOccupancy>,
}

/// 代理状态明细（`proxy_status_detail`）。旧命令 `proxy_status`（bool）保持不变。
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, TS)]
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

// ── T0c：设置总览 / 更新设置 ──

/// 设置总览里的备份摘要（读 `backup/settings`，不触发 aidog_backup 的版本迁移）。
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct BackupOverview {
    pub enabled: bool,
    /// 上次成功备份，毫秒 Unix；0 = 从未。
    #[ts(type = "number")]
    pub last_backup_at: i64,
    /// 上次错误信息，空 = 无。
    pub last_backup_error: String,
}

/// 设置总览（`settings_overview`）：设置页总览卡与提醒条一次取全。
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct SettingsOverview {
    pub proxy: ProxyStatusDetail,
    pub auto_update_enabled: bool,
    pub backup: BackupOverview,
    /// 全局 Claude Code 配置与内置 oss 预设在顶层键上的差异数（值不同、仅一侧有的键各算 1）；未保存过自定义配置 = 0。
    pub claude_deviation_count: u32,
    pub platform_count: u32,
    pub group_count: u32,
    pub mcp_server_count: u32,
    /// 已启用的中间件规则数。
    pub middleware_enabled_count: u32,
    pub unread_notifications: u32,
    /// 全局日预算（美元），未设置 = null。
    pub daily_budget: Option<f64>,
}

/// 更新设置（`update_settings_get`）：关于页的自动检查开关与版本信息。
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct UpdateSettingsInfo {
    pub auto_update_enabled: bool,
    pub app_version: String,
    /// 内核引擎版本 = 本进程内核代码（aidog_core）的版本，桌面内嵌内核时与 app_version 相同。
    /// 独立安装的内核二进制版本走内核管理接口 `kernel_update_status.current_version`。
    pub kernel_version: String,
    /// 上次自动检查更新时刻，毫秒 Unix；从未检查 = null。
    #[ts(type = "number | null")]
    pub last_check_at: Option<i64>,
    /// 检查到、尚未被用户处理的新版本号。
    pub pending_version: Option<String>,
}
