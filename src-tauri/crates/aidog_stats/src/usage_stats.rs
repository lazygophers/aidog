use crate::{local_today_hour_key, utc_ms_to_local_hour_key};
use aidog_db::{Db, load_auto_from_map};
use rusqlite::{Connection, OptionalExtension, Result as SqlResult, params};

/// stats_agg_hourly 累计聚合列块（列序固定，row.get 依赖此序）：
/// SUM(request_count), SUM(success_count), SUM(input/output/cache tokens), SUM(est_cost)。
/// get_platform_usage_stats / get_group_usage_stats / get_all_group_usage_stats /
/// platform_usage_stats_all 4 处逐字共用。
const AGG_TOTAL_COLS: &str = "COALESCE(SUM(request_count), 0), \
     COALESCE(SUM(success_count), 0), \
     COALESCE(SUM(sum_input_tokens), 0), COALESCE(SUM(sum_output_tokens), 0), COALESCE(SUM(sum_cache_tokens), 0), \
     COALESCE(SUM(sum_est_cost), 0.0)";

/// 今日失败率（百分比 0..100）；今日无请求 = 0。
fn today_fail_rate(requests: i64, success: i64) -> f64 {
    if requests > 0 { (requests - success).max(0) as f64 / requests as f64 * 100.0 } else { 0.0 }
}

/// 最近至多 50 条 2xx 请求耗时（duration_ms > 0）中位数（nearest-rank）；无样本 None。
/// 过滤口径同 `recent_health_single`（直挂 + 自动分组回溯），走 platform_created / group_created 索引。
fn recent_latency_p50(conn: &Connection, platform_id: u64, auto_keys: &[String]) -> Option<f64> {
    let pid = platform_id as i64;
    let mut binds: Vec<&dyn rusqlite::types::ToSql> = vec![&pid];
    let group_clause = if auto_keys.is_empty() {
        String::new()
    } else {
        let placeholders: Vec<String> = (0..auto_keys.len()).map(|i| format!("?{}", i + 2)).collect();
        for k in auto_keys {
            binds.push(k);
        }
        format!(" OR (platform_id = 0 AND group_key IN ({}))", placeholders.join(", "))
    };
    let sql = format!(
        "SELECT duration_ms FROM proxy_log WHERE deleted_at = 0 AND (platform_id = ?1{group_clause}) \
         AND status_code >= 200 AND status_code < 300 AND duration_ms > 0 ORDER BY created_at DESC LIMIT 50"
    );
    let mut v: Vec<f64> = conn
        .prepare(&sql)
        .and_then(|mut st| st.query_map(binds.as_slice(), |r| r.get::<_, f64>(0))?.collect::<SqlResult<Vec<_>>>())
        .unwrap_or_default();
    if v.is_empty() {
        return None;
    }
    v.sort_by(|a, b| a.total_cmp(b));
    let idx = ((0.5 * v.len() as f64).ceil() as usize).clamp(1, v.len()) - 1;
    Some(v[idx])
}

/// 单平台最近 5 条请求健康度（recent_total / recent_failures），仍裸查 proxy_log：
/// 聚合表 stats_agg_hourly 丢失请求级顺序无法重建近 5 条。LIMIT 5 走索引、便宜。
///
/// 过滤须与 stats_agg_hourly 的 eff_pid 归属一致（对齐改造前 where_clause 回溯语义）：
/// 直挂日志 `platform_id = ?1`；自动分组日志 `platform_id = 0` 经 group.auto_from_platform
/// （十进制字符串）回溯，按 group.group_key 匹配 proxy_log.group_key（gk_<hex>，非显示名 g.name；
/// 见 migration 20260727-04（原 024）/ group-name-group-key-split）。
///
/// proxy-log-db-split s3：`"group"` 表在主库，`proxy_log` 在 log.db。`auto_keys` 由调用方
/// 在主库闭包内预查后传入（跨库禁在一个连接内同时查两库）。
fn recent_health_single(conn: &Connection, platform_id: u64, auto_keys: &[String]) -> (i64, i64) {
    let pid = platform_id as i64;
    // proxy_log 裸单表查近 5 条：platform_id 直挂 OR (platform_id=0 AND group_key IN(动态列表))。
    // 动态构造 ?2,?3,... 占位（无子查询）；auto_keys 为空时退化为纯 platform_id 匹配。
    let mut binds: Vec<&dyn rusqlite::types::ToSql> = vec![&pid];
    let group_clause = if auto_keys.is_empty() {
        String::new()
    } else {
        let placeholders: Vec<String> = auto_keys
            .iter()
            .enumerate()
            .map(|(i, _)| format!("?{}", i + 2))
            .collect();
        for k in auto_keys {
            binds.push(k);
        }
        format!(
            " OR (platform_id = 0 AND group_key IN ({}))",
            placeholders.join(", ")
        )
    };
    let where_clause = format!("deleted_at = 0 AND (platform_id = ?1{group_clause})");
    conn.query_row(
        &format!("SELECT COUNT(*), SUM(CASE WHEN status_code < 200 OR status_code >= 300 THEN 1 ELSE 0 END) \
         FROM (SELECT status_code FROM proxy_log WHERE {where_clause} ORDER BY created_at DESC LIMIT 5)"),
        binds.as_slice(),
        |row| Ok((row.get(1).unwrap_or(0), row.get(0).unwrap_or(0))),
    )
    .unwrap_or((0, 0))
}

#[track_caller]
pub fn get_platform_usage_stats(
    db: &Db,
    platform_id: u64,
) -> impl std::future::Future<Output = Result<aidog_db::models::PlatformUsageStats, String>> + '_ {
    get_platform_usage_stats_window(db, platform_id, None)
}

