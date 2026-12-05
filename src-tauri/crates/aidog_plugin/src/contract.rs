use std::collections::BTreeSet;
use serde::{Deserialize, Serialize};
use serde_json::Value;

pub const OPERATIONS: &[&str] = &["convert_request", "convert_response", "parse_sse", "extract_usage", "classify_upstream_error"];
pub const CLIENT_FORMATS: &[&str] = &["claude_code", "codex_tui", "default"];

/// preset.endpoints 的条目引用：`<分支>/<下标>`（多协议端点按下标区分）。
pub fn preset_endpoint_refs(preset: &Value) -> Vec<String> {
    let mut refs = Vec::new();
    for (branch, entries) in preset["endpoints"].as_object().into_iter().flatten() {
        for (i, _) in entries.as_array().into_iter().flatten().enumerate() {
            refs.push(format!("{branch}/{i}"));
        }
    }
    refs
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct EndpointContract {
    pub endpoint: String,
    pub operation: String,
    pub client_format: String,
    pub state: String,
    #[serde(default)]
    pub binding: Option<String>,
    /// 未建模顶层字段（`ChatRequest::extra` flatten）的处理声明（issue #262）：
    /// `passthrough`（缺省，随请求透传）/ `reject`（明确报错）/ `omit`（剥离）。
    #[serde(default)]
    pub extra_fields: Option<String>,
    /// 上游 wire 格式标识（issue #282 R1b）：词表外专有协议端点的声明必带，
    /// 值 = 端点 preset `protocol` 原值；标准协议端点缺省 None。分发键仍是
    /// `client_format`（Runtime::adapt 按它找 binding），本字段只作路由匹配标签。
    #[serde(default)]
    pub upstream_format: Option<String>,
}

pub const EXTRA_FIELDS_POLICIES: &[&str] = &["passthrough", "reject", "omit"];

/// 该 (endpoint, operation, client_format) 声明下的未建模字段策略；缺声明或缺省 = passthrough。
pub fn extra_fields_policy<'a>(contract: &'a [EndpointContract], endpoint: &str, operation: &str, client_format: &str) -> &'a str {
    contract
        .iter()
        .find(|item| item.endpoint == endpoint && item.operation == operation && item.client_format == client_format)
        .and_then(|item| item.extra_fields.as_deref())
        .unwrap_or("passthrough")
}

pub fn validate_contract(package: &str, code: &str, contract: &[EndpointContract], exports: &[String], endpoints: &[String]) -> Result<(), String> {
    let context = |endpoint: &str, operation: &str, message: &str| format!("package={package} code={code} endpoint={endpoint} operation={operation}: {message}");
    let mut declarations = BTreeSet::new();
    let mut bindings = BTreeSet::new();
    for item in contract {
        let fail = |message: &str| context(&item.endpoint, &item.operation, message);
        if !endpoints.contains(&item.endpoint) || !OPERATIONS.contains(&item.operation.as_str()) || !CLIENT_FORMATS.contains(&item.client_format.as_str()) {
            return Err(fail("invalid endpoint, operation or client format"));
        }
        if let Some(policy) = item.extra_fields.as_deref()
            && !EXTRA_FIELDS_POLICIES.contains(&policy)
        {
            return Err(fail("invalid extra_fields policy"));
        }
        if !declarations.insert((&item.endpoint, &item.operation, &item.client_format)) {
            return Err(fail("duplicate declaration"));
        }
        match (item.state.as_str(), item.binding.as_deref()) {
            ("unsupported", None) => {},
            ("supported", Some(binding)) if !binding.is_empty() => {
                if !bindings.insert(binding) { return Err(fail("duplicate binding")); }
                if !exports.iter().any(|export| export == binding) { return Err(fail("missing export")); }
            },
            ("supported", _) => return Err(fail("supported operation requires binding")),
            _ => return Err(fail("invalid state or unsupported binding")),
        }
    }
    for endpoint in endpoints {
        for operation in OPERATIONS {
            for format in CLIENT_FORMATS {
                if !contract.iter().any(|item| item.endpoint == *endpoint && item.operation == *operation && item.client_format == *format) {
                    return Err(context(endpoint, operation, &format!("missing declaration for client format {format}")));
                }
            }
        }
    }
    Ok(())
}

pub fn ensure_supported(contract: &[EndpointContract], endpoint: &str, operation: &str, client_format: &str) -> Result<(), String> {
    match contract.iter().find(|item| item.endpoint == endpoint && item.operation == operation && item.client_format == client_format) {
        Some(item) if item.state == "supported" => Ok(()),
        Some(_) => Err(format!("unsupported endpoint={endpoint} operation={operation} client_format={client_format}")),
        None => Err(format!("missing declaration endpoint={endpoint} operation={operation} client_format={client_format}")),
    }
}

/// 词表外专有协议端点的契约核验（issue #282 R1b，安装层 fail closed）：
/// 每个 raw 端点引用（`<分支>/<下标>`）必须五操作全部有 supported 声明，
/// 且该声明携带 `upstream_format` == 端点 preset `protocol` 原值。
/// 词表（哪些协议算 raw）由调用方持有——本 crate 不依赖宿主协议枚举；
/// `raw_endpoints` 元素 = (endpoint 引用, raw 协议名)。
pub fn validate_raw_protocol_contract(code: &str, contract: &[EndpointContract], raw_endpoints: &[(&str, &str)]) -> Result<(), String> {
    for (endpoint, upstream) in raw_endpoints {
        for operation in OPERATIONS {
            let fail = |message: String| format!("code={code} endpoint={endpoint} operation={operation}: {message}");
            let Some(item) = contract.iter().find(|item| item.endpoint == *endpoint && item.operation == *operation && item.state == "supported") else {
                return Err(fail("raw protocol endpoint requires a supported declaration".into()));
            };
            if item.upstream_format.as_deref() != Some(*upstream) {
                return Err(fail(format!(
                    "supported declaration carries upstream_format {:?}, expected {upstream:?}",
                    item.upstream_format
                )));
            }
        }
    }
    Ok(())
}
