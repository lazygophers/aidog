//! 插件包安装命令（#259 声明式安装半边）：校验 → 入库 → 缓存刷新。
//!
//! 执行能力（聊天转发等）由后续票交付；本模块只做「装得进去、查得到、
//! 无效整包拒绝、原列表不变」。签名验定与命名空间前缀规则在 `aidog_plugin`，
//! 落库事务在 `aidog_db::install_plugin_package`；这里串流程 + 内置覆盖逐项确认。

mod version_store;
mod builtin;
pub(crate) mod middleware_hooks;
mod missing;
pub mod cache;
pub mod update_check;

pub use builtin::{builtin_package_ids, builtin_reserved_codes, install_builtin_middleware_plugins, install_builtin_plugins, is_builtin_package_id};

use std::path::Path;
use std::sync::Arc;

pub mod catalog;
pub mod market;

/// Run the isolated script entry point before starting the application.
pub fn run_script_worker_if_requested() -> bool {
    if std::env::args_os().nth(1).as_deref() != Some(std::ffi::OsStr::new("--script-worker")) {
        return false;
    }
    aidog_plugin::worker::worker_main();
    true
}

static VERSION_SWITCH_LOCK: tokio::sync::Mutex<()> = tokio::sync::Mutex::const_new(());

/// 在途版本引用计数（(package_id, version) → 持有数）。
///
/// 语义（issue #374）：在 `VERSION_SWITCH_LOCK` 之外读版本目录的代码（未来的
/// 插件执行运行时、在途转发等）必须经 [`pinned_version`] 持引用、guard drop 时
/// 释放；引用计数按持有次数累加（嵌套持有安全）。`0→1` 的跃迁由
/// [`pinned_version`] 在 `VERSION_SWITCH_LOCK` 内完成：cleanup 持同一把锁做
/// 「判定 + 删除」，判定时为 0 的引用不可能在删除前变为 1，不存在「引用刚
/// 出现又删掉」的窗口；判定时 ≥1 的引用只会在 snapshot 之后递减，cleanup
/// 照常跳过不删。释放（1→0）不取锁：递减不影响已做出的跳过判定。
static VERSION_PINS: std::sync::LazyLock<std::sync::Mutex<std::collections::HashMap<(String, String), usize>>> =
    std::sync::LazyLock::new(|| std::sync::Mutex::new(std::collections::HashMap::new()));

/// 持有一个版本目录的在途引用；drop 时释放。见 [`VERSION_PINS`]。
fn pinned_version(id: &str, version: &str, _switch: &tokio::sync::MutexGuard<'_, ()>) -> VersionPinGuard {
    let key = (id.to_string(), version.to_string());
    *VERSION_PINS.lock().unwrap().entry(key.clone()).or_default() += 1;
    VersionPinGuard { key }
}

#[derive(Debug)]
pub(crate) struct VersionPinGuard {
    key: (String, String),
}

impl Drop for VersionPinGuard {
    fn drop(&mut self) {
        let mut pins = VERSION_PINS.lock().unwrap();
        if let Some(count) = pins.get_mut(&self.key) {
            *count -= 1;
            if *count == 0 {
                pins.remove(&self.key);
            }
        }
    }
}

fn pinned_version_set() -> std::collections::HashSet<(String, String)> {
    VERSION_PINS.lock().unwrap().keys().cloned().collect()
}

use aidog_db::{list_plugin_entries, list_plugin_packages, refresh_presets_cache};
use aidog_plugin::{
    check_platform_code, classify_signature, fingerprint_from_b64, parse_package_manifest,
    pubkey_from_b64, EntryKind, SigOutcome, PACKAGE_FILE, PACKAGE_SIG_FILE,
};
use minisign_verify::PublicKey;
use serde::Deserialize;
use sha2::{Digest, Sha256};
use ts_rs::TS;

/// URL 安装的单文件下载上限（清单与签名各适用；声明式包实际远小于此，
/// 自定口径：对齐 Wasmtime 包预算量级，防大响应占满内存）。
pub const SIDELOAD_MAX_BYTES: u64 = 32 * 1024 * 1024;


#[cfg(test)]
#[path = "test_plugin_cmd.rs"]
mod test_plugin_cmd;

/// 安装入参：`path` = 包目录（含 package.json，可选 package.sig）。
#[derive(Debug, Clone, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct PluginInstallInput {
    pub path: String,
    /// 目标为内置条目（覆盖内置 registry 平台）时按 #258 的逐项确认流程：
    /// 用户已逐项确认的 platform code 列表；未确认项使整包激活失败。
    #[serde(default)]
    pub confirm_override_codes: Vec<String>,
    /// 检查页展示的 manifest SHA-256（hex）。安装时复验：不匹配 = 包在检查后被替换
    /// 或篡改（「摘要变化」），整包拒绝（#273 验收）。
    #[serde(default)]
    pub confirm_sha256: String,
}

/// 安装结果。
#[derive(Debug, Clone, serde::Serialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct PluginInstallReport {
    pub package_id: String,
    pub version: String,
    /// minisign 验签通过 = 官方包（可声明内置 code）。
    pub official: bool,
    /// 非官方包命中受信作者公钥（#273）。
    pub trusted: bool,
    /// 本次登记的平台 code。
    pub platforms: Vec<String>,
    /// 本次登记且宿主尚不执行的条目类型名（已登记、未执行）。
    pub middleware: Vec<String>,
}

/// 管理界面列表行（包级摘要 + 条目归类）。
#[derive(Debug, Clone, serde::Serialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct PluginPackageSummary {
    pub id: String,
    #[ts(type = "string | Record<string, string> | null")]
    pub name: Option<aidog_plugin::LocalizedText>,
    #[ts(type = "string | Record<string, string> | null")]
    pub description: Option<aidog_plugin::LocalizedText>,
    pub features: Vec<String>,
    /// 包类型（platform / middleware）：包内条目互斥同类，一包可多个同类条目。
    pub kind: String,
    pub version: String,
    pub official: bool,
    pub install_source: String,
    /// 命中受信作者公钥（#273）。
    pub trusted: bool,
    /// 包级启用（#363）：停用后该包平台从添加平台入口消失。
    pub enabled: bool,
    pub installed_at: i64,
    pub platforms: Vec<String>,
    /// 包内所有中间件条目 ID，包含已启用和仅登记的条目。
    pub middleware: Vec<String>,
    /// 已登记、未执行的条目（宿主不认识 / 尚不执行的类型）。
    pub pending: Vec<PluginPendingEntry>,
}

#[derive(Debug, Clone, serde::Serialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct PluginPendingEntry {
    pub entry_id: String,
    pub kind: String,
    pub r#type: String,
}

/// 平台条目的镜像来源行（#264 来源列，详情页展示）。
#[derive(Debug, Clone, serde::Serialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct PluginPackageSource {
    pub code: String,
    /// platform_preset.source：bundled / sideload / official_catalog。
    pub source: String,
}

/// 包详情（详情页）：包行 + 条目 + 平台镜像来源。
#[derive(Debug, Clone, serde::Serialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct PluginPackageDetail {
    pub package: aidog_db::PluginPackageRow,
    pub entries: Vec<aidog_db::PluginEntryRow>,
    pub sources: Vec<PluginPackageSource>,
    pub known_protocols: Vec<String>,
}

fn known_declared_protocols(json: &str) -> Vec<String> {
    let Ok(manifest) = serde_json::from_str::<serde_json::Value>(json) else {
        return Vec::new();
    };
    manifest
        .get("entries")
        .and_then(|value| value.as_array())
        .into_iter()
        .flatten()
        .filter_map(|entry| entry.get("preset")?.get("endpoints")?.as_object())
        .flat_map(|branches| branches.values())
        .filter_map(|branch| branch.as_array())
        .flatten()
        .filter_map(|endpoint| endpoint.get("protocol").and_then(|value| value.as_str()))
        .filter(|raw| {
            aidog_db::models::Protocol::from_db_str(raw) != aidog_db::models::Protocol::Unknown
        })
        .map(str::to_owned)
        .collect()
}

/// 包详情读取（命令与测试共用）。
pub async fn package_detail(db: &aidog_db::Db, package_id: String) -> Result<PluginPackageDetail, String> {
    let packages = list_plugin_packages(db).await?;
    let package = packages
        .into_iter()
        .find(|p| p.id == package_id)
        .ok_or_else(|| "plugin package not found".to_string())?;
    let entries = aidog_db::plugin_entries_of(db, package_id).await?;
    let codes: Vec<String> = entries
        .iter()
        .filter(|e| e.kind == "platform" && !e.code.is_empty())
        .map(|e| e.code.clone())
        .collect();
    let sources = aidog_db::platform_preset_sources(db, codes)
        .await?
        .into_iter()
        .map(|(code, source)| PluginPackageSource { code, source })
        .collect();
    let known_protocols = known_declared_protocols(&package.manifest_json);
    Ok(PluginPackageDetail {
        package,
        entries,
        sources,
        known_protocols,
    })
}

