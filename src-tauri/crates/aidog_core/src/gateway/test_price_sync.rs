//! registry 灌种覆盖：首种全量、幂等空转、prune 上一版残留行、种后计费走镜像表。
use super::*;
use aidog_db::test_support::test_db;

#[tokio::test]
async fn seed_fresh_db_fills_all_bundled_rows() {
    // seed_registry_from_bundled 会刷新进程级 presets 缓存：持锁与其他读方互斥。
    let _cache = aidog_db::test_support::PRESET_CACHE_LOCK.lock().await;
    let db = test_db().await;
    let r = seed_registry_from_bundled(&db).await.unwrap();
    let want_platforms = aidog_db::registry::bundled_platform_files().len() as u32;
    let want_models = aidog_db::registry::bundled_model_files().len() as u32;
    assert_eq!(r.added, want_platforms + want_models, "首种全为 added");
    assert_eq!(r.failed, 0, "内置文件必须全部解析成功: {:?}", r.failures);
    let entries = aidog_db::select_model_entries(&db, None).await.unwrap();
    assert_eq!(entries.len() as u32, want_models);
}

#[tokio::test]
async fn seed_is_idempotent_second_run_no_writes() {
    // seed_registry_from_bundled 会刷新进程级 presets 缓存：持锁与其他读方互斥。
    let _cache = aidog_db::test_support::PRESET_CACHE_LOCK.lock().await;
    let db = test_db().await;
    seed_registry_from_bundled(&db).await.unwrap();
    let r2 = seed_registry_from_bundled(&db).await.unwrap();
    assert_eq!(r2.added, 0, "二次种不得新增");
    assert_eq!(r2.updated, 0, "二次种不得改写");
    assert_eq!(r2.unchanged, r2.total, "全部 unchanged");
}

#[tokio::test]
async fn seed_prunes_stale_rows_from_older_binary() {
    // seed_registry_from_bundled 会刷新进程级 presets 缓存：持锁与其他读方互斥。
    let _cache = aidog_db::test_support::PRESET_CACHE_LOCK.lock().await;
    let db = test_db().await;
    seed_registry_from_bundled(&db).await.unwrap();
    // 模拟上一版二进制残留：塞一行不在内置清单的镜像行
    let stale = ModelEntry {
        platform_code: "stale_platform".into(),
        model_id: "stale-model".into(),
        display_name: "stale-model".into(),
        canonical_model: "stale-model".into(),
        family: "stale".into(),
        version: String::new(),
        predecessor: String::new(),
        capabilities: vec!["text".into()],
        builtin_tools_excluded: vec![],
        max_input_tokens: None,
        max_output_tokens: None,
        context_window: None,
        official: false,
        price_data: r#"{"model_id":"stale-model"}"#.into(),
        updated_at: 0,
    };
    let write_failures = aidog_db::upsert_model_entries_best_effort(&db, vec![stale]).await.unwrap().1;
    assert!(write_failures.is_empty(), "写入残留行失败: {write_failures:?}");

    let r = seed_registry_from_bundled(&db).await.unwrap();
    assert_eq!(r.added, 0);
    assert_eq!(r.updated, 0);
    let entries = aidog_db::select_model_entries(&db, None).await.unwrap();
    assert!(
        entries.iter().all(|e| e.platform_code != "stale_platform"),
        "残留行必须被 prune"
    );
}

/// 编译期 registry 已空：用户已有平台所用 code 的旧 bundled 行经灌种保留，计费仍命中 model_entry。
#[tokio::test]
async fn seeded_rows_of_in_use_code_feed_resolve_price() {
    // seed_registry_from_bundled 会刷新进程级 presets 缓存：持锁与其他读方互斥。
    let _cache = aidog_db::test_support::PRESET_CACHE_LOCK.lock().await;
    let db = test_db().await;
    aidog_db::test_support::seed_package_rows(&db, &["anthropic"]).await;
    aidog_db::create_platform(&db, aidog_db::test_support::sample_platform("in-use-anthropic")).await.unwrap();
    seed_registry_from_bundled(&db).await.unwrap();
    let settings = get_sync_settings(&db).await;
    let r = aidog_db::resolve_price(
        &db,
        "anthropic",
        "claude-opus-4-6",
        settings.fallback_input_price,
        settings.fallback_output_price,
        0,
        0,
        false,
    )
    .await
    .unwrap();
    assert_eq!(r.price.source, "model_entry");
    assert!(r.price.input_cost_per_token > 0.0);
}

