//! 插件市场：内置官方市场（id `official`）+ 用户添加的第三方市场（`plugin_market` 表）。

use aidog_plugin::LocalizedText;
use minisign_verify::PublicKey;
use serde::Serialize;
use sha2::{Digest, Sha256};
use ts_rs::TS;

use super::{catalog, catalog_pubkey, catalog_urls, install_package_bytes, PluginInstallReport, VERSION_SWITCH_LOCK};

pub const OFFICIAL_MARKET_ID: &str = "official";

#[derive(Debug, Clone, Serialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct PluginMarket {
    pub id: String,
    pub index_url: String,
    pub builtin: bool,
    #[ts(type = "string | Record<string, string> | null")]
    pub name: Option<LocalizedText>,
    #[ts(type = "string | Record<string, string> | null")]
    pub description: Option<LocalizedText>,
    /// official / user / index / none
    pub key_source: String,
    pub plugin_count: Option<u32>,
    pub error: Option<String>,
    /// 清单取自本地旧缓存（网络读取失败的回落，非最新）。
    pub offline: bool,
    /// 清单缓存最近一次向上游确认的时刻，毫秒 Unix；没有缓存记录或已被强制刷新标记过期（fetched_at=0）= null。
    #[ts(type = "number | null")]
    pub refreshed_at: Option<i64>,
}

#[derive(Debug, Clone, Serialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct MarketPluginRow {
    pub market_id: String,
    pub id: String,
    pub version: String,
    #[ts(type = "string | Record<string, string> | null")]
    pub name: Option<LocalizedText>,
    #[ts(type = "string | Record<string, string> | null")]
    pub description: Option<LocalizedText>,
    #[ts(type = "string | Record<string, string> | null")]
    pub author: Option<LocalizedText>,
    /// official / signed / sha256_only
    pub verify: String,
    pub installed_version: Option<String>,
    pub installed_source: Option<String>,
    pub installed_market_id: Option<String>,
}

#[derive(Debug, Clone, Serialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct MarketError {
    pub market_id: String,
    pub message: String,
}

#[derive(Debug, Clone, Serialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct CatalogAll {
    pub rows: Vec<MarketPluginRow>,
    pub errors: Vec<MarketError>,
    /// 清单取自本地旧缓存的市场 id（非最新）。
    pub offline_markets: Vec<String>,
}

/// 安装前预览：验真通过的包清单摘要（不写库、不落盘）。
#[derive(Debug, Clone, Serialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct MarketPreview {
    pub id: String,
    pub version: String,
    #[ts(type = "string | Record<string, string>")]
    pub name: LocalizedText,
    #[ts(type = "string | Record<string, string>")]
    pub description: LocalizedText,
    #[ts(type = "string | Record<string, string>")]
    pub author: LocalizedText,
    /// official / signed / sha256_only
    pub verify: String,
    pub permissions: Vec<String>,
    /// 包内全部平台条目的 code。
    pub platforms: Vec<String>,
    /// not_installed / same_version / upgrade / downgrade / installed_from_other_source
    pub installed_relation: String,
    pub installed_version: Option<String>,
}

pub(super) struct Source {
    pub(super) id: String,
    pub(super) index_url: String,
    pub(super) builtin: bool,
    pub(super) user_key: Option<String>,
}

pub(super) struct Loaded {
    pub(super) index_url: String,
    pub(super) key: Option<PublicKey>,
    pub(super) key_source: &'static str,
    pub(super) index: catalog::MarketIndex,
}

async fn sources(db: &aidog_db::Db) -> Result<Vec<Source>, String> {
    let mut out = vec![Source {
        id: OFFICIAL_MARKET_ID.into(),
        index_url: catalog_urls().into_iter().next().unwrap_or_default(),
        builtin: true,
        user_key: None,
    }];
    for row in aidog_db::list_plugin_markets(db).await? {
        out.push(Source { id: row.id, index_url: row.index_url, builtin: false, user_key: row.pubkey_b64 });
    }
    Ok(out)
}

pub(super) async fn find_source(db: &aidog_db::Db, id: &str) -> Result<Source, String> {
    sources(db).await?.into_iter().find(|s| s.id == id).ok_or_else(|| "market_not_found".to_string())
}

pub(super) async fn load(db: &aidog_db::Db, src: &Source) -> Result<Loaded, String> {
    load_with(db, src, false).await
}