/// URL 安装入参（#273）：清单 URL，签名取 `<URL>.sig`（缺失按无签名处理）。
#[derive(Debug, Clone, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct PluginInstallFromUrlInput {
    pub url: String,
    #[serde(default)]
    pub confirm_override_codes: Vec<String>,
    /// 同 [`PluginInstallInput::confirm_sha256`]（检查页摘要绑定）。
    #[serde(default)]
    pub confirm_sha256: String,
}

/// 受信作者条目（管理列表 / 导入返回；公钥本体不出账面）。
#[derive(Debug, Clone, serde::Serialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct TrustedAuthorInfo {
    pub fingerprint: String,
    pub alias: String,
    pub added_at: i64,
}

/// 侧载安装预览（检查结果；确认页展示与安装校验同一条验签链）。
#[derive(Debug, Clone, serde::Serialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct PluginSideloadPreview {
    pub source: String,
    /// 纯字符串或「语言代码 → 文本」对象，原样交前端按当前语言取值。
    #[ts(type = "string | Record<string, string>")]
    pub name: aidog_plugin::LocalizedText,
    pub version: String,
    #[ts(type = "string | Record<string, string>")]
    pub author: aidog_plugin::LocalizedText,
    #[ts(type = "string | Record<string, string>")]
    pub description: aidog_plugin::LocalizedText,
    pub permissions: Vec<String>,
    pub protocols: Vec<String>,
    pub known_protocols: Vec<String>,
    pub official: bool,
    pub trusted: bool,
    /// 命中受信作者时为其指纹，否则空串。
    pub author_fingerprint: String,
    /// unsigned / official / trusted / untrusted（前端 `plugins.sideload.sig.<state>` i18n）。
    pub sig_state: String,
    /// manifest 原文 SHA-256 hex（展示与校验同函数）。
    pub sha256: String,
}

impl PluginSideloadPreview {
    fn with_source(mut self, source: String) -> Self {
        self.source = source;
        self
    }
}

/// 从 DB 读全部受信作者并解出公钥（含指纹）。
async fn trusted_keys(db: &aidog_db::Db) -> Result<Vec<(String, PublicKey)>, String> {
    aidog_db::list_trusted_authors(db)
        .await?
        .into_iter()
        .map(|r| {
            pubkey_from_b64(&r.pubkey_b64)
                .map(|k| (r.fingerprint, k))
                .map_err(|e| e.to_string())
        })
        .collect()
}

/// manifest 原文 SHA-256 hex（小写）。
fn sha256_hex(bytes: &[u8]) -> String {
    Sha256::digest(bytes).iter().map(|b| format!("{b:02x}")).collect()
}

/// 验签链分档到预览字段：畸形签名 = Err（包损坏，拒绝）；其余档不拒绝安装。
fn inspect_package_bytes(
    bytes: &[u8],
    sig_text: Option<&str>,
    pubkey: &PublicKey,
    trusted_keys: &[(String, PublicKey)],
) -> Result<PluginSideloadPreview, String> {
    let manifest = parse_package_manifest(
        std::str::from_utf8(bytes).map_err(|e| format!("包清单非 UTF-8：{e}"))?,
    )
    .map_err(|e| e.to_string())?;
    let outcome = classify_signature(bytes, sig_text, pubkey, trusted_keys).map_err(|e| e.to_string())?;
    let (official, trusted, author_fingerprint, sig_state) = match outcome {
        SigOutcome::Unsigned => (false, false, String::new(), "unsigned"),
        SigOutcome::Official => (true, false, String::new(), "official"),
        SigOutcome::Trusted(fp) => (false, true, fp, "trusted"),
        SigOutcome::Unmatched => (false, false, String::new(), "untrusted"),
    };
    let protocols = manifest
        .entries
        .iter()
        .filter_map(|entry| {
            entry
                .preset
                .get("endpoints")
                .and_then(|value| value.as_object())
        })
        .flat_map(|branches| branches.values())
        .filter_map(|branch| branch.as_array())
        .flatten()
        .filter_map(|endpoint| endpoint.get("protocol").and_then(|value| value.as_str()))
        .map(str::to_owned)
        .collect();
    let known_protocols =
        known_declared_protocols(std::str::from_utf8(bytes).map_err(|e| e.to_string())?);
    Ok(PluginSideloadPreview {
        protocols,
        known_protocols,
        source: String::new(),
        name: manifest.name,
        version: manifest.version.to_string(),
        author: manifest.author,
        description: manifest.description,
        permissions: manifest.permissions,
        official,
        trusted,
        author_fingerprint,
        sig_state: sig_state.into(),
        sha256: sha256_hex(bytes),
    })
}

/// URL 抓清单（仅 HTTPS；`<URL>.sig` 拿不到 = 无签名）；大小上限 [`SIDELOAD_MAX_BYTES`]。
async fn fetch_sideload_from_url(
    db: &aidog_db::Db,
    url: &str,
) -> Result<(Vec<u8>, Option<String>), String> {
    if !url.starts_with("https://") {
        return Err("URL 安装仅支持 HTTPS".to_string());
    }
    // 无重定向 client：重定向（含 https→http 降级）一律不跟随，非 2xx 直接报错。
    let client =
        crate::gateway::http_client::build_http_client_system_no_redirect(&Arc::new(db.clone())).await?;
    let fetch = |u: String| {
        let client = &client;
        async move {
            let resp = client.get(&u).send().await.map_err(|e| format!("下载失败：{e}"))?;
            if !resp.status().is_success() {
                return Err(format!("下载失败：HTTP {}", resp.status()));
            }
            if let Some(len) = resp.content_length()
                && len > SIDELOAD_MAX_BYTES
            {
                return Err(format!("包超过大小上限（{len} > {SIDELOAD_MAX_BYTES} 字节）"));
            }
            let bytes = resp.bytes().await.map_err(|e| format!("读取响应失败：{e}"))?;
            if bytes.len() as u64 > SIDELOAD_MAX_BYTES {
                return Err(format!("包超过大小上限（{} > {SIDELOAD_MAX_BYTES} 字节）", bytes.len()));
            }
            Ok(bytes.to_vec())
        }
    };
    let manifest_bytes = fetch(url.to_string()).await?;
    let sig = match fetch(format!("{url}.sig")).await {
        Ok(b) => Some(String::from_utf8(b).map_err(|e| format!("签名文件非 UTF-8：{e}"))?),
        Err(_) => None,
    };
    Ok((manifest_bytes, sig))
}

/// 本地 / URL 统一取包：`https://` 前缀走 URL 下载，其余按本地目录路径读。
async fn read_sideload_package(
    db: &aidog_db::Db,
    source: &str,
) -> Result<(Vec<u8>, Option<String>), String> {
    if source.starts_with("https://") {
        return fetch_sideload_from_url(db, source).await;
    }
    let dir = Path::new(source);
    let bytes = std::fs::read(dir.join(PACKAGE_FILE))
        .map_err(|e| format!("读取 {}: {e}", dir.join(PACKAGE_FILE).display()))?;
    let sig_text = std::fs::read_to_string(dir.join(PACKAGE_SIG_FILE)).ok();
    Ok((bytes, sig_text))
}

crate::tauri_command! {
pub async fn plugin_install(input: PluginInstallInput) -> Result<PluginInstallReport, String> {
    let db = aidog_ctx::db();
    let pubkey = aidog_plugin::official_pubkey().map_err(|e| e.to_string())?;
    let trusted = trusted_keys(db).await?;
    install_package_from_dir(db, Path::new(&input.path), &pubkey, &trusted, &input.confirm_override_codes, Some(&input.confirm_sha256)).await
}
}

crate::tauri_command! {
pub async fn plugin_install_from_url(input: PluginInstallFromUrlInput) -> Result<PluginInstallReport, String> {
    let db = aidog_ctx::db();
    let pubkey = aidog_plugin::official_pubkey().map_err(|e| e.to_string())?;
    let trusted = trusted_keys(db).await?;
    install_package_from_url(db, &input.url, &pubkey, &trusted, &input.confirm_override_codes, Some(&input.confirm_sha256)).await
}
}

crate::tauri_command! {
pub async fn plugin_trusted_author_add(alias: String, pubkey_b64: String) -> Result<TrustedAuthorInfo, String> {
    let db = aidog_ctx::db();
    // 先验公钥可解（不合法不入库）；指纹由公钥推导，与包内声明无关。
    let fingerprint = fingerprint_from_b64(pubkey_b64.trim()).map_err(|e| e.to_string())?;
    pubkey_from_b64(pubkey_b64.trim()).map_err(|e| e.to_string())?;
    aidog_db::upsert_trusted_author(
        db,
        aidog_db::TrustedAuthorRow {
            fingerprint: fingerprint.clone(),
            alias: alias.trim().to_string(),
            pubkey_b64: pubkey_b64.trim().to_string(),
            added_at: aidog_db::now(),
        },
    )
    .await?;
    Ok(TrustedAuthorInfo { fingerprint, alias: alias.trim().to_string(), added_at: aidog_db::now() })
}
}