#[track_caller]
pub fn get_platform_usage_stats_window<'a>(
    db: &'a Db,
    platform_id: u64,
    window: Option<&'a str>,
) -> impl std::future::Future<Output = Result<aidog_db::models::PlatformUsageStats, String>> + 'a {
    let __db_caller = std::panic::Location::caller();
    async move {
        let today_key = local_today_hour_key();
        let since = match window.unwrap_or("all") {
            "today" => Some(today_key.clone()),
            "7d" => Some(crate::utc_ms_to_local_hour_key(
                chrono::Utc::now().timestamp_millis() - 7 * 86_400_000,
            )),
            "30d" => Some(crate::utc_ms_to_local_hour_key(
                chrono::Utc::now().timestamp_millis() - 30 * 86_400_000,
            )),
            "all" => None,
            other => return Err(format!("platform usage stats: unknown window {other:?}")),
        };
        // stats-agg-to-main-db s4：`"group"` 在 platform.db，stats_agg_hourly 在主库，proxy_log 在 log.db。
        // 先 platform 库预查该 platform 作为 auto_from_platform 源的 group_key 列表（recent_health 回溯用）。
        let pid_str = platform_id.to_string();
        let auto_keys: Vec<String> = db
            .call_read_platform_traced(None, __db_caller, move |conn| {
                let mut stmt = conn.prepare(
                "SELECT group_key FROM \"group\" WHERE auto_from_platform = ?1 AND deleted_at = 0",
            )?;
                let rows = stmt.query_map(params![pid_str], |r| r.get::<_, String>(0))?;
                Ok(rows.filter_map(|r| r.ok()).collect::<Vec<_>>())
            })
            .await
            .map_err(|e| format!("platform usage stats load auto_keys: {e}"))?;
        // 两阶段读（stats_agg_hourly 在主库 / proxy_log 在 log.db，跨库禁同闭包）：
        // ① 主库读池：stats_agg_hourly 累计/今日；② log.db 读池：proxy_log 近 5 条健康度。
        let mut stats = db
        .call_read_traced(None, __db_caller, move |conn| {
            // 累计/今日从聚合表查。stats_agg_hourly.platform_id 写入时已按 group.auto_from_platform
            // 回溯（upsert_stats_agg），故直接 `platform_id = ?1`，无需 proxy_log 那套子查询回溯。
            let pid = platform_id as i64;
            let mut stmt = conn.prepare_cached(
                &format!("SELECT {AGG_TOTAL_COLS}, \
                 COALESCE(SUM(CASE WHEN time_hour >= ?2 THEN sum_input_tokens + sum_output_tokens ELSE 0 END), 0), \
                 COALESCE(SUM(CASE WHEN time_hour >= ?2 THEN sum_est_cost ELSE 0.0 END), 0.0), \
                 COALESCE(SUM(CASE WHEN time_hour >= ?2 THEN request_count ELSE 0 END), 0), \
                 COALESCE(SUM(CASE WHEN time_hour >= ?2 THEN success_count ELSE 0 END), 0) \
                 FROM stats_agg_hourly WHERE platform_id = ?1 AND deleted_at = 0 \
                 AND (?3 IS NULL OR time_hour >= ?3)"),
            )?;
            let stats = stmt.query_row(params![pid, today_key, since], |row| {
                let total: i64 = row.get(0)?;
                let success: i64 = row.get(1)?;
                let inp: i64 = row.get(2)?;
                let out: i64 = row.get(3)?;
                let cache: i64 = row.get(4)?;
                let cost: f64 = row.get(5)?;
                let today_tokens: i64 = row.get(6)?;
                let today_cost: f64 = row.get(7)?;
                let today_requests: i64 = row.get(8)?;
                let today_success: i64 = row.get(9)?;
                Ok(aidog_db::models::PlatformUsageStats {
                    total_requests: total,
                    success_count: success,
                    total_input_tokens: inp,
                    total_output_tokens: out,
                    total_cache_tokens: cache,
                    cache_rate: if inp + cache > 0 { cache as f64 / (inp + cache) as f64 * 100.0 } else { 0.0 },
                    recent_failures: 0,
                    recent_total: 0,
                    total_cost: cost,
                    today_tokens,
                    today_cost,
                    today_requests,
                    today_success,
                    latency_p50_ms: None,
                    today_fail_rate: today_fail_rate(today_requests, today_success),
                })
            })?;
            Ok(stats)
        })
        .await
        .map_err(|e| format!("platform usage stats agg: {e}"))?;
        // ② log.db 读池：最近 5 条健康度（聚合表无法重建，裸查 proxy_log LIMIT 5 走索引）。
        let ((recent_failures, recent_total), latency_p50) = db
            .call_read_proxy_log_traced(None, __db_caller, move |conn| {
                Ok((
                    recent_health_single(conn, platform_id, &auto_keys),
                    recent_latency_p50(conn, platform_id, &auto_keys),
                ))
            })
            .await
            .map_err(|e| format!("platform usage stats recent_health: {e}"))?;
        stats.recent_failures = recent_failures;
        stats.recent_total = recent_total;
        stats.latency_p50_ms = latency_p50;
        Ok(stats)
    }
}

/// 取某 platform 最近一条 `kind='test'` 的 request_log（model_test 落日志时 platform_id 为真实 id，
/// 无需 auto_from_platform 回溯）。返回 None 表示该平台从未测试过。
#[track_caller]
pub fn get_last_test_result(
    db: &Db,
    platform_id: u64,
) -> impl std::future::Future<Output = Result<Option<aidog_db::models::LastTestResult>, String>> + '_
{
    let __db_caller = std::panic::Location::caller();
    async move {
        // 优先读平台 extra.last_test（写入时覆盖，不随日志清理消失）；没有（升级前测过的平台）回落 request_log。
        let stored = db
            .call_read_platform_traced(None, __db_caller, move |conn| {
                conn.query_row("SELECT extra FROM \"platform\" WHERE id = ?1", [platform_id as i64], |r| r.get::<_, String>(0))
                    .optional()
            })
            .await
            .map_err(|e| format!("last test result: {e}"))?
            .and_then(|raw| serde_json::from_str::<serde_json::Value>(&raw).ok())
            .and_then(|v| serde_json::from_value::<aidog_db::models::LastTestResult>(v.get("last_test")?.clone()).ok());
        if stored.is_some() {
            return Ok(stored);
        }
        // request_log 在 log.db，走专用读池。
        db.call_read_proxy_log_traced(None, __db_caller, move |conn| {
            let pid = platform_id as i64;
            let mut stmt = conn.prepare_cached(
                "SELECT status_code, duration_ms, created_at, response_body \
                 FROM request_log \
                 WHERE platform_id = ?1 AND kind = 'test' \
                 ORDER BY created_at DESC LIMIT 1",
            )?;
            let mut rows = stmt.query_map([&pid], |row| {
                let status_code: i32 = row.get(0).unwrap_or(0);
                let duration_ms: i32 = row.get(1).unwrap_or(0);
                let created_at: i64 = row.get(2).unwrap_or(0);
                let response_body: String = row.get(3).unwrap_or_default();
                Ok((status_code, duration_ms, created_at, response_body))
            })?;
            match rows.next().transpose()? {
                Some((status_code, duration_ms, created_at, response_body)) => Ok(Some(
                    aidog_db::models::LastTestResult::from_row(status_code, duration_ms, created_at, &response_body),
                )),
                None => Ok(None),
            }
        })
        .await
        .map_err(|e| format!("last test result: {e}"))
    }
}

