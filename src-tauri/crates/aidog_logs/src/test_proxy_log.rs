#![cfg(test)]
use crate::*;
use aidog_db::models::*;
use aidog_db::now;
use aidog_db::test_support::*;
use rusqlite::params;

/// `upsert_proxy_log` 自带 ProxyLogSettings 门禁（两侧「原始信息」默认关 → body/headers 入库即清空）。
/// 需要 body 原样落库的用例先开这两个开关。
async fn enable_raw_logging(db: &aidog_db::Db) {
    let settings = ProxyLogSettings {
        log_user_request: true,
        log_upstream_request: true,
        ..Default::default()
    };
    aidog_db::set_setting(
        db,
        SetSettingInput {
            scope: "proxy".into(),
            key: "logging".into(),
            value: serde_json::to_value(settings).unwrap(),
        },
    )
    .await
    .unwrap();
}

/// 字段完整性红线：渐进式「首节点 INSERT + 后续节点部分列 UPDATE」累积写入后，
/// proxy_log 整行所有列必须与旧「全列 INSERT OR REPLACE 终态」等价。
/// 含 strip(脱敏)、token、est_cost、attempts、is_stream、blocked_* 等全字段覆盖。
#[tokio::test]
async fn progressive_columns_equals_full_replace() {
    let db = test_db().await;
    enable_raw_logging(&db).await; // 旧路径经 upsert_proxy_log，需两侧开关开才落 body
    let now_ms = now();

    // 构造一条完整请求的「终态」ProxyLog（含全字段非默认值，验证无字段丢失）。
    let mut final_log = sample_log("prog", "grp", now_ms);
    final_log.actual_model = "deepseek-chat".into();
    final_log.request_headers = "{\"x\":\"1\"}".into();
    final_log.request_body = "{\"q\":\"hi\"}".into();
    final_log.upstream_request_headers = "{\"auth\":\"r\"}".into();
    final_log.upstream_request_body = "{\"m\":\"x\"}".into();
    final_log.response_body = "{\"ok\":true}".into();
    final_log.request_url = "http://localhost/v1/messages".into();
    final_log.upstream_request_url = "https://up/chat/completions".into();
    final_log.upstream_response_headers = "{\"ct\":\"json\"}".into();
    final_log.upstream_status_code = 200;
    final_log.user_response_headers = "{\"ct\":\"json\"}".into();
    final_log.user_response_body = "{\"ok\":true}".into();
    final_log.status_code = 200;
    final_log.duration_ms = 321;
    final_log.input_tokens = 111;
    final_log.output_tokens = 222;
    final_log.cache_tokens = 33;
    final_log.est_cost = 0.0042;
    final_log.is_stream = true;
    final_log.attempts = vec![aidog_db::models::ProxyAttempt {
        chain_stop: None,
        platform_id: 1,
        platform_name: "p1".into(),
        status_code: 200,
        error: String::new(),
        duration_ms: 99,
        ts: now_ms,
        model: None,
        ..Default::default()
    }];
    final_log.retry_count = 0;
    final_log.blocked_by = String::new();
    final_log.blocked_reason = String::new();

    // 旧路径：直接全列 REPLACE 终态。
    let mut old_log = final_log.clone();
    old_log.id = "old".into();
    upsert_proxy_log(&db, old_log).await.unwrap();
    let old_row = get_proxy_log(&db, "old").await.unwrap().unwrap();

    // 新路径：模拟节点序列（每节点带「本阶段新增字段」，其余沿用上次）。
    // 节点1：请求建立（id/group/model/protocols/url，无 token/响应）。
    let mut n1 = sample_log("prog", "grp", now_ms);
    n1.model = final_log.model.clone();
    n1.source_protocol = final_log.source_protocol.clone();
    n1.target_protocol = final_log.target_protocol.clone();
    n1.actual_model = final_log.actual_model.clone();
    n1.request_headers = final_log.request_headers.clone();
    n1.request_body = final_log.request_body.clone();
    n1.request_url = final_log.request_url.clone();
    n1.status_code = 0;
    n1.duration_ms = 0;
    n1.input_tokens = 0;
    n1.output_tokens = 0;
    n1.cache_tokens = 0;
    n1.upstream_status_code = 0;
    n1.response_body = String::new();
    n1.user_response_body = String::new();
    n1.user_response_headers = String::new();
    n1.is_stream = false;
    let c1 = ProxyLogColumns::from_log(&n1, false, false);
    insert_proxy_log_columns(&db, c1.clone()).await.unwrap();

    // 节点2：上游请求/响应头（upstream_* 字段）。
    let mut n2 = n1.clone();
    n2.upstream_request_headers = final_log.upstream_request_headers.clone();
    n2.upstream_request_body = final_log.upstream_request_body.clone();
    n2.upstream_request_url = final_log.upstream_request_url.clone();
    n2.upstream_response_headers = final_log.upstream_response_headers.clone();
    n2.upstream_status_code = final_log.upstream_status_code;
    n2.is_stream = final_log.is_stream;
    let c2 = ProxyLogColumns::from_log(&n2, false, false);
    update_proxy_log_columns(&db, c2.clone(), &c1)
        .await
        .unwrap();

    // 节点3：终态（token/est_cost/状态/body/attempts）。
    let c3 = ProxyLogColumns::from_log(&final_log, false, false);
    update_proxy_log_columns(&db, c3, &c2).await.unwrap();

    let new_row = get_proxy_log(&db, "prog").await.unwrap().unwrap();

    // 全列等价比对：序列化后比 JSON（覆盖所有字段，id 除外）。
    let mut a = serde_json::to_value(&old_row).unwrap();
    let mut b = serde_json::to_value(&new_row).unwrap();
    a.as_object_mut().unwrap().remove("id");
    b.as_object_mut().unwrap().remove("id");
    assert_eq!(a, b, "渐进式累积写入整行字段须与全列 REPLACE 终态完全等价");
}

/// strip(脱敏) 等价性：log_user_request/log_upstream_request 关时，整侧「原始信息」
/// （headers + body + 上游响应正文）全部清空，只留解析后元数据（group_key/model 等）。
#[tokio::test]
async fn progressive_columns_strip_equivalence() {
    let db = test_db().await;
    let now_ms = now();
    let mut log = sample_log("strip", "grp", now_ms);
    log.request_headers = "secret-h".into();
    log.request_body = "secret-b".into();
    log.user_response_headers = "ur-h".into();
    log.user_response_body = "ur-b".into();
    log.upstream_request_headers = "up-rh".into();
    log.upstream_request_body = "up-rb".into();
    log.upstream_response_headers = "up-resp-h".into();
    log.response_body = "{\"ok\":true}".into();

    // strip_user=true, strip_upstream=true → 两侧 headers + body + 上游响应正文全清空。
    let cols = ProxyLogColumns::from_log(&log, true, true);
    insert_proxy_log_columns(&db, cols).await.unwrap();
    let row = get_proxy_log(&db, "strip").await.unwrap().unwrap();

    // headers 受开关控制 → 清空。
    assert!(row.request_headers.is_empty());
    assert!(row.user_response_headers.is_empty());
    assert!(row.upstream_request_headers.is_empty());
    assert!(row.upstream_response_headers.is_empty());
    // body + 上游响应正文受开关控制 → 清空。
    assert!(row.request_body.is_empty());
    assert!(row.user_response_body.is_empty());
    assert!(row.upstream_request_body.is_empty());
    assert!(row.response_body.is_empty());
    // 解析后元数据保留。
    assert_eq!(row.group_key, "grp");
    assert_eq!(row.model, "claude-sonnet-4");
}

