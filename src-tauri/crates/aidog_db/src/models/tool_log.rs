//! 工具日志模型（tool_log 表行，log.db）。

use serde::{Deserialize, Serialize};
use ts_rs::TS;

/// 一次工具执行（网关代执行 / HTTP MCP）。列表接口不带 `result`（正文按需经详情取）。
#[derive(Debug, Clone, Serialize, Deserialize, TS, Default)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct ToolLog {
    #[ts(type = "number")]
    pub id: i64,
    /// 毫秒 Unix。
    #[ts(type = "number")]
    pub created_at: i64,
    /// web_search | web_fetch | generate_image（历史行可能含已移除的 generate_video）。
    pub tool: String,
    /// `gateway`（网关代执行）| `mcp`（HTTP MCP）。
    pub trigger: String,
    pub group_name: String,
    /// 代执行时被绕开的平台名；MCP 触发为空。
    pub platform: String,
    /// 搜索词 / URL / 提示词。`log_user_request` 关时置空。
    pub query: String,
    #[ts(type = "number")]
    pub result_count: i64,
    /// 各引擎明细 JSON：`[{engine,count,latency_ms,error}]`。
    pub engines: String,
    #[ts(type = "number")]
    pub duration_ms: i64,
    pub success: bool,
    pub error: String,
    /// 结果内容。`log_user_request` 关时置空；列表接口恒为空串。
    pub result: String,
}

/// 列表筛选；`None` / 空串 = 不过滤。
#[derive(Debug, Clone, Default, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct ToolLogFilter {
    pub tool: Option<String>,
    pub trigger: Option<String>,
    pub group_name: Option<String>,
    /// 起始时间（毫秒 Unix，含）。
    #[serde(default)]
    #[ts(optional, type = "number | null")]
    pub time_start: Option<i64>,
    /// 结束时间（毫秒 Unix，含）。
    #[serde(default)]
    #[ts(optional, type = "number | null")]
    pub time_end: Option<i64>,
    /// `Some(true)` 仅成功 / `Some(false)` 仅失败 / `None` 全部。
    #[serde(default)]
    #[ts(optional, type = "boolean | null")]
    pub success: Option<bool>,
}

/// 工具日志统计（`tool_log_stats`）：「今日」= 本地时区当日 0 点起；`total` 为全部时间。
/// 三个计数都先过 filter 里的 tool / trigger / group_name / success 筛选（time_start / time_end 不参与，
/// 因为「今日」自带时间窗）。
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct ToolLogStats {
    #[ts(type = "number")]
    pub today_calls: i64,
    #[ts(type = "number")]
    pub today_failed: i64,
    #[ts(type = "number")]
    pub total: i64,
}

/// 分页结果。
#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct ToolLogPage {
    #[ts(type = "number")]
    pub total: i64,
    pub rows: Vec<ToolLog>,
}
