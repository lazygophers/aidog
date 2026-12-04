//! 平台余额 & Coding Plan 配额查询服务 —— facade。
//! 实现已下沉 aidog_adapter::quota（quota-scripts spec：执行统一走 registry JS 脚本，
//! `run_quota_script` → `script::run_custom_query`）；本模块仅 re-export 保持
//! `gateway::quota::*` 调用路径不变。

pub use aidog_adapter::quota::{
    BalanceInfo, CodingPlanInfo, PlatformQuota, QuotaTier, discover_magpie_quota_names, query_quota,
    query_quota_for, query_quota_with_draft_requires,
};

mod plugin_http;
pub use plugin_http::plugin_quota_http;

pub use aidog_adapter::devin::quota::query_quota_devin;
pub use aidog_adapter::newapi::quota::query_quota_newapi;