#[track_caller]
pub fn get_group_usage_stats<'a>(
    db: &'a Db,
    group_key: &'a str,
) -> impl std::future::Future<Output = Result<aidog_db::models::PlatformUsageStats, String>> + 'a {
    let __db_caller = std::panic::Location::caller();
    async move {
        let group_key = group_key.to_string();
        let today_key = local_today_hour_key();
        // stats_agg_hourly 已迁回主库（stats-agg-to-main-db s1），走主库读池。
        db
        .call_read_traced(None, __db_caller, move |conn| {
            // 从聚合表查单组累计 + 今日。recent_failures/recent_total 聚合表无法重建（需逐请求近 5 条），
            // 置 0（Groups 页不渲染该健康点；与批量版 get_all_group_usage_stats 一致）。
            let mut stmt = conn.prepare_cached(
                &format!("SELECT {AGG_TOTAL_COLS}, \
                 COALESCE(SUM(CASE WHEN time_hour >= ?2 THEN sum_input_tokens + sum_output_tokens ELSE 0 END), 0), \
                 COALESCE(SUM(CASE WHEN time_hour >= ?2 THEN sum_est_cost ELSE 0.0 END), 0.0), \
                 COALESCE(SUM(CASE WHEN time_hour >= ?2 THEN request_count ELSE 0 END), 0), \
                 COALESCE(SUM(CASE WHEN time_hour >= ?2 THEN success_count ELSE 0 END), 0) \
                 FROM stats_agg_hourly WHERE group_key = ?1 AND deleted_at = 0"),
            )?;
            let stats = stmt.query_row(
                params![group_key, today_key],
                |row| {
                    let total: i64 = row.get(0)?;
                    let success: i64 = row.get(1)?;
                    let inp: i64 = row.get(2)?;
                    let out: i64 = row.get(3)?;
                    let cache: i64 = row.get(4)?;
                    let cost: f64 = row.get(5)?;
                    let today_tokens: i64 = row.get(6)?;
                    let today_cost: f64 = row.get(7)?;
                    let today_requests: i64 = row.get(8)?;
                    let today_success: i64 = row.get(9)?;
                    Ok(aidog_db::models::PlatformUsageStats {
                        total_requests: total,
                        success_count: success,
                        total_input_tokens: inp,
                        total_output_tokens: out,
                        total_cache_tokens: cache,
                        cache_rate: if inp + cache > 0 { cache as f64 / (inp + cache) as f64 * 100.0 } else { 0.0 },
                        recent_failures: 0,
                        recent_total: 0,
                        total_cost: cost,
                        today_tokens,
                        today_cost,
                        today_requests,
                        today_success,
                        latency_p50_ms: None,
                        today_fail_rate: today_fail_rate(today_requests, today_success),
                    })
                },
            )?;
            Ok(stats)
        })
        .await
        .map_err(|e| format!("group usage stats: {e}"))
    }
}

/// 批量：单查 `GROUP BY group_key` 返回所有 group → 聚合 map（问题6 N+1 消除）。
/// 替代前端逐 group 调 `get_group_usage_stats`（N 次往返 → 1 次）。
/// `GROUP BY group_key` 天然满足 CLAUDE.md「共享平台不重复计入」：日志按 group_key 归属，
/// 同一平台被多 group 共享时各 group 只统计经本 group 进来的请求，无重复。
/// recent_failures/recent_total/cache_rate 不在批量结果内（Groups 页不渲染，避免每组 5 行子查询）。
#[track_caller]
pub fn get_all_group_usage_stats(
    db: &Db,
) -> impl std::future::Future<
    Output = Result<
        std::collections::HashMap<String, aidog_db::models::PlatformUsageStats>,
        String,
    >,
> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        // stats_agg_hourly 已迁回主库（stats-agg-to-main-db s1），走主库读池。
        db.call_read_traced(None, __db_caller, move |conn| {
            let today_key = local_today_hour_key();
            let mut stmt = conn.prepare_cached(&format!(
                "SELECT group_key, {AGG_TOTAL_COLS}, \
                 COALESCE(SUM(CASE WHEN time_hour >= ?1 THEN request_count ELSE 0 END), 0), \
                 COALESCE(SUM(CASE WHEN time_hour >= ?1 THEN success_count ELSE 0 END), 0) \
                 FROM stats_agg_hourly WHERE deleted_at = 0 AND group_key <> '' \
                 GROUP BY group_key"
            ))?;
            let rows = stmt.query_map(params![today_key], |row| {
                let group_key: String = row.get(0)?;
                let total: i64 = row.get(1).unwrap_or(0);
                let success: i64 = row.get(2).unwrap_or(0);
                let inp: i64 = row.get(3).unwrap_or(0);
                let out: i64 = row.get(4).unwrap_or(0);
                let cache: i64 = row.get(5).unwrap_or(0);
                let cost: f64 = row.get(6).unwrap_or(0.0);
                let today_requests: i64 = row.get(7).unwrap_or(0);
                let today_success: i64 = row.get(8).unwrap_or(0);
                Ok((
                    group_key,
                    aidog_db::models::PlatformUsageStats {
                        total_requests: total,
                        success_count: success,
                        total_input_tokens: inp,
                        total_output_tokens: out,
                        total_cache_tokens: cache,
                        cache_rate: if inp + cache > 0 {
                            cache as f64 / (inp + cache) as f64 * 100.0
                        } else {
                            0.0
                        },
                        recent_failures: 0,
                        recent_total: 0,
                        total_cost: cost,
                        today_tokens: 0,
                        today_cost: 0.0,
                        today_requests,
                        today_success,
                        latency_p50_ms: None,
                        today_fail_rate: today_fail_rate(today_requests, today_success),
                    },
                ))
            })?;
            let mut map = std::collections::HashMap::new();
            for r in rows {
                let (name, stats) = r?;
                map.insert(name, stats);
            }
            Ok(map)
        })
        .await
        .map_err(|e| format!("all group usage stats: {e}"))
    }
}

