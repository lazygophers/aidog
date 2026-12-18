//! 界面数据源补齐（T0a）：代理状态明细 / 全局日预算 / 额度总览 / 提醒汇总 / 日志按状态计数与客户端候选。
use crate::gateway;
use aidog_db::Db;
use aidog_db::models::*;
use std::sync::atomic::{AtomicI64, AtomicU16, Ordering};

// ── D1 代理状态明细 ──

/// 当前代理实际监听端口（0 = 未运行）。仅 `proxy_start` / `proxy_stop` 写入。
static RUN_PORT: AtomicU16 = AtomicU16::new(0);
/// 当前代理启动时刻（unix ms，0 = 未运行）。
static STARTED_AT_MS: AtomicI64 = AtomicI64::new(0);

pub(crate) fn mark_proxy_started(port: u16, now_ms: i64) {
    RUN_PORT.store(port, Ordering::SeqCst);
    STARTED_AT_MS.store(now_ms, Ordering::SeqCst);
}

pub(crate) fn mark_proxy_stopped() {
    RUN_PORT.store(0, Ordering::SeqCst);
    STARTED_AT_MS.store(0, Ordering::SeqCst);
}

/// 纯函数：运行态 + 已保存端口 → 明细。运行中取实际监听端口，未运行回落设置端口。
pub fn proxy_status_view(running: bool, saved_port: u16) -> ProxyStatusDetail {
    if running {
        ProxyStatusDetail {
            running: true,
            port: RUN_PORT.load(Ordering::SeqCst),
            started_at_ms: STARTED_AT_MS.load(Ordering::SeqCst),
        }
    } else {
        ProxyStatusDetail { running: false, port: saved_port, started_at_ms: 0 }
    }
}

crate::tauri_command! {
/// 代理状态明细：{running, port, started_at_ms}。旧命令 `proxy_status`（bool）不变，二者并存。
pub async fn proxy_status_detail() -> Result<ProxyStatusDetail, String> {
    let db = aidog_ctx::db();
    let running = super::proxy::proxy_status()?;
    let saved = crate::shared::load_proxy_settings(db).await?.port;
    Ok(proxy_status_view(running, saved))
}
}

// ── C2 全局日预算 ──

const BUDGET_SCOPE: &str = "budget";
const BUDGET_KEY: &str = "daily";

/// 读全局日预算（美元）；未设置 = None。
pub async fn read_daily_budget(db: &Db) -> Result<Option<f64>, String> {
    Ok(aidog_db::get_setting(db, BUDGET_SCOPE, BUDGET_KEY)
        .await?
        .and_then(|v| v.as_f64())
        .filter(|v| v.is_finite() && *v > 0.0))
}

/// 写全局日预算；None 清除。非有限数或 <= 0 → Err。
pub async fn write_daily_budget(db: &Db, value: Option<f64>) -> Result<(), String> {
    let json = match value {
        Some(v) if v.is_finite() && v > 0.0 => serde_json::json!(v),
        Some(v) => return Err(format!("daily budget must be a finite number > 0, got {v}")),
        None => serde_json::Value::Null,
    };
    aidog_db::set_setting(
        db,
        SetSettingInput { scope: BUDGET_SCOPE.into(), key: BUDGET_KEY.into(), value: json },
    )
    .await
}

crate::tauri_command! {
/// 全局日预算（美元，首页「花费 / 预算」刻度）；未设置 = null。
pub async fn daily_budget_get() -> Result<Option<f64>, String> {
    read_daily_budget(aidog_ctx::db()).await
}
}

crate::tauri_command! {
/// 设置全局日预算；null 清除；非有限数或 <= 0 报错。
pub async fn daily_budget_set(value: Option<f64>) -> Result<(), String> {
    write_daily_budget(aidog_ctx::db(), value).await
}
}

// ── C1 额度总览 ──