crate::tauri_command! {
pub async fn plugin_trusted_author_list() -> Result<Vec<TrustedAuthorInfo>, String> {
    let db = aidog_ctx::db();
    Ok(aidog_db::list_trusted_authors(db)
        .await?
        .into_iter()
        .map(|r| TrustedAuthorInfo { fingerprint: r.fingerprint, alias: r.alias, added_at: r.added_at })
        .collect())
}
}

crate::tauri_command! {
pub async fn plugin_trusted_author_remove(fingerprint: String) -> Result<(), String> {
    let db = aidog_ctx::db();
    aidog_db::remove_trusted_author(db, fingerprint).await
}
}

crate::tauri_command! {
pub async fn plugin_sideload_inspect(source: String) -> Result<PluginSideloadPreview, String> {
    let db = aidog_ctx::db();
    let pubkey = aidog_plugin::official_pubkey().map_err(|e| e.to_string())?;
    let trusted = trusted_keys(db).await?;
    let (bytes, sig_text) = read_sideload_package(db, &source).await?;
    inspect_package_bytes(&bytes, sig_text.as_deref(), &pubkey, &trusted)
        .map(|p| p.with_source(source))
}
}

crate::tauri_command! {
pub async fn plugin_rollback(id: String, version: String, confirm_override_codes: Vec<String>) -> Result<PluginInstallReport, String> {
    let db = aidog_ctx::db();
    let pubkey = aidog_plugin::official_pubkey().map_err(|e| e.to_string())?;
    let root = crate::shared::aidog_data_dir()?.join("plugins");
    rollback_with_root(db, &root, &id, &version, &pubkey, &confirm_override_codes).await
}
}

async fn rollback_with_root(
    db: &aidog_db::Db,
    root: &Path,
    id: &str,
    version: &str,
    pubkey: &PublicKey,
    confirm_override_codes: &[String],
) -> Result<PluginInstallReport, String> {
    let _guard = VERSION_SWITCH_LOCK.lock().await;
    if !list_plugin_packages(db).await?.iter().any(|package| package.id == id) {
        return Err("package is not installed".into());
    }
    let dir = version_store::find_version(root, id, version)?;
    install_package_locked(db, &dir, pubkey, &[], confirm_override_codes, None, root, Some((id, version))).await
}

crate::tauri_command! {
pub async fn plugin_package_list() -> Result<Vec<PluginPackageSummary>, String> {
    let db = aidog_ctx::db();
    package_summaries(db).await
}
}

/// 保守维护入口：退役超 7 天且无引用（非当前版本、无在途 pin）的版本目录删除。
/// 在途引用 snapshot 与判定、删除同持 `VERSION_SWITCH_LOCK`（见 [`VERSION_PINS`]），
/// 判定为无引用的版本不可能在删除前被新引用命中，无「刚出现又删掉」竞态窗口。
pub(crate) async fn cleanup_retired_versions(
    db: &aidog_db::Db,
    root: &Path,
    now: i64,
) -> Result<cache::RemovedStats, String> {
    let mut removed = cache::RemovedStats::default();
    let _guard = VERSION_SWITCH_LOCK.lock().await;
    let in_flight = pinned_version_set();
    for package in list_plugin_packages(db).await? {
        for kind in ["platform", "middleware"] {
            let parent = root.join(kind).join(&package.id);
            match std::fs::symlink_metadata(&parent) {
                Ok(metadata) if metadata.file_type().is_dir() => {},
                Ok(_) => continue,
                Err(error) if error.kind() == std::io::ErrorKind::NotFound => continue,
                Err(error) => return Err(error.to_string()),
            }
            for item in std::fs::read_dir(&parent).map_err(|e| e.to_string())? {
                let item = item.map_err(|e| e.to_string())?;
                if !item.file_type().map_err(|e| e.to_string())?.is_file() { continue; }
                let name = item.file_name();
                let Some(version) = name.to_str().and_then(|name| name.strip_prefix(".retired-")) else { continue; };
                let Ok(retired_at) = std::fs::read_to_string(item.path()).and_then(|value| value.trim().parse::<i64>().map_err(std::io::Error::other)) else { continue; };
                if retired_at <= 0 || !version_store::may_remove_version(
                    retired_at, now, version == package.version,
                    in_flight.contains(&(package.id.clone(), version.to_string())),
                ) { continue; }
                let Ok(path) = version_store::find_version(root, &package.id, version) else { continue; };
                if path.parent() != Some(parent.as_path()) { continue; }
                let Ok(text) = std::fs::read_to_string(path.join(PACKAGE_FILE)) else { continue; };
                let Ok(manifest) = parse_package_manifest(&text) else { continue; };
                if manifest.id != package.id || !manifest.version.equals_text(version) { continue; }
                let bytes = cache::dir_size(&path);
                std::fs::remove_dir_all(path).map_err(|e| e.to_string())?;
                std::fs::remove_file(item.path()).map_err(|e| e.to_string())?;
                removed.dirs += 1;
                removed.bytes += bytes;
            }
        }
    }
    Ok(removed)
}

crate::tauri_command! {
pub async fn plugin_package_detail(package_id: String) -> Result<PluginPackageDetail, String> {
    package_detail(aidog_ctx::db(), package_id).await
}
}

crate::tauri_command! {
pub async fn plugin_uninstall_preview(package_id: String) -> Result<Vec<(String, Vec<String>)>, String> {
    aidog_db::plugin_uninstall_impact(aidog_ctx::db(), package_id).await
}
}

crate::tauri_command! {
pub async fn plugin_uninstall(package_id: String) -> Result<(), String> {
    let root = crate::shared::aidog_data_dir()?.join("plugins");
    uninstall_with_root(aidog_ctx::db(), &root, package_id).await?;
    aidog_ctx::emit_unit("registry-updated");
    Ok(())
}
}

/// Load installed middleware modules before the proxy starts serving requests.
pub async fn load_installed_middleware_hooks(db: &aidog_db::Db) -> Result<(), String> {
    let root = crate::shared::aidog_data_dir()?.join("plugins");
    let _guard = VERSION_SWITCH_LOCK.lock().await;
    middleware_hooks::reload(db, &root).await
}

async fn reload_middleware_rules(db: &aidog_db::Db, root: &Path) {
    let Some(ctx) = aidog_ctx::try_ctx() else { return; };
    if let Err(error) = aidog_db::refresh_plugin_middleware_key_prefixes(db).await {
        tracing::warn!(%error, "refresh middleware key prefixes after plugin change failed");
    }
    if let Err(error) = ctx.middleware().reload(db).await {
        tracing::warn!(%error, "reload middleware rules after plugin change failed");
    }
    if let Err(error) = middleware_hooks::reload(db, root).await {
        tracing::warn!(%error, "reload middleware WASM modules after plugin change failed");
    }
}

/// 卸载：先删数据库记录（内置包在这里被拒），成功后立即删该包全部版本文件。
async fn uninstall_with_root(db: &aidog_db::Db, root: &Path, package_id: String) -> Result<(), String> {
    let _guard = VERSION_SWITCH_LOCK.lock().await;
    aidog_db::uninstall_plugin_package(db, package_id.clone()).await?;
    reload_middleware_rules(db, root).await;
    // 数据库记录已删：立即删该包全部版本文件。失败只记日志，残留目录由启动清理收走。
    if let Err(error) = cache::remove_package_files(root, &package_id) {
        tracing::warn!(%error, package = %package_id, "remove uninstalled plugin files failed");
    }
    Ok(())
}

/// 启动时一次性退役已下线的 `claude-code` 包（claude_code 订阅平台下线）：未装则空转（幂等）。
pub(crate) async fn retire_claude_code_package(db: &aidog_db::Db, root: &Path) {
    const ID: &str = "claude-code";
    match aidog_db::get_plugin_package(db, ID.into()).await {
        Ok(Some(_)) => match uninstall_with_root(db, root, ID.into()).await {
            Ok(()) => tracing::info!("retired plugin package claude-code"),
            Err(error) => tracing::warn!(%error, "retire plugin package claude-code failed"),
        },
        Ok(None) => {}
        Err(error) => tracing::warn!(%error, "retire plugin package claude-code: lookup failed"),
    }
}

