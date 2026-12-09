#![cfg(test)]
use crate::*;
use aidog_db::now;
use aidog_db::test_support::*;
use aidog_logs::*;

/// 批量 `platform_usage_stats_all` 结果必须逐平台等于单平台 `get_platform_usage_stats`，
/// 含 platform_id=0 自动分组日志按 group_key → auto_from_platform 回溯归属源平台。
#[tokio::test]
async fn platform_usage_stats_all_matches_per_platform() {
    let db = test_db().await;
    let p1 = insert_test_platform(&db, "P1").await;
    let p2 = insert_test_platform(&db, "P2").await;
    // 自动分组：显示名 name=auto_p1，路由/归属键 group_key=gk_auto_p1（刻意 ≠ name，
    // 复刻真实 gk_<hex> 场景，防回归 join 误用 g.name），auto_from_platform=p1（十进制字符串）。
    insert_test_group(&db, "auto_p1", Some("gk_auto_p1"), &p1.to_string()).await;

    let now = chrono::Utc::now().timestamp_millis();

    // P1 直挂日志（platform_id=p1）：2 条，1 成功 1 失败。
    let mut a1 = sample_log("a1", "g1", now);
    a1.platform_id = p1;
    a1.status_code = 200;
    a1.input_tokens = 10;
    a1.output_tokens = 20;
    a1.cache_tokens = 5;
    a1.est_cost = 0.01;
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&a1, false, false))
        .await
        .unwrap();
    let mut a2 = sample_log("a2", "g1", now);
    a2.platform_id = p1;
    a2.status_code = 500;
    a2.input_tokens = 7;
    a2.output_tokens = 0;
    a2.est_cost = 0.0;
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&a2, false, false))
        .await
        .unwrap();

    // platform_id=0 自动分组日志，group_key=gk_auto_p1（= group.group_key，≠ name）→ 回溯归 p1。
    let mut a0 = sample_log("a0", "gk_auto_p1", now);
    a0.platform_id = 0;
    a0.status_code = 200;
    a0.input_tokens = 100;
    a0.output_tokens = 200;
    a0.cache_tokens = 50;
    a0.est_cost = 0.05;
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&a0, false, false))
        .await
        .unwrap();

    // P2 直挂日志：1 条成功。
    let mut b1 = sample_log("b1", "g2", now);
    b1.platform_id = p2;
    b1.status_code = 200;
    b1.input_tokens = 3;
    b1.output_tokens = 4;
    b1.est_cost = 0.002;
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&b1, false, false))
        .await
        .unwrap();

    // 回溯不到的孤儿 platform_id=0 日志（无匹配 auto 分组）→ 不应归任何平台卡片。
    let mut orphan = sample_log("orphan", "no_such_group", now);
    orphan.platform_id = 0;
    orphan.status_code = 200;
    orphan.est_cost = 0.99;
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&orphan, false, false))
        .await
        .unwrap();

    // platform usage 累计/今日现读 stats_agg_hourly；测试直插 proxy_log，须先回填聚合表。
    // recent-5 健康度仍裸查 proxy_log，不依赖此回填。
    rebuild_stats_agg_from_logs(&db).await.unwrap();

    let batch = platform_usage_stats_all(&db).await.expect("batch");

    for pid in [p1, p2] {
        let single = get_platform_usage_stats(&db, pid).await.expect("single");
        let b = batch
            .get(&pid)
            .unwrap_or_else(|| panic!("missing pid {pid} in batch"));
        assert_eq!(
            b.total_requests, single.total_requests,
            "pid {pid} total_requests"
        );
        assert_eq!(
            b.success_count, single.success_count,
            "pid {pid} success_count"
        );
        assert_eq!(
            b.total_input_tokens, single.total_input_tokens,
            "pid {pid} input"
        );
        assert_eq!(
            b.total_output_tokens, single.total_output_tokens,
            "pid {pid} output"
        );
        assert_eq!(
            b.total_cache_tokens, single.total_cache_tokens,
            "pid {pid} cache"
        );
        assert!(
            (b.total_cost - single.total_cost).abs() < 1e-9,
            "pid {pid} cost"
        );
        assert!(
            (b.cache_rate - single.cache_rate).abs() < 1e-9,
            "pid {pid} cache_rate"
        );
        // recent_* 必须与单平台版一致（批量补齐近期健康度，供平台卡片健康点配色）。
        assert_eq!(
            b.recent_total, single.recent_total,
            "pid {pid} recent_total"
        );
        assert_eq!(
            b.recent_failures, single.recent_failures,
            "pid {pid} recent_failures"
        );
    }

    // p1 含回溯日志：total=3（a1+a2+a0），success=2，input=117。
    let p1b = batch.get(&p1).unwrap();
    assert_eq!(p1b.total_requests, 3, "p1 含 platform_id=0 回溯归属");
    assert_eq!(p1b.success_count, 2);
    assert_eq!(p1b.total_input_tokens, 117);
    // p1 近期 3 条（a1 200 / a2 500 / a0 200）：recent_total=3，recent_failures=1（a2）。
    // 非恒 0 → 平台卡片健康点恢复（healthStatus(3,1)=warning）。
    assert_eq!(p1b.recent_total, 3, "p1 recent_total 应非 0（健康点回归）");
    assert_eq!(p1b.recent_failures, 1, "p1 recent_failures（a2 500）");

    // 孤儿日志（est_cost=0.99）不得归任何平台 → 平台合计 cost 不含 0.99。
    let summed: f64 = batch.values().map(|s| s.total_cost).sum();
    assert!(
        summed < 0.9,
        "orphan platform_id=0 leaked into platform stats: {summed}"
    );
}

