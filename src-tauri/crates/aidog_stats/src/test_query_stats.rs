#![cfg(test)]
use crate::*;
use aidog_db::models::*;
use aidog_db::test_support::*;
use aidog_logs::*;

#[tokio::test]
async fn query_stats_platform_dim_and_filter() {
    let db = test_db().await;
    let p = insert_test_platform(&db, "P1").await;
    let now = chrono::Utc::now().timestamp_millis();
    let mut lg = sample_log("l1", "g1", now);
    lg.platform_id = p;
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&lg, false, false))
        .await
        .unwrap();
    let q = StatsQuery {
        start: None,
        end: None,
        granularity: Some("daily".into()),
        group_by: Some("platform".into()),
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: None,
    };
    let r = query_stats(&db, &q).await;
    println!("NO-FILTER platform dim: {:?}", r.as_ref().err());
    assert!(r.is_ok(), "no-filter platform dim failed: {:?}", r.err());
    let q2 = StatsQuery {
        start: None,
        end: None,
        granularity: Some("daily".into()),
        group_by: Some("platform".into()),
        filter_group: None,
        filter_model: None,
        filter_platform: Some(p.to_string()),
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: None,
    };
    let r2 = query_stats(&db, &q2).await;
    println!("PLATFORM-FILTER: {:?}", r2.as_ref().err());
    assert!(r2.is_ok(), "platform filter failed: {:?}", r2.err());
    let res = r2.unwrap();
    println!("overview total_requests = {}", res.overview.total_requests);
    println!("dim entries = {}", res.dimension_data.len());
}

#[tokio::test]
async fn dimension_cache_rate_matches_input_plus_cache_tokens() {
    let db = test_db().await;
    let now = chrono::Utc::now().timestamp_millis();

    let mut a = sample_log("cache-dim-a", "g1", now);
    a.actual_model = "cache-rate-model".into();
    a.input_tokens = 30;
    a.cache_tokens = 10;
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&a, false, false))
        .await
        .unwrap();
    rebuild_stats_agg_from_logs(&db).await.unwrap();

    for granularity in ["daily", "minute"] {
        let q = StatsQuery {
            start: Some(now - 3_600_000),
            end: Some(now + 3_600_000),
            granularity: Some(granularity.into()),
            group_by: Some("model".into()),
            filter_group: None,
            filter_model: None,
            filter_platform: None,
            filter_coding_plan: None,
            filter_clients: None,
            series_by: None,
            limit: None,
        };
        let res = query_stats(&db, &q).await.unwrap();
        let dim = res
            .dimension_data
            .iter()
            .find(|d| d.name == "cache-rate-model")
            .expect("cache-rate-model dimension");
        assert!((dim.cache_rate - 25.0).abs() < 1e-9, "{granularity}: {dim:?}");
    }
}

/// 批量 `query_stats_batch` 必须逐项等于逐卡 `query_stats`（同 query 同结果，顺序对齐）。
/// 覆盖浮窗各卡参数组合：overall/platform/group × today(hourly)/7d(daily)。
#[tokio::test]
async fn query_stats_batch_matches_per_query() {
    let db = test_db().await;
    let p = insert_test_platform(&db, "P1").await;
    let now = chrono::Utc::now().timestamp_millis();

    // 两条日志：一条挂 P1/g1，一条挂 g2，覆盖 group/platform 过滤分支。
    let mut a = sample_log("a", "g1", now);
    a.platform_id = p;
    a.status_code = 200;
    a.input_tokens = 10;
    a.output_tokens = 20;
    a.cache_tokens = 5;
    a.est_cost = 0.01;
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&a, false, false))
        .await
        .unwrap();
    let mut b = sample_log("b", "g2", now);
    b.platform_id = p;
    b.status_code = 500;
    b.input_tokens = 3;
    b.output_tokens = 0;
    b.est_cost = 0.0;
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&b, false, false))
        .await
        .unwrap();

    let day = 86_400_000i64;
    let queries = vec![
        // overall 7d daily
        StatsQuery {
            start: Some(now - 7 * day),
            end: Some(now),
            granularity: Some("daily".into()),
            group_by: None,
            filter_group: None,
            filter_model: None,
            filter_platform: None,
            filter_coding_plan: None,
            filter_clients: None,
            series_by: None,
            limit: None,
        },
        // overall today hourly
        StatsQuery {
            start: Some(now - day),
            end: Some(now),
            granularity: Some("hourly".into()),
            group_by: None,
            filter_group: None,
            filter_model: None,
            filter_platform: None,
            filter_coding_plan: None,
            filter_clients: None,
            series_by: None,
            limit: None,
        },
        // platform 7d daily
        StatsQuery {
            start: Some(now - 7 * day),
            end: Some(now),
            granularity: Some("daily".into()),
            group_by: None,
            filter_group: None,
            filter_model: None,
            filter_platform: Some(p.to_string()),
            filter_coding_plan: None,
            filter_clients: None,
            series_by: None,
            limit: None,
        },
        // group today hourly
        StatsQuery {
            start: Some(now - day),
            end: Some(now),
            granularity: Some("hourly".into()),
            group_by: None,
            filter_group: Some("g1".into()),
            filter_model: None,
            filter_platform: None,
            filter_coding_plan: None,
            filter_clients: None,
            series_by: None,
            limit: None,
        },
    ];

    let batch = query_stats_batch(&db, queries.clone())
        .await
        .expect("batch");
    assert_eq!(batch.len(), queries.len(), "batch 长度须等于 query 数");

    for (i, q) in queries.iter().enumerate() {
        let single = query_stats(&db, q).await.expect("single");
        let bz = &batch[i];
        // overview 全字段对账
        assert_eq!(
            bz.overview.total_requests, single.overview.total_requests,
            "q{i} total_requests"
        );
        assert_eq!(
            bz.overview.total_input_tokens, single.overview.total_input_tokens,
            "q{i} input"
        );
        assert_eq!(
            bz.overview.total_output_tokens, single.overview.total_output_tokens,
            "q{i} output"
        );
        assert_eq!(
            bz.overview.total_cache_tokens, single.overview.total_cache_tokens,
            "q{i} cache"
        );
        assert!(
            (bz.overview.total_cost - single.overview.total_cost).abs() < 1e-12,
            "q{i} cost"
        );
        assert!(
            (bz.overview.success_rate - single.overview.success_rate).abs() < 1e-9,
            "q{i} success_rate"
        );
        // buckets：桶数与逐桶 cost/req 一致（曲线卡口径）
        assert_eq!(bz.buckets.len(), single.buckets.len(), "q{i} bucket count");
        for (j, (bb, sb)) in bz.buckets.iter().zip(single.buckets.iter()).enumerate() {
            assert_eq!(bb.time_bucket, sb.time_bucket, "q{i} bucket{j} time");
            assert_eq!(bb.total_requests, sb.total_requests, "q{i} bucket{j} req");
            assert!(
                (bb.total_cost - sb.total_cost).abs() < 1e-12,
                "q{i} bucket{j} cost"
            );
        }
    }
}