crate::tauri_command! {
/// 包级启停（#363）：emit registry-updated 让前端 defaults 文档缓存失效，
/// 停用包的平台即从添加平台入口消失。
pub async fn plugin_package_set_enabled(package_id: String, enabled: bool) -> Result<(), String> {
    let db = aidog_ctx::db();
    let root = crate::shared::aidog_data_dir()?.join("plugins");
    let _guard = VERSION_SWITCH_LOCK.lock().await;
    aidog_db::set_plugin_package_enabled(db, package_id, enabled).await?;
    reload_middleware_rules(db, &root).await;
    aidog_ctx::emit_unit("registry-updated");
    Ok(())
}
}

crate::tauri_command! {
/// 已安装（活动条目 + enabled 包）插件平台 id 集（issue #282 棒 B，只读）：前端平台
/// 可选列表据此过滤「包已卸载/停用但平台行残留」的 raw 平台（#258 未安装不可选）。
pub async fn plugin_installed_platform_ids() -> Result<Vec<i64>, String> {
    aidog_db::installed_plugin_platform_ids(aidog_ctx::db()).await
}
}

crate::tauri_command! {
pub async fn plugin_market_list() -> Result<Vec<market::PluginMarket>, String> {
    market::market_list(aidog_ctx::db()).await
}
}

crate::tauri_command! {
/// 强制刷新：全部市场清单缓存标记过期，之后读取清单时向上游确认（返回受影响条数）。
pub async fn plugin_market_refresh() -> Result<u32, String> {
    market::market_refresh(aidog_ctx::db()).await
}
}

crate::tauri_command! {
/// 清理插件缓存：市场清单缓存 + 已退役旧版本；在用版本与在途请求引用的版本不动。
pub async fn plugin_cache_clear() -> Result<cache::PluginCacheClearReport, String> {
    let root = crate::shared::aidog_data_dir()?.join("plugins");
    cache::clear_cache(aidog_ctx::db(), &root).await
}
}

crate::tauri_command! {
/// 开着自动更新的已装市场包 id（逐包开关，缺省关）。
pub async fn plugin_package_auto_update_list() -> Result<Vec<String>, String> {
    aidog_db::plugin_package_auto_update_ids(aidog_ctx::db()).await
}
}

crate::tauri_command! {
/// 设置某个已装市场包的自动更新开关；内置包与侧载包报错。
pub async fn plugin_package_auto_update_set(package_id: String, enabled: bool) -> Result<(), String> {
    update_check::set_auto_update(aidog_ctx::db(), package_id, enabled).await
}
}

crate::tauri_command! {
/// 启动检查记录下来的可更新插件（已装到最新的自动剔除）。
pub async fn plugin_updates_available() -> Result<Vec<update_check::PluginUpdateInfo>, String> {
    update_check::updates_available(aidog_ctx::db()).await
}
}

crate::tauri_command! {
pub async fn plugin_market_add(index_url: String, pubkey_b64: Option<String>) -> Result<market::PluginMarket, String> {
    market::market_add(aidog_ctx::db(), index_url, pubkey_b64).await
}
}

crate::tauri_command! {
pub async fn plugin_market_remove(market_id: String) -> Result<(), String> {
    market::market_remove(aidog_ctx::db(), market_id).await
}
}

crate::tauri_command! {
pub async fn plugin_market_plugins(market_id: String) -> Result<Vec<market::MarketPluginRow>, String> {
    market::market_plugins(aidog_ctx::db(), market_id).await
}
}

crate::tauri_command! {
pub async fn plugin_catalog_all() -> Result<market::CatalogAll, String> {
    market::catalog_all(aidog_ctx::db()).await
}
}

crate::tauri_command! {
/// 缺插件清单：用户已有平台所用 code 中没有对应已安装插件的那些，附应装的包 id（只读）。
pub async fn plugin_missing_platforms() -> Result<Vec<missing::MissingPluginPlatform>, String> {
    missing::missing_plugin_platforms(aidog_ctx::db()).await
}
}

crate::tauri_command! {
/// 安装前预览：下载验真后读出权限与平台清单，不安装、不写库。
pub async fn plugin_market_preview(market_id: String, plugin_id: String) -> Result<market::MarketPreview, String> {
    market::market_preview(aidog_ctx::db(), market_id, plugin_id).await
}
}

crate::tauri_command! {
pub async fn plugin_market_install(market_id: String, plugin_id: String) -> Result<PluginInstallReport, String> {
    market::market_install(aidog_ctx::db(), market_id, plugin_id, &[]).await
}
}

#[cfg(test)]
static CATALOG_TEST_CONFIG: std::sync::Mutex<Option<(String, String)>> = std::sync::Mutex::new(None);

fn catalog_pubkey() -> Result<PublicKey, String> {
    #[cfg(test)]
    if let Some((_, key)) = CATALOG_TEST_CONFIG.lock().unwrap().as_ref() {
        return aidog_plugin::pubkey_from_b64(key).map_err(|e| format!("validation: {e}"));
    }
    aidog_plugin::official_pubkey().map_err(|e| format!("validation: {e}"))
}

const CATALOG_GITHUB_URL: &str = "https://raw.githubusercontent.com/lazygophers/aidog/master/plugins/index.json";
/// 同一仓库文件的 jsDelivr 镜像；GitHub 读不到时才用。包与签名按目录相对路径从同一来源下载，签名校验不变。
const CATALOG_JSDELIVR_URL: &str = "https://cdn.jsdelivr.net/gh/lazygophers/aidog@master/plugins/index.json";

/// 按顺序尝试的目录地址：测试配置或 `AIDOG_PLUGIN_CATALOG_URL` 只用该地址，否则 GitHub → jsDelivr。
fn catalog_urls() -> Vec<String> {
    #[cfg(test)]
    if let Some((url, _)) = CATALOG_TEST_CONFIG.lock().unwrap().as_ref() {
        return vec![url.clone()];
    }
    catalog_urls_for(std::env::var("AIDOG_PLUGIN_CATALOG_URL").ok())
}

fn catalog_urls_for(override_url: Option<String>) -> Vec<String> {
    match override_url.filter(|url| !url.trim().is_empty()) {
        Some(url) => vec![url],
        None => vec![CATALOG_GITHUB_URL.into(), CATALOG_JSDELIVR_URL.into()],
    }
}

#[test]
fn catalog_urls_fall_back_to_jsdelivr_only_without_override() {
    assert_eq!(catalog_urls_for(None), vec![CATALOG_GITHUB_URL.to_string(), CATALOG_JSDELIVR_URL.to_string()]);
    assert_eq!(catalog_urls_for(Some("  ".into())).len(), 2);
    assert_eq!(catalog_urls_for(Some("https://x.invalid/v1/index.json".into())), vec!["https://x.invalid/v1/index.json".to_string()]);
}

/// 读目录：返回实际读成功的地址（后续包下载沿用它）与条目；全部失败时报各地址的错误。
/// 清单经本地缓存（有效期、条件请求、离线回落见 `catalog::fetch_index_any`）；包字节仍按目录条目的
/// sha256 与签名逐包校验，缓存只省清单下载。
async fn catalog_fetch(db: &aidog_db::Db) -> Result<(String, Vec<catalog::CatalogEntry>), String> {
    let (url, index) = catalog::fetch_index_any(db, &catalog_urls()).await?;
    Ok((url, index.plugins.into_iter().map(|m| m.entry).collect()))
}

crate::tauri_command! {
pub async fn plugin_catalog_list() -> Result<serde_json::Value, String> {
    let (_, entries) = catalog_fetch(aidog_ctx::db()).await?;
    serde_json::to_value(entries).map_err(|e| format!("catalog: {e}"))
}
}

crate::tauri_command! {
pub async fn plugin_catalog_preview(id: String, version: String, sha256: String) -> Result<Vec<String>, String> {
    let db = aidog_ctx::db();
    let (source, entries) = catalog_fetch(db).await?;
    let entry = entries.iter().find(|entry| entry.id == id && entry.version == version && entry.sha256 == sha256)
        .ok_or_else(|| "catalog: selected package version has changed".to_string())?;
    let pubkey = catalog_pubkey()?;
    catalog::preview(db, &source, entry, &pubkey).await
}
}

crate::tauri_command! {
pub async fn plugin_catalog_install(id: String, version: String, sha256: String, confirm_override_codes: Vec<String>) -> Result<PluginInstallReport, String> {
    let db = aidog_ctx::db();
    let (source, entries) = catalog_fetch(db).await?;
    let entry = entries.iter().find(|entry| entry.id == id && entry.version == version && entry.sha256 == sha256)
        .ok_or_else(|| "catalog: selected package version has changed".to_string())?;
    let pubkey = catalog_pubkey()?;
    catalog::install(db, &source, entry, &pubkey, &confirm_override_codes).await
}
}