// ── 单平台动态窗口日速率：从 stats_agg_hourly 算，按 platform_id 过滤 ──
#[tokio::test]
async fn platform_hourly_rate_filters_by_platform() {
    let db = test_db().await;
    let now_ms = now();
    // platform 1：~2h 前一条 est_cost=4.0；platform 2：另一条 est_cost=99（不应计入 p1）。
    // 用稍大于 2h 偏移确保 earliest 小时桶起点 >= now-2h（span 上界 ~2h），rate 不被低估。
    let mut l1 = sample_log("r1", "g", now_ms - 2 * 3_600_000 + 60_000);
    l1.platform_id = 1;
    l1.est_cost = 4.0;
    let mut l2 = sample_log("r2", "g", now_ms - 1_000);
    l2.platform_id = 2;
    l2.est_cost = 99.0;
    upsert_proxy_log(&db, l1).await.unwrap();
    upsert_proxy_log(&db, l2).await.unwrap();
    // 从 proxy_log 回填 stats_agg_hourly（speed rate 现在查 agg 表）。
    rebuild_stats_agg_from_logs(&db).await.unwrap();

    // p1：span = clamp(now - earliest桶起点, 5min, 7d)，earliest 桶是 ~2h 前那个整点。
    // rate = 4.0 / span_hours。span 介于 ~2h（earliest 桶起点）与 ~3h（跨整点）间，
    // 故 rate 落 [1.0, 2.5]；断言只校验「计入 p1 的 4.0、未串入 p2 的 99」即可。
    let rate = get_platform_hourly_rate(&db, 1).await.unwrap();
    assert!(rate.is_some(), "p1 应有速率");
    let r = rate.unwrap();
    assert!((1.0..=2.5).contains(&r), "p1 rate 应 ~4.0/2h 量级，got {r}");

    // 无任何用量的平台 → None。
    let none = get_platform_hourly_rate(&db, 999).await.unwrap();
    assert!(none.is_none(), "无用量平台应 None，got {none:?}");
}

// ── 关日志场景：proxy_log 无行，仅 stats_agg_hourly 有聚合 → 速率仍可算 ──
#[tokio::test]
async fn platform_hourly_rate_from_agg_without_logs() {
    let db = test_db().await;
    let now_ms = now();
    // 不写 proxy_log，直接写 agg（模拟关日志期间 proxy 终态仍 upsert_stats_agg）。
    upsert_stats_agg(
        &db,
        StatsAggInput {
            created_at: now_ms - 2 * 3_600_000 + 60_000,
            model: "m".into(),
            group_key: "g".into(),
            platform_id: 7,
            client: String::new(),
            req_model: String::new(),
            request_class: String::new(),
            status_code: 200,
            input_tokens: 10,
            output_tokens: 20,
            cache_tokens: 0,
            est_cost: 4.0,
            duration_ms: 100,
        },
    )
    .await
    .unwrap();

    // proxy_log 为空（关日志），速率仍应从 agg 表算出。
    let rate = get_platform_hourly_rate(&db, 7).await.unwrap();
    assert!(rate.is_some(), "关日志但 agg 有数据，速率不应为 None");
    let r = rate.unwrap();
    assert!(
        (1.0..=2.5).contains(&r),
        "agg-only rate 应 ~4.0/2h 量级，got {r}"
    );
}