/// `revalidate`：忽略清单缓存有效期，向上游确认是否有更新（启动更新检查用）。
pub(super) async fn load_with(db: &aidog_db::Db, src: &Source, revalidate: bool) -> Result<Loaded, String> {
    let fetch = |urls: Vec<String>| async move {
        if revalidate {
            catalog::fetch_index_revalidate(db, &urls).await
        } else {
            catalog::fetch_index_any(db, &urls).await
        }
    };
    if src.builtin {
        let (index_url, index) = fetch(catalog_urls()).await?;
        return Ok(Loaded { index_url, key: Some(catalog_pubkey()?), key_source: "official", index });
    }
    let index = fetch(vec![src.index_url.clone()]).await?.1;
    // 清单声明了公钥地址却取不到时直接失败，不降级成只校验 sha256。
    let (key, key_source) = if let Some(b64) = &src.user_key {
        (Some(aidog_plugin::pubkey_from_b64(b64).map_err(|e| format!("public key: {e}"))?), "user")
    } else if let Some(url) = &index.public_key_url {
        (Some(catalog::fetch_public_key(db, &src.index_url, url).await?), "index")
    } else {
        (None, "none")
    };
    Ok(Loaded { index_url: src.index_url.clone(), key, key_source, index })
}

/// 同 id 多个版本时只保留最高版本。
pub(super) fn latest(entries: &[catalog::MarketEntry]) -> Vec<&catalog::MarketEntry> {
    let mut out: Vec<&catalog::MarketEntry> = Vec::new();
    for e in entries {
        match out.iter().position(|o| o.entry.id == e.entry.id) {
            Some(i) => {
                let newer = match (aidog_plugin::PluginVersion::parse(&e.entry.version), aidog_plugin::PluginVersion::parse(&out[i].entry.version)) {
                    (Ok(a), Ok(b)) => a > b,
                    _ => true,
                };
                if newer {
                    out[i] = e;
                }
            }
            None => out.push(e),
        }
    }
    out
}

fn verify_level(key_source: &str) -> &'static str {
    match key_source {
        "official" => "official",
        "none" => "sha256_only",
        _ => "signed",
    }
}

async fn rows_of(db: &aidog_db::Db, market_id: &str, loaded: &Loaded) -> Result<Vec<MarketPluginRow>, String> {
    let verify = verify_level(loaded.key_source);
    let mut rows = Vec::new();
    for e in latest(&loaded.index.plugins) {
        let origin = aidog_db::plugin_package_origin(db, e.entry.id.clone()).await?;
        let (iv, is, im) = match origin {
            Some((v, s, m)) => {
                let mid = match s.as_str() {
                    "official_catalog" => Some(OFFICIAL_MARKET_ID.to_string()),
                    "market" => Some(m),
                    _ => None,
                };
                (Some(v), Some(s), mid)
            }
            None => (None, None, None),
        };
        rows.push(MarketPluginRow {
            market_id: market_id.into(),
            id: e.entry.id.clone(),
            version: e.entry.version.clone(),
            name: e.name.clone(),
            description: e.description.clone(),
            author: e.author.clone(),
            verify: verify.into(),
            installed_version: iv,
            installed_source: is,
            installed_market_id: im,
        });
    }
    Ok(rows)
}

/// 清单缓存最近一次向上游确认的时刻（毫秒）；无缓存行或 fetched_at<=0（强制刷新后待重取）= None。
pub(super) async fn cache_refreshed_at(db: &aidog_db::Db, url: &str) -> Option<i64> {
    aidog_db::get_plugin_index_cache(db, url.to_string())
        .await
        .ok()
        .flatten()
        .map(|r| r.fetched_at)
        .filter(|t| *t > 0)
        .map(|t| t.saturating_mul(1000))
}

async fn describe(db: &aidog_db::Db, src: &Source) -> PluginMarket {
    let fallback_key = if src.user_key.is_some() { "user" } else { "none" };
    match load(db, src).await {
        Ok(l) => PluginMarket {
            id: src.id.clone(),
            index_url: l.index_url.clone(),
            builtin: src.builtin,
            name: l.index.name.clone(),
            description: l.index.description.clone(),
            key_source: l.key_source.into(),
            plugin_count: Some(latest(&l.index.plugins).len() as u32),
            error: None,
            offline: l.index.offline,
            refreshed_at: cache_refreshed_at(db, &l.index_url).await,
        },
        Err(e) => PluginMarket {
            id: src.id.clone(),
            index_url: src.index_url.clone(),
            builtin: src.builtin,
            name: None,
            description: None,
            key_source: if src.builtin { "official" } else { fallback_key }.into(),
            plugin_count: None,
            error: Some(e),
            offline: false,
            refreshed_at: cache_refreshed_at(db, &src.index_url).await,
        },
    }
}

