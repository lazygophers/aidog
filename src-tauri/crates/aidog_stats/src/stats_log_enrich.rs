//! T0a：stats_query 结果从 proxy_log（log.db）补首字延迟（TTFT）分位数与错误按状态码分布。
//!
//! 聚合表 stats_agg_hourly 在主库且不带这两类数据，proxy_log 在 log.db，故在主结果算完后
//! 另走一次 log.db 读（跨库禁同闭包）。
//!
//! 数据真值与代价：
//! - TTFT = proxy_log.attempts（JSON 数组列）末项的 ttfb_ms（上游响应头到达耗时，见 ProxyAttempt.ttfb_ms），
//!   仅取 2xx 且 ttfb_ms > 0 的行；旧日志 / 连接失败无该字段，不入样本。
//! - 查询范围 = 时间窗内命中筛选的 proxy_log 行（走 created_at 索引），对每行做一次 json_extract；
//!   样本取最近 [`TTFT_SCAN_ROWS`] 行封顶，超出封顶时分位数代表最近样本。
//! - 平台筛选按 proxy_log.platform_id 原值等值（自动分组 platform_id=0 的行不被平台筛选命中，
//!   与聚合路径的 eff_pid 回溯口径有差异，仅影响 TTFT / 错误分布）。
use crate::Db;
use crate::query_stats::{client_in_clause, in_clause, utc_ms_to_local_hour_key, utc_ms_to_local_minute_key};
use aidog_db::models::*;
use rusqlite::Connection;
use std::collections::{BTreeMap, HashSet};

/// TTFT 样本扫描行数上限（最近优先）。
const TTFT_SCAN_ROWS: u32 = 200_000;

#[derive(Default)]
pub(crate) struct LogEnrich {
    p50: Option<f64>,
    p95: Option<f64>,
    bucket_p50: BTreeMap<String, f64>,
    errors: Vec<StatusErrorCount>,
}

/// 最近邻（nearest-rank）分位数；`sorted` 升序非空。
fn percentile(sorted: &[f64], p: f64) -> f64 {
    let idx = ((p * sorted.len() as f64).ceil() as usize).clamp(1, sorted.len()) - 1;
    sorted[idx]
}

/// 与聚合 / minute 路径同口径的桶键。
fn bucket_key(granularity: Option<&str>, created_at: i64) -> String {
    match granularity {
        Some("hourly") => utc_ms_to_local_hour_key(created_at),
        Some("minute") => utc_ms_to_local_minute_key(created_at, false),
        Some("5min") => utc_ms_to_local_minute_key(created_at, true),
        _ => utc_ms_to_local_hour_key(created_at).chars().take(10).collect(),
    }
}