/// 批量：单查 `GROUP BY platform_id` 返回所有平台 → 聚合 map（platform_id → stats）。
/// 替代前端逐平台调 `get_platform_usage_stats`（N 次往返 / 2N 次 SQL → 1 次往返 / 2 次 SQL）。
///
/// 累计/今日聚合数据源 = `stats_agg_hourly`，其 `platform_id` 列写入时已按
/// `group.auto_from_platform` 回溯（upsert_stats_agg），即已是 eff_pid——故直接
/// `GROUP BY platform_id`，无需 proxy_log 那套子查询回溯。回溯不到的自动分组日志
/// 归 platform_id=0（写入时即落 0），此处与改造前一致跳过（不归任何平台卡片）。
///
/// recent_total/recent_failures 仍按每平台最近 5 条（created_at DESC）裸查 proxy_log：
/// 聚合表丢请求级顺序无法重建近 5 条。逐平台复用 recent_health_single（LIMIT 5 走现有
/// platform_created / group_created 索引，每平台常数时间）；auto_map 内存倒排
/// pid→group_key 列表，等价 resolve_eff_pid 回溯（proxy_log.platform_id=0）。
/// cache_rate 按 inp/cache 算。
#[track_caller]
pub fn platform_usage_stats_all(
    db: &Db,
) -> impl std::future::Future<
    Output = Result<std::collections::HashMap<u64, aidog_db::models::PlatformUsageStats>, String>,
> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        let today_key = local_today_hour_key();
        // stats-agg-to-main-db s4：`"group"` 在 platform.db，stats_agg_hourly 在主库，proxy_log 在 log.db。
        // 先 platform 库预查 auto_map（recent 的 eff_pid 内存回溯需要），再两阶段读（主库聚合 + log.db 近 5 条）。
        let auto_map = db
            .call_read_platform_traced(None, __db_caller, |conn| {
                load_auto_from_map(conn)
            })
            .await
            .map_err(|e| format!("all platform usage stats load auto_map: {e}"))?;
        // ① 主库读池：全量聚合（每 platform_id 的 total/success/tokens/cost + 今日 tokens/cost），
        // 直接从 stats_agg_hourly GROUP BY platform_id（已是 eff_pid，无需回溯）。
        let mut map: std::collections::HashMap<u64, aidog_db::models::PlatformUsageStats> = db
        .call_read_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare_cached(
                &format!("SELECT platform_id, {AGG_TOTAL_COLS}, \
                 COALESCE(SUM(CASE WHEN time_hour >= ?1 THEN sum_input_tokens + sum_output_tokens ELSE 0 END), 0), \
                 COALESCE(SUM(CASE WHEN time_hour >= ?1 THEN sum_est_cost ELSE 0.0 END), 0.0), \
                 COALESCE(SUM(CASE WHEN time_hour >= ?1 THEN request_count ELSE 0 END), 0), \
                 COALESCE(SUM(CASE WHEN time_hour >= ?1 THEN success_count ELSE 0 END), 0) \
                 FROM stats_agg_hourly WHERE deleted_at = 0 \
                 GROUP BY platform_id"),
            )?;
            let rows = stmt.query_map(params![today_key], |row| {
                let eff_pid: i64 = row.get(0)?;
                let total: i64 = row.get(1).unwrap_or(0);
                let success: i64 = row.get(2).unwrap_or(0);
                let inp: i64 = row.get(3).unwrap_or(0);
                let out: i64 = row.get(4).unwrap_or(0);
                let cache: i64 = row.get(5).unwrap_or(0);
                let cost: f64 = row.get(6).unwrap_or(0.0);
                let today_tokens: i64 = row.get(7).unwrap_or(0);
                let today_cost: f64 = row.get(8).unwrap_or(0.0);
                let today_requests: i64 = row.get(9).unwrap_or(0);
                let today_success: i64 = row.get(10).unwrap_or(0);
                Ok((
                    eff_pid,
                    aidog_db::models::PlatformUsageStats {
                        total_requests: total,
                        success_count: success,
                        total_input_tokens: inp,
                        total_output_tokens: out,
                        total_cache_tokens: cache,
                        cache_rate: if inp + cache > 0 { cache as f64 / (inp + cache) as f64 * 100.0 } else { 0.0 },
                        recent_failures: 0,
                        recent_total: 0,
                        total_cost: cost,
                        today_tokens,
                        today_cost,
                        today_requests,
                        today_success,
                        latency_p50_ms: None,
                        today_fail_rate: today_fail_rate(today_requests, today_success),
                    },
                ))
            })?;
            let mut map = std::collections::HashMap::new();
            for r in rows {
                let (eff_pid, stats) = r?;
                if eff_pid <= 0 {
                    continue; // platform_id=0 = 未知平台（回溯不到），不归任何平台卡片
                }
                map.insert(eff_pid as u64, stats);
            }
            Ok(map)
        })
        .await
        .map_err(|e| format!("all platform usage stats agg: {e}"))?;

        // ② log.db 读池：每平台最近 5 条健康度（recent_total/recent_failures）仍裸查 proxy_log：
        // 聚合表无法重建请求级顺序。逐平台复用 recent_health_single（子查询 ORDER BY
        // created_at DESC LIMIT 5，走现有 idx_proxy_log_platform_created /
        // idx_proxy_log_group_created，每平台常数时间）；auto_map 内存倒排成 pid→group_key
        // 列表传入，与 resolve_eff_pid 回溯等价（直挂取原 pid，pid=0 按 group_key 回溯，
        // 回溯不到不归任何平台卡片）。perf-backend 票 03 L5：旧实现单查 ORDER BY
        // created_at DESC 无 LIMIT 全表扫描，20.5 万行 524ms；逐平台 6 平台 0.08ms。
        let auto_keys_by_pid: std::collections::HashMap<i64, Vec<String>> = {
            let mut inv: std::collections::HashMap<i64, Vec<String>> =
                std::collections::HashMap::new();
            for (gk, pid) in &auto_map {
                inv.entry(*pid).or_default().push(gk.clone());
            }
            inv
        };
        let map_pids: Vec<u64> = map.keys().copied().collect();
        let recent: std::collections::HashMap<i64, (i64, i64, Option<f64>)> = db
            .call_read_proxy_log_traced(None, __db_caller, move |conn| {
                // eff_pid → (近 5 条计数, 其中失败数)
                let mut recent: std::collections::HashMap<i64, (i64, i64, Option<f64>)> =
                    std::collections::HashMap::new();
                for pid in map_pids {
                    let auto_keys = auto_keys_by_pid
                        .get(&(pid as i64))
                        .cloned()
                        .unwrap_or_default();
                    let (recent_failures, recent_total) =
                        recent_health_single(conn, pid, &auto_keys);
                    recent.insert(pid as i64, (recent_total, recent_failures, recent_latency_p50(conn, pid, &auto_keys)));
                }
                Ok(recent)
            })
            .await
            .map_err(|e| format!("all platform usage stats recent_health: {e}"))?;
        for (eff_pid, (recent_total, recent_failures, latency_p50)) in recent {
            if let Some(stats) = map.get_mut(&(eff_pid as u64)) {
                stats.recent_total = recent_total;
                stats.recent_failures = recent_failures;
                stats.latency_p50_ms = latency_p50;
            }
        }

        Ok(map)
    }
}