/// #264 验收 2/3：独立临时库（three_file_db）验证灌种不触碰外装行——同键外装行的
/// source 标签与数据原样保留，断言落到「写后重开 DB 读回」级别。
#[tokio::test]
async fn seed_preserves_external_rows_across_reopen() {
    // seed_registry_from_bundled 会刷新进程级 presets 缓存：持锁与其他读方互斥。
    let _cache = aidog_db::test_support::PRESET_CACHE_LOCK.lock().await;
    use aidog_db::test_support::{raw_count, raw_execute, three_file_db};
    let (db, dir) = three_file_db().await;
    aidog_db::test_support::seed_package_rows(&db, &["anthropic"]).await;
    raw_execute(
        &db,
        "UPDATE model_entry SET source = 'sideload', price_data = '{\"override\":1}'
         WHERE platform_code = 'anthropic' AND model_id = 'claude-opus-4-6'",
    )
    .await;
    raw_execute(
        &db,
        "UPDATE platform_preset SET source = 'official_catalog', preset_data = '{\"override\":1}'
         WHERE code = 'anthropic'",
    )
    .await;

    // 塞一行不在内置清单的 bundled 行打破「戳+行数匹配」快速路径，强制走慢路径 diff
    // （快速路径会整体跳过，测不到灌种对外装行的保护）。
    raw_execute(
        &db,
        "INSERT INTO model_entry (platform_code, model_id, source, price_data)
         VALUES ('zz-stale', 's-1', 'bundled', '{}')",
    )
    .await;
    // 重复灌种（重复启动）：外装行数据与来源标签必须原样。
    let r2 = seed_registry_from_bundled(&db).await.unwrap();
    assert_eq!(r2.failed, 0, "{:?}", r2.failures);
    assert_eq!(
        raw_count(
            &db,
            "SELECT COUNT(*) FROM model_entry WHERE platform_code = 'anthropic'
             AND model_id = 'claude-opus-4-6' AND source = 'sideload'
             AND price_data = '{\"override\":1}'"
        )
        .await,
        1,
        "灌种不得改写同键外装 model 行"
    );
    assert_eq!(
        raw_count(
            &db,
            "SELECT COUNT(*) FROM platform_preset WHERE code = 'anthropic'
             AND source = 'official_catalog' AND preset_data = '{\"override\":1}'"
        )
        .await,
        1,
        "灌种不得改写同键外装 preset 行"
    );

    drop(db);
    let db2 = aidog_db::Db::new(dir.path().join("aidog.db").to_str().unwrap())
        .await
        .expect("reopen");
    aidog_db::schema::init_tables_raw(&db2, std::sync::Arc::new(|_conn, _map| Ok(())))
        .await
        .expect("rerun migrations on existing db");
    assert_eq!(
        raw_count(
            &db2,
            "SELECT COUNT(*) FROM model_entry WHERE platform_code = 'anthropic'
             AND model_id = 'claude-opus-4-6' AND source = 'sideload'
             AND price_data = '{\"override\":1}'"
        )
        .await,
        1,
        "外装行跨重开存活且来源可区分"
    );
}

/// #264 验收 4：卸载插件来源后删除该来源的镜像行（编译期 registry 已空，没有 bundled 真值可恢复）；
/// 其它来源行不碰；函数直调即生效；重开库后结果持久。
#[tokio::test]
async fn restore_after_uninstall_removes_only_the_plugin_source_rows() {
    // seed_registry_from_bundled 会刷新进程级 presets 缓存：持锁与其他读方互斥。
    let _cache = aidog_db::test_support::PRESET_CACHE_LOCK.lock().await;
    use aidog_db::test_support::{raw_count, raw_execute, three_file_db};
    let (db, dir) = three_file_db().await;
    aidog_db::test_support::seed_package_rows(&db, &["anthropic"]).await;
    raw_execute(
        &db,
        "UPDATE model_entry SET source = 'sideload', price_data = '{\"override\":1}'
         WHERE platform_code = 'anthropic' AND model_id = 'claude-opus-4-6'",
    )
    .await;
    raw_execute(
        &db,
        "INSERT INTO model_entry (platform_code, model_id, source, price_data)
         VALUES ('plugin-x', 'p-1', 'sideload', '{}')",
    )
    .await;
    raw_execute(
        &db,
        "UPDATE platform_preset SET source = 'official_catalog', preset_data = '{\"override\":1}'
         WHERE code = 'anthropic'",
    )
    .await;
    raw_execute(
        &db,
        "INSERT INTO platform_preset (code, preset_data, source)
         VALUES ('plugin-x', '{}', 'sideload')",
    )
    .await;

    let removed = restore_bundled_after_uninstall(&db, "sideload").await.unwrap();
    assert!(removed >= 2, "sideload 行应被删（覆盖行 + 纯外装行）: {removed}");
    assert_eq!(
        raw_count(&db, "SELECT COUNT(*) FROM model_entry WHERE source = 'sideload'").await,
        0,
        "卸载来源的 model 行清除"
    );
    assert_eq!(
        raw_count(
            &db,
            "SELECT COUNT(*) FROM platform_preset WHERE code = 'anthropic'
             AND source = 'official_catalog'"
        )
        .await,
        1,
        "其它来源行不被卸载恢复触碰"
    );

    drop(db);
    let db2 = aidog_db::Db::new(dir.path().join("aidog.db").to_str().unwrap())
        .await
        .expect("reopen");
    aidog_db::schema::init_tables_raw(&db2, std::sync::Arc::new(|_conn, _map| Ok(())))
        .await
        .expect("rerun migrations on existing db");
    assert_eq!(
        raw_count(&db2, "SELECT COUNT(*) FROM model_entry WHERE source = 'sideload'").await,
        0,
        "删除结果跨重开持久"
    );
}