fn compute(
    conn: &Connection,
    query: &StatsQuery,
    coding_ids: &Option<HashSet<i64>>,
) -> rusqlite::Result<LogEnrich> {
    let end = query.end.unwrap_or_else(|| chrono::Utc::now().timestamp_millis());
    let start = query
        .start
        .unwrap_or_else(|| (chrono::Utc::now() - chrono::Duration::days(7)).timestamp_millis());
    let mut parts = vec!["deleted_at = 0".to_string(), "created_at >= ?1".to_string(), "created_at <= ?2".to_string()];
    let mut binds: Vec<Box<dyn rusqlite::types::ToSql>> = vec![Box::new(start), Box::new(end)];
    if let Some(g) = &query.filter_group {
        parts.push(format!("group_key = ?{}", binds.len() + 1));
        binds.push(Box::new(g.clone()));
    }
    if let Some(m) = &query.filter_model {
        parts.push(format!("(model = ?{0} OR actual_model = ?{0})", binds.len() + 1));
        binds.push(Box::new(m.clone()));
    }
    if let Some(pid) = query.filter_platform.as_ref().and_then(|s| s.parse::<i64>().ok()) {
        parts.push(format!("platform_id = ?{}", binds.len() + 1));
        binds.push(Box::new(pid));
    }
    if query.filter_coding_plan == Some(true) {
        if let Some(set) = coding_ids {
            let (sql, vals) = in_clause(set, binds.len() + 1);
            for v in vals {
                binds.push(Box::new(v));
            }
            parts.push(sql);
        }
    }
    if let Some(cl) = query.filter_clients.as_ref().filter(|c| !c.is_empty()) {
        let (sql, vals) = client_in_clause(cl, binds.len() + 1);
        for v in vals {
            binds.push(Box::new(v));
        }
        parts.push(sql);
    }
    let where_sql = parts.join(" AND ");
    let refs: Vec<&dyn rusqlite::types::ToSql> = binds.iter().map(|b| b.as_ref()).collect();

    // ── TTFT ──
    let mut all: Vec<f64> = Vec::new();
    let mut by_bucket: BTreeMap<String, Vec<f64>> = BTreeMap::new();
    let rows = conn
        .prepare(&format!(
            "SELECT created_at, t FROM (\
               SELECT created_at, CASE WHEN json_valid(attempts) \
                      THEN COALESCE(json_extract(attempts, '$[#-1].ttfb_ms'), 0) ELSE 0 END AS t \
               FROM proxy_log WHERE {where_sql} AND status_code >= 200 AND status_code < 300 \
               ORDER BY created_at DESC LIMIT {TTFT_SCAN_ROWS}\
             ) WHERE t > 0"
        ))?
        .query_map(refs.as_slice(), |r| Ok((r.get::<_, i64>(0)?, r.get::<_, f64>(1)?)))?
        .collect::<rusqlite::Result<Vec<_>>>()?;
    for (created_at, t) in rows {
        all.push(t);
        by_bucket.entry(bucket_key(query.granularity.as_deref(), created_at)).or_default().push(t);
    }
    let mut out = LogEnrich::default();
    if !all.is_empty() {
        all.sort_by(|a, b| a.total_cmp(b));
        out.p50 = Some(percentile(&all, 0.5));
        out.p95 = Some(percentile(&all, 0.95));
    }
    for (k, mut v) in by_bucket {
        v.sort_by(|a, b| a.total_cmp(b));
        out.bucket_p50.insert(k, percentile(&v, 0.5));
    }

    // ── 错误按状态码 ──
    out.errors = conn
        .prepare(&format!(
            "SELECT status_code, COUNT(*) FROM proxy_log WHERE {where_sql} AND status_code >= 400 \
             GROUP BY status_code ORDER BY COUNT(*) DESC, status_code ASC"
        ))?
        .query_map(refs.as_slice(), |r| Ok(StatusErrorCount { code: r.get(0)?, count: r.get(1)? }))?
        .collect::<rusqlite::Result<Vec<_>>>()?;
    Ok(out)
}

/// 给 `results`（与 `queries` 一一对应）补 TTFT 与错误分布；一次 log.db 读闭包跑完全部 query。
pub(crate) async fn enrich_results(
    db: &Db,
    queries: Vec<StatsQuery>,
    coding_ids: Option<HashSet<i64>>,
    results: &mut [StatsResult],
    caller: &'static std::panic::Location<'static>,
) -> Result<(), String> {
    let enriched = db
        .call_read_proxy_log_traced(None, caller, move |conn| {
            queries.iter().map(|q| compute(conn, q, &coding_ids)).collect::<rusqlite::Result<Vec<_>>>()
        })
        .await
        .map_err(|e| format!("stats enrich (ttft / error_by_status): {e}"))?;
    for (res, e) in results.iter_mut().zip(enriched) {
        res.ttft_p50_ms = e.p50;
        res.ttft_p95_ms = e.p95;
        res.error_by_status = e.errors;
        for b in res.buckets.iter_mut() {
            b.ttft_p50_ms = e.bucket_p50.get(&b.time_bucket).copied();
        }
    }
    Ok(())
}