/// 动态窗口日速率公共常量。
const RATE_MIN_SPAN_MS: i64 = 5 * 60 * 1000; // 5min
const RATE_MAX_SPAN_MS: i64 = 7 * 24 * 60 * 60 * 1000; // 7d

/// 本地小时桶文本键 "YYYY-MM-DD HH:00:00" 解析回该桶起点的 UTC ms。无法解析时返回 None。
/// 与 `utc_ms_to_local_hour_key` 互逆（同本地时区语义）。
fn local_hour_key_to_utc_ms(key: &str) -> Option<i64> {
    use chrono::{Local, NaiveDateTime, TimeZone};
    // key 形如 "2026-06-21 09:00:00"，分秒恒为 00；用完整 %H:%M:%S 解析（chrono 需分秒占位
    // 才能构成完整 NaiveDateTime，字面 ":00:00" 会解析失败）。
    let naive = NaiveDateTime::parse_from_str(key, "%Y-%m-%d %H:%M:%S").ok()?;
    Local
        .from_local_datetime(&naive)
        .earliest()
        .map(|dt| dt.timestamp_millis())
}

/// 动态窗口日用量速率核心（同步，锁内调用）。
///
/// 数据源 = `stats_agg_hourly`（聚合表，不受日志开关影响，关日志仍有值）。
/// `window_key` = window_start（now-7d）对应的本地小时桶文本键，`scope_sql` 为附加维度过滤
/// （`group_key = ?` / `platform_id = ?`，agg 表 platform_id 已是回溯后 eff_pid，无需子查询回溯），
/// `scope_params` 从 `?2` 起绑定。span = clamp(now - 最早有花费小时桶起点, 5min, 7d)，
/// `rate_per_hour = SUM(sum_est_cost in span) / span_hours`。无任何用量 → None。
fn hourly_rate_inner(
    conn: &Connection,
    now_ms: i64,
    window_key: &str,
    scope_sql: &str,
    scope_params: &[&dyn rusqlite::types::ToSql],
) -> SqlResult<Option<f64>> {
    let mut binds: Vec<&dyn rusqlite::types::ToSql> = vec![&window_key];
    binds.extend_from_slice(scope_params);
    // 7d 窗口内最早一个有 est_cost(>0) 的小时桶（time_hour 文本桶，字典序 >= 比较）。
    let earliest_sql = format!(
        "SELECT MIN(time_hour) FROM stats_agg_hourly \
         WHERE time_hour >= ?1 AND deleted_at = 0 AND sum_est_cost > 0 AND ({scope_sql})"
    );
    let earliest_key: Option<String> = conn
        .query_row(&earliest_sql, binds.as_slice(), |row| row.get(0))
        .optional()?
        .flatten();
    let earliest_key = match earliest_key {
        Some(k) => k,
        None => return Ok(None), // 无任何用量 → None
    };
    let total_sql = format!(
        "SELECT COALESCE(SUM(sum_est_cost), 0.0) FROM stats_agg_hourly \
         WHERE time_hour >= ?1 AND deleted_at = 0 AND ({scope_sql})"
    );
    let total: f64 = conn.query_row(&total_sql, binds.as_slice(), |row| row.get(0))?;
    if total <= 0.0 {
        return Ok(None);
    }
    // earliest = 最早有花费小时桶的起点 ms；span = clamp(now - earliest, 5min, 7d)。
    // 解析失败兜底为 now（→ span clamp 到 5min 下限），不致 panic。
    let earliest_ms = local_hour_key_to_utc_ms(&earliest_key).unwrap_or(now_ms);
    let span_ms = (now_ms - earliest_ms).clamp(RATE_MIN_SPAN_MS, RATE_MAX_SPAN_MS);
    let span_hours = span_ms as f64 / 3_600_000.0;
    Ok(Some(total / span_hours))
}