/// 批量 group stats（问题6）：单查 GROUP BY group_key 返回所有 group 聚合，
/// 与逐 group get_group_usage_stats 数值一致；不同 group 互不串味；空 group_key 不出现。
#[tokio::test]
async fn all_group_usage_stats_matches_per_group() {
    let db = test_db().await;
    let now_ms = now();
    // group "ga"：2 条成功（各 10+20 tok）；group "gb"：1 条成功。
    upsert_proxy_log(&db, sample_log("a1", "ga", now_ms))
        .await
        .unwrap();
    upsert_proxy_log(&db, sample_log("a2", "ga", now_ms))
        .await
        .unwrap();
    upsert_proxy_log(&db, sample_log("b1", "gb", now_ms))
        .await
        .unwrap();
    // 空 group_key 的日志（未匹配分组场景）：批量结果中不应出现。
    upsert_proxy_log(&db, sample_log("e1", "", now_ms))
        .await
        .unwrap();

    // group usage 读聚合表；测试直插 proxy_log，须先重建聚合。
    rebuild_stats_agg_from_logs(&db).await.unwrap();
    let all = get_all_group_usage_stats(&db).await.unwrap();
    assert_eq!(all.len(), 2, "仅 ga/gb 两个非空 group");
    assert!(!all.contains_key(""), "空 group_key 不计入");

    // 与逐 group 查询数值逐字段一致。
    for name in ["ga", "gb"] {
        let single = get_group_usage_stats(&db, name).await.unwrap();
        let batch = all.get(name).expect("group in batch");
        assert_eq!(
            batch.total_requests, single.total_requests,
            "{name} requests"
        );
        assert_eq!(batch.success_count, single.success_count, "{name} success");
        assert_eq!(
            batch.total_input_tokens, single.total_input_tokens,
            "{name} input"
        );
        assert_eq!(
            batch.total_output_tokens, single.total_output_tokens,
            "{name} output"
        );
        assert_eq!(
            batch.total_cache_tokens, single.total_cache_tokens,
            "{name} cache"
        );
    }
    assert_eq!(all["ga"].total_requests, 2);
    assert_eq!(all["gb"].total_requests, 1);
}

#[tokio::test]
async fn latest_routing_snapshot_reads_most_recent() {
    let db = test_db().await;
    let p1 = insert_test_platform(&db, "P1").await;
    insert_test_group(&db, "g2", Some("gk_g2"), &p1.to_string()).await;
    let now = chrono::Utc::now().timestamp_millis();
    // 两条带 routing 的日志：后者（id 更大）胜出
    for (id, selected_pid) in [("r1", 1u64), ("r2", p1)] {
        let mut l = sample_log(id, "gk_g2", now);
        l.platform_id = selected_pid;
        l.routing = Some(aidog_db::models::RoutingSnapshot {
            mode: None,
            entries: vec![aidog_db::models::RouteCandidate {
                order: 1,
                platform: format!("P{selected_pid}"),
                platform_id: selected_pid,
                level_priority: 1,
                priority: 1,
                reason: aidog_db::models::RouteReason::Selected,
                target_model: None,
                model_via: Vec::new(),
                model_chain: Vec::new(),
                tags: vec![],
            }],
            eval_ms: None,
            ..Default::default()
        });
        insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&l, false, false))
            .await
            .unwrap();
    }
    let latest = latest_routing_snapshot(&db, "gk_g2").await.unwrap().expect("应有快照");
    assert_eq!(latest.platform_id, p1 as i64);
    assert!(latest.snapshot.entries.iter().any(|e| e.platform_id == p1));
    // 无快照 group → None
    assert!(latest_routing_snapshot(&db, "gk_none").await.unwrap().is_none());
}

// ── 请求流向票 03：stats_flow_breakdown ──────────────────────────────────────

/// 直接写一行聚合桶（绕过日志重建，精确控制 time_hour / 六元组 / deleted_at）。
#[allow(clippy::too_many_arguments)]
async fn put_agg(
    db: &aidog_db::Db,
    time_hour: &str,
    client: &str,
    group_key: &str,
    req_model: &str,
    platform_id: i64,
    model: &str,
    req: i64,
    (i, o, c): (i64, i64, i64),
    cost: f64,
    deleted_at: i64,
) {
    let (th, cl, gk, rm, m) = (time_hour.to_string(), client.to_string(), group_key.to_string(), req_model.to_string(), model.to_string());
    db.call_traced(None, std::panic::Location::caller(), move |conn| {
        conn.execute(
            "INSERT INTO stats_agg_hourly (time_hour, model, group_key, platform_id, client, req_model, \
             request_count, sum_input_tokens, sum_output_tokens, sum_cache_tokens, sum_est_cost, deleted_at) \
             VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11,?12)",
            rusqlite::params![th, m, gk, platform_id, cl, rm, req, i, o, c, cost, deleted_at],
        )?;
        Ok(())
    })
    .await
    .unwrap();
}