/// 全部平台最紧额度窗口（remaining_ratio 最小者）；无额度窗口的平台不返回。now_ms 可注入。
pub async fn compute_quota_overview(db: &Db, now_ms: i64) -> Result<Vec<PlatformQuotaOverviewItem>, String> {
    let platforms = aidog_db::list_platforms(db).await?;
    let ids: Vec<u64> = platforms.iter().map(|p| p.id).collect();
    let mut usage = gateway::quota_window::load_usage(db, &ids).await;
    let mut out = Vec::new();
    for p in &platforms {
        let windows = parse_quota_windows(&p.extra);
        if windows.is_empty() {
            continue;
        }
        let mut u = usage.remove(&p.id).unwrap_or_default();
        u.sort_by(|a, b| a.window_key.cmp(&b.window_key));
        let tightest = gateway::quota_window::water_levels(&windows, &u, now_ms)
            .into_iter()
            .min_by(|a, b| a.remaining_ratio.total_cmp(&b.remaining_ratio));
        if let Some(l) = tightest {
            out.push(PlatformQuotaOverviewItem {
                platform_id: p.id,
                platform_name: p.name.clone(),
                tightest: PlatformQuotaWindowLevel {
                    key: l.key,
                    dimension: l.dimension.into(),
                    reset_mode: l.reset_mode.into(),
                    used: l.used,
                    budget: l.budget,
                    remaining_ratio: l.remaining_ratio,
                    resets_at_ms: l.resets_at_ms,
                },
            });
        }
    }
    Ok(out)
}

crate::tauri_command! {
/// 一次返回全部平台的最紧额度窗口，避免首页对每个平台各调一次 `platform_quota_window_levels`。
pub async fn quota_overview() -> Result<Vec<PlatformQuotaOverviewItem>, String> {
    compute_quota_overview(aidog_ctx::db(), chrono::Utc::now().timestamp_millis()).await
}
}

// ── 平台行实时数据（批量） ──

/// 全部平台的健康 / 额度窗口水位 / 限频占用，一次取齐（平台列表行共用，取代每行三个 RPC）。now_ms 可注入。
pub async fn compute_platform_live_all(db: &Db, now_ms: i64) -> Result<Vec<PlatformLiveItem>, String> {
    let platforms = aidog_db::list_platforms(db).await?;
    let ids: Vec<u64> = platforms.iter().map(|p| p.id).collect();
    let mut usage = gateway::quota_window::load_usage(db, &ids).await;
    let mut out = Vec::with_capacity(platforms.len());
    for p in &platforms {
        let health = super::proxy_log::compute_platform_health_detail(db, p.id, now_ms).await?;
        let windows_cfg = parse_quota_windows(&p.extra);
        let mut u = usage.remove(&p.id).unwrap_or_default();
        u.sort_by(|a, b| a.window_key.cmp(&b.window_key));
        let windows = gateway::quota_window::water_levels(&windows_cfg, &u, now_ms)
            .into_iter()
            .map(|l| PlatformQuotaWindowLevel {
                key: l.key,
                dimension: l.dimension.into(),
                reset_mode: l.reset_mode.into(),
                used: l.used,
                budget: l.budget,
                remaining_ratio: l.remaining_ratio,
                resets_at_ms: l.resets_at_ms,
            })
            .collect();
        let occupancy = super::proxy_log::compute_platform_rate_occupancy(p.id, now_ms);
        out.push(PlatformLiveItem { platform_id: p.id, health, windows, occupancy });
    }
    Ok(out)
}

crate::tauri_command! {
/// 平台列表行实时数据（批量）：全部平台的健康明细 / 额度窗口水位 / 限频占用，替代逐平台调
/// `platform_health_detail` / `platform_quota_window_levels` / `platform_rate_occupancy`。只读。
pub async fn platform_live_all() -> Result<Vec<PlatformLiveItem>, String> {
    compute_platform_live_all(aidog_ctx::db(), chrono::Utc::now().timestamp_millis()).await
}
}