/// 某平台自 `since_ms` 起累计预估花费（stats_agg_hourly 聚合表口径，B3 折算行用）。
/// coding plan 平台按 est_coding_plan tier 的 `window_start` 起聚合 est_cost，
/// 得「本周期折算 $」。无用量 / since 无效 → 0.0。短持锁，不跨 await。
#[track_caller]
pub fn sum_est_cost_since(
    db: &Db,
    platform_id: u64,
    since_ms: i64,
) -> impl std::future::Future<Output = Result<f64, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        if since_ms <= 0 {
            return Ok(0.0);
        }
        let since_key = utc_ms_to_local_hour_key(since_ms);
        db.call_read_traced(None, __db_caller, move |conn| {
            let pid = platform_id as i64;
            let total: f64 = conn.query_row(
                "SELECT COALESCE(SUM(sum_est_cost), 0.0) FROM stats_agg_hourly \
                 WHERE time_hour >= ?1 AND deleted_at = 0 AND platform_id = ?2",
                rusqlite::params![since_key, pid],
                |row| row.get(0),
            )?;
            Ok(total)
        })
        .await
        .map_err(|e| format!("sum est cost since: {e}"))
    }
}

/// 分组动态窗口日用量速率（$ / 小时），供 statusline 余额「剩余可用天数」配色。
/// 无任何用量 → None（配色侧视作中性 / 不报警）。短持锁，不跨 await。
#[track_caller]
pub fn get_group_hourly_rate<'a>(
    db: &'a Db,
    group_key: &'a str,
) -> impl std::future::Future<Output = Result<Option<f64>, String>> + 'a {
    let __db_caller = std::panic::Location::caller();
    async move {
        let now_ms = chrono::Utc::now().timestamp_millis();
        let window_key = utc_ms_to_local_hour_key(now_ms - RATE_MAX_SPAN_MS);
        let group_key = group_key.to_string();
        // stats_agg_hourly 已迁回主库（stats-agg-to-main-db s1），走主库读池。
        db.call_read_traced(None, __db_caller, move |conn| {
            hourly_rate_inner(
                conn,
                now_ms,
                &window_key,
                "group_key = ?2",
                &[&group_key],
            )
        })
        .await
        .map_err(|e| format!("group hourly rate: {e}"))
    }
}

/// 单平台动态窗口日用量速率（$ / 小时），供 Platforms 列表页余额按速率配色。
///
/// 数据源 stats_agg_hourly 的 platform_id 列已是回溯后 eff_pid（写入时已按
/// group.auto_from_platform 回溯 platform_id=0 的自动分组日志），故直接 `platform_id = ?`，
/// 无需 proxy_log 那套子查询回溯。无任何用量 → None（前端退中性）。短持锁，不跨 await。
#[track_caller]
pub fn get_platform_hourly_rate(
    db: &Db,
    platform_id: u64,
) -> impl std::future::Future<Output = Result<Option<f64>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        let now_ms = chrono::Utc::now().timestamp_millis();
        let window_key = utc_ms_to_local_hour_key(now_ms - RATE_MAX_SPAN_MS);
        // stats_agg_hourly 已迁回主库（stats-agg-to-main-db s1），走主库读池。
        db.call_read_traced(None, __db_caller, move |conn| {
            let pid = platform_id as i64;
            hourly_rate_inner(
                conn,
                now_ms,
                &window_key,
                "platform_id = ?2",
                &[&pid],
            )
        })
        .await
        .map_err(|e| format!("platform hourly rate: {e}"))
    }
}

/// 请求流向聚合：窗口内 (client, group_key, req_model, request_class, platform_id, model) 元组的请求数 / token / 费用。
/// `group_key` 为 None = 首页全局；Some = 仅该分组。不加 LIMIT（度量与占比由前端算）。
#[track_caller]
pub fn stats_flow_breakdown<'a>(
    db: &'a Db,
    window: &'a str,
    group_key: Option<&'a str>,
) -> impl std::future::Future<Output = Result<Vec<aidog_db::models::FlowRow>, String>> + 'a {
    stats_flow_breakdown_at(db, window, group_key, chrono::Utc::now().timestamp_millis())
}

/// `stats_flow_breakdown` 的可注入时钟版本（测试用边界夹具）。
#[track_caller]
pub fn stats_flow_breakdown_at<'a>(
    db: &'a Db,
    window: &'a str,
    group_key: Option<&'a str>,
    now_ms: i64,
) -> impl std::future::Future<Output = Result<Vec<aidog_db::models::FlowRow>, String>> + 'a {
    let __db_caller = std::panic::Location::caller();
    async move {
        const H: i64 = 3_600_000;
        let end_key = utc_ms_to_local_hour_key(now_ms);
        let since = match window {
            "24h" => utc_ms_to_local_hour_key(now_ms - 24 * H),
            "7d" => utc_ms_to_local_hour_key(now_ms - 7 * 24 * H),
            "today" => format!("{} 00:00:00", &end_key[..10]),
            other => return Err(format!("stats_flow_breakdown: unknown window {other:?}")),
        };
        let group_key = group_key.map(str::to_string);
        db.call_read_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare_cached(
                "SELECT client, group_key, req_model, request_class, platform_id, model, SUM(request_count), \
                        SUM(sum_input_tokens + sum_output_tokens + sum_cache_tokens), SUM(sum_est_cost) \
                 FROM stats_agg_hourly \
                 WHERE time_hour >= ?1 AND time_hour <= ?2 AND deleted_at = 0 AND (?3 IS NULL OR group_key = ?3) \
                 GROUP BY client, group_key, req_model, request_class, platform_id, model ORDER BY 7 DESC",
            )?;
            let rows = stmt.query_map(params![since, end_key, group_key], |row| {
                Ok(aidog_db::models::FlowRow {
                    client: row.get(0)?,
                    group_key: row.get(1)?,
                    req_model: row.get(2)?,
                    request_class: row.get(3)?,
                    platform_id: row.get(4)?,
                    model: row.get(5)?,
                    requests: row.get(6)?,
                    tokens: row.get(7)?,
                    est_cost: row.get(8)?,
                })
            })?;
            rows.collect::<rusqlite::Result<Vec<_>>>()
        })
        .await
        .map_err(|e| format!("stats flow breakdown: {e}"))
    }
}

