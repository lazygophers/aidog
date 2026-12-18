//! 插件包登记读写测试（#259）：安装落库、升级清理、sideload 键集。

#![cfg(test)]
use super::*;
use crate::models::ModelEntry;
use crate::test_support::test_db;

fn pkg_row(id: &str, version: &str) -> PluginPackageRow {
    PluginPackageRow {
        id: id.to_string(),
        version: version.to_string(),
        official: true,
        trusted_author_fp: String::new(),
        manifest_json: format!(r#"{{"id":"{id}","version":"{version}"}}"#),
        installed_at: 1000,
        updated_at: 1000,
        install_source: "sideload".into(),
        enabled: true,
    }
}

fn entry(package_id: &str, entry_id: &str, kind: &str, code: &str) -> PluginEntryRow {
    PluginEntryRow {
        package_id: package_id.to_string(),
        entry_id: entry_id.to_string(),
        kind: kind.to_string(),
        status: if kind == "platform" {
            "active"
        } else {
            "registered"
        }
        .to_string(),
        code: code.to_string(),
        r#type: if kind == "middleware" {
            "example.logger"
        } else {
            ""
        }
        .to_string(),
        config_json: "{}".to_string(),
    }
}

fn model(platform: &str, model_id: &str) -> ModelEntry {
    ModelEntry {
        platform_code: platform.to_string(),
        model_id: model_id.to_string(),
        display_name: String::new(),
        canonical_model: model_id.to_string(),
        family: "glm".to_string(),
        version: "4.6".to_string(),
        predecessor: String::new(),
        capabilities: vec!["text".to_string()],
        builtin_tools_excluded: vec![],
        max_input_tokens: Some(131072),
        max_output_tokens: Some(32768),
        context_window: Some(131072),
        official: true,
        price_data: format!(r#"{{"model_id":"{model_id}","price":{{"input":1.0,"output":2.0}}}}"#),
        updated_at: 0,
    }
}

fn install(id: &str, codes: &[&str], middleware: bool) -> PluginPackageInstall {
    let mut entries = Vec::new();
    let mut presets = Vec::new();
    let mut models = Vec::new();
    for (i, code) in codes.iter().enumerate() {
        entries.push(entry(id, &format!("e{i}"), "platform", code));
        presets.push((
            code.to_string(),
            format!(r#"{{"name":{{"zh-Hans":"{code}"}},"endpoints":[]}}"#),
        ));
        models.push(model(code, "glm-4.6"));
    }
    if middleware {
        entries.push(entry(id, "mw", "middleware", ""));
    }
    PluginPackageInstall {
        package: pkg_row(id, "1.0.0"),
        entries,
        presets,
        models,
    }
}

#[tokio::test]
async fn plugin_rules_transaction_and_crud() {
    let db = test_db().await;
    let template = list_middleware_rules(&db).await.unwrap().into_iter().next().unwrap();
    let mut rule = serde_json::to_value(&template).unwrap();
    rule["id"] = serde_json::json!("stable");
    rule["name"] = serde_json::json!("plugin rule");
    rule["is_builtin"] = serde_json::json!(false);
    let mut package = install("rules-test", &[], false);
    let mut e = entry("rules-test", "rules", "middleware", "");
    e.r#type = "rules".into();
    e.config_json = serde_json::json!({"rules": [rule.clone()]}).to_string();
    assert!(validate_plugin_middleware_rules_config(&e.config_json).is_ok());
    assert!(validate_plugin_middleware_rules_config(&serde_json::json!({"rules": [rule.clone(), rule]}).to_string()).is_err());
    assert!(validate_plugin_middleware_rules_config("{}").is_err());
    package.entries.push(e.clone());
    install_plugin_package(&db, package).await.unwrap();
    let installed = list_middleware_rules(&db).await.unwrap().into_iter().find(|r| r.name == "plugin rule").unwrap();
    assert!(is_plugin_middleware_rule(&db, installed.id).await.unwrap());
    assert!(!is_plugin_middleware_rule(&db, template.id).await.unwrap());
    let mut update: crate::models::UpdateMiddlewareRule = serde_json::from_value(serde_json::to_value(&installed).unwrap()).unwrap();
    update.enabled = false;
    update_middleware_rule(&db, update.clone()).await.unwrap();
    update.name = "changed".into();
    assert!(update_middleware_rule(&db, update).await.is_err());
    assert!(delete_middleware_rule(&db, installed.id).await.is_err());
    assert!(reset_middleware_rule_to_builtin(&db, installed.id).await.is_err());
    let mut upgrade = install("rules-test", &[], false);
    upgrade.entries.push(e.clone());
    install_plugin_package(&db, upgrade).await.unwrap();
    let upgraded = list_middleware_rules(&db).await.unwrap().into_iter().find(|r| r.id == installed.id).unwrap();
    assert!(!upgraded.enabled);
    set_plugin_package_enabled(&db, "rules-test".into(), false).await.unwrap();
    assert!(!list_middleware_rules(&db).await.unwrap().iter().any(|r| r.id == installed.id));
    set_plugin_package_enabled(&db, "rules-test".into(), true).await.unwrap();
    assert!(!list_middleware_rules(&db).await.unwrap().into_iter().find(|r| r.id == installed.id).unwrap().enabled);
    let mut invalid = install("rules-test", &[], false);
    e.config_json = "{}".into();
    invalid.entries.push(e);
    assert!(install_plugin_package(&db, invalid).await.is_err());
    assert!(list_middleware_rules(&db).await.unwrap().iter().any(|r| r.id == installed.id));
    uninstall_plugin_package(&db, "rules-test".into()).await.unwrap();
    assert!(!list_middleware_rules(&db).await.unwrap().iter().any(|r| r.id == installed.id));
}

#[tokio::test]
async fn builtin_rule_packages_keep_legacy_toggle_and_user_edits() {
    let (db, _dir) = crate::test_support::three_file_db().await;
    let rules = list_middleware_rules(&db).await.unwrap();
    let mut legacy = rules.into_iter().filter(|rule| rule.is_builtin && rule.enabled);
    let disabled = legacy.next().unwrap();
    let edited = legacy.next().unwrap();
    for rule in [&disabled, &edited] {
        let mut update: crate::models::UpdateMiddlewareRule =
            serde_json::from_value(serde_json::to_value(rule).unwrap()).unwrap();
        if rule.id == disabled.id {
            update.enabled = false;
        } else {
            update.description = "user description".into();
        }
        update_middleware_rule(&db, update).await.unwrap();
    }

    let mut package = install("builtin-rules-test", &[], false);
    package.package.official = true;
    let mut entry = entry("builtin-rules-test", "rules", "middleware", "");
    entry.r#type = "rules".into();
    let sources: Vec<_> = [(&disabled, "disabled"), (&edited, "edited")].into_iter()
        .map(|(rule, key)| {
            let mut value = serde_json::to_value(rule).unwrap();
            value["id"] = serde_json::json!(key);
            value
        }).collect();
    entry.config_json = serde_json::json!({"rules": sources}).to_string();
    package.entries.push(entry);
    install_plugin_package_with_source(&db, package, "builtin").await.unwrap();

    let rules = list_middleware_rules(&db).await.unwrap();
    let adopted = rules.iter().find(|rule| rule.id == disabled.id).unwrap();
    assert!(adopted.is_plugin && !adopted.enabled);
    let custom = rules.iter().find(|rule| rule.id == edited.id).unwrap();
    assert!(!custom.is_plugin && custom.enabled);
    assert_eq!(custom.description, "user description");
    assert!(rules.iter().any(|rule| rule.name == edited.name && rule.is_plugin && !rule.enabled));
}

#[tokio::test]
async fn install_source_tracks_install_and_failed_transaction() {
    let (db, _dir) = crate::test_support::three_file_db().await;
    db.call_traced(None, std::panic::Location::caller(), |conn| {
        conn.execute("INSERT INTO plugin_package (id, official) VALUES ('legacy', 1)", [])
    }).await.unwrap();
    assert_eq!(plugin_package_install_source(&db, "legacy".into()).await.unwrap().as_deref(), Some("unknown"));
    install_plugin_package_with_source(&db, install("sample", &["sample/demo"], false), "official_catalog").await.unwrap();
    assert_eq!(plugin_package_install_source(&db, "sample".into()).await.unwrap().as_deref(), Some("official_catalog"));
    let mut invalid = install("sample", &["sample/demo"], false);
    invalid.entries.push(invalid.entries[0].clone());
    assert!(install_plugin_package_with_source(&db, invalid, "sideload").await.is_err());
    assert_eq!(plugin_package_install_source(&db, "sample".into()).await.unwrap().as_deref(), Some("official_catalog"));
    let old_identity = plugin_package_install_identity(&db, "sample".into()).await.unwrap().unwrap();
    install_plugin_package(&db, install("sample", &["sample/demo"], false)).await.unwrap();
    let new_identity = plugin_package_install_identity(&db, "sample".into()).await.unwrap().unwrap();
    assert_ne!(old_identity.2, new_identity.2);
    assert_eq!(plugin_package_install_source(&db, "sample".into()).await.unwrap().as_deref(), Some("sideload"));
    uninstall_plugin_package(&db, "sample".into()).await.unwrap();
    install_plugin_package_with_source(&db, install("sample", &["sample/demo"], false), "official_catalog").await.unwrap();
    let reinstalled = plugin_package_install_identity(&db, "sample".into()).await.unwrap().unwrap();
    assert_eq!(old_identity.0, reinstalled.0);
    assert_eq!(old_identity.1, reinstalled.1);
    assert_ne!(old_identity.2, reinstalled.2);
}

#[tokio::test]
async fn active_manifest_requires_enabled_package() {
    let (db, _dir) = crate::test_support::three_file_db().await;
    install_plugin_package(&db, install("sample", &["sample/demo"], false)).await.unwrap();
    assert!(active_plugin_manifest(&db, "sample/demo".into()).await.unwrap().is_some());
    db.call_traced(None, std::panic::Location::caller(), |conn| {
        conn.execute("UPDATE plugin_package SET enabled = 0 WHERE id = 'sample'", [])
    }).await.unwrap();
    assert!(active_plugin_manifest(&db, "sample/demo".into()).await.unwrap().is_none());
}

#[tokio::test]
async fn active_manifest_reads_one_consistent_snapshot_during_updates() {
    let (db, _dir) = crate::test_support::three_file_db().await;
    install_plugin_package(&db, install("sample", &["sample/demo"], false)).await.unwrap();
    db.call_traced(None, std::panic::Location::caller(), |conn| {
        conn.execute_batch("BEGIN; UPDATE plugin_entry SET entry_id='one' WHERE package_id='sample'; UPDATE plugin_package SET manifest_json='{\"version\":\"one\"}' WHERE id='sample'; COMMIT;")
    }).await.unwrap();
    let writer = db.clone();
    let task = tokio::spawn(async move {
        for i in 0..50 {
            let version = if i % 2 == 0 { "two" } else { "one" };
            writer.call_traced(None, std::panic::Location::caller(), move |conn| {
                let tx = conn.transaction()?;
                tx.execute("UPDATE plugin_entry SET entry_id=?1 WHERE package_id='sample'", [version])?;
                tx.execute("UPDATE plugin_package SET manifest_json=?1 WHERE id='sample'", [format!("{{\"version\":\"{version}\"}}")])?;
                tx.commit()
            }).await.unwrap();
        }
    });
    for _ in 0..100 {
        let (entry_id, json) = active_plugin_manifest(&db, "sample/demo".into()).await.unwrap().unwrap();
        let manifest: serde_json::Value = serde_json::from_str(&json).unwrap();
        assert_eq!(manifest["version"], entry_id);
    }
    task.await.unwrap();
}

#[tokio::test]
async fn concurrent_install_rejects_duplicate_platform_owner() {
    let (db, _dir) = crate::test_support::three_file_db().await;
    let (first, second) = tokio::join!(
        install_plugin_package(&db, install("first", &["shared"], false)),
        install_plugin_package(&db, install("second", &["shared"], false))
    );
    assert_ne!(first.is_ok(), second.is_ok());
    assert_eq!(list_plugin_packages(&db).await.unwrap().len(), 1);
}

#[tokio::test]
async fn uninstall_removes_only_target_package_mirrors() {
    let (db, _dir) = crate::test_support::three_file_db().await;
    install_plugin_package(&db, install("target", &["target/a", "target/b"], true))
        .await
        .unwrap();
    install_plugin_package(&db, install("other", &["other/a", "other/b"], false))
        .await
        .unwrap();

    uninstall_plugin_package(&db, "target".into())
        .await
        .unwrap();

    let packages = list_plugin_packages(&db).await.unwrap();
    assert_eq!(packages.len(), 1);
    assert_eq!(packages[0].id, "other");
    assert!(plugin_entries_of(&db, "target".into())
        .await
        .unwrap()
        .is_empty());
    let codes = sideload_preset_codes(&db).await.unwrap();
    assert_eq!(codes.len(), 2);
    assert!(codes.contains(&"other/a".to_string()));
    assert!(codes.contains(&"other/b".to_string()));
    let keys = sideload_model_keys(&db).await.unwrap();
    assert_eq!(keys.len(), 2);
    assert!(keys.iter().all(|(code, _)| code.starts_with("other/")));
}

#[tokio::test]
async fn uninstall_removes_overriding_rows_and_preserves_references() {
    // 编译期 registry 已空：卸载覆盖包后没有 bundled 行可恢复，镜像行随包删除；用户平台与分组引用原样保留。
    let (db, _dir) = crate::test_support::three_file_db().await;
    let mut input = install("target", &["kimi", "target/b"], false);
    input.models[0] = model("kimi", "kimi-k3");
    install_plugin_package(&db, input).await.unwrap();
    db.call_platform_traced(None, std::panic::Location::caller(), |conn| {
        conn.execute(
            "INSERT INTO platform (id, name, platform_type) VALUES (42, 'keep', '\"kimi\"')",
            [],
        )?;
        conn.execute("INSERT INTO \"group\" (id, name) VALUES (13, 'demo group')", [])?;
        conn.execute(
            "INSERT INTO group_platform (group_id, platform_id) VALUES (13, 42)",
            [],
        )?;
        Ok(())
    })
    .await
    .unwrap();

    let impact = plugin_uninstall_impact(&db, "target".into()).await.unwrap();
    assert!(impact.contains(&("kimi".to_string(), vec!["demo group".to_string()])));
    assert!(impact.contains(&("target/b".to_string(), vec![])));
    uninstall_plugin_package(&db, "target".into())
        .await
        .unwrap();
    let models = crate::test_support::raw_count(&db, "SELECT count(*) FROM model_entry WHERE platform_code = 'kimi'").await;
    assert_eq!(models, 0);
    let preset = crate::test_support::raw_count(&db, "SELECT count(*) FROM platform_preset WHERE code = 'kimi'").await;
    assert_eq!(preset, 0);
    let refs: (i64, i64) = db
        .call_read_platform_traced(None, std::panic::Location::caller(), |conn| {
            Ok((
                conn.query_row(
                    "SELECT count(*) FROM platform WHERE id = 42 AND name = 'keep'",
                    [],
                    |r| r.get(0),
                )?,
                conn.query_row(
                    "SELECT count(*) FROM group_platform WHERE group_id = 13 AND platform_id = 42",
                    [],
                    |r| r.get(0),
                )?,
            ))
        })
        .await
        .unwrap();
    assert_eq!(refs, (1, 1));
}

#[tokio::test]
async fn reinstall_after_uninstall_restores_mirrors_and_entries() {
    let (db, _dir) = crate::test_support::three_file_db().await;
    install_plugin_package(&db, install("rt", &["rt/a"], false))
        .await
        .unwrap();
    uninstall_plugin_package(&db, "rt".into()).await.unwrap();
    assert!(sideload_preset_codes(&db).await.unwrap().is_empty());
    assert!(plugin_entries_of(&db, "rt".into()).await.unwrap().is_empty());

    // 同 code 重装（原引用继续使用的形态）：镜像行与条目全部回来。
    install_plugin_package(&db, install("rt", &["rt/a"], false))
        .await
        .unwrap();
    assert_eq!(
        sideload_preset_codes(&db).await.unwrap(),
        vec!["rt/a".to_string()]
    );
    let keys = sideload_model_keys(&db).await.unwrap();
    assert_eq!(keys, vec![("rt/a".to_string(), "glm-4.6".to_string())]);
    let entries = plugin_entries_of(&db, "rt".into()).await.unwrap();
    assert_eq!(entries.len(), 1);
    assert_eq!(entries[0].code, "rt/a");
    assert_eq!(entries[0].status, "active");
}

#[tokio::test]
async fn install_writes_package_entries_and_mirror_rows() {
    let db = test_db().await;
    install_plugin_package(&db, install("acme", &["acme", "acme_pro"], true))
        .await
        .expect("install");

    let pkgs = list_plugin_packages(&db).await.unwrap();
    assert_eq!(pkgs.len(), 1);
    assert_eq!(pkgs[0].id, "acme");
    assert!(pkgs[0].official);

    let entries = plugin_entries_of(&db, "acme".into()).await.unwrap();
    assert_eq!(entries.len(), 3);
    let mw = entries
        .iter()
        .find(|e| e.kind == "middleware")
        .expect("mw row");
    assert_eq!(mw.status, "registered");
    let plat = entries.iter().find(|e| e.code == "acme").expect("plat row");
    assert_eq!(plat.status, "active");

    let codes = sideload_preset_codes(&db).await.unwrap();
    assert!(codes.contains(&"acme".to_string()) && codes.contains(&"acme_pro".to_string()));
    let keys = sideload_model_keys(&db).await.unwrap();
    assert_eq!(keys.len(), 2);
}

#[tokio::test]
async fn upgrade_prunes_removed_codes_and_replaces_entries() {
    let db = test_db().await;
    install_plugin_package(&db, install("acme", &["acme", "acme_pro"], false))
        .await
        .expect("install v1");

    // v2：只剩 acme。
    install_plugin_package(&db, install("acme", &["acme"], false))
        .await
        .expect("install v2");

    let codes = sideload_preset_codes(&db).await.unwrap();
    assert!(codes.contains(&"acme".to_string()));
    assert!(
        !codes.contains(&"acme_pro".to_string()),
        "removed code pruned: {codes:?}"
    );
    let keys = sideload_model_keys(&db).await.unwrap();
    assert_eq!(keys.len(), 1);
    let entries = plugin_entries_of(&db, "acme".into()).await.unwrap();
    assert_eq!(entries.len(), 1);
}

#[tokio::test]
async fn mirror_rows_carry_sideload_source() {
    let db = test_db().await;
    install_plugin_package(&db, install("acme", &["acme/models"], false))
        .await
        .expect("install");

    let source: String = db
        .call_read_traced(None, std::panic::Location::caller(), |conn| {
            conn.query_row(
                "SELECT source FROM platform_preset WHERE code = 'acme/models'",
                [],
                |r| r.get(0),
            )
        })
        .await
        .unwrap();
    assert_eq!(source, "sideload");
}

#[tokio::test]
async fn list_plugin_entries_spans_packages() {
    let db = test_db().await;
    install_plugin_package(&db, install("other", &["other"], false))
        .await
        .unwrap();
    install_plugin_package(&db, install("acme", &["acme/models"], false))
        .await
        .unwrap();
    let all = list_plugin_entries(&db).await.unwrap();
    assert_eq!(all.len(), 2);
}

// ── #273 侧载信任：受信作者 CRUD + 包行作者指纹列 ──

#[tokio::test]
async fn trusted_author_crud_roundtrip() {
    let db = test_db().await;
    upsert_trusted_author(
        &db,
        TrustedAuthorRow {
            fingerprint: "fp0000000000000a".into(),
            alias: "作者甲".into(),
            pubkey_b64: "QUFB".into(),
            added_at: 1,
        },
    )
    .await
    .unwrap();
    // 同指纹重导：覆盖别名，不新增行。
    upsert_trusted_author(
        &db,
        TrustedAuthorRow {
            fingerprint: "fp0000000000000a".into(),
            alias: "作者甲改".into(),
            pubkey_b64: "QUFB".into(),
            added_at: 2,
        },
    )
    .await
    .unwrap();
    let all = list_trusted_authors(&db).await.unwrap();
    assert_eq!(all.len(), 1);
    assert_eq!(all[0].alias, "作者甲改");
    assert_eq!(all[0].added_at, 2);

    upsert_trusted_author(
        &db,
        TrustedAuthorRow {
            fingerprint: "fp0000000000000b".into(),
            alias: "作者乙".into(),
            pubkey_b64: "QkJS".into(),
            added_at: 3,
        },
    )
    .await
    .unwrap();
    assert_eq!(list_trusted_authors(&db).await.unwrap().len(), 2);

    remove_trusted_author(&db, "fp0000000000000a".into()).await.unwrap();
    let rest = list_trusted_authors(&db).await.unwrap();
    assert_eq!(rest.len(), 1);
    assert_eq!(rest[0].fingerprint, "fp0000000000000b");
}

#[tokio::test]
async fn package_row_persists_trusted_author_fp() {
    let db = test_db().await;
    let mut row = pkg_row("acme", "1.0.0");
    row.official = false;
    row.trusted_author_fp = "fp0000000000000c".into();
    install_plugin_package(
        &db,
        PluginPackageInstall {
            package: row,
            entries: vec![],
            presets: vec![],
            models: vec![],
        },
    )
    .await
    .unwrap();
    let all = list_plugin_packages(&db).await.unwrap();
    assert_eq!(all.len(), 1);
    assert!(!all[0].official);
    assert_eq!(all[0].trusted_author_fp, "fp0000000000000c");
}

#[tokio::test]
async fn package_toggle_persists_and_upgrade_preserves_it() {
    let db = test_db().await;
    install_plugin_package(&db, install("acme", &["acmeplat"], false))
        .await
        .unwrap();
    // 缺省启用。
    let all = list_plugin_packages(&db).await.unwrap();
    assert!(all[0].enabled);

    // 停用持久化 + 停用 code 进 disabled 集。
    set_plugin_package_enabled(&db, "acme".into(), false).await.unwrap();
    let all = list_plugin_packages(&db).await.unwrap();
    assert!(!all[0].enabled);
    assert_eq!(
        disabled_package_platform_codes(&db).await.unwrap(),
        vec!["acmeplat".to_string()]
    );

    // 添加入口隐藏停用平台，共享运行时元数据仍须保留。
    let visible = crate::model_entry::presets_doc_value(&db).await.unwrap();
    let runtime = crate::model_entry::presets_doc_value_inner(&db, false).await.unwrap();
    assert!(visible["protocols"].get("acmeplat").is_none());
    assert!(runtime["protocols"].get("acmeplat").is_some());
    let snapshot = crate::model_entry::model_info_snapshot(&db).await.unwrap();
    assert!(!snapshot.platforms.iter().any(|p| p.code == "acmeplat"));
    assert!(!snapshot.pricing_only.iter().any(|code| code == "acmeplat"));
    assert!(!snapshot.groups.iter().any(|group| group.entries.iter().any(|entry| entry.platform_code == "acmeplat")));

    // 同 id 重装（升级）不复活用户停用选择。
    install_plugin_package(&db, install("acme", &["acmeplat"], false))
        .await
        .unwrap();
    let all = list_plugin_packages(&db).await.unwrap();
    assert!(!all[0].enabled);

    // 重新启用后 disabled 集清空；不存在的包报错。
    set_plugin_package_enabled(&db, "acme".into(), true).await.unwrap();
    assert!(disabled_package_platform_codes(&db).await.unwrap().is_empty());
    assert!(set_plugin_package_enabled(&db, "nope".into(), false).await.is_err());
}

// ── #267 审查 B2：安装后平台行写入（platform.db split 路由 + 幂等）──

/// three_file_db 落盘重开：call_platform_traced 写 platform.db 后重开库读回，
/// platform_type 原始带前缀 code 原文可读回（不经 Protocol 往返）。
#[tokio::test]
async fn plugin_platform_row_written_and_raw_type_read_back() {
    let (db, dir) = crate::test_support::three_file_db().await;
    let code = "myplug-1/myplat";
    let created = create_plugin_platform_row(
        &db,
        PluginPlatformSeed {
            code: code.into(),
            name: "我的插件平台".into(),
            quota_contract: false,
            endpoints_json: r#"[{"protocol":"openai","base_url":"https://x.example/v1"}]"#.into(),
        },
    )
    .await
    .expect("create row");
    assert!(created);
    drop(db);
    // 写后重开 DB 读回（db-pool-routing.md：内存库证不了 split 路由，须文件库重开验证）。
    let path = dir.path().join("aidog.db");
    let db2 = Db::new(path.to_str().expect("utf8 path"))
        .await
        .expect("reopen db");
    let caller = std::panic::Location::caller();
    let (raw, name, endpoints): (String, String, String) = db2
        .call_read_platform_traced(None, caller, |conn| {
            conn.query_row(
                "SELECT platform_type, name, endpoints FROM platform WHERE platform_type LIKE 'myplug-1/%'",
                [],
                |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?)),
            )
        })
        .await
        .expect("read back");
    assert_eq!(raw, code);
    assert_eq!(crate::decode_platform_type(raw.clone()), code);
    assert_eq!(crate::models::Protocol::from_db_str(&raw), crate::models::Protocol::Unknown);
    assert_eq!(name, "我的插件平台");
    assert!(endpoints.contains("https://x.example/v1"));
}

