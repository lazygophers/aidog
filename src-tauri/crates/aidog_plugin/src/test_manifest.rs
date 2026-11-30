//! manifest 解析 / 校验测试（票 01 R1/R2 的解析半边）。

use crate::manifest::{
    parse_manifest, BadgeSlot, FieldType, PanelSlot, PluginKind, BADGE_SLOTS, FIELD_TYPES,
    KINDS, PANEL_SLOTS,
};

const VALID: &str = r##"{
  "name": "deepseek",
  "version": "1.0.0",
  "author": "aidog",
  "description": "DeepSeek platform plugin",
  "engines": { "aidog": ">=0.1.0" },
  "kind": "platform",
  "permissions": ["network:quota"],
  "ui": {
    "badges": [{ "slot": "platform_card", "label": "DS", "color": "#4D6BFE" }],
    "settings": [
      { "key": "base_url", "type": "string", "label": "Base URL" },
      { "key": "plan", "type": "select", "label": "Plan", "options": ["standard", "pro"] }
    ],
    "panels": [{ "slot": "platform_detail" }],
    "locales": { "zh-Hans": { "platform.name": "深度求索" } },
    "logo": "deepseek",
    "color": "#4D6BFE"
  }
}"##;

fn err_field(json: &str) -> (String, String) {
    match parse_manifest(json) {
        Err(crate::PluginError::Invalid { field, message }) => (field, message),
        other => panic!("expected Invalid, got {other:?}"),
    }
}