pub async fn market_list(db: &aidog_db::Db) -> Result<Vec<PluginMarket>, String> {
    let srcs = sources(db).await?;
    Ok(futures::future::join_all(srcs.iter().map(|s| describe(db, s))).await)
}

pub async fn market_add(db: &aidog_db::Db, index_url: String, pubkey_b64: Option<String>) -> Result<PluginMarket, String> {
    let index_url = index_url.trim().to_string();
    let pubkey_b64 = pubkey_b64.map(|k| k.trim().to_string()).filter(|k| !k.is_empty());
    if let Some(k) = &pubkey_b64 {
        aidog_plugin::pubkey_from_b64(k).map_err(|e| format!("public key: {e}"))?;
    }
    let id: String = Sha256::digest(index_url.as_bytes()).iter().take(6).map(|b| format!("{b:02x}")).collect();
    let src = Source { id: id.clone(), index_url: index_url.clone(), builtin: false, user_key: pubkey_b64.clone() };
    if catalog_urls().contains(&index_url) {
        return Err("market_already_exists".into());
    }
    load(db, &src).await?; // 先拉一次校验可用
    aidog_db::insert_plugin_market(db, aidog_db::PluginMarketRow { id, index_url, pubkey_b64, created_at: aidog_db::now() }).await?;
    Ok(describe(db, &src).await)
}

pub async fn market_remove(db: &aidog_db::Db, market_id: String) -> Result<(), String> {
    if market_id == OFFICIAL_MARKET_ID {
        return Err("builtin_market_not_removable".into());
    }
    let url = aidog_db::get_plugin_market(db, market_id.clone()).await?.map(|row| row.index_url);
    if !aidog_db::delete_plugin_market(db, market_id).await? {
        return Err("market_not_found".into());
    }
    // 市场已移除：同步删除它的清单缓存，避免留下无人维护的缓存行。
    if let Some(url) = url {
        aidog_db::delete_plugin_index_cache(db, url).await?;
    }
    Ok(())
}

/// 强制刷新：全部清单缓存标记过期，下次读取重新请求（带校验头，未变化则 304 复用）。
pub async fn market_refresh(db: &aidog_db::Db) -> Result<u32, String> {
    Ok(aidog_db::expire_plugin_index_cache(db).await? as u32)
}

pub async fn market_plugins(db: &aidog_db::Db, market_id: String) -> Result<Vec<MarketPluginRow>, String> {
    let src = find_source(db, &market_id).await?;
    let loaded = load(db, &src).await?;
    rows_of(db, &market_id, &loaded).await
}

pub async fn catalog_all(db: &aidog_db::Db) -> Result<CatalogAll, String> {
    let srcs = sources(db).await?;
    let results = futures::future::join_all(srcs.iter().map(|s| async move {
        let loaded = load(db, s).await?;
        Ok::<_, String>((rows_of(db, &s.id, &loaded).await?, loaded.index.offline))
    }))
    .await;
    let mut all = CatalogAll { rows: Vec::new(), errors: Vec::new(), offline_markets: Vec::new() };
    for (s, r) in srcs.iter().zip(results) {
        match r {
            Ok((rows, offline)) => {
                all.rows.extend(rows);
                if offline {
                    all.offline_markets.push(s.id.clone());
                }
            }
            Err(message) => all.errors.push(MarketError { market_id: s.id.clone(), message }),
        }
    }
    Ok(all)
}

/// 已装且来源不是本市场 → `installed_from_other_source`。
async fn check_origin(db: &aidog_db::Db, market_id: &str, plugin_id: &str) -> Result<Option<String>, String> {
    let Some((version, source, mid)) = aidog_db::plugin_package_origin(db, plugin_id.to_string()).await? else {
        return Ok(None);
    };
    // 内置包归官方市场管（自动更新走官方目录装成 official_catalog）。
    let same = if market_id == OFFICIAL_MARKET_ID { source == "official_catalog" || source == "builtin" } else { source == "market" && mid == market_id };
    if same { Ok(Some(version)) } else { Err("installed_from_other_source".into()) }
}