/// 固定时钟：2026-10-30 本地 15:30（key 均由同一函数推出，与时区无关）。
fn flow_now() -> i64 {
    use chrono::{Local, TimeZone};
    Local.with_ymd_and_hms(2026, 10, 30, 15, 30, 0).unwrap().timestamp_millis()
}

#[tokio::test]
async fn flow_breakdown_filters_tokens_unknown_and_deleted() {
    let (db, _dir) = three_file_db().await;
    let now = flow_now();
    let t = utc_ms_to_local_hour_key(now - 3_600_000);
    // 两个客户端 × 两个分组；client='' 历史行单独成行
    put_agg(&db, &t, "claude-code", "g1", "opus", 1, "m1", 2, (10, 20, 5), 0.5, 0).await;
    put_agg(&db, &t, "codex", "g1", "opus", 1, "m1", 1, (1, 1, 1), 0.1, 0).await;
    put_agg(&db, &t, "", "g1", "", 1, "m1", 4, (100, 0, 0), 1.0, 0).await;
    put_agg(&db, &t, "claude-code", "g2", "opus", 2, "m2", 8, (7, 7, 7), 2.0, 0).await;
    // 软删行不计
    put_agg(&db, &t, "claude-code", "g1", "opus", 9, "m9", 99, (1, 1, 1), 9.0, 1).await;

    let all = stats_flow_breakdown_at(&db, "24h", None, now).await.unwrap();
    assert_eq!(all.len(), 4, "{all:?}");
    assert_eq!(all.iter().map(|r| r.requests).sum::<i64>(), 15);
    let cc = all.iter().find(|r| r.client == "claude-code" && r.group_key == "g1").unwrap();
    assert_eq!(cc.tokens, 10 + 20 + 5);
    assert_eq!((cc.requests, cc.platform_id, cc.req_model.as_str(), cc.model.as_str()), (2, 1, "opus", "m1"));
    let unknown = all.iter().find(|r| r.client.is_empty()).unwrap();
    assert_eq!((unknown.requests, unknown.tokens, unknown.req_model.as_str()), (4, 100, ""));
    assert!(all.iter().all(|r| r.platform_id != 9), "deleted_at!=0 不计入");
    assert!(all.windows(2).all(|w| w[0].requests >= w[1].requests), "按请求数降序");

    let g1 = stats_flow_breakdown_at(&db, "24h", Some("g1"), now).await.unwrap();
    assert_eq!(g1.len(), 3);
    assert!(g1.iter().all(|r| r.group_key == "g1"));
    assert!(stats_flow_breakdown_at(&db, "24h", Some("nope"), now).await.unwrap().is_empty());
    assert!(stats_flow_breakdown_at(&db, "bogus", None, now).await.is_err());
}

/// 请求类型是流向图的一个维度：同 (client, group, req_model, platform, model) 下按 request_class 分行，''= 未知。
#[tokio::test]
async fn flow_breakdown_splits_by_request_class() {
    let (db, _dir) = three_file_db().await;
    let now = flow_now();
    let t = utc_ms_to_local_hour_key(now - 3_600_000);
    for (class, req) in [("main", 2i64), ("subagent", 3), ("", 4)] {
        let (th, cl) = (t.clone(), class.to_string());
        db.call_traced(None, std::panic::Location::caller(), move |conn| {
            conn.execute(
                "INSERT INTO stats_agg_hourly (time_hour, model, group_key, platform_id, client, req_model, request_class, request_count) \
                 VALUES (?1,'m','g1',1,'claude-code','opus',?2,?3)",
                rusqlite::params![th, cl, req],
            )?;
            Ok(())
        })
        .await
        .unwrap();
    }
    let rows = stats_flow_breakdown_at(&db, "24h", None, now).await.unwrap();
    let mut got: Vec<(String, i64)> = rows.iter().map(|r| (r.request_class.clone(), r.requests)).collect();
    got.sort();
    assert_eq!(got, vec![("".into(), 4), ("main".into(), 2), ("subagent".into(), 3)]);
}