// ── A1 提醒汇总 ──

/// 额度窗口剩余比例 <= 该值计入「额度将尽」提醒。
pub const QUOTA_ALERT_REMAINING_RATIO: f64 = 0.1;

/// 提醒汇总：聚合平台状态 / 过期 / 健康（冷却 / 熔断 / 高峰禁用）/ 额度窗口。now_ms 可注入。
pub async fn compute_alerts_summary(db: &Db, now_ms: i64) -> Result<AlertsSummary, String> {
    let platforms = aidog_db::list_platforms(db).await?;
    let quota: std::collections::HashMap<u64, PlatformQuotaOverviewItem> = compute_quota_overview(db, now_ms)
        .await?
        .into_iter()
        .map(|i| (i.platform_id, i))
        .collect();
    let mut items = Vec::new();
    for p in &platforms {
        let item = |kind: &str, reason: &str, value: f64, until_ms: i64| AlertItem {
            kind: kind.into(),
            reason: reason.into(),
            platform_id: p.id,
            platform_name: p.name.clone(),
            value,
            until_ms,
        };
        match p.status {
            // 用户手动禁用是主动选择，不算提醒。
            PlatformStatus::Disabled => continue,
            PlatformStatus::AutoDisabled => {
                items.push(item("offline", "auto_disabled", 0.0, p.auto_disabled_until));
                continue;
            }
            PlatformStatus::Enabled => {}
        }
        if p.expires_at > 0 && now_ms >= p.expires_at {
            items.push(item("expired", "", 0.0, p.expires_at));
            continue;
        }
        let h = super::proxy_log::compute_platform_health_detail(db, p.id, now_ms).await?;
        for (secs, reason) in [
            (h.quota_cooldown_secs, "rate_limit"),
            (h.quota_verdict_secs, "quota_verdict"),
            (h.auth_cooldown_secs, "auth"),
            (h.balance_cooldown_secs, "balance"),
        ] {
            if secs > 0 {
                items.push(item("cooldown", reason, secs as f64, now_ms + secs * 1000));
            }
        }
        if h.breaker_open && h.breaker_until_ms > now_ms {
            items.push(item("breaker", "", h.breaker_fails as f64, h.breaker_until_ms));
        }
        if h.peak_disabled {
            items.push(item("peak_disabled", "", 0.0, 0));
        }
        if let Some(q) = quota.get(&p.id) {
            let l = &q.tightest;
            if l.remaining_ratio <= QUOTA_ALERT_REMAINING_RATIO {
                items.push(item("quota", &l.key, 1.0 - l.remaining_ratio, l.resets_at_ms));
            }
        }
    }
    Ok(AlertsSummary { count: items.len() as u32, items })
}

crate::tauri_command! {
/// 提醒汇总（侧栏徽标 / 顶栏 / 首页提醒条）：只返回结构化字段，文案由前端按 kind + reason 翻译。
pub async fn alerts_summary() -> Result<AlertsSummary, String> {
    compute_alerts_summary(aidog_ctx::db(), chrono::Utc::now().timestamp_millis()).await
}
}

// ── G2 / G3 日志页头与筛选 ──

crate::tauri_command! {
/// 日志页头「成功 N / 失败 N / 总数」：忽略 filter.status，其余筛选相同。
pub async fn proxy_log_count_by_status(filter: ProxyLogFilter) -> Result<ProxyLogStatusCounts, String> {
    aidog_logs::count_by_status_proxy_logs(aidog_ctx::db(), &filter).await
}
}

crate::tauri_command! {
/// 日志筛选「客户端」下拉候选：当前筛选下近期出现过的客户端码。
pub async fn proxy_log_distinct_clients(filter: ProxyLogFilter) -> Result<Vec<String>, String> {
    aidog_logs::distinct_clients_proxy_log(aidog_ctx::db(), &filter).await
}
}

#[cfg(test)]
#[path = "test_ui_data.rs"]
mod test_ui_data;
