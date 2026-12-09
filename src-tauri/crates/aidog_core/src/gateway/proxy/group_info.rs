use super::*;

/// statusline 段消费的本地预估信息（只读，不上游真查）
#[derive(serde::Serialize)]
struct GroupInfoResp {
    applicable: bool,
    balance: f64,
    /// 累计预估花费（$ / 平台币种），基于 est_cost 聚合
    spent: f64,
    /// 本周期折算花费 $（spec B3）：coding plan 平台按 est tier window_start 起
    /// SUM(est_cost)；非 coding plan / 无 window_start → 0（statusline 段隐藏）。
    coding_window_cost: f64,
    coding_plan: Vec<CodingTierResp>,
    requests: i64,
    /// 成功率（0-100）
    success_rate: f64,
    /// 缓存命中率（0-100）
    cache_rate: f64,
    total_tokens: i64,
    currency: String,
    /// 余额可用天数 = balance / 动态窗口日均花费；无花费 / 无余额 → null。
    /// statusline 余额段据此上色（<1 红 / <3 黄 / 否则绿）。
    balance_days_remaining: Option<f64>,
    /// 余额使用速率配色级别（usage_color 唯一阈值源）："red"|"yellow"|"green"|"neutral"。
    /// statusline / 前端只消费此 level 不重算阈值。
    balance_level: String,
    /// 分组名（Group.name）。组定位成功即返回（含多平台组）。
    group_name: Option<String>,
    /// 最近一次成功（2xx）请求命中的平台名；无记录 → null。多平台组下作「当前命中平台」。
    last_platform_name: Option<String>,
}

#[derive(serde::Serialize)]
struct CodingTierResp {
    name: String,
    /// 利用率（0-100）
    utilization: f64,
    /// 预期消耗速率分级："fast" | "normal" | "busy"（旧字段，保留兼容；新配色走 level）。
    pace: String,
    /// 使用速率配色级别（usage_color 唯一阈值源）："red"|"yellow"|"green"|"neutral"。
    /// statusline / 前端只消费此 level 不重算阈值。
    level: String,
    /// 预期重置 unix 秒；无可靠来源时 null（statusline 红色时择机展示）。
    reset_at: Option<i64>,
}

fn coding_tiers(json: &str, extra: &str, is_qianfan: bool, now_ms: i64) -> Vec<CodingTierResp> {
    super::estimate::current_plan(json, extra, is_qianfan, now_ms)
        .tiers
        .into_iter()
        .map(|t| {
            let pace = super::estimate::tier_pace(&t).as_str().to_string();
            let level = super::estimate::tier_usage_level(&t, now_ms)
                .as_str()
                .to_string();
            let reset_at = if t.window_end > 0 {
                Some(t.window_end / 1000)
            } else {
                super::usage_color::cycle_ms_for_tier(&t.name)
                    .filter(|_| t.window_start > 0)
                    .map(|cycle| (t.window_start + cycle) / 1000)
            };
            CodingTierResp {
                name: t.name,
                utilization: t.est_utilization,
                pace,
                level,
                reset_at,
            }
        })
        .collect()
}

/// 分组信息端点 — 仅单平台分组返回本地预估值。
/// 鉴权：`Authorization: Bearer <group_key>`；localhost-only（非回环连接 403，
/// bind_lan=true 监听 0.0.0.0 时同样只放行本机）。
/// 多平台 / 无平台分组返回 `{ applicable:false, ... }`（200）。
pub(crate) async fn handle_group_info(
    state: AxumState<Arc<ProxyState>>,
    headers: axum::http::HeaderMap,
    axum::extract::ConnectInfo(addr): axum::extract::ConnectInfo<std::net::SocketAddr>,
) -> Response {
    // 每次 group-info 调用生成独立 trace id（statusline 周期拉取，无上游请求关联），
    // span 内所有日志自动带 group_info{trace_id=xxxxxxxx} 前缀。
    let span = tracing::info_span!("group_info", trace_id = %crate::logging::new_trace_id());
    handle_group_info_inner(state, headers, addr)
        .instrument(span)
        .await
}