/// 幂等：重复安装（同 code 再建行）跳过，不覆盖用户改过的配置。
#[tokio::test]
async fn plugin_platform_row_idempotent_skips_existing() {
    let (db, _dir) = crate::test_support::three_file_db().await;
    let seed = |name: &str| PluginPlatformSeed {
        code: "myplug-1/myplat".into(),
        name: name.into(),
        quota_contract: false,
        endpoints_json: "[]".into(),
    };
    assert!(create_plugin_platform_row(&db, seed("first")).await.expect("first"));
    // 用户改名（模拟用户改过配置）。
    let caller = std::panic::Location::caller();
    db.call_platform_traced(None, caller, |conn| {
        conn.execute("UPDATE platform SET name = '用户改名'", [])
    })
    .await
    .expect("rename");
    let again = create_plugin_platform_row(&db, seed("second")).await.expect("second");
    assert!(!again);
    let (count, name): (i64, String) = db
        .call_read_platform_traced(None, std::panic::Location::caller(), |conn| {
            conn.query_row(
                "SELECT COUNT(*), COALESCE(MAX(name), '') FROM platform WHERE platform_type = 'myplug-1/myplat'",
                [],
                |r| Ok((r.get(0)?, r.get(1)?)),
            )
        })
        .await
        .expect("read");
    assert_eq!((count, name.as_str()), (1, "用户改名"));
}