#[tokio::test]
async fn flow_breakdown_window_edges() {
    use chrono::{Local, TimeZone};
    let (db, _dir) = three_file_db().await;
    let now = flow_now();
    const H: i64 = 3_600_000;
    let key = utc_ms_to_local_hour_key;
    let yesterday_23 = {
        let d = Local.timestamp_millis_opt(now).unwrap().date_naive().pred_opt().unwrap();
        format!("{d} 23:00:00")
    };
    let today_00 = format!("{} 00:00:00", &key(now)[..10]);
    // model 列记标签，便于断言集合；每个窗口边界一 in 一 out
    let rows = [
        ("h24_in", key(now - 24 * H)),
        ("h24_out", key(now - 25 * H)),
        ("now_in", key(now)),
        ("future_out", key(now + H)),
        ("today_in", today_00),
        ("today_out", yesterday_23),
        ("d7_in", key(now - 7 * 24 * H)),
        ("d7_out", key(now - 7 * 24 * H - H)),
    ];
    for (i, (label, th)) in rows.iter().enumerate() {
        put_agg(&db, th, "c", "g", "r", 1, label, 1 + i as i64, (0, 0, 0), 0.0, 0).await;
    }
    let labels = |w: &'static str| {
        let db = &db;
        async move {
            stats_flow_breakdown_at(db, w, None, now).await.unwrap().into_iter().map(|r| r.model).collect::<Vec<_>>()
        }
    };
    let has = |v: &[String], s: &str| v.iter().any(|x| x == s);
    let h24 = labels("24h").await;
    assert!(has(&h24, "h24_in") && has(&h24, "now_in"), "{h24:?}");
    assert!(!has(&h24, "h24_out") && !has(&h24, "future_out"), "{h24:?}");
    let today = labels("today").await;
    assert!(has(&today, "today_in") && has(&today, "now_in"), "{today:?}");
    assert!(!has(&today, "today_out") && !has(&today, "future_out"), "{today:?}");
    let d7 = labels("7d").await;
    assert!(has(&d7, "d7_in") && has(&d7, "h24_out") && has(&d7, "today_out"), "{d7:?}");
    assert!(!has(&d7, "d7_out") && !has(&d7, "future_out"), "{d7:?}");

    // 24h 边界与首页维度趋势一致：同夹具下两边请求总数相同（桶集合相同）
    let q = aidog_db::models::StatsQuery {
        start: Some(now - 24 * H),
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
    };
    let trend = query_stats(&db, &q).await.unwrap();
    let trend_total: i64 = trend.buckets.iter().map(|b| b.total_requests as i64).sum();
    let flow_total: i64 = stats_flow_breakdown_at(&db, "24h", None, now).await.unwrap().iter().map(|r| r.requests).sum();
    assert_eq!(flow_total, trend_total);
    assert!(flow_total > 0);
}

/// 行数膨胀回归栏杆：168h × 20 组合 × 3 客户端 × 3 请求模型 ≈ 3 万聚合行，7d 查询须远小于 500ms。
#[tokio::test]
async fn flow_breakdown_7d_scale_guard() {
    let (db, _dir) = three_file_db().await;
    let now = flow_now();
    let keys: std::collections::BTreeSet<String> =
        (0..168).map(|h| utc_ms_to_local_hour_key(now - h * 3_600_000)).collect(); // 去 DST 重复键
    let n_rows = keys.len() * 20 * 3 * 3;
    db.call_traced(None, std::panic::Location::caller(), move |conn| {
        let tx = conn.transaction()?;
        {
            let mut st = tx.prepare(
                "INSERT INTO stats_agg_hourly (time_hour, model, group_key, platform_id, client, req_model, \
                 request_count, sum_input_tokens, sum_output_tokens, sum_cache_tokens, sum_est_cost) \
                 VALUES (?1,?2,?3,?4,?5,?6,1,1,1,1,0.01)",
            )?;
            for k in &keys {
                for combo in 0..20 {
                    for c in ["claude-code", "codex", "gemini"] {
                        for r in ["opus", "sonnet", "haiku"] {
                            st.execute(rusqlite::params![k, format!("m{}", combo % 5), format!("g{}", combo % 4), combo, c, r])?;
                        }
                    }
                }
            }
        }
        tx.commit()?;
        Ok(())
    })
    .await
    .unwrap();
    let t0 = std::time::Instant::now();
    let rows = stats_flow_breakdown_at(&db, "7d", None, now).await.unwrap();
    let el = t0.elapsed();
    println!("flow 7d scale: {n_rows} agg rows -> {} flow rows in {el:?}", rows.len());
    assert_eq!(rows.len(), 20 * 3 * 3, "六元组基数不随小时数膨胀");
    assert!(el < std::time::Duration::from_millis(500), "7d 查询 {el:?} 超上界");
}