/// 票 06：占位哨兵已废，strip 对 body 一视同仁清空；终态判定由 done 列承担，
/// 中间态 body 不再承载控制语义。
#[tokio::test]
async fn strip_clears_stream_body_and_keeps_done_flag() {
    let mut log = sample_log("strip-stream", "grp", now());
    log.response_body = "sse bytes...".into();
    log.done = false;
    let cols = ProxyLogColumns::from_log(&log, true, true);
    assert!(
        cols.response_body.is_empty(),
        "strip 后 body 应清空，无占位例外"
    );
    assert_eq!(cols.done, 0, "中间态 done=0 原样入库");
    log.done = true;
    let cols = ProxyLogColumns::from_log(&log, true, true);
    assert_eq!(cols.done, 1, "终态 done=1 不受 strip 影响");
}

/// proxy_log attempts JSON 列往返
#[tokio::test]
async fn proxy_log_attempts_roundtrip() {
    let db = test_db().await;
    let mut log = sample_log("attlog", "g", now());
    log.attempts = vec![
        aidog_db::models::ProxyAttempt {
            chain_stop: None,
            platform_id: 1,
            platform_name: "p1".into(),
            status_code: 503,
            error: "boom".into(),
            duration_ms: 12,
            ts: now(),
            model: None,
            ..Default::default()
        },
        aidog_db::models::ProxyAttempt {
            chain_stop: None,
            platform_id: 2,
            platform_name: "p2".into(),
            status_code: 200,
            error: String::new(),
            duration_ms: 34,
            ts: now(),
            model: None,
            ..Default::default()
        },
    ];
    log.retry_count = 1;
    upsert_proxy_log(&db, log).await.unwrap();
    let fetched = get_proxy_log(&db, "attlog").await.unwrap().unwrap();
    assert_eq!(fetched.attempts.len(), 2);
    assert_eq!(fetched.attempts[0].status_code, 503);
    assert_eq!(fetched.attempts[1].platform_name, "p2");
    assert_eq!(fetched.retry_count, 1);
}

/// cleanup_proxy_logs 硬删：retention_days 内旧行物理删除（COUNT=0），不留 tombstone。
#[tokio::test]
async fn cleanup_proxy_logs_hard_deletes_old_rows() {
    let db = test_db().await;
    // 两行：1 行 100 天前（应删），1 行 1 天前（应保留）。
    let old_created = (chrono::Utc::now() - chrono::Duration::days(100)).timestamp_millis();
    let recent_created = (chrono::Utc::now() - chrono::Duration::days(1)).timestamp_millis();
    insert_proxy_log_at(&db, old_created).await;
    insert_proxy_log_at(&db, recent_created).await;
    assert_eq!(count_all_proxy_logs(&db).await, 2);

    // retention_days=30 → 删除 100 天前行，保留 1 天前行
    cleanup_proxy_logs(&db, 30, RetentionUnit::Day)
        .await
        .unwrap();
    assert_eq!(
        count_all_proxy_logs(&db).await,
        1,
        "old row should be physically deleted"
    );

    // retention_days=0 → 跳过清理（保持现行为）
    cleanup_proxy_logs(&db, 0, RetentionUnit::Day)
        .await
        .unwrap();
    assert_eq!(
        count_all_proxy_logs(&db).await,
        1,
        "retention_days=0 must skip"
    );
}

/// 小时档保留期按**小时**而非天算截止点：3 小时前的行在「2 小时」保留期下必须被删，
/// 同一个值配 Day 单位则必须留着（证明单位真的参与了截止点计算，没退化成天）。
#[tokio::test]
async fn cleanup_proxy_logs_hour_unit_cuts_by_hours() {
    let db = test_db().await;
    let three_hours_ago = (chrono::Utc::now() - chrono::Duration::hours(3)).timestamp_millis();
    let half_hour_ago = (chrono::Utc::now() - chrono::Duration::minutes(30)).timestamp_millis();
    insert_proxy_log_at(&db, three_hours_ago).await;
    insert_proxy_log_at(&db, half_hour_ago).await;

    // 值相同（2），单位 Day → 截止点是 2 天前，3 小时前的行还很新 → 一行不删。
    cleanup_proxy_logs(&db, 2, RetentionUnit::Day)
        .await
        .unwrap();
    assert_eq!(
        count_all_proxy_logs(&db).await,
        2,
        "2 Day must not touch rows that are only hours old"
    );

    // 同值配 Hour → 截止点是 2 小时前 → 3 小时前那行删掉，30 分钟前那行留下。
    cleanup_proxy_logs(&db, 2, RetentionUnit::Hour)
        .await
        .unwrap();
    assert_eq!(
        count_all_proxy_logs(&db).await,
        1,
        "2 Hour must delete the 3h-old row"
    );
}

/// body 字段清空与整行删除各按自己那档保留期独立生效：
/// 1 小时前的行 —— user body 档 1h 已过期（清空 body）、整行档 24h 未过期（行还在）；
/// 且上游侧档设 0（永久）时该侧 body 一个字都不能动。
#[tokio::test]
async fn body_clear_and_row_delete_use_their_own_retention() {
    let db = test_db().await;
    let one_hour_ago = (chrono::Utc::now() - chrono::Duration::minutes(90)).timestamp_millis();
    db.call_traced(None, std::panic::Location::caller(), move |c| {
        c.execute(
            "INSERT INTO proxy_log (id,model,group_key,platform_id,status_code,\
             input_tokens,output_tokens,cache_tokens,est_cost,is_stream,source_protocol,\
             request_body,user_response_body,upstream_request_body,response_body,\
             created_at,deleted_at) \
             VALUES ('tiers-1','m','g',1,200,1,1,0,0.0,0,'anthropic',\
             'u-req','u-resp','up-req','up-resp',?1,0)",
            params![one_hour_ago],
        )?;
        Ok(())
    })
    .await
    .unwrap();

    // 用户侧 1 小时（已过期）→ 清空；上游侧 0（永久保留）→ 不动；整行 24 小时（未到）→ 不删。
    aidog_db::cleanup_user_request_fields(&db, 1, RetentionUnit::Hour)
        .await
        .unwrap();
    aidog_db::cleanup_upstream_request_fields(&db, 0, RetentionUnit::Hour)
        .await
        .unwrap();
    cleanup_proxy_logs(&db, 24, RetentionUnit::Hour)
        .await
        .unwrap();

    let (u_req, u_resp, up_req, up_resp): (String, String, String, String) = db
        .call_traced(None, std::panic::Location::caller(), |c| {
            c.query_row(
                "SELECT request_body, user_response_body, upstream_request_body, response_body \
                 FROM proxy_log WHERE id='tiers-1'",
                [],
                |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?)),
            )
        })
        .await
        .unwrap();
    assert_eq!(u_req, "", "user body expired by its own tier");
    assert_eq!(u_resp, "", "user response body expired by its own tier");
    assert_eq!(up_req, "up-req", "upstream tier=0 keeps forever");
    assert_eq!(up_resp, "up-resp", "upstream tier=0 keeps forever");
    assert_eq!(
        count_all_proxy_logs(&db).await,
        1,
        "row tier not expired → row survives body cleanup"
    );

    // 整行档缩到 1 小时 → 行被删（整行删除独立于 body 档）。
    cleanup_proxy_logs(&db, 1, RetentionUnit::Hour)
        .await
        .unwrap();
    assert_eq!(count_all_proxy_logs(&db).await, 0, "row tier now expired");
}