/// 分组 7 天趋势（详情页右栏）：stats_agg_hourly 按本地日 × platform GROUP BY。
#[track_caller]
pub fn group_daily_breakdown<'a>(
    db: &'a Db,
    group_key: &'a str,
    days: i64,
) -> impl std::future::Future<Output = Result<Vec<aidog_db::models::GroupDailyBreakdown>, String>> + 'a {
    let __db_caller = std::panic::Location::caller();
    async move {
        let group_key = group_key.to_string();
        use chrono::Duration;
        let since = (chrono::Local::now() - Duration::days(days))
            .format("%Y-%m-%d 00:00:00")
            .to_string();
        db.call_read_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare_cached(
                "SELECT substr(time_hour, 1, 10), platform_id, SUM(request_count), SUM(sum_est_cost) \
                 FROM stats_agg_hourly WHERE group_key = ?1 AND time_hour >= ?2 AND deleted_at = 0 \
                 GROUP BY substr(time_hour, 1, 10), platform_id ORDER BY 1, 3 DESC",
            )?;
            let rows = stmt.query_map(params![group_key, since], |row| {
                Ok(aidog_db::models::GroupDailyBreakdown {
                    day: row.get(0)?,
                    platform_id: row.get(1)?,
                    requests: row.get(2)?,
                    est_cost: row.get(3)?,
                })
            })?;
            rows.collect::<rusqlite::Result<Vec<_>>>()
        })
        .await
        .map_err(|e| format!("group daily breakdown: {e}"))
    }
}

/// 最近一次路由快照（log.db 读池）：双侧边「最近路由」常驻区数据源。/// 最近一次路由快照（log.db 读池）：双侧边「最近路由」常驻区数据源。
#[track_caller]
pub fn latest_routing_snapshot<'a>(
    db: &'a Db,
    group_key: &'a str,
) -> impl std::future::Future<Output = Result<Option<aidog_db::models::LatestRouting>, String>> + 'a {
    let __db_caller = std::panic::Location::caller();
    async move {
        let group_key = group_key.to_string();
        db.call_read_proxy_log_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare_cached(
                "SELECT platform_id, model, actual_model, created_at, routing \
                 FROM proxy_log WHERE group_key = ?1 AND routing != '' AND deleted_at = 0 \
                 ORDER BY id DESC LIMIT 1",
            )?;
            let mut rows = stmt.query(params![group_key])?;
            match rows.next()? {
                Some(row) => {
                    let routing: String = row.get(4)?;
                    match aidog_db::models::parse_routing(&routing) {
                        Some(snapshot) => Ok(Some(aidog_db::models::LatestRouting {
                            platform_id: row.get(0)?,
                            source_model: row.get(1)?,
                            actual_model: row.get(2)?,
                            created_at: row.get(3)?,
                            snapshot,
                        })),
                        // routing 列有值但 JSON 坏 → 视为无快照（不炸整个面板）
                        None => Ok(None),
                    }
                }
                None => Ok(None),
            }
        })
        .await
        .map_err(|e| format!("latest routing snapshot: {e}"))
    }
}

/// 分组最后一次请求（log.db 读池）：按 `idx_proxy_log_group_created(group_key, created_at)` 逐组 seek 1 行。
/// 排除 test/quota/fetch-models（同 Logs 主页）。无请求的分组不进结果。
#[track_caller]
pub fn group_last_requests<'a>(
    db: &'a Db,
    group_keys: &'a [String],
) -> impl std::future::Future<
    Output = Result<
        std::collections::HashMap<String, aidog_db::models::GroupLastRequest>,
        String,
    >,
> + 'a {
    let __db_caller = std::panic::Location::caller();
    async move {
        let keys = group_keys.to_vec();
        db.call_read_proxy_log_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare_cached(
                "SELECT id, status_code, created_at, duration_ms, blocked_reason, attempts, \
                 substr(response_body, 1, 200) \
                 FROM proxy_log WHERE group_key = ?1 AND deleted_at = 0 \
                 ORDER BY created_at DESC LIMIT 1",
            )?;
            let mut map = std::collections::HashMap::new();
            for key in keys {
                let mut rows = stmt.query(params![key])?;
                if let Some(row) = rows.next()? {
                    let status_code: i32 = row.get(1)?;
                    let attempts = aidog_db::models::parse_attempts(&row.get::<_, String>(5)?);
                    let body: String = row.get(6)?;
                    let error = if (200..300).contains(&status_code) {
                        String::new()
                    } else {
                        attempts
                            .iter()
                            .rev()
                            .find(|a| !a.error.is_empty())
                            .map(|a| a.error.clone())
                            .unwrap_or(body)
                    };
                    map.insert(
                        key,
                        aidog_db::models::GroupLastRequest {
                            id: row.get(0)?,
                            status_code,
                            created_at: row.get(2)?,
                            duration_ms: row.get(3)?,
                            blocked_reason: row.get(4)?,
                            error,
                        },
                    );
                }
            }
            Ok(map)
        })
        .await
        .map_err(|e| format!("group last requests: {e}"))
    }
}

/// 近 24h 每平台成功请求数（usage 路由模式数据源，票 magpie 05）。
///
/// 复用 `stats_agg_hourly` 聚合表（主库读池 `call_read_traced` 一次现查；聚合表
/// `platform_id` 已是回溯后 eff_pid，无需子查询）。窗口 = now-24h 对应的本地小时桶
/// 文本键，与 `time_hour` 字典序比较（同 `utc_ms_to_local_hour_key` 口径）。
/// platform_id=0（回溯不到的自动分组残留）跳过。
/// 读失败 → Err 交调用方退化（usage 排序回落权重序，可用性优先）。
#[track_caller]
pub fn platform_success_counts_24h(
    db: &Db,
    now_ms: i64,
) -> impl std::future::Future<Output = Result<std::collections::HashMap<u64, i64>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        let since = crate::utc_ms_to_local_hour_key(now_ms - 24 * 60 * 60 * 1000);
        db.call_read_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare_cached(
                "SELECT platform_id, COALESCE(SUM(success_count), 0) FROM stats_agg_hourly \
                 WHERE deleted_at = 0 AND time_hour >= ?1 GROUP BY platform_id",
            )?;
            let rows = stmt.query_map(params![since], |row| {
                Ok((row.get::<_, i64>(0)?, row.get::<_, i64>(1)?))
            })?;
            let mut map = std::collections::HashMap::new();
            for r in rows {
                let (pid, n) = r?;
                if pid > 0 {
                    map.insert(pid as u64, n);
                }
            }
            Ok(map)
        })
        .await
        .map_err(|e| format!("platform_success_counts_24h: {e}"))
    }
}