// ── 分组最近一次请求：log.db 读池，三文件库验证路由 ─────────────────────────────

/// 三分组：gA 最新=失败（attempts 带 error）、gB 最新=成功（更早是失败）、gC 无请求；
#[tokio::test]
async fn group_last_requests_picks_latest_per_group() {
    let (db, _dir) = three_file_db().await;
    let base = chrono::Utc::now().timestamp_millis();
    let put = |id: &'static str, gk: &'static str, ts: i64, status: i32, src: &'static str| {
        let mut l = sample_log(id, gk, ts);
        l.status_code = status;
        l.source_protocol = src.to_string();
        l
    };
    let mut a_fail = put("a2", "gA", base + 20, 502, "anthropic");
    a_fail.attempts = vec![aidog_db::models::ProxyAttempt {
        platform_id: 1,
        platform_name: "P1".into(),
        status_code: 502,
        error: "upstream boom".into(),
        duration_ms: 5,
        ts: base,
        model: None,
        chain_stop: None,
        ..Default::default()
    }];
    let rows = vec![
        put("a1", "gA", base + 10, 200, "anthropic"),
        a_fail,
        put("b1", "gB", base + 10, 500, "anthropic"),
        put("b2", "gB", base + 20, 200, "anthropic"),
    ];
    for l in rows {
        insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&l, false, false))
            .await
            .unwrap();
    }
    let keys = vec!["gA".to_string(), "gB".to_string(), "gC".to_string()];
    let m = group_last_requests(&db, &keys).await.unwrap();
    let a = m.get("gA").expect("gA 应有");
    assert_eq!((a.id.as_str(), a.status_code, a.error.as_str()), ("a2", 502, "upstream boom"));
    let b = m.get("gB").expect("gB 应有");
    assert_eq!((b.id.as_str(), b.status_code, b.error.as_str()), ("b2", 200, ""));
    assert!(!m.contains_key("gC"), "无请求的分组不出现");
}

/// 平台卡「最近测试」徽章：读 request_log（kind='test'，取最新一条），三文件库验证路由。
#[tokio::test]
async fn last_test_result_reads_request_log() {
    let (db, _dir) = three_file_db().await;
    let base = chrono::Utc::now().timestamp_millis();
    let mk = |id: &str, kind: &str, status: i32, at: i64| {
        let mut l = sample_log(id, "g", at);
        l.platform_id = 7;
        l.status_code = status;
        l.response_body = "boom".into();
        l.out_of_band(&format!("[{kind}]"), kind)
    };
    for l in [mk("t1", "test", 200, base), mk("t2", "test", 500, base + 10), mk("q1", "quota", 200, base + 20)] {
        aidog_logs::upsert_request_log(&db, l).await.unwrap();
    }
    let r = get_last_test_result(&db, 7).await.unwrap().expect("有测试记录");
    assert_eq!((r.success, r.status_code), (false, 500));
    assert!(get_last_test_result(&db, 8).await.unwrap().is_none());
}

#[tokio::test]
async fn get_last_test_result_prefers_platform_extra() {
    let (db, _dir) = three_file_db().await;
    let pid = insert_test_platform(&db, "lt").await;
    // request_log 里是旧的失败记录，extra.last_test 是较新的成功结果：以 extra 为准。
    let log = sample_log("old", "[test]", 100).out_of_band("[test]", "test");
    let mut log = log;
    log.platform_id = pid;
    log.status_code = 500;
    upsert_request_log(&db, log).await.unwrap();
    aidog_db::update_extra_key(
        &db,
        "platform",
        pid,
        "last_test",
        serde_json::json!({"success": true, "status_code": 200, "duration_ms": 9, "created_at": 999, "error": "", "response_body": "ok"}),
    )
    .await
    .unwrap();
    let r = get_last_test_result(&db, pid).await.unwrap().expect("有结果");
    assert_eq!((r.success, r.status_code, r.created_at), (true, 200, 999));
}