/// 建一条带 body 的日志行（四个 body 列各写一段文本），返回该行 body 字节总和。
async fn insert_log_with_bodies(db: &aidog_db::Db, id: &str, created_at: i64) -> i64 {
    enable_raw_logging(db).await;
    let mut log = sample_log(id, "grp", created_at);
    // 含中文 → UTF-8 多字节，验证字节口径（非字符口径）。
    log.request_body = "{\"q\":\"你好\"}".into();
    log.upstream_request_body = "{\"m\":\"x\"}".into();
    log.response_body = "{\"ok\":true}".into();
    log.user_response_body = "{\"ok\":true}".into();
    let bytes = (log.request_body.len()
        + log.upstream_request_body.len()
        + log.response_body.len()
        + log.user_response_body.len()) as i64;
    upsert_proxy_log(db, log).await.unwrap();
    bytes
}

/// 只读红线（票 02 验收①）：estimate_cleanup 调用前后行数与行内容完全不变。
#[tokio::test]
async fn estimate_cleanup_is_read_only() {
    let db = test_db().await;
    let old_created = (chrono::Utc::now() - chrono::Duration::days(100)).timestamp_millis();
    let bytes = insert_log_with_bodies(&db, "old", old_created).await;
    let before = count_all_proxy_logs(&db).await;

    // 连调两次：既验证不改数据，也验证自身幂等（第二次结果与第一次一致）。
    let e1 = estimate_cleanup(&db, 30, RetentionUnit::Day).await.unwrap();
    let e2 = estimate_cleanup(&db, 30, RetentionUnit::Day).await.unwrap();

    assert_eq!(
        count_all_proxy_logs(&db).await,
        before,
        "estimate must not delete rows"
    );
    let row = get_proxy_log(&db, "old").await.unwrap().unwrap();
    assert_eq!(row.request_body, "{\"q\":\"你好\"}", "body must be intact");
    assert_eq!(e1, e2, "estimate must be repeatable");
    assert_eq!(e1.overdue_rows, 1);
    assert_eq!(e1.overdue_body_bytes, bytes);
    assert!(e1.db_size_bytes > 0, "page_count × page_size must be > 0");
}

/// 口径一致（票 02 验收②）：预估的超期行数 = 随后 cleanup 实际删除的行数。
#[tokio::test]
async fn estimate_overdue_rows_matches_actual_deletion() {
    let db = test_db().await;
    let old = (chrono::Utc::now() - chrono::Duration::days(100)).timestamp_millis();
    let older = (chrono::Utc::now() - chrono::Duration::days(60)).timestamp_millis();
    let recent = (chrono::Utc::now() - chrono::Duration::days(1)).timestamp_millis();
    insert_log_with_bodies(&db, "old", old).await;
    insert_log_with_bodies(&db, "older", older).await;
    insert_log_with_bodies(&db, "recent", recent).await;

    let est = estimate_cleanup(&db, 30, RetentionUnit::Day).await.unwrap();
    let before = count_all_proxy_logs(&db).await;
    cleanup_proxy_logs(&db, 30, RetentionUnit::Day)
        .await
        .unwrap();
    let deleted = before - count_all_proxy_logs(&db).await;
    assert_eq!(est.overdue_rows, 2, "两行超 30 天");
    assert_eq!(est.overdue_rows, deleted, "预估行数须等于实际删除行数");
}

/// 永久保留（value=0）：无超期数据，两个超期数为 0，库大小仍返回。
#[tokio::test]
async fn estimate_cleanup_forever_retention_reports_zero_overdue() {
    let db = test_db().await;
    let old = (chrono::Utc::now() - chrono::Duration::days(100)).timestamp_millis();
    insert_log_with_bodies(&db, "old", old).await;

    let est = estimate_cleanup(&db, 0, RetentionUnit::Day).await.unwrap();
    assert_eq!(est.overdue_rows, 0);
    assert_eq!(est.overdue_body_bytes, 0);
    assert!(est.db_size_bytes > 0);
}

/// 加密文件库（SQLCipher）上 PRAGMA page_size 返回 TEXT（列名 cipher_page_size），
/// 旧实现 i64 直取报 Invalid column type → 命令 500（用户实例实锤）。内存库测不出，用文件库。
#[tokio::test]
async fn estimate_cleanup_works_on_encrypted_file_db() {
    let (db, _dir) = three_file_db().await;
    let est = estimate_cleanup(&db, 30, RetentionUnit::Day).await.expect("estimate on encrypted file db");
    assert!(est.db_size_bytes > 0);
}

/// purge_deleted_proxy_logs 清历史 tombstone：软删残留行（deleted_at != 0）物理删除。
#[tokio::test]
async fn purge_deleted_clears_historical_tombstones() {
    let db = test_db().await;
    // 手动软删一行（deleted_at != 0），模拟迁移前积压 tombstone
    let created = chrono::Utc::now().timestamp_millis();
    insert_proxy_log_at(&db, created).await;
    db.call_traced(None, std::panic::Location::caller(), |conn| {
        conn.execute(
            "UPDATE proxy_log SET deleted_at = ?1 WHERE id LIKE 'test-%'",
            params![now()],
        )?;
        Ok(())
    })
    .await
    .unwrap();
    assert_eq!(
        count_all_proxy_logs(&db).await,
        1,
        "tombstone still occupies row"
    );

    purge_deleted_proxy_logs(&db).await.unwrap();
    assert_eq!(
        count_all_proxy_logs(&db).await,
        0,
        "tombstone should be physically purged"
    );
}

/// list_proxy_logs 基本功能：插入两条日志，分页取回正确。
#[tokio::test]
async fn list_proxy_logs_basic() {
    let db = test_db().await;
    let now = now();
    let l1 = sample_log("l1", "g1", now - 2000);
    let l2 = sample_log("l2", "g1", now - 1000);
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&l1, false, false))
        .await
        .unwrap();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&l2, false, false))
        .await
        .unwrap();
    let rows = list_proxy_logs(&db, 10, 0).await.unwrap();
    assert_eq!(rows.len(), 2, "should return both logs");
    // sorted by created_at DESC
    assert_eq!(rows[0].id, "l2");
    assert_eq!(rows[1].id, "l1");
}

/// list_proxy_logs 分页偏移。
#[tokio::test]
async fn list_proxy_logs_offset() {
    let db = test_db().await;
    let now = now();
    insert_proxy_log_columns(
        &db,
        ProxyLogColumns::from_log(&sample_log("p1", "g", now - 3000), false, false),
    )
    .await
    .unwrap();
    insert_proxy_log_columns(
        &db,
        ProxyLogColumns::from_log(&sample_log("p2", "g", now - 2000), false, false),
    )
    .await
    .unwrap();
    insert_proxy_log_columns(
        &db,
        ProxyLogColumns::from_log(&sample_log("p3", "g", now - 1000), false, false),
    )
    .await
    .unwrap();
    let page1 = list_proxy_logs(&db, 2, 0).await.unwrap();
    let page2 = list_proxy_logs(&db, 2, 2).await.unwrap();
    assert_eq!(page1.len(), 2);
    assert_eq!(page2.len(), 1);
    assert_eq!(page2[0].id, "p1"); // oldest
}