// 注：去 JOIN/子查询重构后 `bucket_time_expr`（SQL 片段拼接）已删除。
// 分钟/5min 分桶改 Rust 内存（utc_ms_to_local_minute_key, chrono::Local），
// 小时/日分桶读 stats_agg_hourly 已物化 localtime time_hour。其 localtime 语义改由
// 下方 `bucket_daily_splits_on_local_midnight` / `stats_minute_and_5min_buckets` /
// `utc_ms_to_local_hour_key_format` 行为级断言守卫（更强，非削弱）。

/// localtime 分桶按本地日界切分：构造跨本地午夜的两条日志，daily 桶须落不同日期键。
/// 用 SQLite 自身求出「本地午夜 ±1h」的 epoch ms，避免硬编码时区。
#[tokio::test]
async fn bucket_daily_splits_on_local_midnight() {
    let db = test_db().await;
    // 本地午夜的 epoch 秒：strftime 本地日期 00:00 转回 unixepoch。
    let local_midnight_ms: i64 = db.call_traced(None, std::panic::Location::caller(), |conn| {
            let secs: i64 = conn.query_row(
                "SELECT CAST(strftime('%s', strftime('%Y-%m-%d 00:00:00', 'now', 'localtime'), 'utc') AS INTEGER)",
                [],
                |r| r.get(0),
            )?;
            Ok(secs * 1000)
        }).await.unwrap();

    // 午夜前 1 小时 + 午夜后 1 小时 → 本地相邻两天。
    let before = local_midnight_ms - 3_600_000;
    let after = local_midnight_ms + 3_600_000;
    let mut a = sample_log("before", "g1", before);
    a.est_cost = 0.01;
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&a, false, false))
        .await
        .unwrap();
    let mut b = sample_log("after", "g1", after);
    b.est_cost = 0.02;
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&b, false, false))
        .await
        .unwrap();

    // 测试直插 proxy_log（绕过 proxy upsert_log 的聚合写）；daily 粒度读聚合表，须先重建。
    rebuild_stats_agg_from_logs(&db).await.unwrap();
    let q = StatsQuery {
        start: Some(before - 3_600_000),
        end: Some(after + 3_600_000),
        granularity: Some("daily".into()),
        group_by: None,
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: None,
    };
    let res = query_stats(&db, &q).await.unwrap();
    // 本地午夜两侧 → 两个不同的本地日桶。
    assert_eq!(
        res.buckets.len(),
        2,
        "跨本地午夜须分到 2 个 daily 桶，得到 {:?}",
        res.buckets
            .iter()
            .map(|x| &x.time_bucket)
            .collect::<Vec<_>>()
    );
    assert_ne!(res.buckets[0].time_bucket, res.buckets[1].time_bucket);
}

