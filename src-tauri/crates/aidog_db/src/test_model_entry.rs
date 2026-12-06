#![cfg(test)]
use super::*;
use crate::models::{ModelEntry, PlatformPreset};
use crate::test_support::{test_db, three_file_db};

fn entry(platform: &str, model: &str, canonical: &str, official: bool) -> ModelEntry {
    ModelEntry {
        platform_code: platform.to_string(),
        model_id: model.to_string(),
        display_name: String::new(),
        canonical_model: canonical.to_string(),
        family: "glm".to_string(),
        version: "4.6".to_string(),
        predecessor: "glm-4.5".to_string(),
        capabilities: vec!["text".to_string(), "tool_use".to_string()],
        builtin_tools_excluded: vec!["WebSearch".to_string()],
        max_input_tokens: Some(131072),
        max_output_tokens: Some(32768),
        context_window: Some(131072),
        official,
        price_data: r#"{"model_id":"glm-4.6","input_cost_per_token":1.1e-6}"#.to_string(),
        updated_at: 0,
    }
}

#[tokio::test]
async fn upsert_roundtrip_preserves_all_columns() {
    let db = test_db().await;
    upsert_model_entries(&db, vec![entry("glm", "glm-4.6", "glm-4.6", true)])
        .await
        .unwrap();

    let got = get_model_entry(&db, "glm", "glm-4.6")
        .await
        .unwrap()
        .expect("row");
    assert_eq!(got.canonical_model, "glm-4.6");
    assert_eq!(got.family, "glm");
    assert_eq!(got.version, "4.6");
    assert_eq!(got.predecessor, "glm-4.5");
    assert_eq!(
        got.capabilities,
        vec!["text".to_string(), "tool_use".to_string()]
    );
    assert_eq!(got.builtin_tools_excluded, vec!["WebSearch".to_string()]);
    assert_eq!(got.max_input_tokens, Some(131072));
    assert_eq!(got.max_output_tokens, Some(32768));
    assert_eq!(got.context_window, Some(131072));
    assert!(got.official);
    assert!(got.price_data.contains("glm-4.6"));
    assert!(got.updated_at > 0, "updated_at 由写入层填当前时间");
}

#[tokio::test]
async fn upsert_is_idempotent_on_composite_key() {
    let db = test_db().await;
    let e = entry("glm", "glm-4.6", "glm-4.6", true);
    upsert_model_entries(&db, vec![e.clone(), e.clone()])
        .await
        .unwrap();
    upsert_model_entries(&db, vec![e]).await.unwrap();
    assert_eq!(count_model_entries(&db).await.unwrap(), 1);

    // 同 model_id 换平台 = 另一行，不覆盖。
    upsert_model_entries(&db, vec![entry("aihubmix", "glm-4.6", "glm-4.6", false)])
        .await
        .unwrap();
    assert_eq!(count_model_entries(&db).await.unwrap(), 2);

    // 同键再写，字段整行覆盖。
    let mut changed = entry("glm", "glm-4.6", "glm-4.6", true);
    changed.max_output_tokens = Some(65536);
    changed.capabilities = vec!["text".to_string()];
    upsert_model_entries(&db, vec![changed]).await.unwrap();
    let got = get_model_entry(&db, "glm", "glm-4.6")
        .await
        .unwrap()
        .unwrap();
    assert_eq!(got.max_output_tokens, Some(65536));
    assert_eq!(got.capabilities, vec!["text".to_string()]);
    assert_eq!(count_model_entries(&db).await.unwrap(), 2);
}

#[tokio::test]
async fn list_filters_by_platform_and_orders_stably() {
    let db = test_db().await;
    upsert_model_entries(
        &db,
        vec![
            entry("kimi", "kimi-k3", "kimi-k3", true),
            entry("kimi", "kimi-k2.6", "kimi-k2.6", true),
            entry("aihubmix", "glm-4.6", "glm-4.6", false),
        ],
    )
    .await
    .unwrap();

    let all = list_model_entries(&db, None).await.unwrap();
    assert_eq!(all.len(), bundled_model_entries().len());
    let keys = all
        .iter()
        .map(|e| (e.platform_code.as_str(), e.model_id.as_str()))
        .collect::<Vec<_>>();
    assert!(keys.windows(2).all(|pair| pair[0] <= pair[1]));
    assert!(keys.contains(&("aihubmix", "glm-4.6")));
    assert!(keys.contains(&("kimi", "kimi-k2.6")));
    assert!(keys.contains(&("kimi", "kimi-k3")));

    let one = list_model_entries(&db, Some("kimi")).await.unwrap();
    assert_eq!(
        one.len(),
        bundled_model_entries()
            .iter()
            .filter(|e| e.platform_code == "kimi")
            .count()
    );
    assert!(one.iter().all(|e| e.platform_code == "kimi"));
    // 不存在的平台没有 bundled 基线 → 返回空。
    assert!(
        list_model_entries(&db, Some("no-such-platform"))
            .await
            .unwrap()
            .is_empty()
    );
}