crate::tauri_command! {
pub async fn plugin_catalog_update(id: String, version: String, sha256: String, confirm_override_codes: Vec<String>) -> Result<PluginInstallReport, String> {
    let db = aidog_ctx::db();
    let (source, entries) = catalog_fetch(db).await?;
    let entry = entries.iter().find(|entry| entry.id == id && entry.version == version && entry.sha256 == sha256)
        .ok_or_else(|| "catalog: selected package version has changed".to_string())?;
    catalog::update(db, &source, entry, &catalog_pubkey()?, &confirm_override_codes).await
}
}

crate::tauri_command! {
pub async fn plugin_catalog_adopt(id: String, version: String, sha256: String) -> Result<(), String> {
    let db = aidog_ctx::db();
    let (source, entries) = catalog_fetch(db).await?;
    let selected = entries.iter().find(|entry| entry.id == id && entry.version == version && entry.sha256 == sha256)
        .ok_or_else(|| "catalog: selected package version has changed".to_string())?;
    let installed = aidog_db::plugin_package_install_identity(db, id.clone()).await?
        .ok_or("package is not installed")?;
    let entry = entries.iter().find(|entry| entry.id == id && entry.version == installed.0).unwrap_or(selected);
    catalog::adopt(db, &source, entry, &catalog_pubkey()?).await
}
}

/// 包列表摘要（安装层与测试共用）。
pub async fn package_summaries(db: &aidog_db::Db) -> Result<Vec<PluginPackageSummary>, String> {
    let pkgs = list_plugin_packages(db).await?;
    let mut out = Vec::with_capacity(pkgs.len());
    for p in &pkgs {
        let entries = aidog_db::plugin_entries_of(db, p.id.clone()).await?;
        let mut manifest: serde_json::Value = serde_json::from_str(&p.manifest_json).unwrap_or_default();
        let mut features = Vec::new();
        if let Some(declared) = manifest["entries"].as_array() {
            for (feature, present) in [
                ("models", declared.iter().any(|entry| entry["models"].as_array().is_some_and(|models| !models.is_empty()))),
                ("quota", declared.iter().any(|entry| !entry["quota"].is_null() || entry["preset"]["quota_scripts"].as_array().is_some_and(|scripts| !scripts.is_empty()))),
                ("wasm", declared.iter().any(|entry| !entry["wasm"].is_null())),
            ] {
                if present {
                    features.push(feature.into());
                }
            }
        }
        if entries.iter().any(|entry| entry.kind == "middleware" && entry.status == "active") {
            features.push("middleware".into());
        }
        let kind = entries.first().map(|entry| entry.kind.as_str())
            .filter(|kind| entries.iter().all(|entry| entry.kind == *kind))
            .unwrap_or_default();
        out.push(PluginPackageSummary {
            id: p.id.clone(),
            name: manifest.get_mut("name").and_then(|value| serde_json::from_value(value.take()).ok()),
            description: manifest.get_mut("description").and_then(|value| serde_json::from_value(value.take()).ok()),
            features,
            kind: kind.into(),
            version: p.version.clone(),
            official: p.official,
            install_source: aidog_db::plugin_package_install_source(db, p.id.clone()).await?.unwrap_or_else(|| "unknown".into()),
            trusted: !p.trusted_author_fp.is_empty(),
            enabled: p.enabled,
            installed_at: p.installed_at,
            platforms: entries
                .iter()
                .filter(|e| e.kind == "platform")
                .map(|e| e.code.clone())
                .collect(),
            middleware: entries.iter().filter(|entry| entry.kind == "middleware")
                .map(|entry| entry.entry_id.clone()).collect(),
            pending: entries
                .iter()
                .filter(|e| e.status == "registered")
                .map(|e| PluginPendingEntry {
                    entry_id: e.entry_id.clone(),
                    kind: e.kind.clone(),
                    r#type: e.r#type.clone(),
                })
                .collect(),
        });
    }
    Ok(out)
}

#[derive(Debug, PartialEq, Eq)]
pub enum AdapterCallError {
    Storage(String),
    Adapt(aidog_plugin::AdaptError),
}

impl From<String> for AdapterCallError {
    fn from(error: String) -> Self { Self::Storage(error) }
}

impl AdapterCallError {
    pub(crate) fn message(&self) -> String {
        match self {
            Self::Storage(message) => message.clone(),
            Self::Adapt(error) => format!("{error:?}"),
        }
    }
}

/// 聊天路径的插件客户端格式：请求来源协议 → wasm 契约的 client_format
/// （镜像 candidates.rs::verify_plugin_wire 的映射与 registry derive_client_type）。
pub(crate) fn client_format_for_wire(protocol: &aidog_db::models::Protocol) -> &'static str {
    use aidog_db::models::Protocol;
    match protocol {
        Protocol::Anthropic => "claude_code",
        Protocol::OpenAI | Protocol::OpenAIResponses | Protocol::OpenAICompletions => "codex_tui",
        _ => "default",
    }
}

/// 聊天路径的 wasm 运行上限（对齐插件上传校验的 16 MiB / 1s）。
pub(crate) fn chat_limits() -> aidog_plugin::RuntimeLimits {
    aidog_plugin::RuntimeLimits {
        memory_bytes: 16 * 1024 * 1024,
        timeout: std::time::Duration::from_secs(1),
    }
}

/// 调用已安装的平台适配器；声明式平台返回 None。
pub async fn adapt_installed(
    db: &aidog_db::Db, code: &str, endpoint: &str, operation: &str,
    client_format: &str, input: &serde_json::Value, limits: aidog_plugin::RuntimeLimits,
) -> Result<Option<serde_json::Value>, AdapterCallError> {
    let root = crate::shared::aidog_data_dir()?.join("plugins");
    adapt_installed_at((db, &root), code, endpoint, operation, client_format, input, limits).await
}

async fn adapt_installed_at(
    (db, root): (&aidog_db::Db, &Path), code: &str, endpoint: &str, operation: &str,
    client_format: &str, input: &serde_json::Value, limits: aidog_plugin::RuntimeLimits,
) -> Result<Option<serde_json::Value>, AdapterCallError> {
    let switch = VERSION_SWITCH_LOCK.lock().await;
    let Some((entry_id, manifest_json)) = aidog_db::active_plugin_manifest(db, code.to_string()).await? else { return Ok(None); };
    let manifest = parse_package_manifest(&manifest_json).map_err(|error| error.to_string())?;
    let entry = manifest.entries.iter().find(|entry| entry.id == entry_id && entry.code == code).ok_or_else(|| AdapterCallError::Storage("插件条目缺失".into()))?;
    if entry.wasm.is_none() {
        return Ok(None);
    }
    aidog_plugin::ensure_supported(&entry.contract, endpoint, operation, client_format).map_err(|error| AdapterCallError::Adapt(aidog_plugin::AdaptError::Unsupported(error)))?;
    let _version_pin = pinned_version(&manifest.id, &manifest.version.to_string(), &switch);
    drop(switch);
    let Some(adapter) = InstalledAdapter::load(root, &manifest, entry, limits)? else { return Ok(None); };
    adapter.adapt(endpoint, operation, client_format, input).map(Some)
}

/// 路由与转发共用活动条目，并持有其版本目录引用。
#[derive(Debug)]
pub(crate) struct PinnedPluginEntry {
    manifest: aidog_plugin::PackageManifest,
    entry_index: usize,
    _pin: VersionPinGuard,
}

impl PinnedPluginEntry {
    pub(crate) async fn read(db: &aidog_db::Db, code: &str) -> Result<Option<Self>, AdapterCallError> {
        let switch = VERSION_SWITCH_LOCK.lock().await;
        let Some((entry_id, manifest_json)) = aidog_db::active_plugin_manifest(db, code.to_string()).await? else {
            return Ok(None);
        };
        let manifest = parse_package_manifest(&manifest_json).map_err(|error| error.to_string())?;
        let entry_index = manifest.entries.iter().position(|entry| {
            entry.id == entry_id && entry.code == code && entry.kind == EntryKind::Platform
        }).ok_or_else(|| AdapterCallError::Storage("插件条目缺失".into()))?;
        let pin = pinned_version(&manifest.id, &manifest.version.to_string(), &switch);
        Ok(Some(Self { manifest, entry_index, _pin: pin }))
    }

    pub(crate) fn entry(&self) -> &aidog_plugin::PackageEntry {
        &self.manifest.entries[self.entry_index]
    }
}

/// 同一请求的转换共用已验证的模块和契约，避免升级在请求与响应之间切换版本。
pub(crate) struct InstalledAdapter {
    contract: Vec<aidog_plugin::EndpointContract>,
    pub(crate) package_id: String,
    runtime: aidog_plugin::Runtime,
}