/// T1 平台详情：`platform_usage_series` 窗口边界（8 天前排除出 7d）、today 小时桶 /
/// 其余天桶、空平台空序列、未知窗口 Err。
#[tokio::test]
async fn platform_usage_series_windows_and_granularity() {
    let db = test_db().await;
    let p = insert_test_platform(&db, "SP").await;
    let now = chrono::Utc::now().timestamp_millis();
    let day_ms: i64 = 86_400_000;
    // 三条日志：8 天前（7d 窗外）、6 天前（7d 窗内）、现在。
    for (i, ago) in [8i64, 6, 0].iter().enumerate() {
        let mut log = sample_log(&format!("sp{i}"), "g1", now - ago * day_ms);
        log.platform_id = p;
        log.status_code = if *ago == 0 { 500 } else { 200 };
        log.input_tokens = 10;
        log.output_tokens = 20;
        log.est_cost = 0.01;
        insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&log, false, false))
            .await
            .unwrap();
    }
    rebuild_stats_agg_from_logs(&db).await.unwrap();

    // 7d：只含 6 天前 + 今天两个天桶。
    let s7 = platform_usage_series(&db, p, "7d").await.unwrap();
    assert_eq!(s7.len(), 2, "7d buckets: {:?}", s7.iter().map(|p| p.time.clone()).collect::<Vec<_>>());
    assert_eq!(s7.iter().map(|p| p.requests).sum::<i64>(), 2);

    // today：小时桶，只含当前小时 1 条失败。
    let st = platform_usage_series(&db, p, "today").await.unwrap();
    assert_eq!(st.len(), 1, "today buckets: {:?}", st.iter().map(|p| p.time.clone()).collect::<Vec<_>>());
    assert_eq!(st[0].requests, 1);
    assert_eq!(st[0].success, 0);
    assert_eq!(st[0].time.len(), 19, "hour bucket key shape");
    assert!(st[0].time.ends_with(":00:00"), "hour-aligned bucket");
    assert_eq!(&st[0].time[..10], &s7[s7.len() - 1].time, "today bucket date == 7d 最新天桶");

    // all：三个桶，时间升序。
    let sa = platform_usage_series(&db, p, "all").await.unwrap();
    assert_eq!(sa.len(), 3);
    assert!(sa.windows(2).all(|w| w[0].time <= w[1].time), "ascending");
    assert_eq!(sa.iter().map(|p| p.est_cost).sum::<f64>(), 0.03);

    // 空平台 → 空序列。
    let p2 = insert_test_platform(&db, "SP2").await;
    assert!(platform_usage_series(&db, p2, "all").await.unwrap().is_empty());

    // 未知窗口 → Err。
    assert!(platform_usage_series(&db, p, "bogus").await.is_err());
}

/// T1 平台详情：`platform_model_distribution` 请求数降序、窗口过滤（today 只含今天行）。
#[tokio::test]
async fn platform_model_distribution_orders_and_filters() {
    let db = test_db().await;
    let p = insert_test_platform(&db, "MD").await;
    let now = chrono::Utc::now().timestamp_millis();
    let day_ms: i64 = 86_400_000;
    // m1：今天 2 条 + 8 天前 1 条；m2：今天 1 条；m3：8 天前 2 条（today 窗外）。
    let rows = [
        ("m1", 0i64), ("m1", 8), ("m1", 0),
        ("m2", 0),
        ("m3", 8), ("m3", 8),
    ];
    for (i, (model, ago)) in rows.iter().enumerate() {
        let mut log = sample_log(&format!("md{i}"), "g1", now - ago * day_ms);
        log.platform_id = p;
        log.actual_model = model.to_string();
        insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&log, false, false))
            .await
            .unwrap();
    }
    rebuild_stats_agg_from_logs(&db).await.unwrap();

    let all = platform_model_distribution(&db, p, "all").await.unwrap();
    let names: Vec<&str> = all.iter().map(|r| r.model.as_str()).collect();
    assert_eq!(names, vec!["m1", "m3", "m2"], "requests desc");
    assert_eq!(all[0].requests, 3);
    // token = (10+20+0) * 3 = 90（sum_input+output+cache）。
    assert_eq!(all[0].tokens, 90);

    let today = platform_model_distribution(&db, p, "today").await.unwrap();
    let names: Vec<&str> = today.iter().map(|r| r.model.as_str()).collect();
    assert_eq!(names, vec!["m1", "m2"], "today filters 8d-old rows");
    assert_eq!(today[0].requests, 2);

    // 空平台 → 空。
    let p2 = insert_test_platform(&db, "MD2").await;
    assert!(platform_model_distribution(&db, p2, "all").await.unwrap().is_empty());
}