/// #267 审查 B1 行为 6：update_platform 不改类型（platform_type=None）时保留数据库
/// 原始 platform_type 列（插件平台带前缀 code 原文不动，不被 JSON 化的 Unknown 覆盖）。
#[tokio::test]
async fn update_platform_without_type_change_preserves_raw_type() {
    let (db, dir) = crate::test_support::three_file_db().await;
    let code = "myplug-1/myplat";
    create_plugin_platform_row(
        &db,
        PluginPlatformSeed {
            code: code.into(),
            name: "插件平台".into(),
            quota_contract: false,
            endpoints_json: r#"[{"protocol":"openai","base_url":"https://x.example/v1"}]"#.into(),
        },
    )
    .await
    .expect("create row");
    let code_owned = code.to_string();
    let plat = crate::get_platform(&db, {
        let caller = std::panic::Location::caller();
        db.call_read_platform_traced(None, caller, move |conn| {
            conn.query_row(
                "SELECT id FROM platform WHERE platform_type = ?1 AND deleted_at = 0",
                rusqlite::params![code_owned],
                |r| r.get::<_, i64>(0),
            )
        })
        .await
        .expect("read id") as u64
    })
    .await
    .expect("read")
    .expect("platform exists");
    update_platform(
        &db,
        UpdatePlatform {
            id: plat.id,
            name: Some("改名".into()),
            platform_type: None,
            base_url: None,
            api_key: None,
            extra: None,
            models: None,
            available_models: None,
            endpoints: None,
            enabled: None,
            status: None,
            manual_budgets: None,
            join_group_ids: None,
            expires_at: None,
            quota_source: None,
        },
    )
    .await
    .expect("update");
    drop(db);
    let path = dir.path().join("aidog.db");
    let db2 = Db::new(path.to_str().expect("utf8 path")).await.expect("reopen db");
    let caller = std::panic::Location::caller();
    let plat_id = plat.id as i64;
    let raw: String = db2
        .call_read_platform_traced(None, caller, move |conn| {
            conn.query_row(
                "SELECT platform_type FROM platform WHERE id = ?1",
                rusqlite::params![plat_id],
                |r| r.get(0),
            )
        })
        .await
        .expect("read raw");
    assert_eq!(raw, code, "不改类型时原始 platform_type 列须原样保留");
}