impl InstalledAdapter {
    pub(crate) fn for_chat(
        pinned: &PinnedPluginEntry,
        wire: &str,
        client_format: &str,
        response_operation: &str,
        limits: aidog_plugin::RuntimeLimits,
    ) -> Result<Option<(Self, String)>, AdapterCallError> {
        let entry = pinned.entry();
        if entry.wasm.is_none() { return Ok(None); }
        let endpoints = entry.preset.get("endpoints").and_then(|v| v.get("default")).and_then(|v| v.as_array())
            .ok_or_else(|| AdapterCallError::Storage("插件端点缺失".into()))?;
        let endpoint = endpoints.iter().enumerate().find_map(|(index, ep)| {
            let endpoint = format!("default/{index}");
            (ep.get("protocol").and_then(|v| v.as_str()) == Some(wire)
                && aidog_plugin::ensure_supported(&entry.contract, &endpoint, "convert_request", client_format).is_ok()
                && aidog_plugin::ensure_supported(&entry.contract, &endpoint, response_operation, client_format).is_ok())
                .then_some(endpoint)
        }).ok_or_else(|| AdapterCallError::Storage(format!("插件端点不支持双向转换: {wire}, {client_format}")))?;
        let root = crate::shared::aidog_data_dir()?.join("plugins");
        let adapter = Self::load(&root, &pinned.manifest, entry, limits)?
            .ok_or_else(|| AdapterCallError::Storage("插件模块缺失".into()))?;
        Ok(Some((adapter, endpoint)))
    }

    pub(crate) fn load(
        root: &Path,
        manifest: &aidog_plugin::PackageManifest,
        entry: &aidog_plugin::PackageEntry,
        limits: aidog_plugin::RuntimeLimits,
    ) -> Result<Option<Self>, AdapterCallError> {
        use std::io::Read;
        use sha2::{Digest, Sha256};
        let Some(wasm) = &entry.wasm else { return Ok(None); };
        let path = root.join("platform").join(&manifest.id).join(manifest.version.to_string()).join(&wasm.path);
        let mut module = Vec::new();
        std::fs::File::open(path).map_err(|error| error.to_string())?.take(16 * 1024 * 1024 + 1)
            .read_to_end(&mut module).map_err(|error| error.to_string())?;
        if module.len() > 16 * 1024 * 1024 {
            return Err(AdapterCallError::Adapt(aidog_plugin::AdaptError::ResourceLimit));
        }
        let digest: String = Sha256::digest(&module).iter().map(|byte| format!("{byte:02x}")).collect();
        if digest != wasm.sha256 {
            return Err(AdapterCallError::Storage("WASM SHA-256 不匹配".into()));
        }
        let bindings: Vec<_> = entry.contract.iter().filter_map(|item| item.binding.as_deref()).collect();
        let runtime = aidog_plugin::Runtime::new(&module, &bindings, limits).map_err(AdapterCallError::Adapt)?;
        Ok(Some(Self { contract: entry.contract.clone(), package_id: manifest.id.clone(), runtime }))
    }

    pub(crate) fn extra_fields_policy(&self, endpoint: &str, client_format: &str) -> &str {
        aidog_plugin::extra_fields_policy(&self.contract, endpoint, "convert_request", client_format)
    }

    pub(crate) fn adapt(
        &self,
        endpoint: &str,
        operation: &str,
        client_format: &str,
        input: &serde_json::Value,
    ) -> Result<serde_json::Value, AdapterCallError> {
        self.runtime.adapt(&self.contract, endpoint, operation, client_format, input).map_err(AdapterCallError::Adapt)
    }
}

/// 发布 WASM 版本目录。Ok(true) = 本次新建目录（DB 事务失败时由调用方回滚——
/// 安装互斥下无并发发布者，且事务未提交故运行时读取也不会引用它）；Ok(false) =
/// 命中既有目录且内容一致（幂等，不删——可能是已提交版本的记录）。
fn publish_package_version(
    root: &Path,
    id: &str,
    version: &str,
    manifest: &[u8],
    signature: Option<&str>,
    modules: &std::collections::BTreeMap<String, Vec<u8>>,
) -> Result<bool, String> {
    let parent = root.join(id);
    std::fs::create_dir_all(&parent).map_err(|e| e.to_string())?;
    let target = parent.join(version);
    let stage = tempfile::Builder::new().prefix(".stage-").tempdir_in(&parent).map_err(|e| e.to_string())?;
    std::fs::write(stage.path().join(PACKAGE_FILE), manifest).map_err(|e| e.to_string())?;
    if let Some(signature) = signature {
        std::fs::write(stage.path().join(PACKAGE_SIG_FILE), signature).map_err(|e| e.to_string())?;
    }
    for (name, bytes) in modules {
        std::fs::write(stage.path().join(name), bytes).map_err(|e| e.to_string())?;
    }
    let same_version = || -> Result<(), String> {
        let mut names: Vec<_> = std::fs::read_dir(&target).map_err(|e| e.to_string())?
            .map(|entry| entry.map(|entry| entry.file_name())).collect::<Result<_, _>>().map_err(|e| e.to_string())?;
        let mut expected: Vec<_> = std::fs::read_dir(stage.path()).map_err(|e| e.to_string())?
            .map(|entry| entry.map(|entry| entry.file_name())).collect::<Result<_, _>>().map_err(|e| e.to_string())?;
        names.sort(); expected.sort();
        if names != expected { return Err("已存在的插件版本内容不一致".into()); }
        for name in names {
            if std::fs::read(target.join(&name)).map_err(|e| e.to_string())? != std::fs::read(stage.path().join(&name)).map_err(|e| e.to_string())? {
                return Err("已存在的插件版本内容不一致".into());
            }
        }
        Ok(())
    };
    if target.exists() { return same_version().map(|_| false); }
    match std::fs::rename(stage.path(), &target) {
        Ok(()) => Ok(true),
        Err(error) if target.exists() => same_version().map(|_| false).map_err(|_| format!("插件版本冲突：{error}")),
        Err(error) => Err(format!("发布插件版本失败：{error}")),
    }
}

/// 安装互斥：前置检查 → 发布目录 → DB 事务三步对同进程内其他安装串行化，
/// 消除「检查时无行、事务间他方提交同版不同内容」的 DB/目录漂移窗口。
static INSTALL_LOCK: tokio::sync::Mutex<()> = tokio::sync::Mutex::const_new(());

/// 安装流程：解析 → 验签分档（官方 / 受信作者 / 无匹配不拒绝）→ 前缀与覆盖校验 →
/// 冲突校验 → 单事务入库 → 缓存刷新。任一步失败即整包拒绝（镜像表 / 包表零变化）。
pub async fn install_package_from_dir(
    db: &aidog_db::Db,
    dir: &Path,
    pubkey: &PublicKey,
    trusted_keys: &[(String, PublicKey)],
    confirm_override_codes: &[String],
    expected_sha256: Option<&str>,
) -> Result<PluginInstallReport, String> {
    let root = crate::shared::aidog_data_dir()?.join("plugins");
    install_package_with_options(db, dir, pubkey, trusted_keys, confirm_override_codes, expected_sha256, &root).await
}

#[cfg(test)]
async fn install_package_with_root(
    db: &aidog_db::Db, dir: &Path, pubkey: &PublicKey,
    confirm_override_codes: &[String], root: &Path,
) -> Result<PluginInstallReport, String> {
    install_package_with_options(db, dir, pubkey, &[], confirm_override_codes, None, root).await
}

async fn install_package_with_options(
    db: &aidog_db::Db,
    dir: &Path,
    pubkey: &PublicKey,
    trusted_keys: &[(String, PublicKey)],
    confirm_override_codes: &[String],
    expected_sha256: Option<&str>,
    root: &Path,
) -> Result<PluginInstallReport, String> {
    let _guard = VERSION_SWITCH_LOCK.lock().await;
    install_package_locked(db, dir, pubkey, trusted_keys, confirm_override_codes, expected_sha256, root, None).await
}

#[allow(clippy::too_many_arguments)]
async fn install_package_locked(
    db: &aidog_db::Db,
    dir: &Path,
    pubkey: &PublicKey,
    trusted_keys: &[(String, PublicKey)],
    confirm_override_codes: &[String],
    expected_sha256: Option<&str>,
    root: &Path,
    expected: Option<(&str, &str)>,
) -> Result<PluginInstallReport, String> {
    let stage = version_store::stage_package(root, dir)?;
    let dir = stage.path();
    let package_path = dir.join(PACKAGE_FILE);
    let bytes = std::fs::read(&package_path)
        .map_err(|e| format!("读取 {}: {e}", package_path.display()))?;
    let sig_text = std::fs::read_to_string(dir.join(PACKAGE_SIG_FILE)).ok();
    install_package_bytes(db, root, Some(dir), &bytes, sig_text.as_deref(), pubkey, trusted_keys, confirm_override_codes, expected_sha256, expected, if expected.is_some() { "unknown" } else { "sideload" }).await
}