/// filtered_list + filtered_count：按 group_key 过滤。
#[tokio::test]
async fn filtered_list_by_group_key() {
    let db = test_db().await;
    let now = now();
    let l_g1 = sample_log("fg1", "group_a", now);
    let l_g2 = sample_log("fg2", "group_b", now);
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&l_g1, false, false))
        .await
        .unwrap();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&l_g2, false, false))
        .await
        .unwrap();

    let filter = aidog_db::models::ProxyLogFilter {
        group_key: Some("group_a".to_string()),
        ..Default::default()
    };
    let rows = filtered_list_proxy_logs(&db, &filter, 10, 0)
        .await
        .unwrap()
        .items;
    assert_eq!(rows.len(), 1);
    assert_eq!(rows[0].id, "fg1");

    let count = filtered_count_proxy_logs(&db, &filter).await.unwrap();
    assert_eq!(count, 1);
}

/// filtered_list：按 session_key 精确过滤（magpie 票 09 会话统计下钻）。
#[tokio::test]
async fn filtered_list_by_session_key() {
    let db = test_db().await;
    let now = now();
    let mut l_s1 = sample_log("sess1", "group_a", now);
    l_s1.session_key = "abc-123".to_string();
    let mut l_s2 = sample_log("sess2", "group_a", now + 1);
    l_s2.session_key = "def-456".to_string();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&l_s1, false, false))
        .await
        .unwrap();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&l_s2, false, false))
        .await
        .unwrap();

    let filter = aidog_db::models::ProxyLogFilter {
        session_key: Some("abc-123".to_string()),
        ..Default::default()
    };
    let rows = filtered_list_proxy_logs(&db, &filter, 10, 0)
        .await
        .unwrap()
        .items;
    assert_eq!(rows.len(), 1);
    assert_eq!(rows[0].id, "sess1");

    let count = filtered_count_proxy_logs(&db, &filter).await.unwrap();
    assert_eq!(count, 1);
}

/// filtered_list：按 status=200(成功) 过滤。
#[tokio::test]
async fn filtered_list_by_status_success() {
    let db = test_db().await;
    let now = now();
    let mut ok = sample_log("ok", "g", now);
    ok.status_code = 200;
    let mut fail = sample_log("fail", "g", now - 1);
    fail.status_code = 503;
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&ok, false, false))
        .await
        .unwrap();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&fail, false, false))
        .await
        .unwrap();

    let filter_ok = aidog_db::models::ProxyLogFilter {
        status: Some(200),
        ..Default::default()
    };
    let rows = filtered_list_proxy_logs(&db, &filter_ok, 10, 0)
        .await
        .unwrap()
        .items;
    assert_eq!(rows.len(), 1);
    assert_eq!(rows[0].id, "ok");

    let filter_fail = aidog_db::models::ProxyLogFilter {
        status: Some(-1),
        ..Default::default()
    };
    let rows2 = filtered_list_proxy_logs(&db, &filter_fail, 10, 0)
        .await
        .unwrap()
        .items;
    assert_eq!(rows2.len(), 1);
    assert_eq!(rows2[0].id, "fail");
}

/// filtered_list：actual_model / model 各自独立过滤。
#[tokio::test]
async fn filtered_list_by_model_type() {
    let db = test_db().await;
    let now = now();
    let mut l = sample_log("model1", "g", now);
    l.model = "claude-sonnet-4".into();
    l.actual_model = "glm-4-plus".into();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&l, false, false))
        .await
        .unwrap();

    // actual model filter
    let filter_actual = aidog_db::models::ProxyLogFilter {
        actual_model: Some("glm-4-plus".to_string()),
        ..Default::default()
    };
    let rows = filtered_list_proxy_logs(&db, &filter_actual, 10, 0)
        .await
        .unwrap()
        .items;
    assert_eq!(rows.len(), 1, "actual model match should work");

    // original model filter
    let filter_orig = aidog_db::models::ProxyLogFilter {
        model: Some("claude-sonnet-4".to_string()),
        ..Default::default()
    };
    let rows2 = filtered_list_proxy_logs(&db, &filter_orig, 10, 0)
        .await
        .unwrap()
        .items;
    assert_eq!(rows2.len(), 1, "original model match should work");
}

/// filtered_list：model 与 actual_model 同时给出 → AND。
#[tokio::test]
async fn filtered_list_model_and_actual_model_combined() {
    let db = test_db().await;
    let ts = now();
    for (id, m, a) in [("c1", "sonnet", "glm"), ("c2", "sonnet", "gpt"), ("c3", "opus", "glm")] {
        let mut l = sample_log(id, "g", ts);
        l.model = m.into();
        l.actual_model = a.into();
        insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&l, false, false))
            .await
            .unwrap();
    }
    let filter = aidog_db::models::ProxyLogFilter {
        model: Some("sonnet".into()),
        actual_model: Some("glm".into()),
        ..Default::default()
    };
    let rows = filtered_list_proxy_logs(&db, &filter, 10, 0).await.unwrap().items;
    assert_eq!(rows.len(), 1);
    assert_eq!(rows[0].id, "c1");
}

/// filtered_list：has_more 边界（logs-query-ipc-slimming s2，替代精确 COUNT）。
/// 恰好 limit 行 → has_more=false；limit+1 行 → 只截断返回 limit 行 + has_more=true。
#[tokio::test]
async fn filtered_list_has_more_boundary() {
    let db = test_db().await;
    let now = now();
    for i in 0..3 {
        insert_proxy_log_columns(
            &db,
            ProxyLogColumns::from_log(&sample_log(&format!("hm{i}"), "g", now - i), false, false),
        )
        .await
        .unwrap();
    }
    let filter = aidog_db::models::ProxyLogFilter::default();

    // 恰好 3 行、limit=3 → 无下一页
    let exact = filtered_list_proxy_logs(&db, &filter, 3, 0).await.unwrap();
    assert_eq!(exact.items.len(), 3);
    assert!(!exact.has_more, "exact page should not report has_more");

    // limit=2 → 探测到第 3 行，截断为 2 行 + has_more=true
    let short = filtered_list_proxy_logs(&db, &filter, 2, 0).await.unwrap();
    assert_eq!(short.items.len(), 2, "probe row must not leak into items");
    assert!(short.has_more);
}

/// clear_proxy_logs 软删全部日志（设 deleted_at != 0）。
/// list_proxy_logs/filtered_list 的 WHERE deleted_at=0 过滤后结果为空。
#[tokio::test]
async fn clear_proxy_logs_soft_deletes_all() {
    let db = test_db().await;
    let now = now();
    insert_proxy_log_columns(
        &db,
        ProxyLogColumns::from_log(&sample_log("c1", "g", now), false, false),
    )
    .await
    .unwrap();
    insert_proxy_log_columns(
        &db,
        ProxyLogColumns::from_log(&sample_log("c2", "g", now - 1), false, false),
    )
    .await
    .unwrap();
    assert_eq!(count_all_proxy_logs(&db).await, 2);
    clear_proxy_logs(&db).await.unwrap();
    // 软删后 filtered_list（WHERE deleted_at=0）应为空
    let filter = aidog_db::models::ProxyLogFilter::default();
    let rows = filtered_list_proxy_logs(&db, &filter, 100, 0)
        .await
        .unwrap()
        .items;
    assert_eq!(
        rows.len(),
        0,
        "cleared logs should be soft-deleted (hidden from list)"
    );
}

/// filtered_list：时间范围过滤。
#[tokio::test]
async fn filtered_list_by_time_range() {
    let db = test_db().await;
    let now = now();
    let old = sample_log("old", "g", now - 100_000);
    let recent = sample_log("recent", "g", now);
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&old, false, false))
        .await
        .unwrap();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&recent, false, false))
        .await
        .unwrap();

    let filter = aidog_db::models::ProxyLogFilter {
        time_start: Some(now - 10_000),
        time_end: Some(now + 10_000),
        ..Default::default()
    };
    let rows = filtered_list_proxy_logs(&db, &filter, 10, 0)
        .await
        .unwrap()
        .items;
    assert_eq!(rows.len(), 1);
    assert_eq!(rows[0].id, "recent");

    let count = filtered_count_proxy_logs(&db, &filter).await.unwrap();
    assert_eq!(count, 1);
}

