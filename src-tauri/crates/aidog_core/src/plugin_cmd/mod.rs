//! 插件包安装命令（#259 声明式安装半边）：校验 → 入库 → 缓存刷新。
//!
//! 执行能力（聊天转发等）由后续票交付；本模块只做「装得进去、查得到、
//! 无效整包拒绝、原列表不变」。签名验定与命名空间前缀规则在 `aidog_plugin`，
//! 落库事务在 `aidog_db::install_plugin_package`；这里串流程 + 内置覆盖逐项确认。

use std::path::Path;
use std::sync::Arc;

pub mod catalog;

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
    pub version: String,
    pub official: bool,
    /// 命中受信作者公钥（#273）。
    pub trusted: bool,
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
    pub name: String,
    pub version: String,
    pub author: String,
    pub description: String,
    pub permissions: Vec<String>,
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
    Ok(PluginSideloadPreview {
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
            trusted: !p.trusted_author_fp.is_empty(),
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
    let package_path = dir.join(PACKAGE_FILE);
    let bytes = std::fs::read(&package_path)
        .map_err(|e| format!("读取 {}: {e}", package_path.display()))?;
    let sig_text = std::fs::read_to_string(dir.join(PACKAGE_SIG_FILE)).ok();
    install_package_bytes(db, &bytes, sig_text.as_deref(), pubkey, trusted_keys, confirm_override_codes, expected_sha256).await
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
    install_package_bytes(db, &bytes, sig_text.as_deref(), pubkey, trusted_keys, confirm_override_codes, expected_sha256).await
}

/// 字节核心：目录、URL 与官方目录安装共用（同一验签链，确认页展示与安装校验同函数）。
async fn install_package_bytes(
    db: &aidog_db::Db,
    bytes: &[u8],
    sig_text: Option<&str>,
    pubkey: &PublicKey,
    trusted_keys: &[(String, PublicKey)],
    confirm_override_codes: &[String],
    expected_sha256: Option<&str>,
) -> Result<PluginInstallReport, String> {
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

    // 验签分档（#273）：官方 → 受信作者 → 无匹配（不拒绝安装）；畸形签名 Err。
    let outcome = classify_signature(bytes, sig_text, pubkey, trusted_keys)
        .map_err(|e| e.to_string())?;
    let (official, trusted_author_fp) = match &outcome {
        SigOutcome::Official => (true, String::new()),
        SigOutcome::Trusted(fp) => (false, fp.clone()),
        SigOutcome::Unsigned | SigOutcome::Unmatched => (false, String::new()),
    };
    let trusted = matches!(outcome, SigOutcome::Trusted(_));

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
                trusted_author_fp,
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
        trusted,
        platforms,
        middleware,
    })
}