/// window 口径解析：today / 7d / 30d / all → (since_key, 小时粒度)。
/// today → 本地今日零点键 + 小时桶；7d/30d → now-N 天的本地小时键（滚动 24h×N 窗口）+ 天桶；
/// all → 无下界 + 天桶。未知窗口 → Err（命令层透传给前端）。
fn parse_usage_window(window: &str) -> Result<(Option<String>, bool), String> {
    match window {
        "today" => Ok((Some(local_today_hour_key()), true)),
        "7d" => Ok((
            Some(crate::utc_ms_to_local_hour_key(
                chrono::Utc::now().timestamp_millis() - 7 * 86_400_000,
            )),
            false,
        )),
        "30d" => Ok((
            Some(crate::utc_ms_to_local_hour_key(
                chrono::Utc::now().timestamp_millis() - 30 * 86_400_000,
            )),
            false,
        )),
        "all" => Ok((None, false)),
        other => Err(format!("unknown window {other:?}")),
    }
}

/// 平台×时间用量序列（平台详情页曲线）：stats_agg_hourly 按 platform_id 过滤，
/// today 窗口按小时桶（time_hour 原样）、其余窗口按天桶（substr(time_hour,1,10)）聚合
/// 请求数 / 成功数 / 四类 token / est_cost / 总时长，按时间升序。窗口参数同
/// `get_platform_usage_stats_window`；空数据 → 空序列。
#[track_caller]
pub fn platform_usage_series<'a>(
    db: &'a Db,
    platform_id: u64,
    window: &'a str,
) -> impl std::future::Future<Output = Result<Vec<aidog_db::models::PlatformUsageSeriesPoint>, String>> + 'a {
    let __db_caller = std::panic::Location::caller();
    async move {
        let (since, hourly) = parse_usage_window(window).map_err(|e| format!("platform usage series: {e}"))?;
        let pid = platform_id as i64;
        // stats_agg_hourly 已迁回主库（stats-agg-to-main-db s1），走主库读池。
        db.call_read_traced(None, __db_caller, move |conn| {
            let (bucket_expr, group_expr) = if hourly {
                ("time_hour", "time_hour")
            } else {
                ("substr(time_hour, 1, 10)", "substr(time_hour, 1, 10)")
            };
            let mut stmt = conn.prepare_cached(&format!(
                "SELECT {bucket_expr}, \
                 COALESCE(SUM(request_count), 0), COALESCE(SUM(success_count), 0), \
                 COALESCE(SUM(sum_input_tokens), 0), COALESCE(SUM(sum_output_tokens), 0), \
                 COALESCE(SUM(sum_cache_tokens), 0), COALESCE(SUM(sum_est_cost), 0.0), \
                 COALESCE(SUM(sum_duration_ms), 0) \
                 FROM stats_agg_hourly WHERE platform_id = ?1 AND deleted_at = 0 \
                 AND (?2 IS NULL OR time_hour >= ?2) \
                 GROUP BY {group_expr} ORDER BY 1",
            ))?;
            let rows = stmt.query_map(params![pid, since], |row| {
                Ok(aidog_db::models::PlatformUsageSeriesPoint {
                    time: row.get(0)?,
                    requests: row.get(1)?,
                    success: row.get(2)?,
                    input_tokens: row.get(3)?,
                    output_tokens: row.get(4)?,
                    cache_tokens: row.get(5)?,
                    est_cost: row.get(6)?,
                    duration_ms: row.get(7)?,
                })
            })?;
            rows.collect::<rusqlite::Result<Vec<_>>>()
        })
        .await
        .map_err(|e| format!("platform usage series: {e}"))
    }
}

/// 平台×模型分布（平台详情页）：stats_agg_hourly 按 platform_id + 窗口过滤 GROUP BY model，
/// 返回请求数 / token / est_cost，请求数降序、token 降序。空数据 → 空序列。
#[track_caller]
pub fn platform_model_distribution<'a>(
    db: &'a Db,
    platform_id: u64,
    window: &'a str,
) -> impl std::future::Future<Output = Result<Vec<aidog_db::models::PlatformModelDistributionRow>, String>> + 'a {
    let __db_caller = std::panic::Location::caller();
    async move {
        let (since, _hourly) = parse_usage_window(window).map_err(|e| format!("platform model distribution: {e}"))?;
        let pid = platform_id as i64;
        db.call_read_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare_cached(
                "SELECT model, COALESCE(SUM(request_count), 0), \
                 COALESCE(SUM(sum_input_tokens + sum_output_tokens + sum_cache_tokens), 0), \
                 COALESCE(SUM(sum_est_cost), 0.0) \
                 FROM stats_agg_hourly WHERE platform_id = ?1 AND deleted_at = 0 \
                 AND (?2 IS NULL OR time_hour >= ?2) \
                 GROUP BY model ORDER BY 2 DESC, 3 DESC",
            )?;
            let rows = stmt.query_map(params![pid, since], |row| {
                Ok(aidog_db::models::PlatformModelDistributionRow {
                    model: row.get(0)?,
                    requests: row.get(1)?,
                    tokens: row.get(2)?,
                    est_cost: row.get(3)?,
                })
            })?;
            rows.collect::<rusqlite::Result<Vec<_>>>()
        })
        .await
        .map_err(|e| format!("platform model distribution: {e}"))
    }
}
