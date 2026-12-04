use aidog_db::test_support::{sample_group, sample_platform, test_db, HomeGuard};
use aidog_db::GroupPlatformInput;
use base64::{engine::general_purpose::STANDARD, Engine};
use ed25519_dalek::{Signer, SigningKey};
use std::path::PathBuf;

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
    let platform = aidog_db::create_platform(&after, platform_input).await.unwrap();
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
    let members = aidog_db::get_group_platforms(&after, group.id).await.unwrap();
    assert_eq!(members.len(), 1);
    assert_eq!(members[0].platform.id, platform.id);

    let report =
        aidog_core::plugin_cmd::install_package_from_dir(&after, &package, &public, &[], &[], None)
            .await
            .unwrap();
    assert_eq!(report.platforms, ["siliconflow"]);
    let members = aidog_db::get_group_platforms(&after, group.id).await.unwrap();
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
