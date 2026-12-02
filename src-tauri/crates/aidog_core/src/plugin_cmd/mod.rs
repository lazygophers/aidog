//! 插件包安装命令（#259 声明式安装半边）：校验 → 入库 → 缓存刷新。
//!
//! 执行能力（聊天转发等）由后续票交付；本模块只做「装得进去、查得到、
//! 无效整包拒绝、原列表不变」。签名验定与命名空间前缀规则在 `aidog_plugin`，
//! 落库事务在 `aidog_db::install_plugin_package`；这里串流程 + 内置覆盖逐项确认。

use std::path::Path;

pub mod catalog;

use aidog_db::{list_plugin_entries, list_plugin_packages, refresh_presets_cache};
use aidog_plugin::{
    check_platform_code, detect_official, parse_package_manifest, EntryKind, PACKAGE_FILE,
    PACKAGE_SIG_FILE,
};
use minisign_verify::PublicKey;
use serde::Deserialize;
use ts_rs::TS;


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
}

/// 安装结果。
#[derive(Debug, Clone, serde::Serialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct PluginInstallReport {
    pub package_id: String,
    pub version: String,
    /// minisign 验签通过 = 官方包（可声明内置 code）。
    pub official: bool,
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
    pub version: String,
    pub official: bool,
    pub installed_at: i64,
    pub platforms: Vec<String>,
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

crate::tauri_command! {
pub async fn plugin_install(input: PluginInstallInput) -> Result<PluginInstallReport, String> {
    let db = aidog_ctx::db();
    let pubkey = aidog_plugin::official_pubkey().map_err(|e| e.to_string())?;
    install_package_from_dir(db, Path::new(&input.path), &pubkey, &input.confirm_override_codes).await
}
}

crate::tauri_command! {
pub async fn plugin_package_list() -> Result<Vec<PluginPackageSummary>, String> {
    let db = aidog_ctx::db();
    package_summaries(db).await
}
}

crate::tauri_command! {
pub async fn plugin_uninstall_preview(package_id: String) -> Result<Vec<(String, Vec<String>)>, String> {
    aidog_db::plugin_uninstall_impact(aidog_ctx::db(), package_id).await
}
}

