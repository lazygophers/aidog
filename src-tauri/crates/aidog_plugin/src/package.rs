//! 包清单（`package.json`）解析与校验：包 = 分发单位，一份清单登记多条目（#259）。
//!
//! 四个维度在清单里分别表示、不互相推导：包 id（`id`）、条目类型（`entries[].kind`）、
//! 平台 code（`entries[].code`）、请求协议（`entries[].preset.endpoints[].protocol`）。
//!
//! 校验规则（装前全量，任一失败整包拒绝）：
//! - `id`：slug，`[a-z0-9][a-z0-9_-]*`（同时充当非官方包的命名空间前缀）。
//! - `engines.aidog`：最低宿主版本（semver requirement，须匹配当前宿主版本，#285）。
//! - 包 `kind`（包类型）：platform / middleware 互斥——平台包不能混装中间件条目，
//!   反之亦然；同类型条目可多个。显式声明须与条目一致，缺省按条目推导（兼容旧清单）。
//! - 条目 ≥ 1；条目 `id` 包内唯一；`kind` 宿主词表（platform / middleware）。
//! - platform 条目：`code` 非空且包内唯一；`preset` 为对象且含 `endpoints`（数组）
//!   与 `name`（对象）；`models[]` 每项含非空 `model_id`。middleware 条目不得携带
//!   platform 专属字段（code / preset / models）；`type` 非空。
//! - 命名空间前缀（宿主归属规则）：非官方包的平台 code 必须带 `<包 id>/` 前缀
//!   （官方包由签名验定，无前缀限制）；校验在安装层调 [`check_platform_code`]。
//!
//! 包格式预留「从内置 registry 清单生成的包」形态（#270 输入）：preset / models
//! 沿用内置 registry 的 platform.json / model.json 形状，本 crate 不做形状改写。

use serde::{Deserialize, Serialize};

use crate::manifest::{EngineReqs, PluginKind};
use crate::version::PluginVersion;
use crate::PluginError;

/// 平台条目 kind（复用宿主词表，与 manifest.kind 同源）。
pub const ENTRY_KINDS: &[&str] = crate::manifest::KINDS;

/// 宿主支持的插件 WASM 接口版本名单（#285）：发布说明的兼容名单与这里一致，
/// 本常量是唯一真值源；不在名单内的接口版本一律拒绝，不承诺固定兼容窗口。
pub const SUPPORTED_INTERFACE_VERSIONS: &[&str] = &["1"];

/// 宿主版本（#285 激活前校验的比对基准）。crate 版本随 workspace 同步 `.version`
/// （scripts/sync-version.mjs），与 aidog_core 的 env!("CARGO_PKG_VERSION") 同值。
pub const HOST_VERSION: &str = env!("CARGO_PKG_VERSION");

/// 程序支持的界面语言（与前端 8 个 locale 一致）。
pub const LOCALES: [&str; 8] = [
    "zh-Hans", "en-US", "ar-SA", "fr-FR", "de-DE", "ru-RU", "ja-JP", "es-ES",
];

/// 清单文案：纯字符串（旧写法）或「语言代码 → 文本」对象。原样序列化，前端按当前语言取值。
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(untagged)]
pub enum LocalizedText {
    Plain(String),
    Map(std::collections::BTreeMap<String, String>),
}

impl LocalizedText {
    /// 通用校验：非空；对象写法的语言代码须在 [`LOCALES`] 内、值非空，且含 `en-US`。
    pub fn validate(&self, field: &str) -> Result<(), PluginError> {
        match self {
            Self::Plain(s) => check_non_empty(s, field),
            Self::Map(m) => {
                for (code, text) in m {
                    if !LOCALES.contains(&code.as_str()) {
                        return Err(invalid(field, format!("unsupported locale \"{code}\" (allowed: {})", LOCALES.join(", "))));
                    }
                    check_non_empty(text, &format!("{field}.{code}"))?;
                }
                if !m.contains_key("en-US") {
                    return Err(invalid(field, "locale map must contain en-US".into()));
                }
                Ok(())
            }
        }
    }

    /// 官方包要求：8 种语言齐全（纯字符串视为缺全部）。
    pub fn check_official(&self, field: &str) -> Result<(), PluginError> {
        let missing: Vec<&str> = LOCALES
            .iter()
            .copied()
            .filter(|c| !matches!(self, Self::Map(m) if m.contains_key(*c)))
            .collect();
        if missing.is_empty() {
            Ok(())
        } else {
            Err(invalid(field, format!("official package must provide all 8 locales, missing: {}", missing.join(", "))))
        }
    }
}