/// URL 安装：HTTPS 下载清单 + `<URL>.sig`，走同一校验链入库。
pub async fn install_package_from_url(
    db: &aidog_db::Db,
    url: &str,
    pubkey: &PublicKey,
    trusted_keys: &[(String, PublicKey)],
    confirm_override_codes: &[String],
    expected_sha256: Option<&str>,
) -> Result<PluginInstallReport, String> {
    let (bytes, sig_text) = fetch_sideload_from_url(db, url).await?;
    let root = crate::shared::aidog_data_dir()?.join("plugins");
    let _guard = VERSION_SWITCH_LOCK.lock().await;
    install_package_bytes(db, &root, None, &bytes, sig_text.as_deref(), pubkey, trusted_keys, confirm_override_codes, expected_sha256, None, "sideload").await
}

/// 目录、URL 与官方目录共用安装管线；WASM 模块仅从本地包目录读取。
#[allow(clippy::too_many_arguments)]
async fn install_package_bytes(
    db: &aidog_db::Db,
    root: &Path,
    source_dir: Option<&Path>,
    bytes: &[u8],
    sig_text: Option<&str>,
    pubkey: &PublicKey,
    trusted_keys: &[(String, PublicKey)],
    confirm_override_codes: &[String],
    expected_sha256: Option<&str>,
    expected: Option<(&str, &str)>,
    install_source: &'static str,
) -> Result<PluginInstallReport, String> {
    let _install_guard = INSTALL_LOCK.lock().await;
    // 摘要绑定闸（#273「摘要变化」）：检查页展示的哈希与实际包内容不一致 → 拒绝。
    // 官方目录安装已在上游 verified_manifest 按目录 sha256 校验，传 None 走本函数其余闸。
    if let Some(expect) = expected_sha256
        && !expect.is_empty()
        && expect != sha256_hex(bytes)
    {
        return Err("包内容与检查结果不一致（摘要变化）：包在检查后被替换或篡改，拒绝安装".to_string());
    }
    let manifest = parse_package_manifest(
        std::str::from_utf8(bytes).map_err(|e| format!("包清单非 UTF-8：{e}"))?,
    )
    .map_err(|e| e.to_string())?;
    let builtin_install = install_source == "builtin";
    if !builtin_install
        && (is_builtin_package_id(&manifest.id)
            || manifest.entries.iter().any(|e| builtin_reserved_codes().contains(e.code.as_str())))
    {
        return Err("builtin_reserved: package id or platform code is reserved by the built-in plugin".into());
    }
    if let Some((id, version)) = expected
        && (manifest.id != id || !manifest.version.equals_text(version))
    {
        return Err("saved package id or version does not match requested version".into());
    }

    // 验签分档（#273）：官方 → 受信作者 → 无匹配（不拒绝安装）；畸形签名 Err。
    let outcome = classify_signature(bytes, sig_text, pubkey, trusted_keys)
        .map_err(|e| e.to_string())?;
    let (official, trusted_author_fp) = match &outcome {
        SigOutcome::Official => (true, String::new()),
        SigOutcome::Trusted(fp) => (false, fp.clone()),
        SigOutcome::Unsigned | SigOutcome::Unmatched => (false, String::new()),
    };
    let trusted = matches!(outcome, SigOutcome::Trusted(_));
    if builtin_install && !official {
        return Err("builtin package signature is not official".into());
    }
    if official {
        manifest.name.check_official("package.name").map_err(|e| e.to_string())?;
        manifest.author.check_official("package.author").map_err(|e| e.to_string())?;
        manifest.description.check_official("package.description").map_err(|e| e.to_string())?;
    }

    let mut modules = std::collections::BTreeMap::new();
    for entry in &manifest.entries {
        if let Some(wasm) = &entry.wasm {
            let dir = source_dir.ok_or_else(|| "catalog 包不支持 WASM 条目".to_string())?;
            let path = dir.join(&wasm.path);
            let metadata = std::fs::symlink_metadata(&path)
                .map_err(|e| format!("读取 WASM 元数据失败：{e}"))?;
            if !metadata.file_type().is_file() {
                return Err("WASM 路径必须是普通文件".into());
            }
            use std::io::Read;
            use sha2::{Digest, Sha256};
            const MAX_MODULE_BYTES: u64 = 16 * 1024 * 1024;
            let file = std::fs::File::open(path).map_err(|e| format!("读取 WASM 失败：{e}"))?;
            let mut module = Vec::new();
            file.take(MAX_MODULE_BYTES + 1).read_to_end(&mut module)
                .map_err(|e| format!("读取 WASM 失败：{e}"))?;
            if module.len() as u64 > MAX_MODULE_BYTES {
                return Err("WASM 文件超过大小上限".into());
            }
            let digest: String = Sha256::digest(&module).iter().map(|byte| format!("{byte:02x}")).collect();
            if digest != wasm.sha256 {
                return Err("WASM SHA-256 不匹配".into());
            }
            let hooks = entry.middleware_hooks();
            let bindings: Vec<&str> = if let Some(hooks) = &hooks {
                hooks.hooks.iter().map(|hook| hook.binding.as_str()).collect()
            } else {
                entry.contract.iter().filter_map(|item| item.binding.as_deref()).collect()
            };
            let runtime = aidog_plugin::Runtime::new(&module, &bindings, aidog_plugin::RuntimeLimits {
                memory_bytes: 16 * 1024 * 1024,
                timeout: std::time::Duration::from_secs(1),
            }).map_err(|e| format!("无效 WASM：{e:?}"))?;
            runtime.validate_abi(&bindings).map_err(|e| format!("无效 WASM：{e:?}"))?;
            if let Some(previous) = modules.insert(wasm.path.clone(), module.clone())
                && previous != module {
                    return Err("同名 WASM 模块内容不一致".into());
                }
        }
    }

    let mut platforms: Vec<String> = Vec::new();
    let mut middleware: Vec<String> = Vec::new();
    let mut presets: Vec<(String, String)> = Vec::new();
    let mut models: Vec<aidog_db::models::ModelEntry> = Vec::new();
    let mut platform_seeds: Vec<aidog_db::PluginPlatformSeed> = Vec::new();

    for entry in &manifest.entries {
        match entry.kind {
            EntryKind::Platform => {
                check_platform_code(official, &manifest.id, &entry.code)
                    .map_err(|e| format!("条目 {}：{e}", entry.id))?;
                // raw 专有协议端点强制契约段（issue #282 R1b，fail closed）：preset 端点
                // protocol 落在宿主词表外（≠ "unknown" 字面量）→ 该端点引用必须五 op 全
                // supported 且声明携带 upstream_format == protocol 原值；缺失即整包拒绝。
                {
                    let raw_endpoints: Vec<(String, String)> = entry
                        .preset
                        .get("endpoints")
                        .and_then(|v| v.as_object())
                        .into_iter()
                        .flatten()
                        .flat_map(|(branch, entries)| {
                            entries.as_array().into_iter().flatten().enumerate().filter_map(
                                move |(index, ep)| {
                                    let proto = ep.get("protocol")?.as_str()?;
                                    (aidog_db::Protocol::from_db_str(proto) == aidog_db::Protocol::Unknown
                                        && proto.trim() != "unknown")
                                        .then(|| (format!("{branch}/{index}"), proto.to_string()))
                                },
                            )
                        })
                        .collect();
                    if !raw_endpoints.is_empty() {
                        let refs: Vec<(&str, &str)> =
                            raw_endpoints.iter().map(|(r, p)| (r.as_str(), p.as_str())).collect();
                        aidog_plugin::validate_raw_protocol_contract(&entry.code, &entry.contract, &refs)
                            .map_err(|e| format!("条目 {}：{e}", entry.id))?;
                    }
                }
                for (j, m) in entry.models.iter().enumerate() {
                    let raw = serde_json::to_string(m)
                        .map_err(|e| format!("条目 {} models[{j}] 序列化失败：{e}", entry.id))?;
                    let row = aidog_db::model_entry_from_json(&entry.code, &raw).ok_or_else(|| {
                        format!("条目 {} models[{j}]：缺少 model_id，无法登记", entry.id)
                    })?;
                    models.push(row);
                }
                // 盖 last_updated 戳：前端 doc / effective_presets 按 per-code 较新者取
                // （registry.rs::merge_presets_doc），包条目不盖戳会被同 code 的 bundled
                // 压住（覆盖内置 = 官方包的核心形态）。升级重装时戳随包版本推高。
                let mut preset = entry.preset.clone();
                if let Some(obj) = preset.as_object_mut() {
                    obj.insert("last_updated".into(), serde_json::json!(aidog_db::now() / 1000));
                }
                let preset_text = serde_json::to_string(&preset)
                    .map_err(|e| format!("条目 {} preset 序列化失败：{e}", entry.id))?;
                presets.push((entry.code.clone(), preset_text));
                platforms.push(entry.code.clone());
                // 安装即建行种子（#267 审查 B2）：端点取 preset default 分支（标准 wire
                // 形状），manifest 条目无显示名 → 名称用 code。
                let endpoints: Vec<aidog_db::models::PlatformEndpoint> = match preset.get("endpoints") {
                    Some(serde_json::Value::Object(branch)) => branch
                        .get("default")
                        .cloned()
                        .and_then(|v| serde_json::from_value(v).ok()),
                    Some(v) => serde_json::from_value(v.clone()).ok(),
                    None => None,
                }
                .unwrap_or_default();
                // 内置包不建平台行：用户在界面按需添加。
                if !builtin_install {
                    platform_seeds.push(aidog_db::PluginPlatformSeed {
                        code: entry.code.clone(),
                        name: entry.code.clone(),
                        endpoints_json: aidog_db::serialize_endpoints(&endpoints),
                        quota_contract: entry.quota.is_some(),
                    });
                }
            }
            EntryKind::Middleware => {
                if entry.r#type == "rules" {
                    aidog_db::validate_plugin_middleware_rules_config(&entry.config.to_string())
                        .map_err(|error| format!("middleware entry {}: {error}", entry.id))?;
                }
                middleware.push(entry.r#type.clone());
            }
        }
    }

    // 冲突校验：平台 code 归属另一已登记包 → 拒（跨包同 code 冲突的处理在 #258，
    // 本票先拒绝激活，保持整包原子性）。
    let existing = list_plugin_entries(db).await?;
    for code in &platforms {
        if let Some(owner) = existing.iter().find(|e| e.kind == "platform" && &e.code == code)
            && owner.package_id != manifest.id
        {
            return Err(format!(
                "平台 code \"{code}\" 已由包 \"{}\" 登记：跨包同 code 冲突，拒绝激活",
                owner.package_id
            ));
        }
    }

    // 内置覆盖逐项确认（#258）：官方包声明内置 registry 平台 code 时，每个目标
    // 都须出现在确认清单里，缺一项整包失败并点名缺哪个。
    let builtin_codes: std::collections::HashSet<&str> =
        aidog_db::registry::bundled_platform_files().iter().map(|(c, _)| *c).collect();
    if official && !builtin_install {
        for code in &platforms {
            if builtin_codes.contains(code.as_str())
                && !confirm_override_codes.iter().any(|c| c == code)
            {
                return Err(format!(
                    "平台 code \"{code}\" 覆盖内置条目：需要逐项确认（confirm_override_codes 缺少 \"{code}\"）"
                ));
            }
        }
    }

    let ts = aidog_db::now();
    let manifest_text = String::from_utf8_lossy(bytes).to_string();
    let version_text = manifest.version.to_string();

    // 发布前置检查（与安装事务同判据，same_version_conflict）：内容类拒装发生在
    // 任何文件落盘之前——拒装零残留，不会挡住该版本后续合法内容。历史边界：版本
    // 目录自本功能启用起记录；启用前安装、且已升级离开的旧版本无目录历史也无法
    // 从 DB 重建（旧行被升级覆盖），这类旧版本的同版内容保护不生效（DB 行仅兜住
    // 当前版本）。
    if let Some(existing) = aidog_db::get_plugin_package(db, manifest.id.clone()).await?
        && existing.version == version_text
        && aidog_db::same_version_conflict(&existing.manifest_json, &manifest_text)
    {
        return Err("同版本插件包内容不一致，拒绝安装".into());
    }

    // 版本目录 = 两种形态共用的不可变历史记录（声明式包发布清单快照目录，
    // modules 为空）；目录层逐字节比对兜住 DB 行被升级覆盖后的 A→B→A 场景。
    // publish 在前置检查（版本保留 / 内容信任 / 异 kind 冲突）之后执行：
    // 检查类 Err 返回零目录落盘，不留半版残留挡住后续合法重装。
    let entries: Vec<aidog_db::PluginEntryRow> = manifest
        .entries
        .iter()
        .map(|e| match e.kind {
            EntryKind::Platform => aidog_db::PluginEntryRow {
                package_id: manifest.id.clone(),
                entry_id: e.id.clone(),
                kind: "platform".into(),
                status: "active".into(),
                code: e.code.clone(),
                r#type: String::new(),
                config_json: "{}".into(),
            },
            EntryKind::Middleware => aidog_db::PluginEntryRow {
                package_id: manifest.id.clone(),
                entry_id: e.id.clone(),
                kind: "middleware".into(),
                status: if matches!(e.r#type.as_str(), "rules" | "hooks") { "active" } else { "registered" }.into(),
                code: String::new(),
                r#type: e.r#type.clone(),
                config_json: e.config.to_string(),
            },
        })
        .collect();

    let kind = if platforms.is_empty() { "middleware" } else { "platform" };
    let other_kind = if platforms.is_empty() { "platform" } else { "middleware" };
    let version = manifest.version.to_string();
    let mut previous_version = None;
    if let Some(current) = list_plugin_packages(db).await?.into_iter().find(|p| p.id == manifest.id) {
        if current.version != version {
            previous_version = Some(version_store::find_version(root, &manifest.id, &current.version)
                .map_err(|e| format!("current package version cannot be preserved: {e}"))?);
        } else if current.manifest_json.as_bytes() != bytes || current.official != official {
            return Err("package version conflicts with installed manifest or trust".into());
        }
    }
    if root.join(other_kind).join(&manifest.id).join(&version).exists() {
        return Err("package version already exists in another kind".into());
    }
    if let Some(previous) = &previous_version {
        version_store::clear_retirement(previous)?;
    }

    let kind_root = root.join(kind);
    let target = kind_root.join(&manifest.id).join(&version_text);
    let published = if modules.is_empty() {
        let new = !target.exists();
        std::fs::create_dir_all(root).map_err(|error| error.to_string())?;
        let materialized = tempfile::Builder::new().prefix(".src-").tempdir_in(root)
            .map_err(|error| error.to_string())?;
        std::fs::write(materialized.path().join(PACKAGE_FILE), bytes).map_err(|error| error.to_string())?;
        if let Some(sig) = sig_text {
            std::fs::write(materialized.path().join(PACKAGE_SIG_FILE), sig).map_err(|error| error.to_string())?;
        }
        version_store::save_version(&kind_root, &manifest.id, &version_text, materialized.path())?;
        new
    } else {
        publish_package_version(&kind_root, &manifest.id, &version_text, bytes, sig_text, &modules)?
    };
    let published_dir = published.then_some(target);

    // 部分失败恢复边界：事务失败时回滚**本次新建**的版本目录（互斥下无并发发布
    // 者、事务未提交故运行时不引用）；既有目录（幂等命中 / 历史已提交版本）不删。
    // 回滚后该版本回到「无快照」状态，任意内容的合法重试都不被残留目录阻挡。
    if let Err(error) = aidog_db::install_plugin_package_with_source(
        db,
        aidog_db::PluginPackageInstall {
            package: aidog_db::PluginPackageRow {
                id: manifest.id.clone(),
                version: version_text.clone(),
                official,
                trusted_author_fp,
                manifest_json: manifest_text,
                installed_at: ts,
                updated_at: ts,
                // 新装包恒启用；INSERT 的 ON CONFLICT 分支不写 enabled，重装保留用户选择。
                enabled: true,
                install_source: install_source.into(),
            },
            entries,
            presets,
            models,
        },
        install_source,
    )
    .await
    {
        if let Some(dir) = published_dir {
            let _ = std::fs::remove_dir_all(&dir);
        }
        return Err(error);
    }
    if let Some(previous) = &previous_version
        && let Err(error) = version_store::mark_retired(previous, aidog_db::now() / 1000)
    {
        tracing::warn!(%error, "cannot record plugin version retirement; version will be retained");
    }

    // 安装即建行（#267 审查 B2）：每个平台条目在 platform.db 建 platform 行，用户安装完
    // 即可选用。幂等：行已存在跳过（不覆盖用户配置）。
    for seed in &platform_seeds {
        aidog_db::create_plugin_platform_row(db, aidog_db::PluginPlatformSeed {
            code: seed.code.clone(),
            name: seed.name.clone(),
            endpoints_json: seed.endpoints_json.clone(),
            quota_contract: seed.quota_contract,
        })
        .await?;
    }

    // 声明式配置即刻生效：preset 缓存重装（路由 / 计费 / 前端 doc 同一份），前端
    // docPromise 经既有 registry-updated 事件失效重拉。
    refresh_presets_cache(db).await?;
    reload_middleware_rules(db, root).await;
    aidog_ctx::emit_unit("registry-updated");

    Ok(PluginInstallReport {
        package_id: manifest.id,
        version: manifest.version.to_string(),
        official,
        trusted,
        platforms,
        middleware,
    })
}