/// 安装与预览共用：定位市场、读清单、取该插件最新版条目。
async fn resolve(db: &aidog_db::Db, market_id: &str, plugin_id: &str) -> Result<(Source, Loaded, catalog::CatalogEntry), String> {
    let src = find_source(db, market_id).await?;
    let loaded = load(db, &src).await?;
    let entry = latest(&loaded.index.plugins).into_iter().find(|e| e.entry.id == plugin_id).ok_or("plugin_not_found")?.entry.clone();
    Ok((src, loaded, entry))
}

/// 下载并验真（签名 / sha256 / 路径与大小限制同安装），解析清单后返回摘要；不写库、不落盘。
pub async fn market_preview(db: &aidog_db::Db, market_id: String, plugin_id: String) -> Result<MarketPreview, String> {
    let (_, loaded, entry) = resolve(db, &market_id, &plugin_id).await?;
    let (bytes, _) = catalog::verified_manifest_with(db, &loaded.index_url, &entry, loaded.key.as_ref()).await?;
    let text = std::str::from_utf8(&bytes).map_err(|e| format!("validation: manifest UTF-8: {e}"))?;
    let m = aidog_plugin::parse_package_manifest(text).map_err(|e| format!("validation: {e}"))?;
    let (installed_relation, installed_version) = match aidog_db::plugin_package_origin(db, plugin_id).await? {
        None => ("not_installed", None),
        Some((v, source, mid)) => {
            let same = if market_id == OFFICIAL_MARKET_ID { source == "official_catalog" || source == "builtin" } else { source == "market" && mid == market_id };
            let rel = if !same {
                "installed_from_other_source"
            } else {
                match aidog_plugin::PluginVersion::parse(&v) {
                    Ok(cur) if cur == m.version => "same_version",
                    Ok(cur) if cur > m.version => "downgrade",
                    _ => "upgrade",
                }
            };
            (rel, Some(v))
        }
    };
    Ok(MarketPreview {
        id: m.id,
        version: m.version.to_string(),
        name: m.name,
        description: m.description,
        author: m.author,
        verify: verify_level(loaded.key_source).into(),
        permissions: m.permissions,
        platforms: m.entries.iter().filter(|e| e.kind == aidog_plugin::EntryKind::Platform).map(|e| e.code.clone()).collect(),
        installed_relation: installed_relation.into(),
        installed_version,
    })
}

pub async fn market_install(
    db: &aidog_db::Db,
    market_id: String,
    plugin_id: String,
    confirm_override_codes: &[String],
) -> Result<PluginInstallReport, String> {
    let (src, loaded, entry) = resolve(db, &market_id, &plugin_id).await?;
    let installed = check_origin(db, &market_id, &plugin_id).await?;
    if src.builtin {
        let key = loaded.key.as_ref().ok_or("validation: missing official key")?;
        return if installed.is_some() {
            catalog::update(db, &loaded.index_url, &entry, key, confirm_override_codes).await
        } else {
            catalog::install(db, &loaded.index_url, &entry, key, confirm_override_codes).await
        };
    }
    let (bytes, _) = catalog::verified_manifest_with(db, &loaded.index_url, &entry, loaded.key.as_ref()).await?;
    let stage = catalog::stage_modules(db, &loaded.index_url, &entry, &bytes).await?;
    let root = crate::shared::aidog_data_dir()?.join("plugins");
    let _guard = VERSION_SWITCH_LOCK.lock().await;
    check_origin(db, &market_id, &plugin_id).await?;
    // 签名只用于上面的市场验真；不把它交给安装管线，避免第三方包被判成官方包。
    let pubkey = aidog_plugin::official_pubkey().map_err(|e| e.to_string())?;
    let report = install_package_bytes(db, &root, Some(stage.path()), &bytes, None, &pubkey, &[], &[], None, None, "market")
        .await
        .map_err(|e| format!("installation: {e}"))?;
    aidog_db::set_plugin_package_market(db, plugin_id, market_id).await?;
    Ok(report)
}

#[cfg(test)]
#[path = "test_market.rs"]
mod test_market;