#[test]
fn valid_manifest_parses_with_all_fields() {
    let m = parse_manifest(VALID).expect("valid manifest must parse");
    assert_eq!(m.name, "deepseek");
    assert_eq!(m.version.to_string(), "1.0.0");
    assert_eq!(m.author, "aidog");
    assert_eq!(m.description, "DeepSeek platform plugin");
    assert_eq!(m.engines.aidog.to_string(), ">=0.1.0");
    assert_eq!(m.kind, PluginKind::Platform);
    assert_eq!(m.permissions, vec!["network:quota".to_string()]);

    assert_eq!(m.ui.badges.len(), 1);
    assert_eq!(m.ui.badges[0].slot, BadgeSlot::PlatformCard);
    assert_eq!(m.ui.badges[0].label, "DS");
    assert_eq!(m.ui.badges[0].color.as_deref(), Some("#4D6BFE"));

    assert_eq!(m.ui.settings.len(), 2);
    assert_eq!(m.ui.settings[0].key, "base_url");
    assert_eq!(m.ui.settings[0].r#type, FieldType::String);
    assert_eq!(m.ui.settings[1].r#type, FieldType::Select);
    assert_eq!(m.ui.settings[1].options, vec!["standard", "pro"]);

    assert_eq!(m.ui.panels.len(), 1);
    assert_eq!(m.ui.panels[0].slot, PanelSlot::PlatformDetail);

    assert_eq!(
        m.ui.locales.get("zh-Hans").map(|l| l.get("platform.name")),
        Some(Some(&"深度求索".to_string()))
    );
    assert_eq!(m.ui.logo.as_deref(), Some("deepseek"));
    assert_eq!(m.ui.color.as_deref(), Some("#4D6BFE"));
}

#[test]
fn empty_ui_object_is_valid() {
    let json = r##"{
      "name": "x", "version": "0.1.0", "author": "a", "description": "d",
      "engines": { "aidog": ">=0.1.0" }, "kind": "middleware",
      "permissions": [], "ui": {}
    }"##;
    let m = parse_manifest(json).expect("empty ui must parse");
    assert_eq!(m.kind, PluginKind::Middleware);
    assert!(m.ui.badges.is_empty());
}

#[test]
fn missing_required_field_is_rejected_and_located() {
    // 缺 name：serde 错误消息含字段名。
    let json = VALID.replace("\"name\": \"deepseek\",", "");
    let (field, message) = err_field(&json);
    assert_eq!(field, "manifest");
    assert!(message.contains("name"), "message must name the field: {message}");
}

#[test]
fn empty_required_field_is_rejected_with_field_path() {
    let json = VALID.replace("\"author\": \"aidog\"", "\"author\": \"  \"");
    let (field, message) = err_field(&json);
    assert_eq!(field, "manifest.author");
    assert!(message.contains("non-empty"));
}

#[test]
fn unknown_kind_is_rejected_with_field_path() {
    let json = VALID.replace("\"kind\": \"platform\"", "\"kind\": \"widget\"");
    let (field, message) = err_field(&json);
    assert_eq!(field, "manifest.kind");
    assert!(message.contains("widget") && message.contains("platform"), "{message}");
}

#[test]
fn unknown_badge_slot_is_rejected_with_field_path() {
    let json = VALID.replace("\"slot\": \"platform_card\"", "\"slot\": \"sidebar\"");
    let (field, message) = err_field(&json);
    assert_eq!(field, "ui.badges[0].slot");
    assert!(message.contains("sidebar"), "{message}");
}

#[test]
fn unknown_setting_type_is_rejected_with_field_path() {
    let json = VALID.replace("\"type\": \"string\"", "\"type\": \"richtext\"");
    let (field, message) = err_field(&json);
    assert_eq!(field, "ui.settings[0].type");
    assert!(message.contains("richtext"), "{message}");
}

#[test]
fn select_without_options_and_string_with_options_are_rejected() {
    let no_opts = VALID.replace(", \"options\": [\"standard\", \"pro\"]", "");
    let (field, message) = err_field(&no_opts);
    assert_eq!(field, "ui.settings[1].options");
    assert!(message.contains("select"), "{message}");

    let with_opts = VALID.replace("\"type\": \"string\"", "\"type\": \"string\", \"options\": [\"a\"]");
    let (field, _) = err_field(&with_opts);
    assert_eq!(field, "ui.settings[0].options");
}

#[test]
fn invalid_semver_version_and_engine_requirement_are_rejected() {
    let bad_ver = VALID.replace("\"version\": \"1.0.0\"", "\"version\": \"one\"");
    let (field, _) = err_field(&bad_ver);
    assert_eq!(field, "manifest.version");

    let bad_engine = VALID.replace("\">=0.1.0\"", "\"latest\"");
    let (field, _) = err_field(&bad_engine);
    assert_eq!(field, "manifest.engines.aidog");
}

#[test]
fn ui_code_entry_fields_are_denied() {
    // ui{} 禁 component/entry 代码入口字段：deny_unknown_fields 硬拦
    // （serde 一次只报第一个未知字段，两个键分开验）。
    let json = VALID.replace(
        "\"badges\":",
        "\"component\": \"./index.js\", \"badges\":",
    );
    let (field, message) = err_field(&json);
    assert_eq!(field, "manifest");
    assert!(message.contains("component"), "{message}");

    let json2 = VALID.replace(
        "\"badges\":",
        "\"entry\": \"main.js\", \"badges\":",
    );
    let (_, message2) = err_field(&json2);
    assert!(message2.contains("entry"), "{message2}");

    // manifest 顶层同样禁未知字段。
    let top = VALID.replace("\"kind\":", "\"main\": \"index.js\", \"kind\":");
    let (field, message) = err_field(&top);
    assert_eq!(field, "manifest");
    assert!(message.contains("main"), "{message}");
}

#[test]
fn invalid_json_reports_manifest_io_style_invalid() {
    match parse_manifest("{ not json") {
        Err(crate::PluginError::Invalid { field, .. }) => assert_eq!(field, "manifest"),
        other => panic!("expected Invalid, got {other:?}"),
    }
}

#[test]
fn vocabularies_are_nonempty_host_enums() {
    assert_eq!(KINDS, &["platform", "middleware"]);
    assert_eq!(BADGE_SLOTS, &["platform_card", "group_card"]);
    assert_eq!(PANEL_SLOTS, &["platform_detail"]);
    assert_eq!(
        FIELD_TYPES,
        &["string", "number", "boolean", "select"]
    );
}