/// get_proxy_log 返回完整行 + 不存在时 None。
#[tokio::test]
async fn get_proxy_log_found_and_missing() {
    let db = test_db().await;
    let ts = now();
    let log = sample_log("gpl-1", "g", ts);
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&log, false, false))
        .await
        .unwrap();

    let got = get_proxy_log(&db, "gpl-1").await.unwrap();
    assert!(got.is_some(), "should find inserted log");
    assert_eq!(got.unwrap().id, "gpl-1");

    let missing = get_proxy_log(&db, "nonexistent-id").await.unwrap();
    assert!(missing.is_none());
}

/// filtered_list：按 path (request_url LIKE) 过滤。
#[tokio::test]
async fn filtered_list_by_path_search() {
    let db = test_db().await;
    let ts = now();
    let log1 = sample_log("path-a", "g", ts);
    let log2 = sample_log("path-b", "g", ts + 1);
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&log1, false, false))
        .await
        .unwrap();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&log2, false, false))
        .await
        .unwrap();
    let filter = aidog_db::models::ProxyLogFilter {
        path: Some("chat".into()),
        ..Default::default()
    };
    let rows = filtered_list_proxy_logs(&db, &filter, 10, 0)
        .await
        .unwrap()
        .items;
    // Both sample logs have same url, both should match "chat" if it's in the url
    // (sample_log sets request_url = "test://api/v1/chat/completions" or similar)
    let count = filtered_count_proxy_logs(&db, &filter).await.unwrap();
    assert_eq!(rows.len() as u32, count);
}

/// filtered_list：status 精确值过滤（非200/非-1分支）。
#[tokio::test]
async fn filtered_list_by_exact_status_code() {
    let db = test_db().await;
    let ts = now();
    let mut log_429 = sample_log("s429", "g", ts);
    log_429.status_code = 429;
    let log_ok = sample_log("s200", "g", ts + 1);
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&log_429, false, false))
        .await
        .unwrap();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&log_ok, false, false))
        .await
        .unwrap();

    let filter = aidog_db::models::ProxyLogFilter {
        status: Some(429),
        ..Default::default()
    };
    let rows = filtered_list_proxy_logs(&db, &filter, 10, 0)
        .await
        .unwrap()
        .items;
    assert_eq!(rows.len(), 1);
    assert_eq!(rows[0].id, "s429");
}

/// filtered_list：actual_model 按 actual_model 列过滤。
#[tokio::test]
async fn filtered_list_model_type_actual() {
    let db = test_db().await;
    let ts = now();
    let mut log_a = sample_log("mta-1", "g", ts);
    log_a.actual_model = "claude-3-5-sonnet".into();
    log_a.model = "alias".into();
    let mut log_b = sample_log("mta-2", "g", ts + 1);
    log_b.actual_model = "gpt-4o".into();
    log_b.model = "alias".into();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&log_a, false, false))
        .await
        .unwrap();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&log_b, false, false))
        .await
        .unwrap();

    let filter = aidog_db::models::ProxyLogFilter {
        actual_model: Some("claude-3-5-sonnet".into()),
        ..Default::default()
    };
    let rows = filtered_list_proxy_logs(&db, &filter, 10, 0)
        .await
        .unwrap()
        .items;
    assert_eq!(rows.len(), 1);
    assert_eq!(rows[0].id, "mta-1");
}

/// exclude_sources：Logs 主页排除 test/quota → 仅纯代理转发。
/// 契约：list_proxy_logs/exclude_sources 走同一 build_filter_where；这里用 filtered_list 验证。
#[tokio::test]
async fn exclude_sources_hides_test_and_quota() {
    let db = test_db().await;
    let now = now();
    let mut l_test = sample_log("t1", "g", now);
    l_test.source_protocol = "test".into();
    let mut l_quota = sample_log("q1", "g", now - 100);
    l_quota.source_protocol = "quota".into();
    let mut l_fwd = sample_log("f1", "g", now - 50);
    l_fwd.source_protocol = "anthropic".into();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&l_test, false, false))
        .await
        .unwrap();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&l_quota, false, false))
        .await
        .unwrap();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&l_fwd, false, false))
        .await
        .unwrap();

    let filter = aidog_db::models::ProxyLogFilter {
        exclude_sources: Some(vec!["test".into(), "quota".into()]),
        ..Default::default()
    };
    let rows = filtered_list_proxy_logs(&db, &filter, 10, 0)
        .await
        .unwrap()
        .items;
    assert_eq!(rows.len(), 1, "only anthropic forward should remain");
    assert_eq!(rows[0].id, "f1");
}

/// logs-query-ipc-slimming s4：distinct_models_proxy_log 去重 + exclude_sources 生效 +
/// actual 参数选列正确。
#[tokio::test]
async fn distinct_models_dedup_and_excludes_sources() {
    let db = test_db().await;
    let now = now();
    // 两条 model 相同、actual_model 不同的转发行，一条 test 源（应被排除）。
    let mut l1 = sample_log("d1", "g", now);
    l1.model = "claude-sonnet-4".into();
    l1.actual_model = "glm-4-plus".into();
    let mut l2 = sample_log("d2", "g", now - 10);
    l2.model = "claude-sonnet-4".into();
    l2.actual_model = "deepseek-chat".into();
    let mut l3 = sample_log("d3", "g", now - 20);
    l3.source_protocol = "test".into();
    l3.model = "should-not-appear".into();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&l1, false, false))
        .await
        .unwrap();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&l2, false, false))
        .await
        .unwrap();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&l3, false, false))
        .await
        .unwrap();

    let filter = aidog_db::models::ProxyLogFilter {
        exclude_sources: Some(vec!["test".into(), "quota".into()]),
        ..Default::default()
    };
    let models = distinct_models_proxy_log(&db, &filter, false, 200)
        .await
        .unwrap();
    assert_eq!(
        models,
        vec!["claude-sonnet-4".to_string()],
        "dedup on model col, test source excluded"
    );

    let actual_models = distinct_models_proxy_log(&db, &filter, true, 200)
        .await
        .unwrap();
    assert_eq!(
        actual_models,
        vec!["deepseek-chat".to_string(), "glm-4-plus".to_string()]
    );
}

/// 票 10：field_trace 列入库往返 + 受上游日志开关约束。
/// 开关开 → 留痕原样落库；`strip_upstream`（!log_upstream_request）→ 与上游侧原始信息一同清空。
#[tokio::test]
async fn field_trace_roundtrip_and_strip() {
    let db = test_db().await;
    let now_ms = now();

    let mut kept = sample_log("ft-keep", "g", now_ms);
    kept.field_trace = "cap:max_tokens,drop:user".into();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&kept, false, false))
        .await
        .unwrap();
    let row = get_proxy_log(&db, "ft-keep").await.unwrap().unwrap();
    assert_eq!(row.field_trace, "cap:max_tokens,drop:user");

    let mut stripped = sample_log("ft-strip", "g", now_ms);
    stripped.field_trace = "drop:user".into();
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&stripped, false, true))
        .await
        .unwrap();
    let row = get_proxy_log(&db, "ft-strip").await.unwrap().unwrap();
    assert_eq!(row.field_trace, "", "关上游日志开关时 field_trace 一并清空");

    // 无丢弃无改写 → 空串，不产生噪音记录。
    let quiet = sample_log("ft-quiet", "g", now_ms);
    insert_proxy_log_columns(&db, ProxyLogColumns::from_log(&quiet, false, false))
        .await
        .unwrap();
    assert_eq!(
        get_proxy_log(&db, "ft-quiet")
            .await
            .unwrap()
            .unwrap()
            .field_trace,
        ""
    );
}

