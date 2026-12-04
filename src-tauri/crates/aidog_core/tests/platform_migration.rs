use aidog_db::test_support::{sample_group, sample_platform, test_db, HomeGuard};
use aidog_db::GroupPlatformInput;
use base64::{engine::general_purpose::STANDARD, Engine};
use ed25519_dalek::{Signer, SigningKey};
use std::path::PathBuf;

#[tokio::test]
async fn seed_prunes_only_stale_bundled_mirrors() {
    let _home = HomeGuard::new();
    let db = test_db().await;
    db.call_traced(None, std::panic::Location::caller(), |conn| {
        for (code, source) in [
            ("fixture-stale", "bundled"),
            ("fixture-side", "sideload"),
            ("fixture-catalog", "official_catalog"),
        ] {
            conn.execute(
                "INSERT INTO platform_preset (code, preset_data, source) VALUES (?1, ?2, ?3)",
                [code, "{\"fixture\":true}", source],
            )?;
            conn.execute(
                "INSERT INTO model_entry (platform_code, model_id, price_data, source) VALUES (?1, ?2, ?3, ?4)",
                [code, "fixture-model", "{\"input\":0.125}", source],
            )?;
        }
        Ok(())
    })
    .await
    .unwrap();

    for _ in 0..2 {
        let seed = aidog_core::gateway::price_sync::seed_registry_from_bundled(&db)
            .await
            .unwrap();
        assert_eq!(seed.failed, 0, "{:?}", seed.failures);
        let rows = db
            .call_traced(None, std::panic::Location::caller(), |conn| {
                let mut stmt = conn.prepare(
                    "SELECT p.code, p.source, p.preset_data, m.source, m.price_data \
                 FROM platform_preset p JOIN model_entry m ON m.platform_code = p.code \
                 WHERE p.code LIKE 'fixture-%' ORDER BY p.code",
                )?;
                let rows = stmt.query_map([], |row| {
                    Ok((
                        row.get::<_, String>(0)?,
                        row.get::<_, String>(1)?,
                        row.get::<_, String>(2)?,
                        row.get::<_, String>(3)?,
                        row.get::<_, String>(4)?,
                    ))
                })?;
                rows.collect::<Result<Vec<_>, _>>()
            })
            .await
            .unwrap();
        assert_eq!(
            rows,
            vec![
                (
                    "fixture-catalog".into(),
                    "official_catalog".into(),
                    "{\"fixture\":true}".into(),
                    "official_catalog".into(),
                    "{\"input\":0.125}".into()
                ),
                (
                    "fixture-side".into(),
                    "sideload".into(),
                    "{\"fixture\":true}".into(),
                    "sideload".into(),
                    "{\"input\":0.125}".into()
                ),
            ]
        );
        let stale = db.call_traced(None, std::panic::Location::caller(), |conn| {
            conn.query_row(
                "SELECT (SELECT count(*) FROM platform_preset WHERE code = 'fixture-stale') + (SELECT count(*) FROM model_entry WHERE platform_code = 'fixture-stale')",
                [], |row| row.get::<_, i64>(0),
            )
        }).await.unwrap();
        assert_eq!(stale, 0);
    }
}