/// available_models 只含实际有记录的模型（actual_model 优先），不含未请求的。
/// 防回归：前端模型筛选项曾派生自配置列表（platform.available_models ∪ group mappings），
/// 导致下拉列出从未请求过的模型。
#[tokio::test]
async fn stats_available_models_only_recorded() {
    let db = test_db().await;
    let now = chrono::Utc::now().timestamp_millis();
    let mut lg1 = sample_log("m1", "g1", now);
    lg1.model = "claude-sonnet-4".into();
    lg1.actual_model = "glm-4-plus".into();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&lg1, false, false))
        .await
        .unwrap();
    let mut lg2 = sample_log("m2", "g1", now);
    lg2.model = "gpt-4o".into();
    lg2.actual_model = String::new(); // 回退到 model
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&lg2, false, false))
        .await
        .unwrap();
    rebuild_stats_agg_from_logs(&db).await.unwrap();

    let q = StatsQuery {
        start: None,
        end: None,
        granularity: None,
        group_by: None,
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: None,
    };
    let s = query_stats(&db, &q).await.expect("query_stats");
    // actual_model 优先 → glm-4-plus；actual_model 空 → 回退 gpt-4o
    assert!(
        s.available_models.contains(&"glm-4-plus".to_string()),
        "missing glm-4-plus: {:?}",
        s.available_models
    );
    assert!(
        s.available_models.contains(&"gpt-4o".to_string()),
        "missing gpt-4o: {:?}",
        s.available_models
    );
    // 未请求过的模型不应出现
    assert!(
        !s.available_models.iter().any(|m| m == "claude-sonnet-4"),
        "requested model leaked: {:?}",
        s.available_models
    );
    assert!(
        !s.available_models.iter().any(|m| m == "never-used-model"),
        "unrecorded model leaked: {:?}",
        s.available_models
    );

    // filter_model 不应收缩 available_models（否则选中后下拉自缩）
    let q2 = StatsQuery {
        start: None,
        end: None,
        granularity: None,
        group_by: None,
        filter_group: None,
        filter_model: Some("glm-4-plus".into()),
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: None,
    };
    let s2 = query_stats(&db, &q2).await.expect("query_stats filtered");
    assert!(
        s2.available_models.contains(&"gpt-4o".to_string()),
        "filter_model shrank available_models: {:?}",
        s2.available_models
    );
}

/// 分钟 / 5 分钟分桶：合成同一小时内不同分钟的日志，断言分桶宽度正确。
/// minute → 每分钟一桶；5min → floor 到 5 分钟边界一桶；hourly → 全部归一桶。
#[tokio::test]
async fn stats_minute_and_5min_buckets() {
    let db = test_db().await;
    // 固定基准：2026-06-16 10:00:00 UTC（毫秒）
    let base = chrono::DateTime::parse_from_rfc3339("2026-06-16T10:00:00Z")
        .unwrap()
        .timestamp_millis();
    // 6 条日志，分布在 10:00 / 10:01 / 10:03 / 10:06 / 10:12 / 10:14
    let offsets_min = [0i64, 1, 3, 6, 12, 14];
    for (i, m) in offsets_min.iter().enumerate() {
        let ts = base + m * 60_000;
        let lg = sample_log(&format!("b{i}"), "g1", ts);
        insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&lg, false, false))
            .await
            .unwrap();
    }
    let start = base - 60_000;
    let end = base + 20 * 60_000;
    // hourly 读聚合表，须重建（minute/5min 仍读 proxy_log，不受影响）。
    rebuild_stats_agg_from_logs(&db).await.unwrap();

    // minute：6 个不同分钟 → 6 桶
    let q_min = StatsQuery {
        start: Some(start),
        end: Some(end),
        granularity: Some("minute".into()),
        group_by: None,
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: None,
    };
    let r_min = query_stats(&db, &q_min).await.expect("minute stats");
    assert_eq!(
        r_min.buckets.len(),
        6,
        "minute 应 6 桶: {:?}",
        r_min
            .buckets
            .iter()
            .map(|b| &b.time_bucket)
            .collect::<Vec<_>>()
    );

    // 5min：分钟落入 [00-04]→2(00,01,03), [05-09]→1(06), [10-14]→2(12,14) → 3 桶
    let q_5 = StatsQuery {
        start: Some(start),
        end: Some(end),
        granularity: Some("5min".into()),
        group_by: None,
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: None,
    };
    let r_5 = query_stats(&db, &q_5).await.expect("5min stats");
    assert_eq!(
        r_5.buckets.len(),
        3,
        "5min 应 3 桶: {:?}",
        r_5.buckets
            .iter()
            .map(|b| &b.time_bucket)
            .collect::<Vec<_>>()
    );
    // 第一桶（10:00）应聚合 3 条请求
    let first = &r_5.buckets[0];
    assert_eq!(first.total_requests, 3, "5min 首桶应聚 3 条: {first:?}");

    // hourly：全在 10 点 → 1 桶
    let q_h = StatsQuery {
        start: Some(start),
        end: Some(end),
        granularity: Some("hourly".into()),
        group_by: None,
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: None,
    };
    let r_h = query_stats(&db, &q_h).await.expect("hourly stats");
    assert_eq!(
        r_h.buckets.len(),
        1,
        "hourly 应 1 桶: {:?}",
        r_h.buckets
            .iter()
            .map(|b| &b.time_bucket)
            .collect::<Vec<_>>()
    );
    assert_eq!(r_h.buckets[0].total_requests, 6, "hourly 桶应聚 6 条");
}

/// utc_ms_to_local_hour_key 输出格式 "YYYY-MM-DD HH:00:00"。
#[test]
fn utc_ms_to_local_hour_key_format() {
    // 2026-01-01 00:00:00 UTC = 1735689600000 ms
    let key = utc_ms_to_local_hour_key(1735689600000);
    // 输出必须包含正确格式（本地时区可能与 UTC 不同，只验格式）
    assert!(key.len() == 19, "key must be 19 chars: {key}");
    assert!(key.contains(':'), "key must contain ':': {key}");
    assert!(key.ends_with(":00:00"), "key must end with :00:00: {key}");
}

#[test]
fn utc_ms_to_local_hour_key_zero_returns_empty_or_valid() {
    // 0 ms = 1970-01-01 00:00:00 UTC; may be valid or empty depending on impl
    let key = utc_ms_to_local_hour_key(0);
    // either empty or valid format
    if !key.is_empty() {
        assert!(key.ends_with(":00:00"), "0ms key format: {key}");
    }
}

