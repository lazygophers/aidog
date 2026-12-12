//! 启动检查插件更新：已装市场插件与市场清单对比，开了自动更新的包直接装新版本。

use serde::Serialize;
use ts_rs::TS;

use super::market;

/// 可更新的已装插件。
#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct PluginUpdateInfo {
    pub package_id: String,
    pub installed_version: String,
    pub latest_version: String,
    /// 来源市场 id（官方为 `official`）。
    pub market_id: String,
}

/// 启动检查记录下来的可更新列表（只在内存，每次检查整体替换）。
static AVAILABLE: std::sync::Mutex<Vec<PluginUpdateInfo>> = std::sync::Mutex::new(Vec::new());

/// 设置自动更新开关（缺省开）；内置包对官方目录更新，市场包对来源市场更新；侧载包没有市场可更新，拒绝。
pub async fn set_auto_update(db: &aidog_db::Db, package_id: String, enabled: bool) -> Result<(), String> {
    match aidog_db::plugin_package_origin(db, package_id.clone()).await? {
        Some((_, source, _)) if source == "builtin" || source == "official_catalog" || source == "market" => {}
        Some(_) => return Err("only builtin and market packages support auto update".into()),
        None => return Err(format!("plugin package not installed: {package_id}")),
    }
    aidog_db::set_plugin_package_auto_update(db, package_id, enabled).await
}

/// 对比已装插件与市场清单（内置与官方目录来源对官方目录、市场包对来源市场）；
/// 开了自动更新的包逐个安装新版本，其余只记录。侧载等非市场来源不参与。
/// 清单读取忽略 24 小时有效期（带校验头向上游确认）；只有离线旧清单时只记录、不自动安装。
pub async fn check_updates(db: &aidog_db::Db) -> Result<Vec<PluginUpdateInfo>, String> {
    let auto_ids = aidog_db::plugin_package_auto_update_ids(db).await?;
    let mut by_market: std::collections::BTreeMap<String, Vec<(String, aidog_plugin::PluginVersion)>> = Default::default();
    for package in aidog_db::list_plugin_packages(db).await? {
        let Some((version, source, market_id)) = aidog_db::plugin_package_origin(db, package.id.clone()).await? else { continue };
        let market_id = match source.as_str() {
            "builtin" | "official_catalog" => market::OFFICIAL_MARKET_ID.to_string(),
            "market" if !market_id.is_empty() => market_id,
            _ => continue,
        };
        let Ok(installed) = aidog_plugin::PluginVersion::parse(&version) else { continue };
        by_market.entry(market_id).or_default().push((package.id, installed));
    }
    let mut found = Vec::new();
    let mut to_install = Vec::new();
    for (market_id, packages) in by_market {
        let loaded = match async { market::load_with(db, &market::find_source(db, &market_id).await?, true).await }.await {
            Ok(loaded) => loaded,
            Err(error) => {
                tracing::warn!(market = %market_id, %error, "plugin update check: market unavailable");
                continue;
            }
        };
        let latest = market::latest(&loaded.index.plugins);
        for (id, installed) in packages {
            let Some(entry) = latest.iter().find(|e| e.entry.id == id) else { continue };
            let Ok(newer) = aidog_plugin::PluginVersion::parse(&entry.entry.version) else { continue };
            if newer <= installed {
                continue;
            }
            found.push(PluginUpdateInfo {
                package_id: id.clone(),
                installed_version: installed.to_string(),
                latest_version: newer.to_string(),
                market_id: market_id.clone(),
            });
            if auto_ids.contains(&id) && !loaded.index.offline {
                to_install.push((market_id.clone(), id));
            }
        }
    }
    *AVAILABLE.lock().unwrap() = found.clone();
    for (market_id, id) in to_install {
        match market::market_install(db, market_id, id.clone(), &[]).await {
            Ok(report) => {
                tracing::info!(package = %id, version = %report.version, "plugin auto-updated");
                AVAILABLE.lock().unwrap().retain(|u| u.package_id != id);
            }
            Err(error) => tracing::warn!(package = %id, %error, "plugin auto-update failed"),
        }
    }
    Ok(found)
}

/// 记录下来的可更新列表，剔除已经装到最新（或已卸载）的包。
pub async fn updates_available(db: &aidog_db::Db) -> Result<Vec<PluginUpdateInfo>, String> {
    let recorded = AVAILABLE.lock().unwrap().clone();
    let mut out = Vec::new();
    for update in recorded {
        let Some((version, _, _)) = aidog_db::plugin_package_origin(db, update.package_id.clone()).await? else { continue };
        let (Ok(installed), Ok(latest)) = (aidog_plugin::PluginVersion::parse(&version), aidog_plugin::PluginVersion::parse(&update.latest_version)) else { continue };
        if installed < latest {
            out.push(PluginUpdateInfo { installed_version: version, ..update });
        }
    }
    Ok(out)
}

/// 启动任务（内置包安装之后）：清孤儿目录，再检查更新；失败只记日志，不影响启动。
pub async fn startup_tasks(db: &aidog_db::Db) {
    match crate::shared::aidog_data_dir() {
        Ok(dir) => super::retire_claude_code_package(db, &dir.join("plugins")).await,
        Err(error) => tracing::warn!(%error, "retire claude-code package: data dir unavailable"),
    }
    match crate::shared::aidog_data_dir() {
        Ok(dir) => match super::cache::cleanup_orphan_dirs(db, &dir.join("plugins")).await {
            Ok(removed) if removed.dirs > 0 => {
                tracing::info!(dirs = removed.dirs, bytes = removed.bytes, "plugin orphan directories removed");
            }
            Ok(_) => {}
            Err(error) => tracing::warn!(%error, "plugin orphan cleanup failed"),
        },
        Err(error) => tracing::warn!(%error, "plugin orphan cleanup: data dir unavailable"),
    }
    if let Err(error) = check_updates(db).await {
        tracing::warn!(%error, "plugin update check failed");
    }
}

#[cfg(test)]
#[path = "test_update.rs"]
mod test_update;