#[tokio::test]
async fn group_by_canonical_picks_official_as_primary() {
    let groups = group_by_canonical(
        vec![
            entry("zzz", "glm-4.6", "glm-4.6", false),
            entry("glm", "glm-4.6", "glm-4.6", true),
            entry("aihubmix", "glm-4.5", "glm-4.5", false),
        ],
        &Default::default(),
    );
    assert_eq!(groups.len(), 2);
    assert_eq!(groups[0].canonical_model, "glm-4.5");
    // 无 official → 取 platform_code 字典序第一条
    assert_eq!(groups[0].primary_platform, "aihubmix");
    assert_eq!(groups[1].canonical_model, "glm-4.6");
    assert_eq!(groups[1].primary_platform, "glm");
    assert_eq!(
        groups[1]
            .entries
            .iter()
            .map(|e| e.platform_code.as_str())
            .collect::<Vec<_>>(),
        vec!["glm", "zzz"]
    );
}

/// 票 #20：聚合商把 coding 套餐折算价挂成独立 `model_id` 又标 official，字典序还排第一，
/// 于是套餐价成了聚合行代表价。同名（`model_id == canonical_model`）优先把它们挡在代表位外。
/// `display_name` 留空时回落 `model_id`，用它反查代表条目是哪条。
#[tokio::test]
async fn group_by_canonical_prefers_same_name_entry_over_plan_price_variant() {
    let groups = group_by_canonical(
        vec![
            // 套餐折算价条目：官方标记 + 字典序第一，旧链会选中它。
            entry("aihubmix", "coding-glm-5.3", "glm-5.3", true),
            entry("aihubmix", "coding-glm-5.3-free", "glm-5.3", true),
            entry("aihubmix", "glm-5.3", "glm-5.3", true),
            entry("glm", "glm-5.3", "glm-5.3", true),
        ],
        &Default::default(),
    );
    assert_eq!(groups.len(), 1);
    // 同名条目里再按 official + platform_code 字典序 → aihubmix 的按量条目。
    assert_eq!(groups[0].primary_platform, "aihubmix");
    assert_eq!(groups[0].display_name, "glm-5.3");

    // 同名条目非 official 时仍胜过异名的 official 条目（异名 = 套餐/别名，计价口径不同）。
    let groups = group_by_canonical(
        vec![
            entry("aihubmix", "claude-opus-4-6-think", "claude-opus-4-6", true),
            entry("zzz", "claude-opus-4-6", "claude-opus-4-6", false),
        ],
        &Default::default(),
    );
    assert_eq!(groups[0].primary_platform, "zzz");
    assert_eq!(groups[0].display_name, "claude-opus-4-6");

    // 全组无同名条目 → 退回原链（official 优先），不因新判据挑不出代表条目。
    let groups = group_by_canonical(
        vec![
            entry("aihubmix", "MiniMax-M2", "minimax-m2", false),
            entry("minimax", "MiniMax-M2-x", "minimax-m2", true),
        ],
        &Default::default(),
    );
    assert_eq!(groups[0].primary_platform, "minimax");
}