#[tokio::test]
async fn platform_preset_sources_reads_main_db_mirror_rows() {
    // platform_preset 在主库；三库分离下读错 handle 会 no such table。
    let (db, _dir) = crate::test_support::three_file_db().await;
    install_plugin_package_with_source(&db, install("acme", &["acme", "acme_pro"], false), "builtin")
        .await
        .unwrap();
    install_plugin_package_with_source(&db, install("side", &["side/x"], false), "sideload")
        .await
        .unwrap();
    let mut got = platform_preset_sources(
        &db,
        vec!["acme".into(), "acme_pro".into(), "side/x".into(), "absent".into()],
    )
    .await
    .unwrap();
    got.sort();
    assert_eq!(
        got,
        vec![
            ("acme".to_string(), "builtin".to_string()),
            ("acme_pro".to_string(), "builtin".to_string()),
            ("side/x".to_string(), "sideload".to_string()),
        ]
    );
}

#[tokio::test]
async fn plugin_market_rows_survive_reopen_and_reject_duplicates() {
    let (db, dir) = crate::test_support::three_file_db().await;
    let row = PluginMarketRow { id: "m1".into(), index_url: "https://a.example/index.json".into(), pubkey_b64: Some("k".into()), created_at: 5 };
    insert_plugin_market(&db, row.clone()).await.unwrap();
    assert_eq!(insert_plugin_market(&db, row.clone()).await.unwrap_err(), "market_already_exists");
    let same_url = PluginMarketRow { id: "m2".into(), ..row.clone() };
    assert_eq!(insert_plugin_market(&db, same_url).await.unwrap_err(), "market_already_exists");
    drop(db);
    // 写后重开：三库拆分下主库表经另一个 Db 句柄读回；再跑一次建表验证迁移幂等。
    let db = Db::new(dir.path().join("aidog.db").to_str().unwrap()).await.unwrap();
    crate::schema::init_tables_raw(&db, std::sync::Arc::new(|_c, _m| Ok(()))).await.unwrap();
    let rows = list_plugin_markets(&db).await.unwrap();
    assert_eq!(rows.len(), 1);
    assert_eq!(rows[0].index_url, "https://a.example/index.json");
    assert_eq!(rows[0].pubkey_b64.as_deref(), Some("k"));
    assert_eq!(get_plugin_market(&db, "m1".into()).await.unwrap().unwrap().created_at, 5);
    assert!(delete_plugin_market(&db, "m1".into()).await.unwrap());
    assert!(!delete_plugin_market(&db, "m1".into()).await.unwrap());
    assert!(list_plugin_markets(&db).await.unwrap().is_empty());
}