async fn handle_group_info_inner(
    AxumState(state): AxumState<Arc<ProxyState>>,
    headers: axum::http::HeaderMap,
    addr: std::net::SocketAddr,
) -> Response {
    if !addr.ip().is_loopback() {
        return reject_non_loopback(&addr, "group-info");
    }
    let empty = || GroupInfoResp {
        applicable: false,
        balance: 0.0,
        spent: 0.0,
        coding_window_cost: 0.0,
        coding_plan: Vec::new(),
        requests: 0,
        success_rate: 0.0,
        cache_rate: 0.0,
        total_tokens: 0,
        currency: String::new(),
        balance_days_remaining: None,
        balance_level: super::usage_color::UsageLevel::Neutral.as_str().to_string(),
        group_name: None,
        last_platform_name: None,
    };

    // 从 Authorization: Bearer <token> 提取 group_key
    let group_key = headers
        .get("authorization")
        .and_then(|v| v.to_str().ok())
        .and_then(|v| v.strip_prefix("Bearer "))
        .map(|s| s.trim().to_string());
    let group_key = match group_key {
        Some(n) if !n.is_empty() => n,
        _ => {
            let mut r = StatusCode::UNAUTHORIZED.into_response();
            inject_trace_header(&mut r);
            return r;
        }
    };

    macro_rules! ok_empty {
        () => {{
            let mut r = (StatusCode::OK, Json(empty())).into_response();
            inject_trace_header(&mut r);
            return r;
        }};
    }

    // 定位分组
    let groups = match aidog_db::list_groups(&state.db).await {
        Ok(g) => g,
        Err(e) => {
            tracing::warn!(error = %e, "group-info: list_groups failed, returning not-applicable");
            ok_empty!();
        }
    };
    let group = match groups.iter().find(|g| g.group_key == group_key) {
        Some(g) => g,
        None => {
            tracing::debug!(group = %group_key, "group-info: group not found, not-applicable");
            ok_empty!();
        }
    };

    // 关联平台 —— 恰好 1 个才适用
    let platforms = match aidog_db::get_group_platforms(&state.db, group.id).await {
        Ok(p) => p,
        Err(e) => {
            tracing::warn!(group = %group_key, error = %e, "group-info: get_group_platforms failed, not-applicable");
            ok_empty!();
        }
    };
    // 平台选择：单平台组直接取；多平台组回落「最近成功命中的平台」= 当前激活平台，
    // 让 statusline 展示它的 coding plan / 余额（组级 usage 统计仍按 group_key 聚合）。
    let selected = match crate::gateway::router::sole_platform(&platforms) {
        Some(gp) => Some(gp),
        None => match aidog_logs::last_success_platform_id(&state.db, group_key.clone()).await {
            Ok(Some(pid)) => platforms.iter().find(|gp| gp.platform.id as i64 == pid),
            _ => None,
        },
    };
    let Some(gp) = selected else {
        // 多平台组且尚无成功请求：选不出激活平台，只带 group_name 以 applicable=false 返回。
        let mut r = (
            StatusCode::OK,
            Json(GroupInfoResp {
                group_name: Some(group.name.clone()),
                ..empty()
            }),
        )
            .into_response();
        inject_trace_header(&mut r);
        return r;
    };
    let platform = &gp.platform;

    // usage 统计（复用现有 db 查询，只读）
    let stats = aidog_stats::get_group_usage_stats(&state.db, &group.group_key)
        .await
        .unwrap_or(super::models::PlatformUsageStats {
            total_requests: 0,
            success_count: 0,
            total_input_tokens: 0,
            total_output_tokens: 0,
            total_cache_tokens: 0,
            cache_rate: 0.0,
            recent_failures: 0,
            recent_total: 0,
            total_cost: 0.0,
            today_tokens: 0,
            today_cost: 0.0,
            today_requests: 0,
            today_success: 0,
            latency_p50_ms: None,
            today_fail_rate: 0.0,
        });

    let success_rate = if stats.total_requests > 0 {
        stats.success_count as f64 / stats.total_requests as f64 * 100.0
    } else {
        0.0
    };
    let total_tokens =
        stats.total_input_tokens + stats.total_output_tokens + stats.total_cache_tokens;

    let now_ms = aidog_db::now();
    let mut coding_plan = coding_tiers(
        &platform.est_coding_plan,
        &platform.extra,
        platform.platform_type == aidog_db::models::Protocol::QianfanCoding,
        now_ms,
    );

    // 追加 manual budgets 为 coding_plan tiers（让 statusline 显示各窗口预算利用率）
    // 只追加窗口类预算（rolling/fixed/daily），"total" 由 balance 段单独展示。
    for b in platform
        .manual_budgets
        .iter()
        .filter(|b| b.enabled && b.kind != "total")
    {
        let util = if b.amount > 0.0 {
            (b.consumed / b.amount * 100.0).min(100.0)
        } else {
            0.0
        };
        let label = match b.kind.as_str() {
            "total" => "total".to_string(),
            _ => {
                let w = b.window_hours.unwrap_or(1.0);
                let short = match b.window_unit {
                    super::models::WindowUnit::Minute => "m",
                    super::models::WindowUnit::Hour => "h",
                    super::models::WindowUnit::Day => "d",
                    super::models::WindowUnit::Week => "w",
                    super::models::WindowUnit::Month => "mo",
                };
                let w_int = w.fract() == 0.0;
                if w_int {
                    format!("{}{}", w as i64, short)
                } else {
                    format!("{}{}", w, short)
                }
            }
        };
        let pace = if util > 80.0 {
            "fast"
        } else if util > 50.0 {
            "normal"
        } else {
            "busy"
        }
        .to_string();
        // level 走 usage_color：按窗口剩余时间 + 利用率算剩余可用时间%。
        // 窗口预算的 cycle = window_duration_ms，remain = window_start_at + dur - now；
        // 无窗口起点 / total 类 → 中性。
        let level = {
            let dur = super::manual_budget::window_duration_ms(b);
            match (dur, b.window_start_at) {
                (Some(dur), Some(start)) => {
                    let remain = start + dur - now_ms;
                    super::usage_color::coding_tier_level(util, Some(remain), Some(dur))
                }
                _ => super::usage_color::UsageLevel::Neutral,
            }
        }
        .as_str()
        .to_string();
        coding_plan.push(CodingTierResp {
            name: label,
            utilization: util,
            pace,
            level,
            reset_at: None,
        });
    }

    // 余额 = max(est_balance_remaining, manual "total" budget remaining)
    // 只取 kind="total" 的手动预算作为余额来源；rolling/fixed/daily 是窗口限速，不是余额。
    let manual_total_remaining: f64 = platform
        .manual_budgets
        .iter()
        .filter(|b| b.enabled && b.kind == "total")
        .map(super::manual_budget::remaining)
        .sum::<f64>();
    // est_balance_remaining 是平台原币种；statusline 脚本拼 "$" 前缀，输出恒为 USD 数值（不按显示币种），
    // 故只把原币种折 USD（票 08），再与手动预算取大。
    let cur = aidog_db::currency::get_display_currency(&state.db).await;
    let ccys = aidog_db::currency::get_balance_currencies(&state.db).await;
    let est_usd = cur.balance_to_usd(
        platform.est_balance_remaining,
        ccys.get(&platform.id).map(String::as_str),
    );
    let balance = est_usd.max(manual_total_remaining);

    // 余额可用天数：动态窗口日速率（rate_per_hour，prd B）→ days = (balance / rate_per_hour) / 24。
    // 无用量数据 / 无余额 → null（配色中性，不报警）。
    let balance_days_remaining = {
        let rate_per_hour = aidog_stats::get_group_hourly_rate(&state.db, &group.group_key)
            .await
            .unwrap_or(None);
        match rate_per_hour {
            Some(rate) if rate > 0.0 && balance > 0.0 => Some((balance / rate) / 24.0),
            _ => None,
        }
    };
    let balance_level = super::usage_color::balance_level(balance_days_remaining)
        .as_str()
        .to_string();

    // B3 折算 $：coding plan tier 的 window_start 起按 platform_id 聚合 est_cost
    // （stats_agg_hourly 的 platform_id 已是回溯后 eff_pid，与该平台日志对齐）。
    let since = super::estimate::current_plan(
        &platform.est_coding_plan,
        &platform.extra,
        platform.platform_type == aidog_db::models::Protocol::QianfanCoding,
        now_ms,
    )
    .tiers
    .iter()
    .map(|t| t.window_start)
    .find(|&ws| ws > 0);
    let coding_window_cost = match since {
        Some(since) => aidog_stats::sum_est_cost_since(&state.db, platform.id, since)
            .await
            .unwrap_or(0.0),
        None => 0.0,
    };

    let resp = GroupInfoResp {
        applicable: true,
        balance,
        spent: stats.total_cost,
        coding_window_cost,
        coding_plan,
        requests: stats.total_requests,
        success_rate,
        cache_rate: stats.cache_rate,
        total_tokens,
        currency: String::new(),
        balance_days_remaining,
        balance_level,
        group_name: Some(group.name.clone()),
        last_platform_name: Some(platform.name.clone()),
    };

    let mut r = (StatusCode::OK, Json(resp)).into_response();
    inject_trace_header(&mut r);
    r
}

#[cfg(test)]
mod calendar_tests {
    use super::*;
    #[test]
    fn qianfan_tiers_reset_without_requests_and_use_short_month() {
        let ts = |s: &str| {
            chrono::DateTime::parse_from_rfc3339(s)
                .unwrap()
                .timestamp_millis()
        };
        let now = ts("2026-02-28T00:00:00+08:00");
        let json = r#"{"tiers":[{"name":"weekly_limit","est_utilization":80,"window_start":1},{"name":"monthly","est_utilization":90,"window_start":1}]}"#;
        let tiers = coding_tiers(
            json,
            r#"{"subscription_start_date":"2026-01-31"}"#,
            true,
            now,
        );
        assert_eq!(tiers[0].utilization, 0.0);
        assert_eq!(tiers[1].utilization, 0.0);
        assert_eq!(
            tiers[1].reset_at,
            Some(ts("2026-03-31T00:00:00+08:00") / 1000)
        );
        let tiers = coding_tiers(json, "{}", true, now);
        assert_eq!(tiers.len(), 1);
        assert_eq!(tiers[0].name, "weekly_limit");
    }
}
