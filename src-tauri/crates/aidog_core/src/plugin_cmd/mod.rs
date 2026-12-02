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
    Ok(PluginPackageDetail { package, entries, sources })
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

/// 安装流程：解析 → 验签定官方性 → 前缀与覆盖校验 → 冲突校验 → 单事务入库 →
/// 缓存刷新。任一步失败即整包拒绝（镜像表 / 包表零变化）。
pub async fn install_package_from_dir(
    db: &aidog_db::Db,
    dir: &Path,
    pubkey: &PublicKey,
    confirm_override_codes: &[String],
) -> Result<PluginInstallReport, String> {
    let package_path = dir.join(PACKAGE_FILE);
    let bytes = std::fs::read(&package_path)
        .map_err(|e| format!("读取 {}: {e}", package_path.display()))?;
    let sig_text = std::fs::read_to_string(dir.join(PACKAGE_SIG_FILE)).ok();
    install_package_bytes(db, &bytes, sig_text.as_deref(), pubkey, confirm_override_codes).await
}

async fn install_package_bytes(
    db: &aidog_db::Db,
    bytes: &[u8],
    sig_text: Option<&str>,
    pubkey: &PublicKey,
    confirm_override_codes: &[String],
) -> Result<PluginInstallReport, String> {
    let manifest = parse_package_manifest(
        std::str::from_utf8(bytes).map_err(|e| format!("包清单非 UTF-8：{e}"))?,
    )
    .map_err(|e| e.to_string())?;

    let official = detect_official(bytes, sig_text, pubkey)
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

    aidog_db::install_plugin_package(
        db,
        aidog_db::PluginPackageInstall {
            package: aidog_db::PluginPackageRow {
                id: manifest.id.clone(),
                version: manifest.version.to_string(),
                official,
                manifest_json: String::from_utf8_lossy(bytes).to_string(),
                installed_at: ts,
                updated_at: ts,
            },
            entries,
            presets,
            models,
        },
    )
    .await?;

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