// bucket_time_expr_{minute,5min,hourly,daily} 单测随 `bucket_time_expr` 删除一并移除
// （测的是已删私有 SQL 拼接函数的实现细节；分桶粒度/边界行为由上方 minute_5min /
// daily_splits 集成测试断言，覆盖更强）。

/// group_by=model 维度分解（agg 路径）。
#[tokio::test]
async fn stats_group_by_model_dimension() {
    let db = test_db().await;
    let now = chrono::Utc::now().timestamp_millis();
    let mut a = sample_log("ma1", "g1", now);
    a.model = "gpt-4o".into();
    a.actual_model = "gpt-4o".into();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&a, false, false))
        .await
        .unwrap();
    let mut b = sample_log("ma2", "g1", now);
    b.model = "claude-sonnet-4".into();
    b.actual_model = "claude-sonnet-4".into();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&b, false, false))
        .await
        .unwrap();
    rebuild_stats_agg_from_logs(&db).await.unwrap();

    let q = StatsQuery {
        start: None,
        end: None,
        granularity: Some("daily".into()),
        group_by: Some("model".into()),
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: None,
    };
    let res = query_stats(&db, &q).await.unwrap();
    assert_eq!(
        res.dimension_data.len(),
        2,
        "2 models → 2 dimension entries"
    );
    let models: Vec<&str> = res.dimension_data.iter().map(|d| d.name.as_str()).collect();
    assert!(models.contains(&"gpt-4o"), "gpt-4o missing: {:?}", models);
    assert!(
        models.contains(&"claude-sonnet-4"),
        "claude-sonnet-4 missing: {:?}",
        models
    );
}

/// group_by=model 排除空 model 行（agg 路径）：/models 探测、statusline 等
/// 无模型请求落聚合表时 model=''，按模型分组它们不是「一个模型」，混进来
/// 会被前端错标成「未知平台」并占 TopN 一席。
#[tokio::test]
async fn stats_group_by_model_dimension_excludes_empty_model() {
    let db = test_db().await;
    let now = chrono::Utc::now().timestamp_millis();
    let mut a = sample_log("e1", "g1", now);
    a.model = "gpt-4o".into();
    a.actual_model = "gpt-4o".into();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&a, false, false))
        .await
        .unwrap();
    // 空 model 请求（无分组 + 无平台，实库里 /models 探测的形状）。
    let mut b = sample_log("e2", "", now);
    b.model = String::new();
    b.actual_model = String::new();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&b, false, false))
        .await
        .unwrap();
    rebuild_stats_agg_from_logs(&db).await.unwrap();

    let q = StatsQuery {
        start: None,
        end: None,
        granularity: Some("daily".into()),
        group_by: Some("model".into()),
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: None,
    };
    let res = query_stats(&db, &q).await.unwrap();
    let models: Vec<&str> = res.dimension_data.iter().map(|d| d.name.as_str()).collect();
    assert_eq!(models, vec!["gpt-4o"], "空 model 不应出现在维度里: {models:?}");
}

/// series_by=model 同口径排除空串行（agg 路径）：空名序列在前端同样被错标。
#[tokio::test]
async fn stats_series_by_model_excludes_empty_model() {
    let db = test_db().await;
    let now = chrono::Utc::now().timestamp_millis();
    let mut a = sample_log("s1", "g1", now);
    a.model = "gpt-4o".into();
    a.actual_model = "gpt-4o".into();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&a, false, false))
        .await
        .unwrap();
    let mut b = sample_log("s2", "", now);
    b.model = String::new();
    b.actual_model = String::new();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&b, false, false))
        .await
        .unwrap();
    rebuild_stats_agg_from_logs(&db).await.unwrap();

    let q = StatsQuery {
        start: None,
        end: None,
        granularity: Some("daily".into()),
        group_by: None,
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: Some("model".into()),
        limit: None,
    };
    let res = query_stats(&db, &q).await.unwrap();
    let names: Vec<&str> = res.series.iter().map(|s| s.name.as_str()).collect();
    assert_eq!(names, vec!["gpt-4o"], "空 model 不应成为序列: {names:?}");
}

/// minute 路径（proxy_log 直查）同口径：actual_model 空的行不进维度。
#[tokio::test]
async fn stats_group_by_model_minute_excludes_empty_model() {
    let db = test_db().await;
    let now = chrono::Utc::now().timestamp_millis();
    let mut a = sample_log("m1", "g1", now);
    a.model = "gpt-4o".into();
    a.actual_model = "gpt-4o".into();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&a, false, false))
        .await
        .unwrap();
    let mut b = sample_log("m2", "g1", now);
    b.model = String::new();
    b.actual_model = String::new();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&b, false, false))
        .await
        .unwrap();

    let q = StatsQuery {
        start: None,
        end: None,
        granularity: Some("minute".into()),
        group_by: Some("model".into()),
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: None,
    };
    let res = query_stats(&db, &q).await.unwrap();
    let models: Vec<&str> = res.dimension_data.iter().map(|d| d.name.as_str()).collect();
    assert_eq!(models, vec!["gpt-4o"], "minute 路径空 model 不应进维度: {models:?}");
}

