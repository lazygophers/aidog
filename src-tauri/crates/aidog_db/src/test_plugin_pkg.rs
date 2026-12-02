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
    }
}

fn entry(package_id: &str, entry_id: &str, kind: &str, code: &str) -> PluginEntryRow {
    PluginEntryRow {
        package_id: package_id.to_string(),
        entry_id: entry_id.to_string(),
        kind: kind.to_string(),
        status: if kind == "platform" { "active" } else { "registered" }.to_string(),
        code: code.to_string(),
        r#type: if kind == "middleware" { "example.logger" } else { "" }.to_string(),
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
        presets.push((code.to_string(), format!(r#"{{"name":{{"zh-Hans":"{code}"}},"endpoints":[]}}"#)));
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
async fn install_writes_package_entries_and_mirror_rows() {
    let db = test_db().await;
    install_plugin_package(&db, install("zhipu", &["glm", "glm_coding"], true))
        .await
        .expect("install");

    let pkgs = list_plugin_packages(&db).await.unwrap();
    assert_eq!(pkgs.len(), 1);
    assert_eq!(pkgs[0].id, "zhipu");
    assert!(pkgs[0].official);

    let entries = plugin_entries_of(&db, "zhipu".into()).await.unwrap();
    assert_eq!(entries.len(), 3);
    let mw = entries.iter().find(|e| e.kind == "middleware").expect("mw row");
    assert_eq!(mw.status, "registered");
    let plat = entries.iter().find(|e| e.code == "glm").expect("plat row");
    assert_eq!(plat.status, "active");

    let codes = sideload_preset_codes(&db).await.unwrap();
    assert!(codes.contains(&"glm".to_string()) && codes.contains(&"glm_coding".to_string()));
    let keys = sideload_model_keys(&db).await.unwrap();
    assert_eq!(keys.len(), 2);
}

#[tokio::test]
async fn upgrade_prunes_removed_codes_and_replaces_entries() {
    let db = test_db().await;
    install_plugin_package(&db, install("zhipu", &["glm", "glm_coding"], false))
        .await
        .expect("install v1");

    // v2：只剩 glm。
    install_plugin_package(&db, install("zhipu", &["glm"], false))
        .await
        .expect("install v2");

    let codes = sideload_preset_codes(&db).await.unwrap();
    assert!(codes.contains(&"glm".to_string()));
    assert!(!codes.contains(&"glm_coding".to_string()), "removed code pruned: {codes:?}");
    let keys = sideload_model_keys(&db).await.unwrap();
    assert_eq!(keys.len(), 1);
    let entries = plugin_entries_of(&db, "zhipu".into()).await.unwrap();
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
    install_plugin_package(&db, install("zhipu", &["glm"], false)).await.unwrap();
    install_plugin_package(&db, install("acme", &["acme/models"], false)).await.unwrap();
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
