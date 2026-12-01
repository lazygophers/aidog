//! 磁盘加载器测试（票 01 R1/R2/R3 的布局半边）。全部走 tempdir 内构造的 fixture
//! 插件包目录，无真实外呼。

use std::path::Path;

use tempfile::TempDir;

use crate::loader::discover_plugins;
use crate::{PluginError, PluginKind};

const VALID: &str = r##"{
  "name": "deepseek",
  "version": "1.0.0",
  "author": "aidog",
  "description": "DeepSeek platform plugin",
  "engines": { "aidog": ">=0.1.0" },
  "kind": "platform",
  "permissions": ["network:quota"],
  "ui": { "logo": "deepseek" }
}"##;

fn manifest_for(name: &str, version: &str, kind: &str) -> String {
    VALID
        .replace("deepseek", name)
        .replace("\"1.0.0\"", &format!("\"{version}\""))
        .replace("\"kind\": \"platform\"", &format!("\"kind\": \"{kind}\""))
}

/// 写一个版本包：`<root>/<kind>/<id>/<version>/manifest.json`。
fn write_pkg(root: &Path, kind: &str, id: &str, version: &str, json: &str) -> std::io::Result<()> {
    let dir = root.join(kind).join(id).join(version);
    std::fs::create_dir_all(&dir)?;
    std::fs::write(dir.join("manifest.json"), json)
}

#[test]
fn valid_package_loads_with_full_fields_and_location() {
    let tmp = TempDir::new().unwrap();
    write_pkg(tmp.path(), "platform", "deepseek", "1.0.0", VALID).unwrap();

    let mut plugins = discover_plugins(tmp.path()).expect("valid package must load");
    assert_eq!(plugins.len(), 1);
    let p = plugins.pop().unwrap();
    assert_eq!(p.manifest.name, "deepseek");
    assert_eq!(p.manifest.kind, PluginKind::Platform);
    assert_eq!(p.manifest.version.to_string(), "1.0.0");
    assert_eq!(p.manifest.ui.logo.as_deref(), Some("deepseek"));
    assert_eq!(
        p.dir,
        tmp.path().join("platform").join("deepseek").join("1.0.0")
    );
}

#[test]
fn multiple_plugins_and_versions_are_all_discovered() {
    let tmp = TempDir::new().unwrap();
    write_pkg(tmp.path(), "platform", "deepseek", "1.0.0", VALID).unwrap();
    write_pkg(tmp.path(), "platform", "deepseek", "1.1.0", &manifest_for("deepseek", "1.1.0", "platform")).unwrap();
    write_pkg(tmp.path(), "middleware", "my-validator", "0.2.0", &manifest_for("my-validator", "0.2.0", "middleware")).unwrap();

    let plugins = discover_plugins(tmp.path()).expect("all packages must load");
    let mut ids: Vec<String> = plugins.iter().map(|p| p.manifest.name.clone()).collect();
    ids.sort();
    assert_eq!(ids.len(), 3);
    // 同 id 多版本并存是布局设计的正常形态，不算重复 id。
    assert_eq!(ids.iter().filter(|i| *i == "deepseek").count(), 2);
}

#[test]
fn bad_version_directory_is_rejected_with_path() {
    let tmp = TempDir::new().unwrap();
    write_pkg(tmp.path(), "platform", "deepseek", "1.0", VALID).unwrap();

    match discover_plugins(tmp.path()) {
        Err(PluginError::BadLayout { path, message }) => {
            assert!(path.contains("deepseek"), "{path}");
            assert!(message.contains("1.0"), "{message}");
        }
        other => panic!("expected BadLayout, got {other:?}"),
    }
}

#[test]
fn unknown_kind_directory_is_rejected() {
    let tmp = TempDir::new().unwrap();
    write_pkg(tmp.path(), "widget", "gadget", "1.0.0", VALID).unwrap();

    match discover_plugins(tmp.path()) {
        Err(PluginError::BadLayout { path, message }) => {
            assert!(path.contains("widget"), "{path}");
            assert!(message.contains("widget"), "{message}");
        }
        other => panic!("expected BadLayout, got {other:?}"),
    }
}

#[test]
fn missing_manifest_file_is_rejected() {
    let tmp = TempDir::new().unwrap();
    let dir = tmp.path().join("platform").join("deepseek").join("1.0.0");
    std::fs::create_dir_all(&dir).unwrap();

    match discover_plugins(tmp.path()) {
        Err(PluginError::ManifestIo { path, .. }) => {
            assert!(path.ends_with("manifest.json"), "{path}");
        }
        other => panic!("expected ManifestIo, got {other:?}"),
    }
}

#[test]
fn directory_name_must_match_manifest_name_and_version() {
    let tmp = TempDir::new().unwrap();
    // 目录 id=other，manifest name=deepseek。
    write_pkg(tmp.path(), "platform", "other", "1.0.0", VALID).unwrap();

    match discover_plugins(tmp.path()) {
        Err(PluginError::Invalid { field, message }) => {
            assert_eq!(field, "manifest.name");
            assert!(message.contains("other") && message.contains("deepseek"), "{message}");
        }
        other => panic!("expected Invalid, got {other:?}"),
    }

    let tmp2 = TempDir::new().unwrap();
    write_pkg(tmp2.path(), "platform", "deepseek", "2.0.0", VALID).unwrap();
    match discover_plugins(tmp2.path()) {
        Err(PluginError::Invalid { field, message }) => {
            assert_eq!(field, "manifest.version");
            assert!(message.contains("2.0.0") && message.contains("1.0.0"), "{message}");
        }
        other => panic!("expected Invalid, got {other:?}"),
    }
}

#[test]
fn duplicate_plugin_id_across_kinds_is_rejected_at_loader_layer() {
    // DB 唯一约束兜底在票 05；本票加载层先判定：同 id 出现在两个 kind 目录下即拒。
    let tmp = TempDir::new().unwrap();
    write_pkg(tmp.path(), "platform", "deepseek", "1.0.0", VALID).unwrap();
    write_pkg(
        tmp.path(),
        "middleware",
        "deepseek",
        "1.0.0",
        &manifest_for("deepseek", "1.0.0", "middleware"),
    )
    .unwrap();

    match discover_plugins(tmp.path()) {
        Err(PluginError::DuplicateId { id }) => assert_eq!(id, "deepseek"),
        other => panic!("expected DuplicateId, got {other:?}"),
    }
}

#[test]
fn nonexistent_root_yields_empty() {
    let tmp = TempDir::new().unwrap();
    let plugins = discover_plugins(&tmp.path().join("nope")).expect("missing root is empty");
    assert!(plugins.is_empty());
}

#[test]
fn illegal_manifest_in_valid_layout_is_rejected_with_field() {
    let tmp = TempDir::new().unwrap();
    write_pkg(tmp.path(), "platform", "broken", "1.0.0", "{\"name\": \"broken\"}").unwrap();

    match discover_plugins(tmp.path()) {
        Err(PluginError::Invalid { field, message }) => {
            assert_eq!(field, "manifest");
            assert!(message.contains("version"), "{message}");
        }
        other => panic!("expected Invalid, got {other:?}"),
    }
}