/// group_by=group 维度分解（agg 路径）。
#[tokio::test]
async fn stats_group_by_group_dimension() {
    let db = test_db().await;
    let now = chrono::Utc::now().timestamp_millis();
    let mut a = sample_log("ga1", "grpA", now);
    a.status_code = 200;
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&a, false, false))
        .await
        .unwrap();
    let mut b = sample_log("ga2", "grpB", now);
    b.status_code = 200;
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&b, false, false))
        .await
        .unwrap();
    rebuild_stats_agg_from_logs(&db).await.unwrap();

    let q = StatsQuery {
        start: None,
        end: None,
        granularity: Some("daily".into()),
        group_by: Some("group".into()),
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: None,
    };
    let res = query_stats(&db, &q).await.unwrap();
    assert_eq!(
        res.dimension_data.len(),
        2,
        "2 groups → 2 dimension entries"
    );
    let groups: Vec<&str> = res.dimension_data.iter().map(|d| d.name.as_str()).collect();
    assert!(groups.contains(&"grpA"), "grpA missing: {:?}", groups);
    assert!(groups.contains(&"grpB"), "grpB missing: {:?}", groups);
}

/// filter_model 过滤 minute 粒度（走 proxy_log 路径，非聚合表）。
#[tokio::test]
async fn stats_minute_filter_model() {
    let db = test_db().await;
    let now = chrono::Utc::now().timestamp_millis();
    let mut a = sample_log("fm1", "g1", now);
    a.model = "gpt-4o".into();
    a.actual_model = "".into();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&a, false, false))
        .await
        .unwrap();
    let mut b = sample_log("fm2", "g1", now);
    b.model = "claude-sonnet-4".into();
    b.actual_model = "claude-sonnet-4".into();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&b, false, false))
        .await
        .unwrap();

    let q = StatsQuery {
        start: Some(now - 3_600_000),
        end: Some(now + 3_600_000),
        granularity: Some("minute".into()),
        group_by: None,
        filter_group: None,
        filter_model: Some("gpt-4o".into()),
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: None,
    };
    let res = query_stats(&db, &q).await.unwrap();
    assert_eq!(
        res.overview.total_requests, 1,
        "filter_model=gpt-4o should return 1"
    );
}

/// filter_group + filter_platform minute 路径组合。
#[tokio::test]
async fn stats_minute_filter_group_and_platform() {
    let db = test_db().await;
    let p = insert_test_platform(&db, "FP").await;
    let now = chrono::Utc::now().timestamp_millis();
    let mut a = sample_log("fgp1", "grpFP", now);
    a.platform_id = p;
    a.status_code = 200;
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&a, false, false))
        .await
        .unwrap();
    let mut b = sample_log("fgp2", "grpOther", now);
    b.platform_id = p;
    b.status_code = 200;
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&b, false, false))
        .await
        .unwrap();

    let q = StatsQuery {
        start: Some(now - 3_600_000),
        end: Some(now + 3_600_000),
        granularity: Some("minute".into()),
        group_by: None,
        filter_group: Some("grpFP".into()),
        filter_model: None,
        filter_platform: Some(p.to_string()),
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: None,
    };
    let res = query_stats(&db, &q).await.unwrap();
    assert_eq!(
        res.overview.total_requests, 1,
        "filter group+platform should return 1"
    );
}

/// group_by=platform dimension via agg table.
#[tokio::test]
async fn stats_group_by_platform_dimension() {
    let db = test_db().await;
    let p = insert_test_platform(&db, "DimP").await;
    let now = chrono::Utc::now().timestamp_millis();
    let mut a = sample_log("dp1", "g1", now);
    a.platform_id = p;
    a.status_code = 200;
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&a, false, false))
        .await
        .unwrap();
    rebuild_stats_agg_from_logs(&db).await.unwrap();

    let q = StatsQuery {
        start: None,
        end: None,
        granularity: Some("daily".into()),
        group_by: Some("platform".into()),
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: None,
    };
    let res = query_stats(&db, &q).await.unwrap();
    assert!(
        !res.dimension_data.is_empty(),
        "platform dimension should have entries"
    );
    assert!(
        res.dimension_data.iter().any(|d| d.name == "DimP"),
        "platform name DimP not found"
    );
}

/// query_stats with no data returns zero overview.
#[tokio::test]
async fn stats_empty_db_returns_zero_overview() {
    let db = test_db().await;
    let q = StatsQuery {
        start: None,
        end: None,
        granularity: Some("daily".into()),
        group_by: None,
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: None,
    };
    let res = query_stats(&db, &q).await.unwrap();
    assert_eq!(res.overview.total_requests, 0);
    assert_eq!(res.buckets.len(), 0);
    assert_eq!(res.dimension_data.len(), 0);
}

/// granularity=hourly produces hourly buckets.
#[tokio::test]
async fn stats_granularity_hourly_produces_hourly_buckets() {
    let db = test_db().await;
    let now = chrono::Utc::now().timestamp_millis();
    let lg = sample_log("h1", "grp_h", now);
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&lg, false, false))
        .await
        .unwrap();
    rebuild_stats_agg_from_logs(&db).await.unwrap();

    let q = StatsQuery {
        start: Some(now - 3_600_000),
        end: Some(now + 3_600_000),
        granularity: Some("hourly".into()),
        group_by: None,
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: None,
    };
    let res = query_stats(&db, &q).await.unwrap();
    assert_eq!(res.overview.total_requests, 1);
    assert!(
        !res.buckets.is_empty(),
        "hourly granularity should have buckets"
    );
    // hourly bucket key is YYYY-MM-DD HH:00
    if let Some(b) = res.buckets.first() {
        assert!(
            b.time_bucket.len() >= 10,
            "hourly bucket key: {}",
            b.time_bucket
        );
    }
}