crate::tauri_command! {
pub async fn plugin_uninstall(package_id: String) -> Result<(), String> {
    aidog_db::uninstall_plugin_package(aidog_ctx::db(), package_id).await?;
    aidog_ctx::emit_unit("registry-updated");
    Ok(())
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

fn catalog_url() -> Result<String, String> {
    #[cfg(test)]
    if let Some((url, _)) = CATALOG_TEST_CONFIG.lock().unwrap().as_ref() {
        return Ok(url.clone());
    }
    Ok(std::env::var("AIDOG_PLUGIN_CATALOG_URL")
        .ok()
        .filter(|url| !url.trim().is_empty())
        .unwrap_or_else(|| "https://raw.githubusercontent.com/lazygophers/aidog/master/src-tauri/defaults/plugin-catalog/v1/index.json".into()))
}

crate::tauri_command! {
pub async fn plugin_catalog_list() -> Result<serde_json::Value, String> {
    let entries = catalog::list(aidog_ctx::db(), &catalog_url()?).await?;
    serde_json::to_value(entries).map_err(|e| format!("catalog: {e}"))
}
}

crate::tauri_command! {
pub async fn plugin_catalog_preview(id: String, version: String, sha256: String) -> Result<Vec<String>, String> {
    let db = aidog_ctx::db();
    let source = catalog_url()?;
    let entries = catalog::list(db, &source).await?;
    let entry = entries.iter().find(|entry| entry.id == id && entry.version == version && entry.sha256 == sha256)
        .ok_or_else(|| "catalog: selected package version has changed".to_string())?;
    let pubkey = catalog_pubkey()?;
    catalog::preview(db, &source, entry, &pubkey).await
}
}

crate::tauri_command! {
pub async fn plugin_catalog_install(id: String, version: String, sha256: String, confirm_override_codes: Vec<String>) -> Result<PluginInstallReport, String> {
    let db = aidog_ctx::db();
    let source = catalog_url()?;
    let entries = catalog::list(db, &source).await?;
    let entry = entries.iter().find(|entry| entry.id == id && entry.version == version && entry.sha256 == sha256)
        .ok_or_else(|| "catalog: selected package version has changed".to_string())?;
    let pubkey = catalog_pubkey()?;
    catalog::install(db, &source, entry, &pubkey, &confirm_override_codes).await
}
}

/// 包列表摘要（安装层与测试共用）。
pub async fn package_summaries(db: &aidog_db::Db) -> Result<Vec<PluginPackageSummary>, String> {
    let pkgs = list_plugin_packages(db).await?;
    let mut out = Vec::with_capacity(pkgs.len());
    for p in &pkgs {
        let entries = aidog_db::plugin_entries_of(db, p.id.clone()).await?;
        out.push(PluginPackageSummary {
            id: p.id.clone(),
            version: p.version.clone(),
            official: p.official,
            installed_at: p.installed_at,
            platforms: entries
                .iter()
                .filter(|e| e.kind == "platform")
                .map(|e| e.code.clone())
                .collect(),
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
    use std::io::Read;
    use sha2::{Digest, Sha256};
    let Some((entry_id, manifest_json)) = aidog_db::active_plugin_manifest(db, code.to_string()).await? else { return Ok(None); };
    let manifest = parse_package_manifest(&manifest_json).map_err(|e| e.to_string())?;
    let entry = manifest.entries.iter().find(|entry| entry.id == entry_id && entry.code == code).ok_or_else(|| AdapterCallError::Storage("插件条目缺失".into()))?;
    let Some(wasm) = &entry.wasm else { return Ok(None); };
    aidog_plugin::ensure_supported(&entry.contract, endpoint, operation, client_format).map_err(|error| AdapterCallError::Adapt(aidog_plugin::AdaptError::Unsupported(error)))?;
    let path = root.join("platform").join(&manifest.id).join(manifest.version.to_string()).join(&wasm.path);
    let mut module = Vec::new();
    std::fs::File::open(path).map_err(|e| e.to_string())?.take(16 * 1024 * 1024 + 1)
        .read_to_end(&mut module).map_err(|e| e.to_string())?;
    if module.len() > 16 * 1024 * 1024 { return Err(AdapterCallError::Adapt(aidog_plugin::AdaptError::ResourceLimit)); }
    let digest: String = Sha256::digest(&module).iter().map(|byte| format!("{byte:02x}")).collect();
    if digest != wasm.sha256 { return Err(AdapterCallError::Storage("WASM SHA-256 不匹配".into())); }
    let bindings: Vec<_> = entry.contract.iter().filter_map(|item| item.binding.as_deref()).collect();
    let runtime = aidog_plugin::Runtime::new(&module, &bindings, limits).map_err(AdapterCallError::Adapt)?;
    runtime.adapt(&entry.contract, endpoint, operation, client_format, input).map(Some).map_err(AdapterCallError::Adapt)
}

/// 发布 WASM 版本目录。Ok(true) = 本次新建目录（DB 事务失败时由调用方回滚——
/// 安装互斥下无并发发布者，且事务未提交故运行时读取也不会引用它）；Ok(false) =
/// 命中既有目录且内容一致（幂等，不删——可能是已提交版本的记录）。
fn publish_wasm_version(
    root: &Path,
    id: &str,
    version: &str,
    manifest: &[u8],
    signature: Option<&str>,
    modules: &std::collections::BTreeMap<String, Vec<u8>>,
) -> Result<bool, String> {
    let parent = root.join("platform").join(id);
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

/// 安装流程：解析 → 验签定官方性 → 前缀与覆盖校验 → 冲突校验 → 单事务入库 →
/// 缓存刷新。任一步失败即整包拒绝（镜像表 / 包表零变化）。
pub async fn install_package_from_dir(
    db: &aidog_db::Db,
    dir: &Path,
    pubkey: &PublicKey,
    confirm_override_codes: &[String],
) -> Result<PluginInstallReport, String> {
    let root = crate::shared::aidog_data_dir()?.join("plugins");
    install_package_with_root(db, dir, pubkey, confirm_override_codes, &root).await
}

async fn install_package_with_root(
    db: &aidog_db::Db,
    dir: &Path,
    pubkey: &PublicKey,
    confirm_override_codes: &[String],
    root: &Path,
) -> Result<PluginInstallReport, String> {
    let package_path = dir.join(PACKAGE_FILE);
    let bytes = std::fs::read(&package_path)
        .map_err(|e| format!("读取 {}: {e}", package_path.display()))?;
    let sig_text = std::fs::read_to_string(dir.join(PACKAGE_SIG_FILE)).ok();
    install_package_bytes(db, root, Some(dir), &bytes, sig_text.as_deref(), pubkey, confirm_override_codes).await
}

/// 唯一安装管线（本地目录与官方 catalog 共用）：INSTALL_LOCK 互斥 → 前置同版
/// 内容检查 → 版本目录发布 → 单事务入库（失败回滚本次新建目录）。source_dir =
/// 本地包目录（WASM 模块文件来源）；catalog 路径传 None，其清单禁带 WASM 条目。
async fn install_package_bytes(
    db: &aidog_db::Db,
    root: &Path,
    source_dir: Option<&Path>,
    bytes: &[u8],
    sig_text: Option<&str>,
    pubkey: &PublicKey,
    confirm_override_codes: &[String],
) -> Result<PluginInstallReport, String> {
    let _install_guard = INSTALL_LOCK.lock().await;
    let manifest = parse_package_manifest(
        std::str::from_utf8(bytes).map_err(|e| format!("包清单非 UTF-8：{e}"))?,
    )
    .map_err(|e| e.to_string())?;

    let official = detect_official(bytes, sig_text, pubkey)
        .map_err(|e| e.to_string())?;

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
            let bindings: Vec<&str> = entry.contract.iter().filter_map(|item| item.binding.as_deref()).collect();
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

    for entry in &manifest.entries {
        match entry.kind {
            EntryKind::Platform => {
                check_platform_code(official, &manifest.id, &entry.code)
                    .map_err(|e| format!("条目 {}：{e}", entry.id))?;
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
            }
            EntryKind::Middleware => {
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
    if official {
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
    let published_dir = if publish_wasm_version(root, &manifest.id, &version_text, bytes, sig_text, &modules)? {
        Some(root.join("platform").join(&manifest.id).join(&version_text))
    } else {
        None
    };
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
                status: "registered".into(),
                code: String::new(),
                r#type: e.r#type.clone(),
                config_json: e.config.to_string(),
            },
        })
        .collect();

    // 部分失败恢复边界：事务失败时回滚**本次新建**的版本目录（互斥下无并发发布
    // 者、事务未提交故运行时不引用）；既有目录（幂等命中 / 历史已提交版本）不删。
    // 回滚后该版本回到「无快照」状态，任意内容的合法重试都不被残留目录阻挡。
    if let Err(error) = aidog_db::install_plugin_package(
        db,
        aidog_db::PluginPackageInstall {
            package: aidog_db::PluginPackageRow {
                id: manifest.id.clone(),
                version: version_text.clone(),
                official,
                manifest_json: manifest_text,
                installed_at: ts,
                updated_at: ts,
            },
            entries,
            presets,
            models,
        },
    )
    .await
    {
        if let Some(dir) = published_dir {
            let _ = std::fs::remove_dir_all(&dir);
        }
        return Err(error);
    }

    // 声明式配置即刻生效：preset 缓存重装（路由 / 计费 / 前端 doc 同一份），前端
    // docPromise 经既有 registry-updated 事件失效重拉。
    refresh_presets_cache(db).await?;
    aidog_ctx::emit_unit("registry-updated");

    Ok(PluginInstallReport {
        package_id: manifest.id,
        version: manifest.version.to_string(),
        official,
        platforms,
        middleware,
    })
}