#[tokio::test]
async fn package_market_id_is_set_then_cleared_by_other_source_install() {
    let (db, _dir) = crate::test_support::three_file_db().await;
    install_plugin_package_with_source(&db, install("sample", &["sample/demo"], false), "market").await.unwrap();
    set_plugin_package_market(&db, "sample".into(), "m1".into()).await.unwrap();
    let origin = plugin_package_origin(&db, "sample".into()).await.unwrap().unwrap();
    assert_eq!((origin.1.as_str(), origin.2.as_str()), ("market", "m1"));
    install_plugin_package_with_source(&db, install("sample", &["sample/demo"], false), "sideload").await.unwrap();
    let origin = plugin_package_origin(&db, "sample".into()).await.unwrap().unwrap();
    assert_eq!((origin.1.as_str(), origin.2.as_str()), ("sideload", ""));
    assert!(plugin_package_origin(&db, "none".into()).await.unwrap().is_none());
}

fn cache_row(url: &str, body: &[u8], fetched_at: i64) -> PluginIndexCacheRow {
    PluginIndexCacheRow {
        url: url.into(),
        body: body.to_vec(),
        etag: "\"e1\"".into(),
        last_modified: "Sat, 01 Jan 2026 00:00:00 GMT".into(),
        fetched_at,
    }
}