/// filter_model isolates by model name (uses actual_model field).
#[tokio::test]
async fn stats_filter_model_isolates_model() {
    let db = test_db().await;
    let now = chrono::Utc::now().timestamp_millis();
    // stats_agg uses actual_model if non-empty; set actual_model to distinguish
    let mut lg = sample_log("m1", "grp_m", now);
    lg.actual_model = "unique-model-xyz".to_string();
    let mut lg2 = sample_log("m2", "grp_m", now);
    lg2.actual_model = "other-model-abc".to_string();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&lg, false, false))
        .await
        .unwrap();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&lg2, false, false))
        .await
        .unwrap();
    rebuild_stats_agg_from_logs(&db).await.unwrap();

    let q = StatsQuery {
        start: None,
        end: None,
        granularity: Some("daily".into()),
        group_by: None,
        filter_group: None,
        filter_model: Some("unique-model-xyz".into()),
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: None,
    };
    let res = query_stats(&db, &q).await.unwrap();
    assert_eq!(
        res.overview.total_requests, 1,
        "filter_model should isolate to 1 request"
    );
}

/// group_by=model dimension returns model breakdown (additional).
#[tokio::test]
async fn stats_group_by_model_dimension_extra() {
    let db = test_db().await;
    let now = chrono::Utc::now().timestamp_millis();
    let mut lg = sample_log("md1", "grp_md", now);
    lg.actual_model = "distinct-model-extra".to_string();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&lg, false, false))
        .await
        .unwrap();
    rebuild_stats_agg_from_logs(&db).await.unwrap();

    let q = StatsQuery {
        start: None,
        end: None,
        granularity: Some("daily".into()),
        group_by: Some("model".into()),
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: None,
    };
    let res = query_stats(&db, &q).await.unwrap();
    assert!(
        !res.dimension_data.is_empty(),
        "model dimension should have entries"
    );
    assert!(
        res.dimension_data
            .iter()
            .any(|d| d.name == "distinct-model-extra"),
        "model not found in dim"
    );
}

/// filter_coding_plan 只算 coding plan 平台（endpoints 任一 coding_plan=true，spec B3）。
/// 覆盖 agg（daily 读聚合表 SQL IN 过滤）+ minute（proxy_log 内存 eff_pid 过滤）两路径。
#[tokio::test]
async fn stats_filter_coding_plan_both_paths() {
    use rusqlite::params;
    let db = test_db().await;
    let cp = insert_test_platform(&db, "CP").await;
    let plain = insert_test_platform(&db, "Plain").await;
    // CP 平台 endpoints 标 coding_plan=true（与 router/ordering.rs 判定同口径）。
    db.call_platform_traced(None, std::panic::Location::caller(), move |conn| {
            conn.execute(
                "UPDATE platform SET endpoints = ?1 WHERE id = ?2",
                params![
                    r#"[{"protocol":"anthropic","base_url":"https://example.com","client_type":"default","coding_plan":true}]"#,
                    cp as i64
                ],
            )?;
            Ok(())
        })
        .await
        .unwrap();

    let now = chrono::Utc::now().timestamp_millis();
    for (pid, tag) in [(cp, "cp1"), (plain, "pl1")] {
        let mut lg = sample_log(tag, "g1", now);
        lg.platform_id = pid;
        insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&lg, false, false))
            .await
            .unwrap();
    }
    rebuild_stats_agg_from_logs(&db).await.unwrap();

    for granularity in ["daily", "minute"] {
        let q = StatsQuery {
            start: Some(now - 3_600_000),
            end: Some(now + 3_600_000),
            granularity: Some(granularity.into()),
            group_by: None,
            filter_group: None,
            filter_model: None,
            filter_platform: None,
            filter_coding_plan: Some(true),
            filter_clients: None,
            series_by: None,
            limit: None,
        };
        let res = query_stats(&db, &q).await.unwrap();
        assert_eq!(
            res.overview.total_requests, 1,
            "{granularity}: 只应剩 coding plan 平台的 1 条请求"
        );
    }
    // 不过滤 → 2 条（flag 只在 Some(true) 生效）。
    let q = StatsQuery {
        start: Some(now - 3_600_000),
        end: Some(now + 3_600_000),
        granularity: Some("daily".into()),
        group_by: None,
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: Some(false),
        filter_clients: None,
        series_by: None,
        limit: None,
    };
    let res = query_stats(&db, &q).await.unwrap();
    assert_eq!(res.overview.total_requests, 2, "Some(false) 不应过滤");
}

// ─── chart-engine #32：交叉聚合 series（D1）+ LIMIT 参数化（D3）───

