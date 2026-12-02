//! 包清单解析 / 校验测试（#259：一包多平台 + 命名空间前缀 + 中间件条目可识别）。

use crate::package::{check_platform_code, parse_package_manifest, EntryKind};

fn base_package(entries: serde_json::Value) -> String {
    format!(
        r#"{{
        "id": "zhipu",
        "name": "智谱",
        "version": "1.0.0",
        "author": "zhipu",
        "description": "智谱平台包",
        "engines": {{ "aidog": ">=0.1.0" }},
        "permissions": [],
        "entries": {entries}
    }}"#
    )
}

fn platform_entry_json(id: &str, code: &str) -> serde_json::Value {
    serde_json::json!({
        "id": id,
        "kind": "platform",
        "version": "1.0.0",
        "code": code,
        "preset": {
            "endpoints": { "default": [{ "protocol": "openai", "base_url": "https://open.bigmodel.cn/api/paas/v4" }] },
            "name": { "zh-Hans": "智谱", "en-US": "Zhipu" }
        },
        "models": [
            { "model_id": "glm-4.6", "price": { "input": 1.0, "output": 2.0 } }
        ]
    })
}

fn middleware_entry_json(id: &str, type_name: &str) -> serde_json::Value {
    serde_json::json!({
        "id": id,
        "kind": "middleware",
        "version": "0.2.0",
        "type": type_name,
        "config": { "interval": 30 }
    })
}

#[test]
fn parses_multi_platform_package() {
    let json = base_package(serde_json::json!([
        platform_entry_json("glm", "glm"),
        platform_entry_json("glm_coding", "glm_coding")
    ]));
    let pkg = parse_package_manifest(&json).expect("valid package");
    assert_eq!(pkg.id, "zhipu");
    assert_eq!(pkg.entries.len(), 2);
    assert_eq!(pkg.entries[0].kind, EntryKind::Platform);
    assert_eq!(pkg.entries[0].code, "glm");
    assert_eq!(pkg.entries[1].code, "glm_coding");
    assert_eq!(pkg.entries[0].models.len(), 1);
    assert_eq!(pkg.version.to_string(), "1.0.0");
}

#[test]
fn parses_mixed_platform_and_middleware() {
    let json = base_package(serde_json::json!([
        platform_entry_json("glm", "glm"),
        middleware_entry_json("logger", "example.http-logger")
    ]));
    let pkg = parse_package_manifest(&json).expect("valid package");
    assert_eq!(pkg.entries.len(), 2);
    let mid = &pkg.entries[1];
    assert_eq!(mid.kind, EntryKind::Middleware);
    assert_eq!(mid.r#type, "example.http-logger");
    assert_eq!(mid.config.get("interval"), Some(&serde_json::json!(30)));
    assert!(mid.code.is_empty());
}

#[test]
fn rejects_duplicate_platform_code_within_package() {
    let json = base_package(serde_json::json!([
        platform_entry_json("a", "glm"),
        platform_entry_json("b", "glm")
    ]));
    let err = parse_package_manifest(&json).expect_err("duplicate code must fail");
    assert!(err.to_string().contains("duplicate platform code"), "{err}");
}

#[test]
fn rejects_duplicate_entry_id() {
    let json = base_package(serde_json::json!([
        platform_entry_json("same", "glm"),
        platform_entry_json("same", "other")
    ]));
    let err = parse_package_manifest(&json).expect_err("duplicate entry id must fail");
    assert!(err.to_string().contains("duplicate entry id"), "{err}");
}

#[test]
fn rejects_empty_entries() {
    let json = base_package(serde_json::json!([]));
    let err = parse_package_manifest(&json).expect_err("empty entries must fail");
    assert!(err.to_string().contains("at least one entry"), "{err}");
}

#[test]
fn rejects_bad_preset_shape() {
    let mut e = platform_entry_json("a", "glm");
    e["preset"] = serde_json::json!({ "name": {} });
    let json = base_package(serde_json::json!([e]));
    let err = parse_package_manifest(&json).expect_err("preset without endpoints must fail");
    assert!(err.to_string().contains("endpoints"), "{err}");
}

#[test]
fn rejects_model_without_model_id() {
    let mut e = platform_entry_json("a", "glm");
    e["models"] = serde_json::json!([{ "display_name": "no id" }]);
    let json = base_package(serde_json::json!([e]));
    let err = parse_package_manifest(&json).expect_err("model without model_id must fail");
    assert!(err.to_string().contains("model_id"), "{err}");
}

#[test]
fn middleware_entry_must_not_carry_platform_fields() {
    let mut e = middleware_entry_json("logger", "example.logger");
    e["code"] = serde_json::json!("glm");
    let json = base_package(serde_json::json!([e]));
    let err = parse_package_manifest(&json).expect_err("middleware with code must fail");
    assert!(err.to_string().contains("only platform entries"), "{err}");
}

#[test]
fn rejects_unknown_kind_and_bad_id_and_bad_semver() {
    let mut e = platform_entry_json("a", "glm");
    e["kind"] = serde_json::json!("hook");
    let err = parse_package_manifest(&base_package(serde_json::json!([e])))
        .expect_err("unknown kind must fail");
    assert!(err.to_string().contains("unknown value"), "{err}");

    let pkg = base_package(serde_json::json!([platform_entry_json("a", "glm")]));
    let pkg = pkg.replace("\"id\": \"zhipu\"", "\"id\": \"Bad Id\"");
    let err = parse_package_manifest(&pkg).expect_err("non-slug id must fail");
    assert!(err.to_string().contains("not a valid package id"), "{err}");

    let pkg = base_package(serde_json::json!([platform_entry_json("a", "glm")]))
        .replace("\"version\": \"1.0.0\"", "\"version\": \"abc\"");
    let err = parse_package_manifest(&pkg).expect_err("bad semver must fail");
    assert!(err.to_string().contains("not a valid semver"), "{err}");
}

// ── 命名空间前缀归属 ──

#[test]
fn non_official_code_requires_package_prefix() {
    let err = check_platform_code(false, "acme", "bare").expect_err("missing prefix must fail");
    assert!(err.contains("缺少命名空间前缀"), "{err}");
    assert!(err.contains("acme/"), "{err}");

    let err = check_platform_code(false, "acme", "other/x").expect_err("wrong prefix must fail");
    assert!(err.contains("缺少命名空间前缀"), "{err}");

    let err = check_platform_code(false, "acme", "acme/").expect_err("bare prefix must fail");
    assert!(err.contains("缺少命名空间前缀"), "{err}");

    check_platform_code(false, "acme", "acme/models").expect("prefixed code passes");
}

#[test]
fn official_code_has_no_prefix_restriction() {
    check_platform_code(true, "zhipu", "glm").expect("official builtin code passes");
    check_platform_code(true, "zhipu", "zhipu/glm").expect("official prefixed code passes");
    check_platform_code(false, "acme", "").expect_err("empty code fails");
}
