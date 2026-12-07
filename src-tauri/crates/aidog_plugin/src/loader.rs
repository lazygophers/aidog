//! 磁盘加载器骨架：每插件一目录 + 每版本一子目录布局定位 + 重复 id 判定。
//!
//! 布局：`<root>/<kind>/<id>/<版本>/manifest.json`，每版本目录完整自包含。
//! 版本目录名必须为合法 semver 且与 manifest.version 一致；kind 目录名必须在该
//! kind 词表内（词表外目录直接拒，不进目录探测）。

use std::collections::BTreeMap;
use std::path::{Path, PathBuf};

use crate::manifest::{parse_manifest, KINDS};
use crate::version::PluginVersion;
use crate::PluginError;

const MANIFEST_FILE: &str = "manifest.json";

/// 加载成功的一个插件版本包：manifest 全字段 + 磁盘位置。
#[derive(Debug, Clone, PartialEq)]
pub struct LoadedPlugin {
    pub manifest: crate::Manifest,
    /// 该版本目录（`<root>/<kind>/<id>/<版本>/`）。
    pub dir: PathBuf,
}

/// 扫描 `<root>` 下全部插件包。发现非法包（词表外 kind 目录、坏版本目录、非法
/// manifest、目录名与 manifest 不一致、重复插件 id）即返回业务错误——装前校验
/// fail-fast 语义，与「安装期校验失败自动回滚」的机械可判定判据一致。
pub fn discover_plugins(root: &Path) -> Result<Vec<LoadedPlugin>, PluginError> {
    let mut plugins = Vec::new();
    let mut by_id: BTreeMap<String, PathBuf> = BTreeMap::new();

    let mut kind_dirs: Vec<_> = read_dirs(root)
        .map_err(|e| PluginError::BadLayout {
            path: root.display().to_string(),
            message: e.to_string(),
        })?
        .into_iter()
        .collect();
    kind_dirs.sort();

    for kind_dir in kind_dirs {
        let kind_name = kind_dir
            .file_name()
            .and_then(|n| n.to_str())
            .unwrap_or_default()
            .to_string();
        if !KINDS.contains(&kind_name.as_str()) {
            return Err(PluginError::BadLayout {
                path: kind_dir.display().to_string(),
                message: format!(
                "unknown kind directory \"{kind_name}\" (expected one of: {})",
                KINDS.join(", ")
            ),
            });
        }

        let mut id_dirs: Vec<_> = read_dirs(&kind_dir)
            .map_err(|e| PluginError::BadLayout {
                path: kind_dir.display().to_string(),
                message: e.to_string(),
            })?
            .into_iter()
            .collect();
        id_dirs.sort();

        for id_dir in id_dirs {
            let id = id_dir
                .file_name()
                .and_then(|n| n.to_str())
                .unwrap_or_default()
                .to_string();

            // 重复插件 id 在加载层判定（DB 唯一约束兜底票 05）：同 id 跨 kind 目录
            // 并存即拒；同 id 多版本子目录并存是布局设计的正常形态。
            if by_id.contains_key(&id) {
                return Err(PluginError::DuplicateId { id });
            }

            let mut version_dirs: Vec<_> = read_dirs(&id_dir)
                .map_err(|e| PluginError::BadLayout {
                    path: id_dir.display().to_string(),
                    message: e.to_string(),
                })?
                .into_iter()
                .collect();
            version_dirs.sort();

            for version_dir in version_dirs {
                let version_name = version_dir
                    .file_name()
                    .and_then(|n| n.to_str())
                    .unwrap_or_default()
                    .to_string();
                let dir_version = PluginVersion::parse(&version_name).map_err(|_| {
                    PluginError::BadLayout {
                        path: version_dir.display().to_string(),
                        message: format!("\"{version_name}\" is not a valid plugin version directory"),
                    }
                })?;

                let manifest_path = version_dir.join(MANIFEST_FILE);
                let json = std::fs::read_to_string(&manifest_path).map_err(|e| {
                    PluginError::ManifestIo {
                        path: manifest_path.display().to_string(),
                        message: e.to_string(),
                    }
                })?;
                let manifest = parse_manifest(&json)?;

                if manifest.name != id {
                    return Err(PluginError::Invalid {
                        field: "manifest.name".to_string(),
                        message: format!(
                            "manifest name \"{}\" does not match directory \"{id}\"",
                            manifest.name
                        ),
                    });
                }
                if manifest.version != dir_version {
                    return Err(PluginError::Invalid {
                        field: "manifest.version".to_string(),
                        message: format!(
                            "manifest version {} does not match directory \"{version_name}\"",
                            manifest.version
                        ),
                    });
                }

                by_id.insert(manifest.name.clone(), id_dir.clone());

                plugins.push(LoadedPlugin {
                    manifest,
                    dir: version_dir,
                });
            }
        }
    }

    Ok(plugins)
}

fn read_dirs(dir: &Path) -> std::io::Result<Vec<PathBuf>> {
    if !dir.exists() {
        return Ok(Vec::new());
    }
    let mut out = Vec::new();
    for entry in std::fs::read_dir(dir)? {
        let entry = entry?;
        let p = entry.path();
        if p.is_dir() {
            out.push(p);
        }
    }
    Ok(out)
}
