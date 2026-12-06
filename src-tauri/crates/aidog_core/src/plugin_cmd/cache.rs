//! 插件缓存维护：卸载删文件、启动清孤儿目录、手动清理缓存。
//!
//! 磁盘布局 `<root>/<kind>/<包 id>/<版本>/`（kind = platform | middleware），退役版本在包目录下带
//! `.retired-<版本>` 标记文件。所有删除只落在 `root` 内、由合法路径组件（单段普通名）拼出的目录。

use std::path::Path;

use serde::Serialize;
use ts_rs::TS;

/// 一次清理删掉的目录数（版本目录、孤儿包目录或临时目录各计 1）与字节数。
#[derive(Debug, Default, Clone, PartialEq, Eq)]
pub(crate) struct RemovedStats {
    pub dirs: u32,
    pub bytes: u64,
}

/// 「清理插件缓存」的结果。
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct PluginCacheClearReport {
    /// 清掉的市场清单缓存条数。
    pub index_entries: u32,
    /// 清掉的退役旧版本目录数。
    pub retired_versions: u32,
    /// 释放的字节数（清单正文 + 版本目录）。
    #[ts(type = "number")]
    pub bytes: u64,
}

/// 目录占用字节（不跟随符号链接；读不到的条目按 0 计）。
pub(crate) fn dir_size(path: &Path) -> u64 {
    let Ok(meta) = std::fs::symlink_metadata(path) else { return 0 };
    if meta.is_file() {
        return meta.len();
    }
    if !meta.is_dir() {
        return 0;
    }
    std::fs::read_dir(path)
        .map(|rd| rd.flatten().map(|e| dir_size(&e.path())).sum())
        .unwrap_or(0)
}

/// 单段普通路径名（拒绝 `..`、绝对路径、多段）。
fn is_component(name: &str) -> bool {
    let mut parts = Path::new(name).components();
    matches!(parts.next(), Some(std::path::Component::Normal(_))) && parts.next().is_none()
}

const KINDS: [&str; 2] = ["platform", "middleware"];
/// 安装流程在 `root` 与包目录下建的临时目录前缀；安装互斥下只会在中断后残留。
const TEMP_PREFIXES: [&str; 3] = [".staging-", ".stage-", ".src-"];

fn is_temp_dir(name: &str) -> bool {
    TEMP_PREFIXES.iter().any(|p| name.starts_with(p))
}

fn io(error: std::io::Error) -> String {
    error.to_string()
}

/// 卸载后删该包全部版本文件；仍被在途请求引用的版本保留（留给下次启动的孤儿清理）。
/// 调用方须持 `VERSION_SWITCH_LOCK`。
pub(crate) fn remove_package_files(root: &Path, id: &str) -> Result<RemovedStats, String> {
    if !is_component(id) {
        return Err("invalid package id".into());
    }
    let pinned = super::pinned_version_set();
    let mut removed = RemovedStats::default();
    for kind in KINDS {
        let parent = root.join(kind).join(id);
        match std::fs::symlink_metadata(&parent) {
            Ok(meta) if meta.file_type().is_dir() => {}
            Ok(_) => continue,
            Err(error) if error.kind() == std::io::ErrorKind::NotFound => continue,
            Err(error) => return Err(io(error)),
        }
        let mut kept = false;
        for item in std::fs::read_dir(&parent).map_err(io)? {
            let item = item.map_err(io)?;
            let file_type = item.file_type().map_err(io)?;
            let name = item.file_name();
            let Some(name) = name.to_str() else { kept = true; continue };
            let version = name.strip_prefix(".retired-").unwrap_or(name);
            if file_type.is_symlink() || pinned.contains(&(id.to_string(), version.to_string())) {
                kept = true;
                continue;
            }
            if file_type.is_dir() {
                let bytes = dir_size(&item.path());
                std::fs::remove_dir_all(item.path()).map_err(io)?;
                removed.dirs += 1;
                removed.bytes += bytes;
            } else {
                std::fs::remove_file(item.path()).map_err(io)?;
            }
        }
        if !kept {
            let _ = std::fs::remove_dir(&parent);
        }
    }
    Ok(removed)
}

/// 启动清理：数据库已无记录的包目录整个删除，并清掉安装中断留下的临时目录。
/// 只处理 `root/<kind>/<单段名>` 与 `root` 下的临时目录；符号链接一律不跟随、不删。
pub(crate) async fn cleanup_orphan_dirs(db: &aidog_db::Db, root: &Path) -> Result<RemovedStats, String> {
    let _guard = super::VERSION_SWITCH_LOCK.lock().await;
    let known: std::collections::HashSet<String> =
        aidog_db::list_plugin_packages(db).await?.into_iter().map(|p| p.id).collect();
    let pinned = super::pinned_version_set();
    let mut removed = RemovedStats::default();
    let remove = |path: &Path, removed: &mut RemovedStats| -> Result<(), String> {
        let bytes = dir_size(path);
        std::fs::remove_dir_all(path).map_err(io)?;
        removed.dirs += 1;
        removed.bytes += bytes;
        Ok(())
    };
    let read = |dir: &Path| -> Result<Vec<std::fs::DirEntry>, String> {
        match std::fs::read_dir(dir) {
            Ok(rd) => rd.collect::<Result<_, _>>().map_err(io),
            Err(error) if error.kind() == std::io::ErrorKind::NotFound => Ok(Vec::new()),
            Err(error) => Err(io(error)),
        }
    };
    for item in read(root)? {
        let name = item.file_name();
        if item.file_type().map_err(io)?.is_dir() && name.to_str().is_some_and(is_temp_dir) {
            remove(&item.path(), &mut removed)?;
        }
    }
    for kind in KINDS {
        for item in read(&root.join(kind))? {
            if !item.file_type().map_err(io)?.is_dir() {
                continue;
            }
            let Some(name) = item.file_name().to_str().map(str::to_owned) else { continue };
            if !is_component(&name) {
                continue;
            }
            if known.contains(&name) {
                for sub in read(&item.path())? {
                    if sub.file_type().map_err(io)?.is_dir() && sub.file_name().to_str().is_some_and(is_temp_dir) {
                        remove(&sub.path(), &mut removed)?;
                    }
                }
            } else if !pinned.iter().any(|(pid, _)| *pid == name) {
                remove(&item.path(), &mut removed)?;
            }
        }
    }
    Ok(removed)
}

/// 手动「清理插件缓存」：清市场清单缓存与已退役旧版本；在用版本与在途请求引用的版本不动。
pub(crate) async fn clear_cache(db: &aidog_db::Db, root: &Path) -> Result<PluginCacheClearReport, String> {
    let (index_entries, index_bytes) = aidog_db::clear_plugin_index_cache(db).await?;
    // now = i64::MAX 越过 7 天保留期；在用版本与在途引用仍由 `may_remove_version` 排除。
    let retired = super::cleanup_retired_versions(db, root, i64::MAX).await?;
    Ok(PluginCacheClearReport {
        index_entries: index_entries as u32,
        retired_versions: retired.dirs,
        bytes: index_bytes + retired.bytes,
    })
}

#[cfg(test)]
#[path = "test_cache.rs"]
mod test_cache;