/// series_by=platform（agg 路径）：按平台拆分逐桶序列，序列合计 = overview 总量（不重不漏），
/// 序列按总请求数降序，桶 key 与总 buckets 同口径。
#[tokio::test]
async fn stats_series_by_platform_agg() {
    let db = test_db().await;
    let pa = insert_test_platform(&db, "SerA").await;
    let pb = insert_test_platform(&db, "SerB").await;
    let now = chrono::Utc::now().timestamp_millis();
    // SerA 2 条 + SerB 1 条（同一小时桶）→ 序列降序 SerA 在前。
    for (i, pid) in [(0, pa), (1, pa), (0, pb)] {
        let mut lg = sample_log(&format!("sp{i}{pid}"), "g1", now);
        lg.platform_id = pid;
        lg.status_code = 200;
        lg.est_cost = 0.01;
        insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&lg, false, false))
            .await
            .unwrap();
    }
    rebuild_stats_agg_from_logs(&db).await.unwrap();

    let q = StatsQuery {
        start: Some(now - 3_600_000),
        end: Some(now + 3_600_000),
        granularity: Some("hourly".into()),
        group_by: None,
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: Some("platform".into()),
        limit: None,
    };
    let res = query_stats(&db, &q).await.unwrap();
    assert_eq!(res.series.len(), 2, "2 平台 → 2 序列: {:?}", res.series);
    assert_eq!(res.series[0].name, "SerA", "总请求数降序：SerA(2) 在前");
    assert_eq!(res.series[1].name, "SerB");
    let a_total: i32 = res.series[0].buckets.iter().map(|b| b.total_requests).sum();
    let b_total: i32 = res.series[1].buckets.iter().map(|b| b.total_requests).sum();
    assert_eq!(a_total, 2, "SerA 序列合计请求数");
    assert_eq!(b_total, 1, "SerB 序列合计请求数");
    assert_eq!(
        a_total + b_total,
        res.overview.total_requests,
        "序列合计 = overview 总请求数（不重不漏）"
    );
    assert_eq!(res.series[0].buckets.len(), 1, "同小时 → 1 桶");
    assert_eq!(
        res.series[0].buckets[0].time_bucket, res.buckets[0].time_bucket,
        "序列桶 key 与总 buckets 同口径"
    );
}

/// series_by=model（minute 路径，proxy_log 裸扫）：桶+维度双键内存聚合，跨桶累计正确。
#[tokio::test]
async fn stats_series_by_model_minute() {
    let db = test_db().await;
    let base = chrono::DateTime::parse_from_rfc3339("2026-06-16T10:00:00Z")
        .unwrap()
        .timestamp_millis();
    // m-x 2 条（10:00 / 10:01 两桶）+ m-y 1 条（10:03）。
    for (id, min, model) in [("sx0", 0i64, "m-x"), ("sx1", 1, "m-x"), ("sy3", 3, "m-y")] {
        let mut lg = sample_log(id, "g1", base + min * 60_000);
        lg.model = model.into();
        lg.actual_model = model.into();
        insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&lg, false, false))
            .await
            .unwrap();
    }

    let q = StatsQuery {
        start: Some(base - 60_000),
        end: Some(base + 20 * 60_000),
        granularity: Some("minute".into()),
        group_by: None,
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: Some("model".into()),
        limit: None,
    };
    let res = query_stats(&db, &q).await.unwrap();
    assert_eq!(res.series.len(), 2, "2 模型 → 2 序列");
    assert_eq!(res.series[0].name, "m-x", "总请求数降序：m-x(2) 在前");
    assert_eq!(res.series[0].buckets.len(), 2, "m-x 跨 2 个分钟桶");
    let x_total: i32 = res.series[0].buckets.iter().map(|b| b.total_requests).sum();
    let y_total: i32 = res.series[1].buckets.iter().map(|b| b.total_requests).sum();
    assert_eq!(x_total, 2);
    assert_eq!(y_total, 1);
    assert_eq!(
        x_total + y_total,
        res.overview.total_requests,
        "序列合计 = overview 总请求数"
    );
    // 桶 key 升序（复刻 buckets 排序）
    let keys: Vec<&str> = res.series[0].buckets.iter().map(|b| b.time_bucket.as_str()).collect();
    assert!(keys[0] < keys[1], "序列桶 key 须升序: {keys:?}");
}

/// limit 参数化（D3）：dimension_data 与 series 共用基数上限；agg 与 minute 两路径均生效。
#[tokio::test]
async fn stats_limit_caps_dimension_and_series() {
    let db = test_db().await;
    let now = chrono::Utc::now().timestamp_millis();
    // 3 个模型，请求数 3/2/1 → limit=2 只留 top2。
    for (model, count) in [("lm-a", 3i32), ("lm-b", 2), ("lm-c", 1)] {
        for i in 0..count {
            let mut lg = sample_log(&format!("{model}{i}"), "g1", now);
            lg.model = model.into();
            lg.actual_model = model.into();
            insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&lg, false, false))
                .await
                .unwrap();
        }
    }
    rebuild_stats_agg_from_logs(&db).await.unwrap();

    // agg 路径 dimension_data LIMIT
    let mut q = StatsQuery {
        start: Some(now - 3_600_000),
        end: Some(now + 3_600_000),
        granularity: Some("daily".into()),
        group_by: Some("model".into()),
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: Some(2),
    };
    let res = query_stats(&db, &q).await.unwrap();
    assert_eq!(res.dimension_data.len(), 2, "limit=2 截断维度");
    let names: Vec<&str> = res.dimension_data.iter().map(|d| d.name.as_str()).collect();
    assert!(names.contains(&"lm-a") && names.contains(&"lm-b"), "top2 保留: {names:?}");
    assert!(!names.contains(&"lm-c"), "lm-c 应被截掉: {names:?}");

    // series 基数沿用同一 limit
    q.group_by = None;
    q.series_by = Some("model".into());
    let res = query_stats(&db, &q).await.unwrap();
    assert_eq!(res.series.len(), 2, "series 同受 limit 截断");
    assert_eq!(res.series[0].name, "lm-a");
    let a_total: i32 = res.series[0].buckets.iter().map(|b| b.total_requests).sum();
    assert_eq!(a_total, 3, "lm-a 3 条");

    // minute 路径 dimension truncate
    q.granularity = Some("minute".into());
    q.group_by = Some("model".into());
    q.series_by = None;
    q.limit = Some(1);
    let res = query_stats(&db, &q).await.unwrap();
    assert_eq!(res.dimension_data.len(), 1, "minute 路径 limit=1");
    assert_eq!(res.dimension_data[0].name, "lm-a", "留请求数最多的");
}

