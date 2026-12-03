//! 插件包安装命令（#259 声明式安装半边）：校验 → 入库 → 缓存刷新。
//!
//! 执行能力（聊天转发等）由后续票交付；本模块只做「装得进去、查得到、
//! 无效整包拒绝、原列表不变」。签名验定与命名空间前缀规则在 `aidog_plugin`，
//! 落库事务在 `aidog_db::install_plugin_package`；这里串流程 + 内置覆盖逐项确认。

mod version_store;

use std::path::Path;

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
/// 当前唯一调用方是测试：插件执行运行时（后续票）接请求路径时改成本 pin 的消费者。
#[allow(dead_code)]
pub(crate) async fn pinned_version(id: &str, version: &str) -> VersionPinGuard {
    // 0→1 跃迁持 VERSION_SWITCH_LOCK，与 cleanup 的「snapshot + 判定 + 删除」互斥。
    let _switch = VERSION_SWITCH_LOCK.lock().await;
    {
        let mut pins = VERSION_PINS.lock().unwrap();
        *pins.entry((id.to_string(), version.to_string())).or_default() += 1;
    }
    VersionPinGuard { key: (id.to_string(), version.to_string()) }
}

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
    install_package_locked(db, &dir, pubkey, confirm_override_codes, root, Some((id, version))).await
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
) -> Result<(), String> {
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
                if manifest.id != package.id || manifest.version.to_string() != version { continue; }
                std::fs::remove_dir_all(path).map_err(|e| e.to_string())?;
                std::fs::remove_file(item.path()).map_err(|e| e.to_string())?;
            }
        }
    }
    Ok(())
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

/// 安装流程：解析 → 验签定官方性 → 前缀与覆盖校验 → 冲突校验 → 单事务入库 →
/// 缓存刷新。任一步失败即整包拒绝（镜像表 / 包表零变化）。
pub async fn install_package_from_dir(
    db: &aidog_db::Db,
    dir: &Path,
    pubkey: &PublicKey,
    confirm_override_codes: &[String],
) -> Result<PluginInstallReport, String> {
    let root = crate::shared::aidog_data_dir()?.join("plugins");
    install_package_with_root(db, dir, pubkey, confirm_override_codes, &root, None).await
}

async fn install_package_with_root(
    db: &aidog_db::Db,
    dir: &Path,
    pubkey: &PublicKey,
    confirm_override_codes: &[String],
    root: &Path,
    expected: Option<(&str, &str)>,
) -> Result<PluginInstallReport, String> {
    let _guard = VERSION_SWITCH_LOCK.lock().await;
    install_package_locked(db, dir, pubkey, confirm_override_codes, root, expected).await
}

async fn install_package_locked(
    db: &aidog_db::Db,
    dir: &Path,
    pubkey: &PublicKey,
    confirm_override_codes: &[String],
    root: &Path,
    expected: Option<(&str, &str)>,
) -> Result<PluginInstallReport, String> {
    let stage = version_store::stage_package(root, dir)?;
    let dir = stage.path();
    let package_path = dir.join(PACKAGE_FILE);
    let bytes = std::fs::read(&package_path)
        .map_err(|e| format!("读取 {}: {e}", package_path.display()))?;
    let manifest = parse_package_manifest(
        std::str::from_utf8(&bytes).map_err(|e| format!("包清单非 UTF-8：{e}"))?,
    )
    .map_err(|e| e.to_string())?;
    if let Some((id, version)) = expected
        && (manifest.id != id || manifest.version.to_string() != version)
    {
        return Err("saved package id or version does not match requested version".into());
    }

    let sig_text = std::fs::read_to_string(dir.join(PACKAGE_SIG_FILE)).ok();
    let official = detect_official(&bytes, sig_text.as_deref(), pubkey)
        .map_err(|e| e.to_string())?;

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
    version_store::save_version(&root.join(kind), &manifest.id, &version, dir)?;
    if let Some(previous) = &previous_version {
        version_store::clear_retirement(previous)?;
    }

    aidog_db::install_plugin_package(
        db,
        aidog_db::PluginPackageInstall {
            package: aidog_db::PluginPackageRow {
                id: manifest.id.clone(),
                version: manifest.version.to_string(),
                official,
                manifest_json: String::from_utf8_lossy(&bytes).to_string(),
                installed_at: ts,
                updated_at: ts,
            },
            entries,
            presets,
            models,
        },
    )
    .await?;
    if let Some(previous) = &previous_version
        && let Err(error) = version_store::mark_retired(previous, aidog_db::now() / 1000)
    {
        tracing::warn!(%error, "cannot record plugin version retirement; version will be retained");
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
