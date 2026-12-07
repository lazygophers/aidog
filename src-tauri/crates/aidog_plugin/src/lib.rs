//! 插件包契约与加载器骨架（spec「插件包格式（唯一契约）」，票 01）。
//!
//! 一个插件 = 磁盘目录包：`<root>/<kind>/<id>/<版本>/`，每版本目录完整自包含，
//! 版本目录内一份 `manifest.json`。manifest = 基础五件（name / version / author /
//! description / engines）+ kind + permissions[] + ui{}（声明式展示段：badges /
//! settings / panels / locales / logo / color）。kind·slot·type 全部宿主枚举词表，
//! 词表外值装前拒绝；ui{} 不设任何 component/entry 代码入口字段（deny_unknown_fields）。
//!
//! 加载层负责重复插件 id 判定（DB 唯一约束兜底在票 05 落）。

mod contract;
mod loader;
mod manifest;
mod package;
mod runner;
mod version;
mod signature;
mod runtime;
pub mod worker;

#[cfg(test)]
mod test_loader;
#[cfg(test)]
mod test_manifest;
#[cfg(test)]
mod test_package;
#[cfg(test)]
mod test_runner;

pub use runtime::{AdaptError, Runtime, RuntimeLimits};
pub use loader::{discover_plugins, LoadedPlugin};
pub use manifest::{
    Badge, BadgeSlot, EngineReqs, FieldType, Manifest, Panel, PanelSlot, PluginKind, SettingField,
    Ui, KINDS,
};
pub use package::{
    check_platform_code, parse_package_manifest, EntryKind, LocalizedText, PackageEntry,
    MiddlewareHook, MiddlewareHooks, MiddlewarePhase, PackageManifest, WasmModule, ENTRY_KINDS,
    LOCALES,
};
pub use contract::{ensure_supported, extra_fields_policy, validate_contract, validate_raw_protocol_contract, EndpointContract, CLIENT_FORMATS, EXTRA_FIELDS_POLICIES, OPERATIONS};
pub use runner::{
    CancelToken, HostFn, HostRegistry, ScriptError, ScriptErrorKind, ScriptLimits,
    DEFAULT_HOST_CALL_TIMEOUT, DEFAULT_INSTRUCTION_BUDGET, run_hook,
};
pub use worker::{WorkerRequest, run_in_worker, worker_main};
pub use version::PluginVersion;
pub use signature::{
    classify_signature, detect_official, fingerprint_from_b64, official_pubkey, pubkey_from_b64,
    verify_signature, SigOutcome, SignatureError, PACKAGE_FILE, PACKAGE_SIG_FILE, UPDATER_RPK_B64,
};

/// 业务错误：消息定位到字段 / 目录路径，可直接映射装前确认弹窗与安装失败提示。
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum PluginError {
    /// manifest 文件级问题（读不到 / 非法 JSON）。path = manifest.json 路径。
    ManifestIo { path: String, message: String },
    /// manifest 字段校验失败。field 形如 `manifest.kind` / `ui.badges[0].slot`。
    Invalid { field: String, message: String },
    /// 目录布局问题（词表外 kind 目录 / 非法版本目录）。path = 出问题的目录。
    BadLayout { path: String, message: String },
    /// 重复插件 id（加载层判定；DB 唯一约束兜底票 05）。
    DuplicateId { id: String },
}

impl std::fmt::Display for PluginError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            Self::ManifestIo { path, message } => write!(f, "{path}: {message}"),
            Self::Invalid { field, message } => write!(f, "{field}: {message}"),
            Self::BadLayout { path, message } => write!(f, "{path}: {message}"),
            Self::DuplicateId { id } => write!(f, "duplicate plugin id \"{id}\""),
        }
    }
}

impl std::error::Error for PluginError {}