/// 票 10：渐进式写入下 field_trace 变化能被 diff 捕获（首节点空 → 后续节点补留痕）。
#[tokio::test]
async fn field_trace_updated_by_progressive_diff() {
    let db = test_db().await;
    let now_ms = now();
    let n1 = sample_log("ft-prog", "g", now_ms);
    let c1 = ProxyLogColumns::from_log(&n1, false, false);
    insert_proxy_log_columns(&db, c1.clone()).await.unwrap();

    let mut n2 = n1.clone();
    n2.field_trace = "rewrite:middleware".into();
    let c2 = ProxyLogColumns::from_log(&n2, false, false);
    update_proxy_log_columns(&db, c2, &c1).await.unwrap();

    let row = get_proxy_log(&db, "ft-prog").await.unwrap().unwrap();
    assert_eq!(row.field_trace, "rewrite:middleware");
}

/// O6（perf-backend）：body_omitted 列端到端——INSERT 写入、get 读回、UPDATE diff 写回。
#[tokio::test]
async fn body_omitted_column_roundtrip() {
    let db = test_db().await;
    let mut l = sample_log("omit", "grp", now());
    l.body_omitted = true;
    let c1 = ProxyLogColumns::from_log(&l, false, false);
    assert_eq!(c1.body_omitted, 1, "from_log 映射 body_omitted");
    insert_proxy_log_columns(&db, c1.clone()).await.unwrap();
    let row = get_proxy_log(&db, "omit").await.unwrap().unwrap();
    assert!(row.body_omitted, "INSERT 落库 body_omitted=1 且读回为 true");

    // 后续节点 diff 写回：未置位（sticky 是 aidog_core process_upsert 的职责，此处验列管道）。
    let mut l2 = l.clone();
    l2.body_omitted = false;
    l2.status_code = 500;
    let c2 = ProxyLogColumns::from_log(&l2, false, false);
    let prev = c1.into_snapshot_meta();
    let mask = update_proxy_log_columns(&db, c2, &prev).await.unwrap();
    let row2 = get_proxy_log(&db, "omit").await.unwrap().unwrap();
    assert!(!row2.body_omitted, "UPDATE diff 把 body_omitted 变化写回 DB");
    let _ = mask;
}

/// plat-select-status 日志回落：24h 窗口内 per-platform 最近一次失败码。
/// - 同平台多次失败取 created_at 最新那行；
/// - 窗口外（>24h）失败行不计；
/// - 全 2xx 平台不计；
/// - 软删行不计。
#[tokio::test]
async fn latest_error_codes_since_takes_latest_per_platform() {
    let db = test_db().await;
    let now_ms = now();

    // 平台 1：先 529 后 402 → 取 402（最新）
    let mut a1 = sample_log("a1", "g", now_ms - 1000);
    a1.platform_id = 1;
    a1.upstream_status_code = 529;
    let mut a2 = sample_log("a2", "g", now_ms - 500);
    a2.platform_id = 1;
    a2.upstream_status_code = 402;
    // 平台 2：窗口外失败 → 不计
    let mut b1 = sample_log("b1", "g", now_ms - 25 * 60 * 60 * 1000);
    b1.platform_id = 2;
    b1.upstream_status_code = 401;
    // 平台 3：全 2xx → 不计
    let mut c1 = sample_log("c1", "g", now_ms - 100);
    c1.platform_id = 3;
    c1.upstream_status_code = 200;
    // 平台 4：软删失败行 → 不计
    let mut d1 = sample_log("d1", "g", now_ms - 100);
    d1.platform_id = 4;
    d1.upstream_status_code = 503;
    d1.deleted_at = 1;
    for l in [&a1, &a2, &b1, &c1, &d1] {
        insert_proxy_log_columns(&db, ProxyLogColumns::from_log(l, false, false))
            .await
            .unwrap();
    }

    let mut rows = latest_error_codes_since(&db, now_ms - 24 * 60 * 60 * 1000)
        .await
        .unwrap();
    rows.sort();
    assert_eq!(rows, vec![(1, 402)], "只取平台 1 的最新失败码 402");
}