/// 通过校验的包清单。
#[derive(Debug, Clone, PartialEq)]
pub struct PackageManifest {
    /// 包 id（slug；非官方包的平台 code 命名空间前缀）。
    pub id: String,
    pub name: LocalizedText,
    pub version: PluginVersion,
    pub author: LocalizedText,
    pub description: LocalizedText,
    pub engines: EngineReqs,
    /// 包类型：包内全部条目的 kind（platform / middleware 互斥，同类可多个）。
    pub kind: PluginKind,
    pub permissions: Vec<String>,
    pub entries: Vec<PackageEntry>,
}

/// 包内一条目。platform / middleware 两形态按 `kind` 区分，未用字段为空。
#[derive(Debug, Clone, PartialEq)]
pub struct PackageEntry {
    /// 条目 id，包内唯一。
    pub id: String,
    pub kind: EntryKind,
    /// 条目实现版本（独立于包版本）。
    pub version: PluginVersion,
    /// platform 专属：平台 code（官方包可为内置 code；非官方必须带 `<包 id>/` 前缀）。
    pub code: String,
    /// platform 专属：platform.json 形状的默认配置（端点 / 模型链 / 计价 / 限频 / 高峰）。
    pub preset: serde_json::Value,
    /// platform 专属：model.json 形状的模型条目（计价与参数真值）。
    pub models: Vec<serde_json::Value>,
    /// middleware 专属：条目类型名（宿主当前不认识的类型原样保留入库）。
    pub r#type: String,
    /// middleware 专属：类型专属声明块（宿主不解析，原样入库）。
    pub config: serde_json::Value,
    /// platform 专属：端点能力契约（`contract` 段；声明式条目缺省 = 无插件实现）。
    pub contract: Vec<crate::contract::EndpointContract>,
    pub wasm: Option<WasmModule>,
    /// 平台额度脚本和允许访问的固定端点。
    pub quota: Option<QuotaContract>,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct QuotaContract {
    pub script: String,
    pub endpoints: Vec<String>,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct WasmModule {
    pub path: String,
    pub interface_version: String,
    pub sha256: String,
}

/// 独立中间件管线声明，供宿主按阶段查找 WASM 导出函数。
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct MiddlewareHooks {
    pub hooks: Vec<MiddlewareHook>,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct MiddlewareHook {
    pub phase: MiddlewarePhase,
    pub binding: String,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, PartialOrd, Ord, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum MiddlewarePhase {
    InboundGroup,
    InboundPlatform,
    Outbound,
    Classify,
}

impl PackageEntry {
    /// 返回已校验的 hooks 声明；其他中间件类型返回 None。
    pub fn middleware_hooks(&self) -> Option<MiddlewareHooks> {
        if self.kind == EntryKind::Middleware && self.r#type == "hooks" {
            serde_json::from_value(self.config.clone()).ok()
        } else {
            None
        }
    }
}

/// 条目类型词表（宿主枚举）。
#[derive(Debug, Clone, Copy, PartialEq, Eq, PartialOrd, Ord)]
pub enum EntryKind {
    Platform,
    Middleware,
}

impl EntryKind {
    pub fn as_str(&self) -> &'static str {
        match self {
            Self::Platform => "platform",
            Self::Middleware => "middleware",
        }
    }
}

// ── 原始结构（serde 边界）：kind 留 String 以便校验层报出精确字段路径 ──

#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct RawPackage {
    id: String,
    name: LocalizedText,
    version: String,
    author: LocalizedText,
    description: LocalizedText,
    engines: RawEngines,
    #[serde(default)]
    permissions: Vec<String>,
    /// 包类型（platform / middleware）；缺省按 entries 推导。
    #[serde(default)]
    kind: Option<String>,
    entries: Vec<RawEntry>,
}

#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct RawEngines {
    aidog: String,
}

#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct RawEntry {
    id: String,
    kind: String,
    version: String,
    /// platform 专属；middleware 条目必须缺省（ deny_unknown_fields 拦不住同结构,
    /// 这里全部 default + 校验层按 kind 拒绝异种字段）。
    #[serde(default)]
    code: String,
    #[serde(default)]
    preset: Option<serde_json::Value>,
    #[serde(default)]
    models: Vec<serde_json::Value>,
    #[serde(default)]
    r#type: String,
    #[serde(default)]
    config: Option<serde_json::Value>,
    #[serde(default)]
    contract: Option<Vec<crate::contract::EndpointContract>>,
    #[serde(default)]
    exports: Vec<String>,
    #[serde(default)]
    wasm: Option<WasmModule>,
    #[serde(default)]
    quota: Option<QuotaContract>,
}