#[tokio::test]
async fn platform_preset_upsert_overwrites_whole_json() {
    let db = test_db().await;
    upsert_platform_presets(
        &db,
        vec![PlatformPreset {
            code: "glm".into(),
            preset_data: r##"{"color":"#111111"}"##.into(),
            updated_at: 0,
        }],
    )
    .await
    .unwrap();
    upsert_platform_presets(
        &db,
        vec![PlatformPreset {
            code: "glm".into(),
            preset_data: r##"{"color":"#222222"}"##.into(),
            updated_at: 0,
        }],
    )
    .await
    .unwrap();
    let rows = list_platform_presets(&db).await.unwrap();
    let glm = rows.iter().find(|p| p.code == "glm").expect("glm preset");
    assert_eq!(glm.preset_data, r##"{"color":"#222222"}"##);
    // 未在本次 upsert 传入的平台不受影响（票 12 best-effort 语义的底座）。
    upsert_platform_presets(
        &db,
        vec![PlatformPreset {
            code: "kimi".into(),
            preset_data: "{}".into(),
            updated_at: 0,
        }],
    )
    .await
    .unwrap();
    let rows = list_platform_presets(&db).await.unwrap();
    assert_eq!(
        rows.iter().find(|p| p.code == "glm").unwrap().preset_data,
        r##"{"color":"#222222"}"##
    );
}

#[tokio::test]
async fn prune_model_entries_removes_only_keys_absent_from_registry() {
    let db = test_db().await;
    upsert_model_entries(
        &db,
        vec![
            entry("keep", "keep-1", "keep-1", true),
            entry("remove", "remove-1", "remove-1", true),
        ],
    )
    .await
    .unwrap();

    let keys = std::collections::HashSet::from([("keep".to_string(), "keep-1".to_string())]);
    assert_eq!(prune_model_entries(&db, &keys).await.unwrap(), 1);
    assert!(get_model_entry(&db, "keep", "keep-1").await.unwrap().is_some());
    assert!(get_model_entry(&db, "remove", "remove-1").await.unwrap().is_none());
}

#[tokio::test]
async fn bundled_fallback_serves_empty_db() {
    let db = test_db().await;
    assert_eq!(count_model_entries(&db).await.unwrap(), 0);

    let all = list_model_entries(&db, None).await.unwrap();
    assert!(!all.is_empty(), "DB 空时应回落编译期内置 registry");
    assert_eq!(all.len(), bundled_model_entries().len());

    let presets = list_platform_presets(&db).await.unwrap();
    assert_eq!(presets.len(), bundled_platform_presets().len());
    assert!(presets.iter().any(|p| p.code == "anthropic"));

    let sample = &bundled_model_entries()[0];
    let got = get_model_entry(&db, &sample.platform_code, &sample.model_id)
        .await
        .unwrap();
    assert_eq!(got.map(|e| e.model_id), Some(sample.model_id.clone()));

    let snap = model_info_snapshot(&db).await.unwrap();
    assert!(snap.bundled);
    assert!(!snap.groups.is_empty());
    assert!(!snap.platforms.is_empty());
}

#[tokio::test]
async fn db_rows_override_same_key_and_preserve_bundled_missing_rows() {
    let db = test_db().await;
    let bundled = bundled_model_entries();
    let db_row = &bundled[0];
    let missing_row = &bundled[1];
    let mut override_row = db_row.clone();
    override_row.family = "db-override".to_string();

    upsert_model_entries(&db, vec![override_row]).await.unwrap();

    let all = list_model_entries(&db, None).await.unwrap();
    assert_eq!(all.len(), bundled.len());
    assert_eq!(
        all.iter()
            .find(|e| e.platform_code == db_row.platform_code && e.model_id == db_row.model_id)
            .unwrap()
            .family,
        "db-override"
    );
    assert!(all.iter().any(|e| {
        e.platform_code == missing_row.platform_code && e.model_id == missing_row.model_id
    }));

    let snap = model_info_snapshot(&db).await.unwrap();
    assert!(snap.bundled, "部分 DB 同步仍包含 bundled 条目");
    let expected_groups = bundled
        .iter()
        .map(|e| e.canonical_model.as_str())
        .collect::<std::collections::BTreeSet<_>>()
        .len();
    assert_eq!(snap.groups.len(), expected_groups);
    // 平台预设表仍为空 → 该维度独立回落 bundled。
    assert_eq!(snap.platforms.len(), bundled_platform_presets().len());
}

#[tokio::test]
async fn display_name_roundtrips_and_falls_back_to_model_id() {
    let db = test_db().await;
    let mut named = entry("glm", "glm-4.6", "glm-4.6", true);
    named.display_name = "GLM-4.6".to_string();
    let blank = entry("glm", "glm-4.5", "glm-4.5", true); // 空串
    let mut spaces = entry("glm", "glm-4.4", "glm-4.4", true);
    spaces.display_name = "   ".to_string(); // 纯空白同样算缺省
    upsert_model_entries(&db, vec![named, blank, spaces])
        .await
        .unwrap();

    // 有值往返无损。
    let got = get_model_entry(&db, "glm", "glm-4.6")
        .await
        .unwrap()
        .unwrap();
    assert_eq!(got.display_name, "GLM-4.6");
    // 空串 / 空白回落 model_id，调用方拿到的恒非空。
    assert_eq!(
        get_model_entry(&db, "glm", "glm-4.5")
            .await
            .unwrap()
            .unwrap()
            .display_name,
        "glm-4.5"
    );
    assert_eq!(
        get_model_entry(&db, "glm", "glm-4.4")
            .await
            .unwrap()
            .unwrap()
            .display_name,
        "glm-4.4"
    );
    assert!(
        list_model_entries(&db, Some("glm"))
            .await
            .unwrap()
            .iter()
            .all(|e| !e.display_name.is_empty())
    );

    // 改名后再写即覆盖（同键整行覆盖，展示名不粘旧值）。
    let mut renamed = entry("glm", "glm-4.6", "glm-4.6", true);
    renamed.display_name = "GLM 4.6 (Coding)".to_string();
    upsert_model_entries(&db, vec![renamed]).await.unwrap();
    assert_eq!(
        get_model_entry(&db, "glm", "glm-4.6")
            .await
            .unwrap()
            .unwrap()
            .display_name,
        "GLM 4.6 (Coding)"
    );
}

#[test]
fn group_display_name_comes_from_official_entry() {
    let mut third_party = entry("aihubmix", "glm-4.6", "glm-4.6", false);
    third_party.display_name = "GLM-4.6-preview".to_string();
    let mut official = entry("glm", "glm-4.6", "glm-4.6", true);
    official.display_name = "GLM-4.6".to_string();
    let groups = group_by_canonical(vec![third_party, official], &Default::default());
    assert_eq!(groups.len(), 1);
    assert_eq!(groups[0].primary_platform, "glm");
    assert_eq!(
        groups[0].display_name, "GLM-4.6",
        "聚合行取 official 那条的展示名"
    );
    // 各平台条目展示名各自独立，不被聚合行覆盖。
    assert_eq!(
        groups[0]
            .entries
            .iter()
            .map(|e| e.display_name.as_str())
            .collect::<Vec<_>>(),
        vec!["GLM-4.6-preview", "GLM-4.6"]
    );

    // 全员缺展示名 → 聚合行也回落 model_id，不出空白。
    let groups = group_by_canonical(
        vec![entry("glm", "glm-4.5", "glm-4.5", true)],
        &Default::default(),
    );
    assert_eq!(groups[0].display_name, "glm-4.5");
}

#[test]
fn from_json_reads_display_name_without_write_side_fallback() {
    let e = model_entry_from_json("glm", r#"{"model_id":"glm-4.6","display_name":"GLM-4.6"}"#)
        .expect("parse");
    assert_eq!(e.display_name, "GLM-4.6");
    // 写入路径不回填 model_id：registry 缺省即空串入库，回落留给读取层。
    let e = model_entry_from_json("glm", r#"{"model_id":"glm-4.6"}"#).expect("parse");
    assert_eq!(e.display_name, "");
    // bundled 兜底是读取路径，展示名恒非空。
    assert!(
        bundled_model_entries()
            .iter()
            .all(|e| !e.display_name.is_empty())
    );
}

#[tokio::test]
async fn legacy_canonical_values_are_normalized_before_grouping() {
    let db = test_db().await;
    let mut legacy = entry(
        "legacy-platform-b",
        "LEGACY-CASING-MODEL",
        "LEGACY-CASING-MODEL",
        false,
    );
    legacy.predecessor = "LEGACY-PREVIOUS-MODEL".to_string();
    upsert_model_entries(
        &db,
        vec![
            entry(
                "legacy-platform-a",
                "legacy-casing-model",
                "legacy-casing-model",
                true,
            ),
            legacy,
        ],
    )
    .await
    .unwrap();

    let entries = list_model_entries(&db, None).await.unwrap();
    let entries = entries
        .into_iter()
        .filter(|e| {
            e.platform_code == "legacy-platform-a" || e.platform_code == "legacy-platform-b"
        })
        .collect::<Vec<_>>();
    assert!(entries.iter().all(|e| e.canonical_model == "legacy-casing-model"));
    assert_eq!(
        entries
            .iter()
            .find(|e| e.platform_code == "legacy-platform-b")
            .expect("legacy row")
            .predecessor,
        "legacy-previous-model"
    );
    let groups = group_by_canonical(entries, &Default::default());
    assert_eq!(groups.len(), 1);
    assert_eq!(groups[0].canonical_model, "legacy-casing-model");
    assert_eq!(groups[0].entries.len(), 2);
}

#[test]
fn canonical_model_and_predecessor_are_normalized_to_lowercase() {
    let entry = model_entry_from_json(
        "glm",
        r#"{"model_id":"glm-5","canonical_model":"GLM-5","predecessor":"GLM-4.5"}"#,
    )
    .expect("parse");
    assert_eq!(entry.canonical_model, "glm-5");
    assert_eq!(entry.predecessor, "glm-4.5");
}

#[test]
fn from_json_defaults_canonical_to_model_id() {
    let e = model_entry_from_json("glm", r#"{"model_id":"glm-4.6"}"#).expect("parse");
    assert_eq!(e.canonical_model, "glm-4.6");
    assert!(e.capabilities.is_empty());
    assert!(!e.official);
    assert_eq!(e.max_output_tokens, None);
    assert_eq!(e.price_data, r#"{"model_id":"glm-4.6"}"#);

    assert!(
        model_entry_from_json("glm", r#"{"canonical_model":"x"}"#).is_none(),
        "缺 model_id 跳过"
    );
    assert!(model_entry_from_json("glm", "not json").is_none());
}

#[test]
fn bundled_registry_entries_are_wellformed() {
    let entries = bundled_model_entries();
    assert!(
        entries.len() > 500,
        "registry 现有 900+ 模型条目，实测 {}",
        entries.len()
    );
    assert!(
        entries
            .iter()
            .all(|e| !e.model_id.is_empty() && !e.canonical_model.is_empty())
    );
    assert!(entries.iter().all(|e| !e.platform_code.is_empty()));
    let presets = bundled_platform_presets();
    assert!(presets.iter().all(|p| p.preset_data.starts_with('{')));
    assert!(
        presets.windows(2).all(|w| w[0].code < w[1].code),
        "code 升序且无重复"
    );
}

/// `get_defaults_json` 的数据源：DB 有同步数据即以 DB 为准，
/// 从未同步过才回落编译期内置那份（`~/.aidog/platform-presets.json` 本地文件层已彻底移除）。
#[tokio::test]
async fn presets_doc_json_prefers_db_over_bundled() {
    let db = test_db().await;
    let empty = presets_doc_json(&db).await.unwrap();
    assert_eq!(
        empty,
        crate::registry::presets_json(),
        "DB 空 → 原样回落 bundled"
    );

    upsert_platform_presets(
        &db,
        vec![PlatformPreset {
            code: "kimi".into(),
            preset_data: r#"{"last_updated":9999999999,"name":{"en-US":"Zhipu Renamed"}}"#.into(),
            updated_at: 0,
        }],
    )
    .await
    .unwrap();

    let doc: serde_json::Value =
        serde_json::from_str(&presets_doc_json(&db).await.unwrap()).unwrap();
    let protocols = doc["protocols"].as_object().expect("protocols");
    assert_eq!(
        protocols["kimi"]["name"]["en-US"], "Zhipu Renamed",
        "同 code 以 DB 行为准"
    );
    // 票 13-C：DB 里没有的协议由 bundled 补齐，不能整篇接管
    assert_eq!(protocols.len(), bundled_platform_presets().len());
    assert!(
        protocols["anthropic"]["homepage"].is_string(),
        "DB 缺的协议须由 bundled 补齐"
    );
    assert!(
        doc["last_updated"].as_i64().unwrap_or(0) > 0,
        "last_updated 取行 updated_at 最大值（秒）"
    );

    // 同一条链在 list 视图上同样是并集
    let rows = list_platform_presets(&db).await.unwrap();
    assert_eq!(rows.len(), bundled_platform_presets().len());
    assert!(
        rows.iter()
            .find(|p| p.code == "kimi")
            .unwrap()
            .preset_data
            .contains("Zhipu Renamed")
    );
}

/// 票 13-H：单协议查询不重建整篇文档，DB 行优先、缺失回落 bundled。
#[tokio::test]
async fn preset_entry_reads_single_row_with_bundled_fallback() {
    let db = test_db().await;
    assert!(
        preset_entry(&db, "anthropic").await.unwrap().is_some(),
        "DB 空 → 回落 bundled"
    );
    assert!(
        preset_entry(&db, "__never_exists__")
            .await
            .unwrap()
            .is_none()
    );

    upsert_platform_presets(
        &db,
        vec![PlatformPreset {
            code: "anthropic".into(),
            preset_data: r#"{"last_updated":9999999999,"logo_url":"newslug"}"#.into(),
            updated_at: 0,
        }],
    )
    .await
    .unwrap();
    let v = preset_entry(&db, "anthropic").await.unwrap().expect("row");
    assert_eq!(v["logo_url"], "newslug");
    // 未同步的协议照旧由 bundled 供给
    assert!(preset_entry(&db, "openai").await.unwrap().is_some());

    // 同步源比二进制旧时不得覆盖：旧行读回来仍是 bundled 那份（与 merge_presets_doc 同规则）
    upsert_platform_presets(
        &db,
        vec![PlatformPreset {
            code: "kimi_coding".into(),
            preset_data: r#"{"last_updated":1,"logo_url":"stale"}"#.into(),
            updated_at: 0,
        }],
    )
    .await
    .unwrap();
    let v = preset_entry(&db, "kimi_coding")
        .await
        .unwrap()
        .expect("entry");
    assert_ne!(v["logo_url"], "stale", "旧行不得盖掉更新的 bundled");
    assert!(
        v["quota_scripts"].is_array(),
        "bundled 的 quota_scripts 须仍可见"
    );
}

/// 票 13-E：bundled 兜底逐键生效——首轮只成功一部分，失败那批仍读得到内置价，
/// 不会因为「表已非空」就整批掉进 fallback。
#[tokio::test]
async fn bundled_fallback_is_per_key_not_whole_table() {
    let db = test_db().await;
    let sample = &bundled_model_entries()[0];
    // 只同步了一个无关条目 → 表非空
    upsert_model_entries(
        &db,
        vec![entry("zzz-only", "zzz-model", "zzz-model", false)],
    )
    .await
    .unwrap();
    assert!(count_model_entries(&db).await.unwrap() > 0);

    let got = get_model_entry(&db, &sample.platform_code, &sample.model_id)
        .await
        .unwrap();
    assert_eq!(
        got.map(|e| e.model_id),
        Some(sample.model_id.clone()),
        "该键 DB 缺失 → 回落 bundled"
    );
    assert!(
        get_model_entry(&db, "zzz-only", "no-such-model")
            .await
            .unwrap()
            .is_none()
    );
}

/// 票 13-I：`pricing_only` 来源不能当聚合行的代表平台（用户根本选不到）。
#[test]
fn primary_platform_skips_pricing_only_sources() {
    let pricing_only: std::collections::HashSet<String> =
        ["mistral".to_string()].into_iter().collect();
    let mut official = entry("mistral", "codestral-2", "codestral-2", true);
    official.display_name = "Codestral".into();
    let groups = group_by_canonical(
        vec![
            official.clone(),
            entry("siliconflow", "codestral-2", "codestral-2", false),
        ],
        &pricing_only,
    );
    assert_eq!(
        groups[0].primary_platform, "siliconflow",
        "official 但不可选 → 让给可选平台"
    );

    // 全组都是 pricing_only → 只能退回它，否则代表平台空白
    let groups = group_by_canonical(vec![official], &pricing_only);
    assert_eq!(groups[0].primary_platform, "mistral");
}

/// 票 13-F：写入层出问题时返回失败清单而不是把整轮结果换成一个 Err
/// （调用方据此把失败的行并进 `PriceSyncResult.failures`，`last_sync_at` 照写）。
#[tokio::test]
async fn best_effort_upserts_report_failures_instead_of_aborting() {
    let db = test_db().await;
    let (ok, failed) = upsert_model_entries_best_effort(
        &db,
        vec![
            entry("glm", "glm-4.5", "glm-4.5", true),
            entry("glm", "glm-4.6", "glm-4.6", true),
        ],
    )
    .await
    .unwrap();
    assert_eq!((ok, failed.len()), (2, 0));
    assert_eq!(count_model_entries(&db).await.unwrap(), 2);

    let (ok, failed) = upsert_platform_presets(
        &db,
        vec![PlatformPreset {
            code: "glm".into(),
            preset_data: "{}".into(),
            updated_at: 0,
        }],
    )
    .await
    .unwrap();
    assert_eq!((ok, failed.len()), (1, 0));
}

/// 票 13-K：导出走裸行，`display_name` 空串原样带出，不把读取层的回落值写死进备份。
#[tokio::test]
async fn select_returns_raw_display_name_for_export() {
    let db = test_db().await;
    upsert_model_entries(&db, vec![entry("glm", "glm-4.5", "glm-4.5", true)])
        .await
        .unwrap();
    let raw = select_model_entries(&db, Some("glm")).await.unwrap();
    assert_eq!(raw[0].display_name, "", "裸行保留空串 = 无展示名");
    let shown = list_model_entries(&db, Some("glm")).await.unwrap();
    assert_eq!(
        shown
            .iter()
            .find(|e| e.model_id == "glm-4.5")
            .unwrap()
            .display_name,
        "glm-4.5",
        "面向 UI 的读取入口才回落"
    );
}

#[tokio::test]
async fn billing_cache_invalidated_by_model_entry_writes() {
    let db = test_db().await;
    // miss 也缓存：DB + bundled 都没有该键 → None
    assert!(
        model_entry_for_billing(&db, "zzz-cache", "no-such-model")
            .await
            .unwrap()
            .is_none()
    );
    // 同键再查，缓存返回的仍是 None（行为一致；命中与否由下面的失效断言区分）
    assert!(
        model_entry_for_billing(&db, "zzz-cache", "no-such-model")
            .await
            .unwrap()
            .is_none()
    );
    // upsert 写入该键 → 缓存必须失效，否则这里仍会返回缓存的 None
    upsert_model_entries(
        &db,
        vec![entry("zzz-cache", "no-such-model", "no-such-model", false)],
    )
    .await
    .unwrap();
    let got = model_entry_for_billing(&db, "zzz-cache", "no-such-model")
        .await
        .unwrap()
        .expect("upsert 后缓存失效，能查到新行");
    assert!(!got.cross_platform, "本平台有条目，不该走跨平台回退");
    assert_eq!(got.entry.platform_code, "zzz-cache");
    assert_eq!(got.entry.model_id, "no-such-model");
}

/// 票 01 性能优化：计费缓存条目 Arc 化 + 预解析归一化 price_data。
/// 命中路径返回同一 Arc 指针 = 零重建零 parse；旧实现值语义 clone 不可能 ptr_eq，
/// 故对新 API 编译红即先红证据（非严格先红，行为不变重构无法产出断言红）。
#[tokio::test]
async fn billing_cache_hit_returns_same_arc_pointer() {
    let db = test_db().await;
    upsert_model_entries(&db, vec![entry("zzz-cache", "arc-model", "arc-model", false)])
        .await
        .unwrap();
    let a = model_entry_for_billing(&db, "zzz-cache", "arc-model")
        .await
        .unwrap()
        .expect("row");
    let b = model_entry_for_billing(&db, "zzz-cache", "arc-model")
        .await
        .unwrap()
        .expect("row");
    assert!(std::sync::Arc::ptr_eq(&a, &b), "命中路径返回同一 Arc = 零重建");
    // 内存单份：BillingEntry 只留预解析 Value，缓存条目不再持有 price_data String 双份。
    assert!(
        a.entry.price_data.is_empty(),
        "缓存条目的 entry.price_data String 必须清空（值已在 price_data Value）"
    );
    // 缓存填充时已归一化：legacy 形状 fixture 的 input 单价已搬进 price 子树。
    assert_eq!(
        a.price_data.get("price").and_then(|p| p.get("input")),
        Some(&serde_json::json!(1.1e-6)),
        "预解析产物 = parse_price_data 归一化结果"
    );
}

/// 模拟插件外装行写入（#264）：内置写入路径不提供该形态，测试按插件路径将要用的
/// 显式 `source` 值直接落行。
async fn raw_execute(db: &crate::Db, sql: &'static str) {
    db.call_traced(None, std::panic::Location::caller(), move |conn| {
        conn.execute(sql, [])
    })
    .await
    .expect("raw execute");
}

async fn raw_count(db: &crate::Db, sql: &'static str) -> i64 {
    db.call_read_traced(None, std::panic::Location::caller(), move |conn| {
        conn.query_row(sql, [], |r| r.get::<_, i64>(0))
    })
    .await
    .expect("raw count")
}

/// #264 验收 1+2：prune 只清 `source = 'bundled'` 行，外装行存活；断言落到
/// 「写后重开 DB 读回」级别（重开同时复跑迁移 = 幂等路径）。
#[tokio::test]
async fn prune_keeps_sideload_rows_across_reopen() {
    let (db, dir) = three_file_db().await;
    upsert_model_entries(&db, vec![entry("rm", "rm-1", "rm-1", true)])
        .await
        .unwrap();
    raw_execute(
        &db,
        "INSERT INTO model_entry (platform_code, model_id, source, price_data)
         VALUES ('plugin', 'p-1', 'sideload', '{}')",
    )
    .await;

    // 空 registry 清单：内置行该清，外装行必须存活。
    let empty = std::collections::HashSet::new();
    assert_eq!(prune_model_entries(&db, &empty).await.unwrap(), 1);

    drop(db);
    let db2 = crate::Db::new(dir.path().join("aidog.db").to_str().unwrap())
        .await
        .expect("reopen");
    crate::schema::init_tables_raw(&db2, std::sync::Arc::new(|_conn, _map| Ok(())))
        .await
        .expect("rerun migrations on existing db");
    assert_eq!(
        raw_count(
            &db2,
            "SELECT COUNT(*) FROM model_entry WHERE platform_code = 'plugin'
             AND model_id = 'p-1' AND source = 'sideload' AND deleted_at = 0"
        )
        .await,
        1,
        "外装行跨重开存活"
    );
    assert_eq!(
        raw_count(&db2, "SELECT COUNT(*) FROM model_entry WHERE source = 'bundled' AND deleted_at = 0")
            .await,
        0,
        "过期内置行已清"
    );
}

/// #264：同键内置 upsert 不改写外装行的来源标签（写入路径区分来源的对称面）。
#[tokio::test]
async fn upsert_on_conflict_preserves_existing_source() {
    let db = test_db().await;
    raw_execute(
        &db,
        "INSERT INTO model_entry (platform_code, model_id, source, price_data)
         VALUES ('glm', 'glm-4.6', 'sideload', '{}')",
    )
    .await;
    upsert_model_entries(&db, vec![entry("glm", "glm-4.6", "glm-4.6", true)])
        .await
        .unwrap();
    assert_eq!(
        raw_count(
            &db,
            "SELECT COUNT(*) FROM model_entry WHERE platform_code = 'glm'
             AND model_id = 'glm-4.6' AND source = 'sideload'"
        )
        .await,
        1,
        "ON CONFLICT UPDATE 不触碰 source"
    );
}

/// #264：platform_preset 的 prune 同样只清内置来源行。
#[tokio::test]
async fn prune_platform_presets_keeps_sideload_rows() {
    let db = test_db().await;
    upsert_platform_presets(
        &db,
        vec![PlatformPreset {
            code: "bundled-p".into(),
            preset_data: "{}".into(),
            updated_at: 0,
        }],
    )
    .await
    .unwrap();
    raw_execute(
        &db,
        "INSERT INTO platform_preset (code, preset_data, source)
         VALUES ('plugin-p', '{}', 'official_catalog')",
    )
    .await;

    let empty = std::collections::HashSet::new();
    assert_eq!(prune_platform_presets(&db, &empty).await.unwrap(), 1);
    assert_eq!(
        raw_count(
            &db,
            "SELECT COUNT(*) FROM platform_preset WHERE code = 'plugin-p'
             AND source = 'official_catalog' AND deleted_at = 0"
        )
        .await,
        1,
        "外装 preset 行存活"
    );
}

/// #264（PR #345 review finding 1）：启动期下架镜像表清理（cleanup_delisted_registry_mirror_rows，
/// 经 init_tables_raw 迁移闭包触发）同样只清内置来源行——下架 code 的外装行跨「写后重开 + 复跑迁移」存活。
#[tokio::test]
async fn delisted_mirror_cleanup_keeps_sideload_rows_across_reopen() {
    let (db, dir) = three_file_db().await;
    raw_execute(
        &db,
        "INSERT INTO platform_preset (code, preset_data, source) VALUES ('micu', '{}', 'sideload')",
    )
    .await;
    raw_execute(
        &db,
        "INSERT INTO model_entry (platform_code, model_id, source, price_data)
         VALUES ('micu', 'm-1', 'sideload', '{}')",
    )
    .await;

    drop(db);
    let db2 = crate::Db::new(dir.path().join("aidog.db").to_str().unwrap())
        .await
        .expect("reopen");
    crate::schema::init_tables_raw(&db2, std::sync::Arc::new(|_conn, _map| Ok(())))
        .await
        .expect("rerun migrations on existing db");
    assert_eq!(
        raw_count(
            &db2,
            "SELECT COUNT(*) FROM platform_preset WHERE code = 'micu'
             AND source = 'sideload' AND deleted_at = 0"
        )
        .await,
        1,
        "下架 code 的外装 preset 行存活"
    );
    assert_eq!(
        raw_count(
            &db2,
            "SELECT COUNT(*) FROM model_entry WHERE platform_code = 'micu'
             AND model_id = 'm-1' AND source = 'sideload' AND deleted_at = 0"
        )
        .await,
        1,
        "下架 code 的外装 model 行存活"
    );
}

/// #259 审查修复：preset_entry 对 sideload 行无条件取 DB（不比 bundled last_updated），
/// 同 merge_presets_doc_with_sideload 的插件所有权规则。
#[tokio::test]
async fn preset_entry_sideload_row_beats_newer_bundled() {
    let db = test_db().await;
    let bundled_stamp = crate::registry::presets()["protocols"]["kimi"]["last_updated"]
        .as_i64()
        .expect("bundled kimi 须带 last_updated");
    let sideload = format!(
        r#"{{"last_updated":{},"homepage":"https://sideload-preset-entry"}}"#,
        bundled_stamp - 1000
    );
    db.call_traced(None, std::panic::Location::caller(), move |conn| {
        conn.execute(
            "INSERT INTO platform_preset (code, preset_data, updated_at, source) VALUES ('kimi', ?1, 1, 'sideload')",
            rusqlite::params![sideload],
        )
    })
    .await
    .expect("insert sideload row");

    let got = preset_entry(&db, "kimi").await.expect("q").expect("row");
    assert_eq!(
        got.get("homepage").and_then(|h| h.as_str()),
        Some("https://sideload-preset-entry"),
        "sideload 行必须无条件胜出，bundled 戳更新也不得回退"
    );
}

/// #264：bundled 灌种 upsert 对同键外装行只保 source 标签不够——数据也必须原样保留
///（「启动灌种保留已获准的覆盖和外装条目」），bundled 真值不得静默改写外装内容。
#[tokio::test]
async fn bundled_upsert_preserves_sideload_row_data() {
    let db = test_db().await;
    raw_execute(
        &db,
        "INSERT INTO model_entry (platform_code, model_id, source, price_data)
         VALUES ('glm', 'glm-4.6', 'sideload', '{\"override\":true}')",
    )
    .await;
    upsert_model_entries(&db, vec![entry("glm", "glm-4.6", "glm-4.6", true)])
        .await
        .unwrap();
    assert_eq!(
        raw_count(
            &db,
            "SELECT COUNT(*) FROM model_entry WHERE platform_code = 'glm'
             AND model_id = 'glm-4.6' AND source = 'sideload'
             AND price_data = '{\"override\":true}'"
        )
        .await,
        1,
        "bundled upsert 不得改写同键外装行的数据"
    );
}

/// #264：platform_preset 的 bundled upsert 同样不得改写外装行数据。
#[tokio::test]
async fn bundled_preset_upsert_preserves_external_row_data() {
    let db = test_db().await;
    raw_execute(
        &db,
        "INSERT INTO platform_preset (code, preset_data, source)
         VALUES ('glm', '{\"override\":true}', 'official_catalog')",
    )
    .await;
    upsert_platform_presets(
        &db,
        vec![PlatformPreset {
            code: "glm".into(),
            preset_data: "{}".into(),
            updated_at: 0,
        }],
    )
    .await
    .unwrap();
    assert_eq!(
        raw_count(
            &db,
            "SELECT COUNT(*) FROM platform_preset WHERE code = 'glm'
             AND source = 'official_catalog' AND preset_data = '{\"override\":true}'"
        )
        .await,
        1,
        "bundled preset upsert 不得改写外装行数据"
    );
}