#[tokio::test]
async fn index_cache_roundtrip_touch_expire_delete_clear() {
    let (db, _dir) = crate::test_support::three_file_db().await;
    assert!(get_plugin_index_cache(&db, "https://a/x.json".into()).await.unwrap().is_none());
    put_plugin_index_cache(&db, cache_row("https://a/x.json", b"[1]", 100)).await.unwrap();
    put_plugin_index_cache(&db, cache_row("https://b/y.json", b"[22]", 200)).await.unwrap();
    let got = get_plugin_index_cache(&db, "https://a/x.json".into()).await.unwrap().unwrap();
    assert_eq!(got, cache_row("https://a/x.json", b"[1]", 100));
    // upsert：同地址覆盖
    put_plugin_index_cache(&db, cache_row("https://a/x.json", b"[333]", 150)).await.unwrap();
    assert_eq!(get_plugin_index_cache(&db, "https://a/x.json".into()).await.unwrap().unwrap().body, b"[333]");
    touch_plugin_index_cache(&db, "https://a/x.json".into(), 999).await.unwrap();
    assert_eq!(get_plugin_index_cache(&db, "https://a/x.json".into()).await.unwrap().unwrap().fetched_at, 999);
    // 过期：保留正文与校验头
    assert_eq!(expire_plugin_index_cache(&db).await.unwrap(), 2);
    let expired = get_plugin_index_cache(&db, "https://b/y.json".into()).await.unwrap().unwrap();
    assert_eq!((expired.fetched_at, expired.body.as_slice(), expired.etag.as_str()), (0, &b"[22]"[..], "\"e1\""));
    delete_plugin_index_cache(&db, "https://b/y.json".into()).await.unwrap();
    assert!(get_plugin_index_cache(&db, "https://b/y.json".into()).await.unwrap().is_none());
    assert_eq!(clear_plugin_index_cache(&db).await.unwrap(), (1, 5));
    assert!(get_plugin_index_cache(&db, "https://a/x.json".into()).await.unwrap().is_none());
}