fn invalid(field: &str, message: String) -> PluginError {
    PluginError::Invalid {
        field: field.to_string(),
        message,
    }
}

fn check_non_empty(value: &str, field: &str) -> Result<(), PluginError> {
    if value.trim().is_empty() {
        Err(invalid(field, "must be non-empty".to_string()))
    } else {
        Ok(())
    }
}

/// 包 id 规则：slug，`[a-z0-9][a-z0-9_-]*`。
fn is_slug(s: &str) -> bool {
    let mut chars = s.chars();
    match chars.next() {
        Some(c) if c.is_ascii_lowercase() || c.is_ascii_digit() => {}
        _ => return false,
    }
    chars.all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '_' || c == '-')
}

/// 命名空间前缀归属校验（宿主规则，安装层调用）：
/// 非官方包的平台 code 必须以 `<包 id>/` 开头且前缀后有非空主体；官方包无前缀限制。
pub fn check_platform_code(official: bool, package_id: &str, code: &str) -> Result<(), String> {
    check_non_empty(code, "code").map_err(|e| e.to_string())?;
    if official {
        return Ok(());
    }
    let prefix = format!("{package_id}/");
    let rest = code.strip_prefix(&prefix).unwrap_or("");
    if rest.is_empty() {
        return Err(format!(
            "平台 code \"{code}\" 缺少命名空间前缀：非官方包的 code 必须以 \"{prefix}\" 开头"
        ));
    }
    Ok(())
}