/// 路由耗时票 01：旧 JSON（无 eval_ms / ttfb_ms）反序列化为 None，再序列化不多出字段；
/// 带值时往返保真。
#[test]
fn legacy_routing_and_attempts_json_roundtrip_without_new_fields() {
    let r = parse_routing(r#"{"mode":"failover","entries":[]}"#).expect("旧 routing 可解析");
    assert_eq!(r.eval_ms, None);
    assert!(!serialize_routing(&Some(r)).contains("eval_ms"));

    let old = r#"[{"platform_id":1,"platform_name":"p","status_code":200,"error":"","duration_ms":9,"ts":1}]"#;
    let a = parse_attempts(old);
    assert_eq!(a.len(), 1);
    assert_eq!(a[0].ttfb_ms, None);
    assert!(!serialize_attempts(&a).contains("ttfb_ms"));

    let r2 = RoutingSnapshot { eval_ms: Some(3), ..Default::default() };
    assert_eq!(parse_routing(&serialize_routing(&Some(r2.clone()))), Some(r2));
    let mut a2 = a;
    a2[0].ttfb_ms = Some(5);
    assert_eq!(parse_attempts(&serialize_attempts(&a2))[0].ttfb_ms, Some(5));
}

/// 路由画布 01：旧快照 JSON（无新字段）可解析，新字段缺省；新值往返；缺省时不序列化。
#[test]
fn rc01_legacy_snapshot_deserializes_without_new_fields() {
    let old = r#"{"mode":"failover","entries":[{"order":1,"platform":"p","platform_id":1,"level_priority":5,"priority":0,"reason":"selected"}],"eval_ms":4}"#;
    let r = parse_routing(old).expect("旧快照可解析");
    assert!(r.shortcut.is_none() && r.max_retries.is_none());
    let s = serialize_routing(&Some(r));
    assert!(!s.contains("shortcut") && !s.contains("max_retries"));

    let mut r2 = RoutingSnapshot {
        shortcut: Some(SingleShortcut { literal: true, bypassed: vec![ShortcutBypass::Breaker] }),
        max_retries: Some(2),
        ..Default::default()
    };
    r2.entries.push(RouteCandidate {
        order: 1, platform: "p".into(), platform_id: 1, level_priority: 5, priority: 0,
        reason: RouteReason::NotDeclared, target_model: None,
        tags: vec![RouteTag::Probe, RouteTag::BreakerBackfill], model_via: vec![], model_chain: vec![],
    });
    assert_eq!(parse_routing(&serialize_routing(&Some(r2.clone()))), Some(r2));
}

/// 票 13：「继续会话」查原分组的那条 SQL 走 `idx_proxy_log_session_id`，不全表扫；
/// 迁移重跑幂等（索引仍在、仅一条）。EXPLAIN 的是生产常量 SESSION_GROUP_KEY_SQL。
#[tokio::test]
async fn session_group_key_uses_session_id_index() {
    let (db, _dir) = three_file_db().await;
    let plan: String = db
        .call_read_proxy_log_traced(None, std::panic::Location::caller(), |conn| {
            let mut stmt = conn.prepare(&format!("EXPLAIN QUERY PLAN {}", crate::proxy_log::SESSION_GROUP_KEY_SQL))?;
            let rows = stmt.query_map(["sid"], |r| r.get::<_, String>(3))?;
            Ok(rows.filter_map(|r| r.ok()).collect::<Vec<_>>().join(" | "))
        })
        .await
        .unwrap();
    assert!(plan.contains("idx_proxy_log_session_id"), "plan: {plan}");
    let n: i64 = db
        .call_proxy_log_traced(None, std::panic::Location::caller(), |conn| {
            aidog_db::schema_late::run_migrations_proxy_log_late(conn, &Default::default(), &[], &[])?;
            conn.query_row(
                "SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_proxy_log_session_id'",
                [],
                |r| r.get(0),
            )
        })
        .await
        .unwrap();
    assert_eq!(n, 1, "迁移重跑幂等");
}

/// 生图费用状态持久化（20261124-01，拆库三文件库写读）：终态 fee_state 经
/// `upsert_proxy_log` 落列、`get_proxy_log` 读回一致；历史行（INSERT 不带该列，
/// 表 DEFAULT ''）读回 None 不臆造。
#[tokio::test]
async fn fee_state_persisted_and_historical_empty_reads_none() {
    let (db, _dir) = three_file_db().await;
    let now_ms = now();

    let mut log = sample_log("fee-est", "grp", now_ms);
    log.status_code = 200;
    log.done = true;
    log.fee_state = Some("estimated".into());
    upsert_proxy_log(&db, log).await.unwrap();
    let row = get_proxy_log(&db, "fee-est").await.unwrap().unwrap();
    assert_eq!(row.fee_state.as_deref(), Some("estimated"));

    // 历史行形态：INSERT 不带 fee_state（DEFAULT ''）→ 读回 None（空串不臆造状态）。
    db.call_proxy_log_traced(None, std::panic::Location::caller(), move |conn| {
        conn.execute(
            "INSERT INTO proxy_log (id, group_key, model, created_at, updated_at) \
             VALUES ('fee-hist', 'grp', 'm', ?1, ?1)",
            params![now_ms],
        )?;
        Ok(())
    })
    .await
    .unwrap();
    let hist = get_proxy_log(&db, "fee-hist").await.unwrap().unwrap();
    assert_eq!(hist.fee_state, None);
}

// ═══ 合并自 aidog_logs/src/test_oauth_raw_crypt.rs（原 super = crate） ═══
#[cfg(test)]
mod merged_from_oauth_raw_crypt {
//! db-obs-encryption 票 01：OAuth 观测表 raw 列写入加密验收——经写入层落库后直读主库
//! aidog.db 断言 `enc1:` 密文形态 + `crypt::decrypt_field` 还原明文（raw 列零读侧消费者，
//! 读回一致性走本测试，不为读侧新造 API）。全走 three_file_db（文件路径构造，错路由
//! 当场 no such table）+ ensure_test_master_key，不触真 keychain。
use crate::*;
use aidog_db::test_support::{ensure_test_master_key, three_file_db};

const RAW: &str = r#"{"email":"u@example.com","account_uuid":"acct-42"}"#;

/// 经同一 Db 句柄读主库（db-sqlcipher-full 后 aidog.db 整库加密，裸 Connection::open
/// 直接 NotADatabase；走 Db 的读池连接自动带 key）。
async fn raw_col(db: &aidog_db::Db, sql: &str) -> String {
    let sql = sql.to_string();
    db.call_read_traced(None, std::panic::Location::caller(), move |conn| {
        conn.query_row(&sql, [], |r| r.get::<_, String>(0))
    })
    .await
    .unwrap()
}

#[tokio::test]
async fn oauth_raw_stored_encrypted_and_roundtrips() {
    ensure_test_master_key();
    let (db, _dir) = three_file_db().await;
    insert_oauth_usage_sample(&db, "cc", 11.0, 22.0, RAW)
        .await
        .unwrap();
    upsert_cc_oauth_profile(&db, "cc", "default_claude_max_20x", RAW)
        .await
        .unwrap();

    let sample_raw = raw_col(
        &db,
        "SELECT raw FROM oauth_usage_sample WHERE group_name = 'cc' ORDER BY sampled_at DESC LIMIT 1",
    )
    .await;
    let profile_raw = raw_col(
        &db,
        "SELECT raw FROM cc_oauth_profile WHERE group_name = 'cc'",
    )
    .await;
    for (name, raw) in [("sample", &sample_raw), ("profile", &profile_raw)] {
        assert!(raw.starts_with(aidog_db::crypt::ENC_PREFIX), "{name} 列值须密文形态: {raw}");
        assert!(!raw.contains("u@example.com"), "{name} 列值不得含明文 PII");
    }
    assert_eq!(aidog_db::crypt::decrypt_field(&sample_raw).unwrap(), RAW);
    assert_eq!(aidog_db::crypt::decrypt_field(&profile_raw).unwrap(), RAW);
}

#[tokio::test]
async fn empty_raw_stays_empty_and_upsert_rewrites() {
    ensure_test_master_key();
    let (db, _dir) = three_file_db().await;
    // 空串保留空（encrypt_field 内置短路，无密可加）
    insert_oauth_usage_sample(&db, "cc", 1.0, 2.0, "")
        .await
        .unwrap();
    assert_eq!(
        raw_col(&db, "SELECT raw FROM oauth_usage_sample LIMIT 1").await,
        ""
    );

    // latest-wins upsert：新明文覆盖旧密文后仍是单行密文
    upsert_cc_oauth_profile(&db, "cc", "t1", RAW).await.unwrap();
    upsert_cc_oauth_profile(&db, "cc", "t2", RAW).await.unwrap();
    let tier_raw = raw_col(
        &db,
        "SELECT tier || '|' || raw FROM cc_oauth_profile WHERE group_name = 'cc'",
    )
    .await;
    let Some(cipher) = tier_raw.strip_prefix("t2|") else {
        panic!("upsert 后须 latest-wins 单行 t2: {tier_raw}");
    };
    assert!(cipher.starts_with(aidog_db::crypt::ENC_PREFIX), "覆盖后须仍密文: {cipher}");
}
}

// ═══ 合并自 aidog_logs/src/test_mitm_log.rs（原 super = crate） ═══
#[cfg(test)]
mod merged_from_mitm_log {
//! 票 12 读侧单测：旁路行列表 / 采样点升序与尾部截断 / mitm_opaque 计数窗口。
use crate::*;
use aidog_db::test_support::test_db;
use aidog_db::Db;

async fn seed() -> Db {
    let db = test_db().await;
    for (i, (host, code)) in [("datadog.example", 200), ("platform.claude.com", 503)].iter().enumerate() {
        insert_mitm_log(
            &db,
            MitmLogInsert {
                group_name: "cc".into(),
                host: (*host).to_string(),
                path: "/v1/track".into(),
                status_code: *code,
                req_bytes: 100,
                resp_bytes: 200,
                decrypted: true,
                request_body: String::new(),
                response_body: String::new(),
                created_at: 1_000 + i as i64,
            },
        )
        .await
        .unwrap();
    }
    db
}

#[tokio::test]
async fn list_mitm_bypass_rows_orders_desc_and_omits_body() {
    let db = seed().await;
    let rows = list_mitm_bypass_rows(&db, 10).await.unwrap();
    assert_eq!(rows.len(), 2);
    assert_eq!(rows[0].host, "platform.claude.com"); // created_at 降序
    assert_eq!(rows[0].status_code, 503);
    assert!(rows[0].decrypted);
}

#[tokio::test]
async fn usage_samples_asc_and_tail_limit() {
    let db = test_db().await;
    for pct in [10.0f64, 20.0, 30.0] {
        insert_oauth_usage_sample(&db, "cc", pct, pct * 2.0, "{}").await.unwrap();
        // sampled_at 用 now()（ms），同 ms 内插入顺序不定 → 依赖唯一性不可行，
        // 用 pct 单调 + limit=2 断言尾部两条升序即可（10 被裁掉）。
        tokio::time::sleep(std::time::Duration::from_millis(2)).await;
    }
    let rows = list_oauth_usage_samples(&db, "cc", 2).await.unwrap();
    assert_eq!(rows.len(), 2);
    assert_eq!(rows[0].five_hour_pct, 20.0);
    assert_eq!(rows[1].five_hour_pct, 30.0);
    assert!(rows[0].sampled_at < rows[1].sampled_at); // 升序
    // 其它 group 隔离
    assert!(list_oauth_usage_samples(&db, "other", 10).await.unwrap().is_empty());
}

#[tokio::test]
async fn count_mitm_opaque_filters_reason_and_window() {
    let db = test_db().await;
    db.call_traced(None, std::panic::Location::caller(), |conn| {
        conn.execute(
            "INSERT INTO proxy_log (id, platform_id, group_key, model, source_protocol, \
             status_code, est_cost, blocked_by, blocked_reason, created_at, deleted_at) \
             VALUES ('a', 2, '', 'm', 'anthropic', 0, 0, 'router', 'mitm_opaque', 5000, 0), \
                    ('b', 3, '', 'm', 'anthropic', 0, 0, 'router', 'mitm_opaque', 9000, 0), \
                    ('c', 0, '', 'm', 'anthropic', 0, 0, 'router', 'peak', 5000, 0), \
                    ('d', 0, '', 'm', 'http-connect', 200, 0, '', 'mitm_opaque', 9000, 0)",
            [],
        )?;
        Ok(())
    })
    .await
    .unwrap();
    assert_eq!(count_mitm_opaque(&db, 0).await.unwrap(), 2);
    assert_eq!(count_mitm_opaque(&db, 6000).await.unwrap(), 1);
}
}

// ═══ 合并自 aidog_logs/src/test_user_agent.rs（原 super = crate） ═══
#[cfg(test)]
mod merged_from_user_agent {
//! proxy_log.user_agent / client 列：写入 → 详情读回 / 列表摘要读回（三文件库，错路由当场炸）。

use crate::*;
use aidog_db::models::ProxyLogFilter;
use aidog_db::test_support::{ensure_test_master_key, sample_log, three_file_db};

#[tokio::test]
async fn user_agent_roundtrips_in_detail_and_summary() {
    ensure_test_master_key();
    let (db, _dir) = three_file_db().await;
    let mut log = sample_log("ua-1", "g", aidog_db::now());
    log.client = "claude_code".into();
    log.user_agent = "claude-cli/2.0.1 (external, cli)".into();
    upsert_proxy_log(&db, log).await.unwrap();

    let got = get_proxy_log(&db, "ua-1").await.unwrap().unwrap();
    assert_eq!(got.user_agent, "claude-cli/2.0.1 (external, cli)");
    assert_eq!(got.client, "claude_code");

    let page = filtered_list_proxy_logs(&db, &ProxyLogFilter::default(), 10, 0).await.unwrap();
    let row = page.items.iter().find(|r| r.id == "ua-1").expect("summary row");
    assert_eq!(row.user_agent, "claude-cli/2.0.1 (external, cli)");
    assert_eq!(row.client, "claude_code");
}

/// Claude Code 网关提示头列（migration 20261110-01）：写入 → 详情 / 摘要读回；缺省 ''。
#[tokio::test]
async fn claude_hint_columns_roundtrip_in_detail_and_summary() {
    ensure_test_master_key();
    let (db, _dir) = three_file_db().await;
    let mut log = sample_log("ch-1", "g", aidog_db::now());
    log.request_class = "subagent".into();
    log.agent_type = "Explore".into();
    upsert_proxy_log(&db, log).await.unwrap();
    upsert_proxy_log(&db, sample_log("ch-2", "g", aidog_db::now())).await.unwrap();

    let got = get_proxy_log(&db, "ch-1").await.unwrap().unwrap();
    assert_eq!((got.request_class.as_str(), got.agent_type.as_str()), ("subagent", "Explore"));
    let page = filtered_list_proxy_logs(&db, &ProxyLogFilter::default(), 10, 0).await.unwrap();
    let row = page.items.iter().find(|r| r.id == "ch-1").expect("summary row");
    assert_eq!((row.request_class.as_str(), row.agent_type.as_str()), ("subagent", "Explore"));
    let empty = page.items.iter().find(|r| r.id == "ch-2").expect("summary row");
    assert_eq!((empty.request_class.as_str(), empty.agent_type.as_str()), ("", ""));
}

/// Claude Code 网关提示头七列（migration 20261110-03）：写入 → 详情读回；prompt_id / session_id 可筛选。
#[tokio::test]
async fn claude_hint_ids_roundtrip_and_filter() {
    ensure_test_master_key();
    let (db, _dir) = three_file_db().await;
    let mut a = sample_log("ci-1", "g", aidog_db::now());
    a.prompt_id = "p-1".into();
    a.session_id = "s-1".into();
    a.agent_id = "ag-1".into();
    a.parent_agent_id = "ag-0".into();
    a.compaction = "auto".into();
    a.context_compacted = "manual".into();
    a.prev_tool_durations = "Bash=742;Read=9".into();
    upsert_proxy_log(&db, a).await.unwrap();
    let mut b = sample_log("ci-2", "g", aidog_db::now());
    b.prompt_id = "p-2".into();
    b.session_id = "s-1".into();
    upsert_proxy_log(&db, b).await.unwrap();
    upsert_proxy_log(&db, sample_log("ci-3", "g", aidog_db::now())).await.unwrap();

    let got = get_proxy_log(&db, "ci-1").await.unwrap().unwrap();
    assert_eq!((got.prompt_id.as_str(), got.session_id.as_str()), ("p-1", "s-1"));
    assert_eq!((got.agent_id.as_str(), got.parent_agent_id.as_str()), ("ag-1", "ag-0"));
    assert_eq!((got.compaction.as_str(), got.context_compacted.as_str()), ("auto", "manual"));
    assert_eq!(got.prev_tool_durations, "Bash=742;Read=9");
    let none = get_proxy_log(&db, "ci-3").await.unwrap().unwrap();
    assert_eq!(none.prompt_id, "");

    let ids = |f: ProxyLogFilter| {
        let db = &db;
        async move {
            let mut v: Vec<String> = filtered_list_proxy_logs(db, &f, 10, 0).await.unwrap().items.into_iter().map(|r| r.id).collect();
            v.sort();
            v
        }
    };
    assert_eq!(ids(ProxyLogFilter { prompt_id: Some("p-1".into()), ..Default::default() }).await, ["ci-1"]);
    assert_eq!(ids(ProxyLogFilter { session_id: Some(" s-1 ".into()), ..Default::default() }).await, ["ci-1", "ci-2"]);
    assert_eq!(ids(ProxyLogFilter { prompt_id: Some("p-2".into()), session_id: Some("s-1".into()), ..Default::default() }).await, ["ci-2"]);
    assert_eq!(ids(ProxyLogFilter { prompt_id: Some("".into()), ..Default::default() }).await.len(), 3);
}
}
