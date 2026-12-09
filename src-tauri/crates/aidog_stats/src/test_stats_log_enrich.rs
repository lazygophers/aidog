#![cfg(test)]
//! T0a：stats_query 的 TTFT 分位数（A2/F1）与错误按状态码分布（F2）。
use crate::*;
use aidog_db::models::*;
use aidog_db::test_support::*;
use aidog_logs::*;

fn q(granularity: &str, now: i64) -> StatsQuery {
    StatsQuery {
        start: Some(now - 3_600_000),
        end: Some(now + 3_600_000),
        granularity: Some(granularity.into()),
        group_by: None,
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: None,
    }
}

async fn put(db: &Db, id: &str, group: &str, now: i64, status: i32, ttfb: Option<i64>) {
    let mut l = sample_log(id, group, now);
    l.status_code = status;
    if let Some(t) = ttfb {
        l.attempts = vec![ProxyAttempt { status_code: status, ttfb_ms: Some(t), ..Default::default() }];
    }
    insert_proxy_log_columns(db, ProxyLogColumns::from_log(&l, false, false)).await.unwrap();
}

/// A2/F1：整体与按桶 TTFT p50 / p95；仅 2xx 且有 ttfb 的行入样本（失败行 / 无 attempts 排除）。
#[tokio::test]
async fn ttft_percentiles_overall_and_per_bucket() {
    let (db, _dir) = three_file_db().await;
    let now = chrono::Utc::now().timestamp_millis();
    for (i, t) in [100, 200, 300, 400, 500].iter().enumerate() {
        put(&db, &format!("t-{i}"), "g1", now - i as i64, 200, Some(*t)).await;
    }
    put(&db, "t-fail", "g1", now - 10, 500, Some(9000)).await;
    put(&db, "t-none", "g1", now - 11, 200, None).await;
    rebuild_stats_agg_from_logs(&db).await.unwrap();

    for g in ["daily", "hourly", "minute"] {
        let r = query_stats(&db, &q(g, now)).await.unwrap();
        assert_eq!(r.ttft_p50_ms, Some(300.0), "{g} p50");
        assert_eq!(r.ttft_p95_ms, Some(500.0), "{g} p95");
        let with: Vec<_> = r.buckets.iter().filter_map(|b| b.ttft_p50_ms).collect();
        assert_eq!(with.len(), 1, "{g}: 样本全落在同一桶");
        assert_eq!(with[0], 300.0, "{g} bucket p50");
    }
}

/// 无样本 → None（不是 0）；filter_group 隔离样本。
#[tokio::test]
async fn ttft_none_without_samples_and_respects_group_filter() {
    let (db, _dir) = three_file_db().await;
    let now = chrono::Utc::now().timestamp_millis();
    let r = query_stats(&db, &q("daily", now)).await.unwrap();
    assert_eq!((r.ttft_p50_ms, r.ttft_p95_ms), (None, None));
    put(&db, "a", "ga", now, 200, Some(100)).await;
    put(&db, "b", "gb", now, 200, Some(900)).await;
    rebuild_stats_agg_from_logs(&db).await.unwrap();
    let mut qa = q("daily", now);
    qa.filter_group = Some("gb".into());
    let r = query_stats(&db, &qa).await.unwrap();
    assert_eq!(r.ttft_p50_ms, Some(900.0));
}

/// F2：错误按状态码分布（status >= 400），次数降序；批量与逐个一致。
#[tokio::test]
async fn error_by_status_counts_desc_and_batch_matches() {
    let (db, _dir) = three_file_db().await;
    let now = chrono::Utc::now().timestamp_millis();
    for (i, code) in [500, 500, 429, 200, 200, 502, 500].iter().enumerate() {
        put(&db, &format!("e-{i}"), "g1", now - i as i64, *code, None).await;
    }
    rebuild_stats_agg_from_logs(&db).await.unwrap();
    let r = query_stats(&db, &q("daily", now)).await.unwrap();
    let got: Vec<(i32, u32)> = r.error_by_status.iter().map(|e| (e.code, e.count)).collect();
    assert_eq!(got, vec![(500, 3), (429, 1), (502, 1)]);
    let batch = query_stats_batch(&db, vec![q("daily", now), q("minute", now)]).await.unwrap();
    assert_eq!(batch.len(), 2);
    for b in &batch {
        let g: Vec<(i32, u32)> = b.error_by_status.iter().map(|e| (e.code, e.count)).collect();
        assert_eq!(g, got);
    }
}