/// 解析 + 全量校验包清单 JSON 文本。
pub fn parse_package_manifest(json: &str) -> Result<PackageManifest, PluginError> {
    let raw: RawPackage = serde_json::from_str(json).map_err(|e| PluginError::Invalid {
        field: "package".to_string(),
        message: e.to_string(),
    })?;

    check_non_empty(&raw.id, "package.id")?;
    if !is_slug(&raw.id) {
        return Err(invalid(
            "package.id",
            format!(
                "\"{}\" is not a valid package id (expected slug [a-z0-9][a-z0-9_-]*)",
                raw.id
            ),
        ));
    }
    raw.name.validate("package.name")?;
    raw.author.validate("package.author")?;
    raw.description.validate("package.description")?;
    let version = PluginVersion::parse(&raw.version).map_err(|e| invalid("package.version", e))?;
    let aidog: semver::VersionReq = raw.engines.aidog.parse().map_err(|_| {
        invalid(
            "package.engines.aidog",
            format!("\"{}\" is not a valid semver requirement", raw.engines.aidog),
        )
    })?;
    // 最低宿主版本（#285）：激活前拒绝版本过低的宿主，错误含字段名与原因。
    let host: semver::Version = HOST_VERSION.parse().expect("workspace version is valid semver");
    if !aidog.matches(&host) {
        return Err(invalid(
            "package.engines.aidog",
            format!(
                "包要求宿主版本 \"{}\"，当前宿主版本 {} 不满足（宿主版本过低，拒绝激活；已装旧版本不受影响）",
                raw.engines.aidog, HOST_VERSION
            ),
        ));
    }
    for (i, p) in raw.permissions.iter().enumerate() {
        check_non_empty(p, &format!("package.permissions[{i}]"))?;
    }
    if raw.entries.is_empty() {
        return Err(invalid("package.entries", "package must declare at least one entry".into()));
    }

    let mut entry_ids = std::collections::BTreeSet::new();
    let mut codes = std::collections::BTreeSet::new();
    let mut entries = Vec::with_capacity(raw.entries.len());
    for (i, e) in raw.entries.into_iter().enumerate() {
        let field = move |suffix: &str| format!("package.entries[{i}].{suffix}");
        check_non_empty(&e.id, &field("id"))?;
        if !entry_ids.insert(e.id.clone()) {
            return Err(invalid(&field("id"), format!("duplicate entry id \"{}\"", e.id)));
        }
        let version = PluginVersion::parse(&e.version).map_err(|e| invalid(&field("version"), e))?;
        let kind = match e.kind.as_str() {
            "platform" => EntryKind::Platform,
            "middleware" => EntryKind::Middleware,
            other => {
                return Err(invalid(
                    &field("kind"),
                    format!("unknown value \"{other}\" (expected one of: {})", ENTRY_KINDS.join(", ")),
                ));
            }
        };

        if let Some(quota) = &e.quota {
            if kind != EntryKind::Platform {
                return Err(invalid(&field("quota"), "only platform entries may declare quota".into()));
            }
            if quota.script.trim().is_empty() || quota.script.len() > 256 * 1024 {
                return Err(invalid(&field("quota.script"), "script must be non-empty and at most 256 KiB".into()));
            }
            if quota.endpoints.is_empty() || quota.endpoints.len() > 16 {
                return Err(invalid(&field("quota.endpoints"), "must declare 1 to 16 endpoints".into()));
            }
            let mut endpoints = std::collections::BTreeSet::new();
            for endpoint in &quota.endpoints {
                let url = url::Url::parse(endpoint).map_err(|_| invalid(&field("quota.endpoints"), "invalid endpoint URL".into()))?;
                if url.scheme() != "https" || url.host_str().is_none() || !url.username().is_empty()
                    || url.password().is_some() || url.query().is_some() || url.fragment().is_some()
                    || url.as_str() != endpoint || !endpoints.insert(endpoint)
                {
                    return Err(invalid(&field("quota.endpoints"), "endpoints must be unique canonical HTTPS URLs without credentials, query or fragment".into()));
                }
            }
        }

        if let Some(wasm) = &e.wasm {
            if !is_slug(&e.id) {
                return Err(invalid(&field("id"), "WASM entry id must be a slug".into()));
            }
            if kind != EntryKind::Platform && !(kind == EntryKind::Middleware && e.r#type == "hooks") {
                return Err(invalid(&field("wasm"), "only platform and hooks middleware entries may declare wasm".into()));
            }
            if !SUPPORTED_INTERFACE_VERSIONS.contains(&wasm.interface_version.as_str()) {
                return Err(invalid(
                    &field("wasm.interface_version"),
                    format!(
                        "无法识别的插件接口版本 \"{}\"（宿主支持: {}）",
                        wasm.interface_version,
                        SUPPORTED_INTERFACE_VERSIONS.join(", ")
                    ),
                ));
            }
            if wasm.sha256.len() != 64 || !wasm.sha256.bytes().all(|c| c.is_ascii_digit() || (b'a'..=b'f').contains(&c)) {
                return Err(invalid(&field("wasm.sha256"), "must be a lowercase SHA-256 digest".into()));
            }
            let path = std::path::Path::new(&wasm.path);
            if wasm.path == "package.json" || wasm.path == "package.sig" || path.components().count() != 1 || !matches!(path.components().next(), Some(std::path::Component::Normal(_))) {
                return Err(invalid(&field("wasm.path"), "must be a single file name".into()));
            }
        }

        let (code, preset, models, r#type, config, contract) = match kind {
            EntryKind::Platform => {
                check_non_empty(&e.code, &field("code"))?;
                if !codes.insert(e.code.clone()) {
                    return Err(invalid(&field("code"), format!("duplicate platform code \"{}\"", e.code)));
                }
                let preset = e.preset.ok_or_else(|| {
                    invalid(&field("preset"), "platform entries require a preset object".into())
                })?;
                validate_preset(&preset, &field("preset"))?;
                if let Some(contract) = &e.contract {
                    let endpoints = crate::contract::preset_endpoint_refs(&preset);
                    crate::contract::validate_contract(&raw.id, &e.code, contract, &e.exports, &endpoints)
                        .map_err(|message| invalid(&field("contract"), message))?;
                }
                for (j, m) in e.models.iter().enumerate() {
                    let id = m.get("model_id").and_then(|x| x.as_str()).unwrap_or("");
                    if id.trim().is_empty() {
                        return Err(invalid(
                            &field(&format!("models[{j}].model_id")),
                            "must be non-empty".into(),
                        ));
                    }
                }
                if !e.r#type.is_empty() {
                    return Err(invalid(&field("type"), "only middleware entries may declare type".into()));
                }
                if e.config.is_some() {
                    return Err(invalid(&field("config"), "only middleware entries may declare config".into()));
                }
                (e.code, preset, e.models, String::new(), serde_json::Value::Null, e.contract.unwrap_or_default())
            }
            EntryKind::Middleware => {
                if e.contract.is_some() || !e.exports.is_empty() {
                    return Err(invalid(&field("contract"), "only platform entries may declare contract or exports".into()));
                }
                check_non_empty(&e.r#type, &field("type"))?;
                if e.r#type == "hooks" {
                    if e.wasm.is_none() {
                        return Err(invalid(&field("wasm"), "hooks middleware requires wasm".into()));
                    }
                    let hooks: MiddlewareHooks = serde_json::from_value(e.config.clone().unwrap_or(serde_json::Value::Null))
                        .map_err(|err| invalid(&field("config"), err.to_string()))?;
                    if hooks.hooks.is_empty() {
                        return Err(invalid(&field("config.hooks"), "must declare at least one hook".into()));
                    }
                    let mut phases = std::collections::BTreeSet::new();
                    for (j, hook) in hooks.hooks.iter().enumerate() {
                        check_non_empty(&hook.binding, &field(&format!("config.hooks[{j}].binding")))?;
                        if !phases.insert(hook.phase) {
                            return Err(invalid(&field(&format!("config.hooks[{j}].phase")), "duplicate phase".into()));
                        }
                    }
                }
                if !e.code.is_empty() {
                    return Err(invalid(&field("code"), "only platform entries may declare code".into()));
                }
                if e.preset.is_some() {
                    return Err(invalid(&field("preset"), "only platform entries may declare preset".into()));
                }
                if !e.models.is_empty() {
                    return Err(invalid(&field("models"), "only platform entries may declare models".into()));
                }
                (
                    String::new(),
                    serde_json::Value::Null,
                    Vec::new(),
                    e.r#type,
                    e.config.unwrap_or(serde_json::Value::Null),
                    Vec::new(),
                )
            }
        };

        entries.push(PackageEntry {
            id: e.id,
            kind,
            version,
            code,
            preset,
            models,
            r#type,
            config,
            contract,
            wasm: e.wasm,
            quota: e.quota,
        });
    }

    // 包类型（platform / middleware 互斥）：包内条目必须同类、可多个；显式声明
    // 与条目不一致整包拒绝，缺省按条目推导（旧清单无此字段仍可解析）。
    let entry_kind = entries[0].kind;
    if let Some(mixed) = entries.iter().find(|e| e.kind != entry_kind) {
        return Err(invalid(
            "package.entries",
            format!(
                "package cannot mix platform and middleware entries (entry \"{}\" is {})",
                mixed.id,
                mixed.kind.as_str(),
            ),
        ));
    }
    if let Some(declared) = raw.kind.as_deref() {
        if !ENTRY_KINDS.contains(&declared) {
            return Err(invalid(
                "package.kind",
                format!("unknown value \"{declared}\" (expected one of: {})", ENTRY_KINDS.join(", ")),
            ));
        }
        if declared != entry_kind.as_str() {
            return Err(invalid(
                "package.kind",
                format!("declared kind \"{declared}\" does not match entry kind \"{}\"", entry_kind.as_str()),
            ));
        }
    }
    let kind = match entry_kind {
        EntryKind::Platform => PluginKind::Platform,
        EntryKind::Middleware => PluginKind::Middleware,
    };

    Ok(PackageManifest {
        id: raw.id,
        name: raw.name,
        version,
        author: raw.author,
        description: raw.description,
        engines: EngineReqs { aidog },
        kind,
        permissions: raw.permissions,
        entries,
    })
}

/// preset 结构最小校验：对象 + `endpoints`（数组）+ `name`（对象）。
/// registry 形状的深度校验（计价 / 限频 / 高峰）由宿主既有读取路径与后续票承担，
/// 无官方资料的字段不猜测、不强填——这里只拦明显无效条目（整包激活失败语义）。
fn validate_preset(preset: &serde_json::Value, field: &str) -> Result<(), PluginError> {
    if !preset.is_object() {
        return Err(invalid(field, "preset must be a JSON object".into()));
    }
    // endpoints 形状对齐 registry platform.json：对象含 default 分支（数组）。
    let endpoints = preset.get("endpoints");
    if !endpoints.is_some_and(|x| x.is_object()) {
        return Err(invalid(
            &format!("{field}.endpoints"),
            "must be an object with a \"default\" branch".into(),
        ));
    }
    if !endpoints.and_then(|e| e.get("default")).is_some_and(|d| d.is_array()) {
        return Err(invalid(&format!("{field}.endpoints.default"), "must be an array".into()));
    }
    let name = preset.get("name");
    if !name.is_some_and(|x| x.is_object()) {
        return Err(invalid(&format!("{field}.name"), "must be an object".into()));
    }
    Ok(())
}