/// 路由热路径缓存：停用 / 启用 / 安装 / 卸载后，下一次读必须立即反映（不得读到旧缓存）。
/// three_file_db：plugin_* 在主库读池，路由错误在内存库测不出（db-pool-routing.md）。
#[tokio::test]
async fn disabled_package_codes_cache_invalidated_on_every_write_path() {
    let (db, _dir) = crate::test_support::three_file_db().await;
    install_plugin_package(&db, install("acme", &["acmeplat"], false)).await.unwrap();
    // 填缓存（空集），再命中一次。
    assert!(disabled_package_platform_codes(&db).await.unwrap().is_empty());
    assert!(disabled_package_platform_codes(&db).await.unwrap().is_empty());

    // 停用后下一次读立即含该 code。
    set_plugin_package_enabled(&db, "acme".into(), false).await.unwrap();
    assert_eq!(disabled_package_platform_codes(&db).await.unwrap(), vec!["acmeplat".to_string()]);
    // 启用后立即清空。
    set_plugin_package_enabled(&db, "acme".into(), true).await.unwrap();
    assert!(disabled_package_platform_codes(&db).await.unwrap().is_empty());

    // 停用态下卸载：缓存里的 code 必须消失。
    set_plugin_package_enabled(&db, "acme".into(), false).await.unwrap();
    assert_eq!(disabled_package_platform_codes(&db).await.unwrap().len(), 1);
    uninstall_plugin_package(&db, "acme".into()).await.unwrap();
    assert!(disabled_package_platform_codes(&db).await.unwrap().is_empty());

    // 重装 + 停用，再升级安装（新增平台 code）后缓存按新条目重建。
    install_plugin_package(&db, install("acme", &["acmeplat"], false)).await.unwrap();
    set_plugin_package_enabled(&db, "acme".into(), false).await.unwrap();
    assert_eq!(disabled_package_platform_codes(&db).await.unwrap(), vec!["acmeplat".to_string()]);
    let mut up = install("acme", &["acmeplat", "acmeplat2"], false);
    up.package.version = "2.0.0".into();
    install_plugin_package(&db, up).await.unwrap();
    let mut got = disabled_package_platform_codes(&db).await.unwrap();
    got.sort();
    assert_eq!(got, vec!["acmeplat".to_string(), "acmeplat2".to_string()]);
}