/// T1 平台详情：`get_platform_usage_stats` 可选窗口 —— today 窗口累计 == 既有今日口径，
/// 7d 排除 8 天前行，缺省 / None == all（旧调用兼容）。
#[tokio::test]
async fn platform_usage_stats_window_semantics() {
    let db = test_db().await;
    let p = insert_test_platform(&db, "WS").await;
    let now = chrono::Utc::now().timestamp_millis();
    let day_ms: i64 = 86_400_000;
    let mut today_log = sample_log("ws0", "g1", now);
    today_log.platform_id = p;
    today_log.status_code = 200;
    today_log.input_tokens = 10;
    today_log.output_tokens = 20;
    today_log.est_cost = 0.01;
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&today_log, false, false))
        .await
        .unwrap();
    let mut old_log = sample_log("ws1", "g1", now - 8 * day_ms);
    old_log.platform_id = p;
    old_log.status_code = 200;
    old_log.input_tokens = 100;
    old_log.output_tokens = 200;
    old_log.est_cost = 0.5;
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&old_log, false, false))
        .await
        .unwrap();
    rebuild_stats_agg_from_logs(&db).await.unwrap();

    let all = get_platform_usage_stats(&db, p).await.unwrap();
    assert_eq!(all.total_requests, 2);
    assert_eq!(all.today_tokens, 30);

    // today 窗口：累计值 == 今日口径字段。
    let today = get_platform_usage_stats_window(&db, p, Some("today")).await.unwrap();
    assert_eq!(today.total_requests, 1);
    assert_eq!(today.total_input_tokens + today.total_output_tokens, all.today_tokens);
    assert!((today.total_cost - all.today_cost).abs() < 1e-9);

    // 7d：排除 8 天前行。
    let s7 = get_platform_usage_stats_window(&db, p, Some("7d")).await.unwrap();
    assert_eq!(s7.total_requests, 1);
    assert_eq!(s7.total_input_tokens, 10);
    assert!((s7.total_cost - 0.01).abs() < 1e-9);

    // None 缺省 == all。
    let none = get_platform_usage_stats_window(&db, p, None).await.unwrap();
    assert_eq!(none.total_requests, 2);

    // 未知窗口 → Err。
    assert!(get_platform_usage_stats_window(&db, p, Some("bogus")).await.is_err());
}

// ── T0a E1：平台延迟 p50 与今日失败率 ──

async fn seed_e1(db: &aidog_db::Db) -> u64 {
    let pid = insert_test_platform(db, "E1").await;
    let now = chrono::Utc::now().timestamp_millis();
    for (i, (code, dur)) in [(200, 300), (200, 100), (200, 200), (500, 50)].iter().enumerate() {
        let mut l = sample_log(&format!("e1-{i}"), "gk-e1", now - i as i64);
        l.platform_id = pid;
        l.status_code = *code;
        l.duration_ms = *dur;
        insert_proxy_log_columns(db, ProxyLogColumns::from_log(&l, false, false)).await.unwrap();
    }
    rebuild_stats_agg_from_logs(db).await.unwrap();
    pid
}

/// E1：单平台 / 批量均给出 latency_p50_ms（最近 2xx 耗时中位数，失败行不入样本）与 today_fail_rate（百分比），
/// 并回填 today_requests / today_success。无请求的平台 → p50 None、失败率 0。
#[tokio::test]
async fn platform_latency_p50_and_today_fail_rate() {
    let (db, _dir) = three_file_db().await;
    let pid = seed_e1(&db).await;
    let idle = insert_test_platform(&db, "E1-idle").await;

    let one = get_platform_usage_stats(&db, pid).await.unwrap();
    assert_eq!((one.today_requests, one.today_success), (4, 3));
    assert!((one.today_fail_rate - 25.0).abs() < 1e-9, "{}", one.today_fail_rate);
    assert_eq!(one.latency_p50_ms, Some(200.0));

    let all = platform_usage_stats_all(&db).await.unwrap();
    let a = &all[&pid];
    assert_eq!((a.today_requests, a.today_success), (4, 3));
    assert!((a.today_fail_rate - 25.0).abs() < 1e-9);
    assert_eq!(a.latency_p50_ms, Some(200.0));

    let none = get_platform_usage_stats(&db, idle).await.unwrap();
    assert_eq!((none.latency_p50_ms, none.today_fail_rate), (None, 0.0));
}

/// E1：分组今日统计同口径带 today_fail_rate。
#[tokio::test]
async fn group_today_fail_rate() {
    let (db, _dir) = three_file_db().await;
    seed_e1(&db).await;
    let g = get_group_usage_stats(&db, "gk-e1").await.unwrap();
    assert_eq!((g.today_requests, g.today_success), (4, 3));
    assert!((g.today_fail_rate - 25.0).abs() < 1e-9);
    let all = get_all_group_usage_stats(&db).await.unwrap();
    assert!((all["gk-e1"].today_fail_rate - 25.0).abs() < 1e-9);
}