/// 无 series_by → series 为空数组（向后兼容，chart-engine D1）。
#[tokio::test]
async fn stats_no_series_by_empty_series() {
    let db = test_db().await;
    let q = StatsQuery {
        start: None,
        end: None,
        granularity: Some("daily".into()),
        group_by: None,
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: None,
        series_by: None,
        limit: None,
    };
    let res = query_stats(&db, &q).await.unwrap();
    assert!(
        res.series.is_empty(),
        "未传 series_by 时 series 须为空数组（向后兼容）"
    );
}

/// 客户端过滤 + 按客户端分组维度（issue #66）：
/// filter_clients 只留命中客户端行；group_by="client" 出各客户端维度；
/// available_clients 列窗口内实际出现的客户端码（不受 filter_clients 影响）。
#[tokio::test]
async fn client_filter_dimension_and_available_clients() {
    let db = test_db().await;
    let now = chrono::Utc::now().timestamp_millis();
    let mut a = sample_log("ca", "g1", now - 100);
    a.client = "claude_code".into();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&a, false, false))
        .await
        .unwrap();
    let mut b = sample_log("cb", "g1", now - 50);
    b.client = "codex".into();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&b, false, false))
        .await
        .unwrap();
    rebuild_stats_agg_from_logs(&db).await.unwrap();

    let mk = |gran: &str, clients: Option<Vec<String>>| StatsQuery {
        start: None,
        end: None,
        granularity: Some(gran.into()),
        group_by: Some("client".into()),
        filter_group: None,
        filter_model: None,
        filter_platform: None,
        filter_coding_plan: None,
        filter_clients: clients,
        series_by: None,
        limit: None,
    };

    // 聚合表路径（daily）：无过滤 → 两个客户端维度 + available_clients 双码
    let all = query_stats(&db, &mk("daily", None)).await.unwrap();
    assert_eq!(all.overview.total_requests, 2);
    assert_eq!(all.dimension_data.len(), 2, "group_by=client 两维度");
    let names: Vec<&str> = all.dimension_data.iter().map(|d| d.name.as_str()).collect();
    assert!(names.contains(&"claude_code") && names.contains(&"codex"));
    assert!(
        all.available_clients.contains(&"claude_code".to_string())
            && all.available_clients.contains(&"codex".to_string()),
        "available_clients = {:?}",
        all.available_clients
    );

    // 过滤 codex → 只剩 1 条，维度只剩 codex；available_clients 仍双码（不受过滤影响）
    let codex_only = query_stats(&db, &mk("daily", Some(vec!["codex".into()]))).await.unwrap();
    assert_eq!(codex_only.overview.total_requests, 1);
    assert_eq!(codex_only.dimension_data.len(), 1);
    assert_eq!(codex_only.dimension_data[0].name, "codex");
    assert_eq!(codex_only.available_clients.len(), 2);

    // minute 路径（proxy_log 内存聚合）：同样按 client 过滤
    let m = query_stats(&db, &mk("minute", Some(vec!["codex".into()]))).await.unwrap();
    assert_eq!(m.overview.total_requests, 1, "minute 路径 client 过滤");
    assert_eq!(m.dimension_data.len(), 1);
    assert_eq!(m.dimension_data[0].name, "codex");
    assert_eq!(m.available_clients.len(), 2, "minute 路径 available_clients");
}

/// series_by=client（agg / minute 两路径）：按客户端拆趋势线，空串客户端保留为未知序列。
#[tokio::test]
async fn stats_series_by_client_agg_and_minute() {
    let db = test_db().await;
    let now = chrono::Utc::now().timestamp_millis();
    for (id, client) in [("c1", "claude_code"), ("c2", "claude_code"), ("c3", "codex"), ("c4", "")] {
        let mut a = sample_log(id, "g1", now);
        a.client = client.into();
        insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&a, false, false))
            .await
            .unwrap();
    }
    rebuild_stats_agg_from_logs(&db).await.unwrap();
    for gran in ["daily", "minute"] {
        let q = StatsQuery {
            start: None,
            end: None,
            granularity: Some(gran.into()),
            group_by: None,
            filter_group: None,
            filter_model: None,
            filter_platform: None,
            filter_coding_plan: None,
            filter_clients: None,
            series_by: Some("client".into()),
            limit: None,
        };
        let res = query_stats(&db, &q).await.unwrap();
        let got: Vec<(String, i32)> = res
            .series
            .iter()
            .map(|s| (s.name.clone(), s.buckets.iter().map(|b| b.total_requests).sum()))
            .collect();
        assert_eq!(got.len(), 3, "{gran}: {got:?}");
        assert_eq!(got[0], ("claude_code".to_string(), 2), "{gran}: 按请求数降序 {got:?}");
        assert!(got.contains(&("codex".to_string(), 1)), "{gran}: {got:?}");
        assert!(got.contains(&(String::new(), 1)), "{gran}: 空串客户端保留 {got:?}");
    }
}
