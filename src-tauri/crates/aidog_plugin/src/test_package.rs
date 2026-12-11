//! 包清单解析 / 校验测试（#259：一包多平台 + 命名空间前缀 + 中间件条目可识别）。

use crate::manifest::PluginKind;
use crate::package::{
    check_platform_code, parse_package_manifest, EntryKind, HOST_VERSION,
    SUPPORTED_INTERFACE_VERSIONS,
};

fn base_package(entries: serde_json::Value) -> String {
    base_package_kind(None, entries)
}

/// kind 传 Some 时在清单里显式声明包类型；None = 缺省（按 entries 推导）。
fn base_package_kind(kind: Option<&str>, entries: serde_json::Value) -> String {
    let kind_line = kind.map(|k| format!("\"kind\": \"{k}\",")).unwrap_or_default();
    format!(
        r#"{{
        "id": "zhipu",
        "name": "智谱",
        "version": "1.0.0",
        "author": "zhipu",
        "description": "智谱平台包",
        "engines": {{ "aidog": ">=0.1.0" }},
        "permissions": [],
        {kind_line}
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
fn quota_manifest_rejects_untrusted_endpoints() {
    let mut entry = platform_entry_json("glm", "glm");
    entry["quota"] = serde_json::json!({"script": "return {}", "endpoints": ["https://example.com/quota"]});
    let parse = |entry| parse_package_manifest(&base_package(serde_json::json!([entry])));
    assert!(parse(entry.clone()).unwrap().entries[0].quota.is_some());
    for endpoint in ["http://example.com/quota", "https://user@example.com/quota", "https://example.com/quota?x=1", "https://example.com/a/../quota"] {
        entry["quota"]["endpoints"] = serde_json::json!([endpoint]);
        assert!(parse(entry.clone()).is_err(), "{endpoint}");
    }
    let mut middleware = middleware_entry_json("other", "logger");
    middleware["quota"] = serde_json::json!({"script": "return {}", "endpoints": ["https://example.com/quota"]});
    assert!(parse(middleware).is_err());
}

#[test]
fn wasm_manifest_checks_version_and_path() {
    let mut entry = platform_entry_json("glm", "glm");
    entry["wasm"] = serde_json::json!({"path":"adapter.wasm", "interface_version":"1", "sha256":"0".repeat(64)});
    let parse = |entry| parse_package_manifest(&base_package(serde_json::json!([entry])));
    assert_eq!(parse(entry.clone()).unwrap().entries[0].wasm.as_ref().unwrap().path, "adapter.wasm");
    entry["wasm"]["interface_version"] = serde_json::json!("2");
    assert!(parse(entry.clone()).is_err());
    entry["wasm"]["interface_version"] = serde_json::json!("1");
    entry["wasm"]["path"] = serde_json::json!("../adapter.wasm");
    assert!(parse(entry).is_err());
    assert!(parse(platform_entry_json("glm", "glm")).unwrap().entries[0].wasm.is_none());
}

#[test]
fn middleware_hooks_manifest_contract() {
    let mut entry = middleware_entry_json("filter", "hooks");
    entry["wasm"] = serde_json::json!({"path":"filter.wasm", "interface_version":"1", "sha256":"0".repeat(64)});
    entry["config"] = serde_json::json!({"hooks": [
        {"phase":"inbound_group", "binding":"group"},
        {"phase":"inbound_platform", "binding":"platform"},
        {"phase":"outbound", "binding":"out"},
        {"phase":"classify", "binding":"classify"}
    ]});
    let parse = |value| parse_package_manifest(&base_package(serde_json::json!([value])));
    let parsed = parse(entry.clone()).unwrap();
    assert_eq!(parsed.entries[0].middleware_hooks().unwrap().hooks.len(), 4);
    let mut invalid = Vec::new();
    let mut value = entry.clone(); value.as_object_mut().unwrap().remove("wasm"); invalid.push(value);
    let mut value = entry.clone(); value["config"]["hooks"][1]["phase"] = serde_json::json!("inbound_group"); invalid.push(value);
    let mut value = entry.clone(); value["config"]["hooks"][0]["binding"] = serde_json::json!("  "); invalid.push(value);
    let mut value = entry.clone(); value["config"]["hooks"][0]["phase"] = serde_json::json!("unknown"); invalid.push(value);
    let mut value = entry.clone(); value["config"]["hooks"][0]["extra"] = serde_json::json!(true); invalid.push(value);
    let mut value = entry.clone(); value["config"]["extra"] = serde_json::json!(true); invalid.push(value);
    let mut value = entry.clone(); value["config"]["hooks"] = serde_json::json!([]); invalid.push(value);
    let mut value = entry.clone(); value["wasm"]["path"] = serde_json::json!("../filter.wasm"); invalid.push(value);
    let mut value = entry.clone(); value["wasm"]["sha256"] = serde_json::json!("bad"); invalid.push(value);
    for value in invalid { assert!(parse(value.clone()).is_err(), "accepted {value}"); }
    assert!(parse(middleware_entry_json("old", "example.http-logger")).is_ok());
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
    // 包类型缺省 = 按条目推导。
    assert_eq!(pkg.kind, PluginKind::Platform);
}

#[test]
fn rejects_mixed_platform_and_middleware() {
    // 包类型互斥：平台包不能混装中间件条目（2026-12-11 定案），反之亦然。
    let json = base_package(serde_json::json!([
        platform_entry_json("glm", "glm"),
        middleware_entry_json("logger", "example.http-logger")
    ]));
    let err = parse_package_manifest(&json).expect_err("mixed kinds must fail");
    assert!(err.to_string().contains("cannot mix platform and middleware"), "{err}");
}

#[test]
fn derives_package_kind_from_entries() {
    let json = base_package(serde_json::json!([middleware_entry_json("logger", "example.http-logger")]));
    let pkg = parse_package_manifest(&json).expect("valid package");
    assert_eq!(pkg.kind, PluginKind::Middleware);
}

#[test]
fn declared_package_kind_must_match_entries() {
    let json = base_package_kind(
        Some("middleware"),
        serde_json::json!([platform_entry_json("glm", "glm")]),
    );
    let err = parse_package_manifest(&json).expect_err("declared kind mismatch must fail");
    assert!(err.to_string().contains("does not match entry kind"), "{err}");
}

#[test]
fn rejects_unknown_package_kind() {
    let json = base_package_kind(
        Some("tool"),
        serde_json::json!([platform_entry_json("glm", "glm")]),
    );
    let err = parse_package_manifest(&json).expect_err("unknown kind must fail");
    assert!(err.to_string().contains("unknown value"), "{err}");
}

#[test]
fn declared_package_kind_matches_entries() {
    let json = base_package_kind(
        Some("platform"),
        serde_json::json!([
            platform_entry_json("glm", "glm"),
            platform_entry_json("glm_coding", "glm_coding")
        ]),
    );
    let pkg = parse_package_manifest(&json).expect("valid package");
    assert_eq!(pkg.kind, PluginKind::Platform);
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
fn rejects_unknown_kind_and_invalid_id_and_version() {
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
    let err = parse_package_manifest(&pkg).expect_err("invalid plugin version must fail");
    assert!(err.to_string().contains("not a valid plugin version"), "{err}");
}

#[test]
fn incomplete_endpoint_contract_reports_context() {
    let mut entry = platform_entry_json("a", "zhipu/glm");
    entry["contract"] = serde_json::json!([]);
    let err = parse_package_manifest(&base_package(serde_json::json!([entry])))
        .expect_err("missing declarations must fail")
        .to_string();
    let missing: Vec<_> = ["zhipu", "zhipu/glm", "default/0", "convert_request"]
        .into_iter()
        .filter(|part| !err.contains(part))
        .collect();
    assert!(missing.is_empty(), "missing context {missing:?}: {err}");
}

#[test]
fn endpoint_contract_matrix() {
    use crate::{ensure_supported, validate_contract, EndpointContract, CLIENT_FORMATS, OPERATIONS};
    let endpoints = vec!["default/0".to_owned()];
    let contract: Vec<_> = OPERATIONS.iter().flat_map(|operation| CLIENT_FORMATS.iter().map(move |format| EndpointContract {
        endpoint: "default/0".into(), operation: (*operation).into(), client_format: (*format).into(), state: "unsupported".into(), binding: None, extra_fields: None, upstream_format: None,
    })).collect();
    let mut failures = Vec::new();
    if let Err(err) = validate_contract("pkg", "pkg/item", &contract, &[], &endpoints) { failures.push(format!("unsupported rejected: {err}")); }
    if ensure_supported(&contract, "default/0", "convert_request", "default").is_ok() { failures.push("unsupported allowed".into()); }
    let mut variants: Vec<(String, _, _, String)> = Vec::new();
    let mut missing = contract.clone(); let op = missing.pop().map(|x| x.operation).unwrap_or_default(); variants.push(("missing declaration".into(), missing, Vec::new(), op));
    let mut duplicate = contract.clone(); duplicate.push(contract[0].clone()); variants.push(("duplicate declaration".into(), duplicate, Vec::new(), "convert_request".into()));
    let mut absent_binding = contract.clone(); absent_binding[0].state = "supported".into(); variants.push(("requires binding".into(), absent_binding, Vec::new(), "convert_request".into()));
    let mut dangling = contract.clone(); dangling[0].state = "supported".into(); dangling[0].binding = Some("missing".into()); variants.push(("missing export".into(), dangling, Vec::new(), "convert_request".into()));
    let mut duplicated_binding = contract.clone(); for item in &mut duplicated_binding[..2] { item.state = "supported".into(); item.binding = Some("shared".into()); } variants.push(("duplicate binding".into(), duplicated_binding, vec!["shared".into()], "convert_request".into()));
    let mut invalid = contract.clone(); invalid[0].client_format = "invalid".into(); variants.push(("invalid endpoint".into(), invalid, Vec::new(), "convert_request".into()));
    for (expected, items, exports, operation) in variants {
        match validate_contract("pkg", "pkg/item", &items, &exports, &endpoints) {
            Err(err) if err.contains(&expected) && ["pkg", "pkg/item", "default/0"].iter().all(|part| err.contains(part)) && err.contains(&operation) => {},
            result => failures.push(format!("{expected}: {result:?}")),
        }
    }
    assert!(failures.is_empty(), "{failures:#?}");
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

/// #285 R1/R2：接口版本可识别 + engines.aidog 满足宿主版本 → 通过校验（继续端点能力检查）；
/// 宿主版本过低或接口版本无法识别 → 拒绝且错误含字段名与原因。
#[test]
fn host_version_and_interface_version_gate() {
    let parse_with_engines = |engines: &str| {
        let pkg = base_package(serde_json::json!([platform_entry_json("glm", "glm")]))
            .replace(r#""engines": { "aidog": ">=0.1.0" }"#, &format!(r#""engines": {{ "aidog": "{}" }}"#, engines));
        parse_package_manifest(&pkg)
    };
    // R1：满足最低宿主版本 → 校验通过
    assert!(parse_with_engines(">=0.1.0").is_ok());
    assert!(parse_with_engines(&format!(">={}", HOST_VERSION)).is_ok());
    // R2：宿主版本过低 → 拒绝，错误含字段名与原因（含宿主当前版本）
    let error = parse_with_engines(">=99.0.0").unwrap_err();
    let (field, message) = match &error {
        crate::PluginError::Invalid { field, message } => (field.clone(), message.clone()),
        other => panic!("expected Invalid, got {other:?}"),
    };
    assert_eq!(field, "package.engines.aidog");
    assert!(message.contains("99.0.0") && message.contains(HOST_VERSION), "message: {message}");
    // R2：接口版本无法识别 → 拒绝，错误含字段名与原因
    let mut entry = platform_entry_json("glm", "glm");
    entry["wasm"] = serde_json::json!({"path":"adapter.wasm", "interface_version":"99", "sha256":"0".repeat(64)});
    let error = parse_package_manifest(&base_package(serde_json::json!([entry]))).unwrap_err();
    let (field, message) = match &error {
        crate::PluginError::Invalid { field, message } => (field.clone(), message.clone()),
        other => panic!("expected Invalid, got {other:?}"),
    };
    assert_eq!(field, "package.entries[0].wasm.interface_version");
    assert!(message.contains("99"), "message: {message}");
}

/// #285 R4：清单被接受的接口版本集 == 宿主常量名单（兼容名单与宿主实际接受一致）。
#[test]
fn interface_version_whitelist_matches_host_constant() {
    assert!(!SUPPORTED_INTERFACE_VERSIONS.is_empty());
    for version in SUPPORTED_INTERFACE_VERSIONS {
        let mut entry = platform_entry_json("glm", "glm");
        entry["wasm"] = serde_json::json!({"path":"adapter.wasm", "interface_version": version, "sha256":"0".repeat(64)});
        assert!(
            parse_package_manifest(&base_package(serde_json::json!([entry]))).is_ok(),
            "名单内的接口版本 {version} 必须被接受"
        );
    }
    // 名单外（相邻值）一律拒绝
    for version in ["0", "2", "1.1", ""] {
        let mut entry = platform_entry_json("glm", "glm");
        entry["wasm"] = serde_json::json!({"path":"adapter.wasm", "interface_version": version, "sha256":"0".repeat(64)});
        assert!(
            parse_package_manifest(&base_package(serde_json::json!([entry]))).is_err(),
            "名单外的接口版本 {version:?} 必须被拒绝"
        );
    }
}

#[test]
fn extra_fields_policy_declared_and_validated() {
    use crate::{extra_fields_policy, validate_contract, EndpointContract, CLIENT_FORMATS, OPERATIONS};
    let endpoints = vec!["default/0".to_owned()];
    let mk = |extra: Option<&str>| -> Vec<EndpointContract> {
        OPERATIONS.iter().flat_map(|operation| CLIENT_FORMATS.iter().map(move |format| EndpointContract {
            endpoint: "default/0".into(), operation: (*operation).into(), client_format: (*format).into(), state: "unsupported".into(), binding: None,
            extra_fields: extra.map(|e| e.to_owned()), upstream_format: None,
        })).collect()
    };
    let mut failures = Vec::new();
    // 缺省与显式 passthrough / reject / omit 均合法。
    for extra in [None, Some("passthrough"), Some("reject"), Some("omit")] {
        if let Err(err) = validate_contract("pkg", "pkg/item", &mk(extra), &[], &endpoints) {
            failures.push(format!("policy {extra:?} rejected: {err}"));
        }
    }
    // 词表外值拒绝，诊断含 endpoint / operation。
    if let Err(err) = validate_contract("pkg", "pkg/item", &mk(Some("strip")), &[], &endpoints) {
        if !(err.contains("invalid extra_fields policy") && err.contains("default/0") && err.contains("convert_request")) {
            failures.push(format!("invalid policy diagnostic mismatch: {err}"));
        }
    } else {
        failures.push("invalid extra_fields policy accepted".into());
    }
    // 缺声明与显式 passthrough 同为 passthrough；声明值生效。
    let none = mk(None);
    let declared = mk(Some("reject"));
    for format in CLIENT_FORMATS {
        if extra_fields_policy(&none, "default/0", "convert_request", format) != "passthrough" {
            failures.push(format!("missing declaration must default to passthrough ({format})"));
        }
        if extra_fields_policy(&declared, "default/0", "convert_request", format) != "reject" {
            failures.push(format!("declared policy not honored ({format})"));
        }
    }
    assert!(failures.is_empty(), "{failures:#?}");
}

// ── issue #282 R1b：upstream_format 字段与 raw 端点契约核验 ──

/// upstream_format 反序列化：缺省 None，带值原样保留；deny_unknown_fields 不受影响。
#[test]
fn upstream_format_field_parses_optional() {
    use crate::EndpointContract;
    let item: EndpointContract = serde_json::from_str(
        r#"{"endpoint":"default/0","operation":"convert_request","client_format":"claude_code","state":"supported","binding":"b","upstream_format":"acme_gateway"}"#,
    ).unwrap();
    assert_eq!(item.upstream_format.as_deref(), Some("acme_gateway"));
    let plain: EndpointContract = serde_json::from_str(
        r#"{"endpoint":"default/0","operation":"convert_request","client_format":"default","state":"unsupported"}"#,
    ).unwrap();
    assert_eq!(plain.upstream_format, None);
}

/// raw 端点核验：五 op 全 supported 且 upstream_format 匹配 → 通过；
/// 缺 op / upstream_format 不匹配 / state=unsupported → 拒绝。
#[test]
fn raw_protocol_contract_requires_all_ops_supported_with_upstream_format() {
    use crate::{validate_raw_protocol_contract, EndpointContract, OPERATIONS};
    let mk = |operation: &str, upstream: Option<&str>| EndpointContract {
        endpoint: "default/0".into(),
        operation: operation.into(),
        client_format: "claude_code".into(),
        state: "supported".into(),
        binding: Some(format!("b_{operation}")),
        extra_fields: None,
        upstream_format: upstream.map(|s| s.to_owned()),
    };
    let good: Vec<_> = OPERATIONS.iter().map(|op| mk(op, Some("acme_gateway"))).collect();
    assert_eq!(
        validate_raw_protocol_contract("acme", &good, &[("default/0", "acme_gateway")]),
        Ok(())
    );
    // 缺一个 op 的 supported 声明 → 拒绝
    let missing = good[..good.len() - 1].to_vec();
    let err = validate_raw_protocol_contract("acme", &missing, &[("default/0", "acme_gateway")]).unwrap_err();
    assert!(err.contains("requires a supported declaration") && err.contains("default/0"), "{err}");
    // upstream_format 不匹配 → 拒绝
    let mismatched: Vec<_> = OPERATIONS.iter().map(|op| mk(op, Some("other_format"))).collect();
    let err = validate_raw_protocol_contract("acme", &mismatched, &[("default/0", "acme_gateway")]).unwrap_err();
    assert!(err.contains("upstream_format") && err.contains("acme_gateway"), "{err}");
    // state=unsupported → 视同缺声明，拒绝
    let mut unsupported = good.clone();
    unsupported.last_mut().unwrap().state = "unsupported".into();
    unsupported.last_mut().unwrap().binding = None;
    assert!(validate_raw_protocol_contract("acme", &unsupported, &[("default/0", "acme_gateway")]).is_err());
    // 标准（无 raw 端点）包零约束
    assert_eq!(validate_raw_protocol_contract("acme", &[], &[]), Ok(()));
}

// ── 清单文案多语言（D6b）──

fn locale_map(codes: &[&str]) -> serde_json::Value {
    codes.iter().map(|c| (c.to_string(), serde_json::json!(format!("text-{c}")))).collect::<serde_json::Map<_, _>>().into()
}

fn package_with(field: &str, value: serde_json::Value) -> Result<crate::package::PackageManifest, crate::PluginError> {
    let mut doc: serde_json::Value = serde_json::from_str(&base_package(serde_json::json!([platform_entry_json("glm", "zhipu/glm")]))).unwrap();
    doc[field] = value;
    parse_package_manifest(&doc.to_string())
}

#[test]
fn localized_plain_string_still_passes() {
    for f in ["name", "author", "description"] {
        assert!(package_with(f, serde_json::json!("plain")).is_ok(), "{f}");
    }
}

#[test]
fn localized_map_with_en_us_passes_and_roundtrips() {
    let map = locale_map(&["en-US", "zh-Hans"]);
    for f in ["name", "author", "description"] {
        let m = package_with(f, map.clone()).unwrap_or_else(|e| panic!("{f}: {e}"));
        let got = match f { "name" => &m.name, "author" => &m.author, _ => &m.description };
        assert_eq!(serde_json::to_value(got).unwrap(), map, "{f}");
    }
}

#[test]
fn localized_map_without_en_us_rejected_for_unofficial() {
    for f in ["name", "author", "description"] {
        let err = package_with(f, locale_map(&["zh-Hans", "ja-JP"])).expect_err(f);
        assert!(err.to_string().contains(&format!("package.{f}")), "{err}");
    }
}

#[test]
fn localized_map_with_unknown_locale_rejected() {
    for f in ["name", "author", "description"] {
        assert!(package_with(f, locale_map(&["en-US", "xx-XX"])).is_err(), "{f}");
    }
}

#[test]
fn localized_map_with_empty_value_rejected() {
    assert!(package_with("name", serde_json::json!({"en-US": "  "})).is_err());
}

#[test]
fn official_requires_all_eight_locales() {
    use crate::package::{LocalizedText, LOCALES};
    let full: LocalizedText = serde_json::from_value(locale_map(&LOCALES)).unwrap();
    assert!(full.check_official("package.name").is_ok());
    let seven: LocalizedText = serde_json::from_value(locale_map(&LOCALES[..7])).unwrap();
    let err = seven.check_official("package.name").unwrap_err().to_string();
    assert!(err.contains("package.name") && err.contains("es-ES"), "{err}");
    let plain = LocalizedText::Plain("x".into());
    assert!(plain.check_official("package.name").is_err());
}