#[tokio::test]
async fn migrated_siliconflow_price_matches_original_registry() {
    let Some(stage) = std::env::var_os("PLATFORM_MIGRATION_STAGE") else {
        return;
    };
    let _home = HomeGuard::new();
    let stage = PathBuf::from(stage);
    let original_dir = stage
        .join("source/src-tauri/defaults/registry/platforms/siliconflow/models/ByteDance-Seed");
    let original = std::fs::read_to_string(
        std::fs::read_dir(original_dir)
            .unwrap()
            .next()
            .unwrap()
            .unwrap()
            .path(),
    )
    .unwrap();
    let row = aidog_db::model_entry_from_json("siliconflow", &original).unwrap();
    let model_id = row.model_id.clone();
    let before = test_db().await;
    aidog_db::upsert_model_entries(&before, vec![row])
        .await
        .unwrap();
    let expected = aidog_db::resolve_price(
        &before,
        "siliconflow",
        &model_id,
        3.0,
        7.5,
        100_000,
        0,
        false,
    )
    .await
    .unwrap();
    assert!(expected.price.input_cost_per_token > 0.0);
    assert!(expected.price.source.starts_with("model_entry"));

    let temp = tempfile::tempdir().unwrap();
    let package = temp.path().join("package");
    std::fs::create_dir(&package).unwrap();
    let bytes = std::fs::read(stage.join("packages/siliconflow/package.json")).unwrap();
    std::fs::write(package.join("package.json"), &bytes).unwrap();
    // The test key is trusted only by this invocation; no release key is used.
    let signing = SigningKey::from_bytes(&[7; 32]);
    let mut key = b"Ed".to_vec();
    key.extend_from_slice(&[0xAB; 8]);
    key.extend_from_slice(&signing.verifying_key().to_bytes());
    let key_text = format!("untrusted comment: test\n{}\n", STANDARD.encode(key));
    let public = aidog_plugin::pubkey_from_b64(&STANDARD.encode(key_text)).unwrap();
    let signature = signing.sign(&bytes).to_bytes();
    let mut signed = b"Ed".to_vec();
    signed.extend_from_slice(&[0xAB; 8]);
    signed.extend_from_slice(&signature);
    let global = signing.sign(&[signature.as_slice(), b"test"].concat());
    let signature_text = format!(
        "untrusted comment: signature from ed25519 key\n{}\ntrusted comment: test\n{}\n",
        STANDARD.encode(signed),
        STANDARD.encode(global.to_bytes())
    );
    std::fs::write(package.join("package.sig"), signature_text).unwrap();
    let after = test_db().await;
    let mut platform_input = sample_platform("existing-siliconflow");
    platform_input.platform_type = aidog_db::Protocol::SiliconFlow.into();
    let platform = aidog_db::create_platform(&after, platform_input)
        .await
        .unwrap();
    let group = aidog_db::create_group(&after, sample_group("existing-group", vec![]))
        .await
        .unwrap();
    aidog_db::set_group_platforms(
        &after,
        group.id,
        &[GroupPlatformInput {
            platform_id: platform.id,
            priority: Some(0),
            weight: Some(1),
            level_priority: Some(5),
        }],
    )
    .await
    .unwrap();
    let members = aidog_db::get_group_platforms(&after, group.id)
        .await
        .unwrap();
    assert_eq!(members.len(), 1);
    assert_eq!(members[0].platform.id, platform.id);

    let report =
        aidog_core::plugin_cmd::install_package_from_dir(&after, &package, &public, &[], &[], None)
            .await
            .unwrap();
    assert_eq!(report.platforms, ["siliconflow"]);
    for _ in 0..2 {
        let seed = aidog_core::gateway::price_sync::seed_registry_from_bundled(&after)
            .await
            .unwrap();
        assert_eq!(seed.failed, 0, "{:?}", seed.failures);
    }
    let members = aidog_db::get_group_platforms(&after, group.id)
        .await
        .unwrap();
    assert_eq!(members.len(), 1);
    assert_eq!(members[0].platform.id, platform.id);
    assert_eq!(members[0].platform.name, "existing-siliconflow");
    let actual = aidog_db::resolve_price(
        &after,
        "siliconflow",
        &model_id,
        3.0,
        7.5,
        100_000,
        0,
        false,
    )
    .await
    .unwrap();
    assert_eq!(actual.price.source, expected.price.source);
    assert_eq!(
        actual.price.input_cost_per_token,
        expected.price.input_cost_per_token
    );
    assert_eq!(
        actual.price.output_cost_per_token,
        expected.price.output_cost_per_token
    );
    assert_eq!(
        actual.price.cache_read_input_token_cost,
        expected.price.cache_read_input_token_cost
    );
    assert_eq!(actual.peak_applied, expected.peak_applied);
}
