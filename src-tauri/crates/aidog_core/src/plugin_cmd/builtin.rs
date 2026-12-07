//! 内置插件（智谱、官方厂商、网关类等，列表见 build.rs `BUILTIN_IDS`）启动安装：包与签名编进二进制，启动时验签入库。
//!
//! 与侧载 / 目录安装的区别：来源写 `builtin`、镜像行 `source='builtin'`（灌种与 prune
//! 都跳过非 bundled 行）、不建平台行、覆盖内置 registry 无需逐项确认。

use minisign_verify::PublicKey;

use super::{install_package_bytes, PluginInstallReport, VERSION_SWITCH_LOCK};

include!(concat!(env!("OUT_DIR"), "/builtin_sig.rs"));

/// 内置包 id 与包字节、签名（build.rs 生成的 `BUILTIN_PACKAGES`）。仅测试按 id 取包。
#[cfg(test)]
pub(super) fn builtin_package(id: &str) -> Option<(&'static [u8], Option<&'static str>)> {
    BUILTIN_PACKAGES.iter().find(|(pid, _, _)| *pid == id).map(|(_, bytes, sig)| (*bytes, *sig))
}

/// 全部内置包 id。
pub fn builtin_package_ids() -> Vec<&'static str> {
    BUILTIN_PACKAGES.iter().map(|(id, _, _)| *id).collect()
}

/// 内置包声明的全部平台 code；其他包声明同名 code 一律拒绝。从内置包字节读出，不在代码里写死平台名。
pub fn builtin_reserved_codes() -> &'static std::collections::HashSet<String> {
    static CODES: std::sync::OnceLock<std::collections::HashSet<String>> = std::sync::OnceLock::new();
    CODES.get_or_init(|| {
        BUILTIN_PACKAGES
            .iter()
            .filter_map(|(_, bytes, _)| serde_json::from_slice::<serde_json::Value>(bytes).ok())
            .flat_map(|v| {
                v["entries"]
                    .as_array()
                    .map(|a| a.iter().filter_map(|e| e["code"].as_str().map(str::to_owned)).collect::<Vec<_>>())
                    .unwrap_or_default()
            })
            .collect()
    })
}

/// 包 id 是否属内置包。
pub fn is_builtin_package_id(id: &str) -> bool {
    BUILTIN_PACKAGES.iter().any(|(pid, _, _)| *pid == id)
}

/// 代理启动前安装内置规则包，完成后才清理改走市场的旧规则。
pub async fn install_builtin_middleware_plugins(db: &aidog_db::Db) -> Result<(), String> {
    let root = crate::shared::aidog_data_dir()?.join("plugins");
    let pubkey = aidog_plugin::official_pubkey().map_err(|error| error.to_string())?;
    for (id, bytes, sig) in BUILTIN_PACKAGES.iter().filter(|(id, _, _)| id.starts_with("mw-")) {
        let sig = sig.ok_or_else(|| format!("builtin package {id}: signature missing"))?;
        install_builtin_package(db, &root, bytes, sig, &pubkey).await?;
    }
    aidog_db::refresh_plugin_middleware_key_prefixes(db).await?;
    aidog_db::finish_builtin_middleware_migration(db).await
}

/// 检查所有内置包的安装版本，记录首个失败并继续处理其他包。
pub async fn install_builtin_plugins(db: &aidog_db::Db) -> Result<(), String> {
    let mut first_error: Option<String> = None;
    for (id, bytes, sig) in BUILTIN_PACKAGES {
        let result = async {
            let sig = sig.ok_or_else(|| format!("builtin package {id}: signature missing"))?;
            let pubkey = aidog_plugin::official_pubkey().map_err(|e| e.to_string())?;
            let root = crate::shared::aidog_data_dir()?.join("plugins");
            install_builtin_package(db, &root, bytes, sig, &pubkey).await.map(|_| ())
        }
        .await;
        if let Err(error) = result {
            tracing::error!(%error, package = id, "install built-in plugin failed");
            first_error.get_or_insert(error);
        }
    }
    // 内置包的 `key_prefixes` 此刻才进入运行期 presets：刷新缓存后重播种内置识别器（PII 密钥前缀段）。
    if let Err(error) = aidog_db::refresh_presets_cache(db).await {
        tracing::warn!(%error, "builtin plugins: refresh presets cache failed");
    } else if let Err(error) = aidog_db::reseed_builtin_middleware_rules(db).await {
        tracing::warn!(%error, "builtin plugins: reseed builtin middleware rules failed");
    }
    match first_error {
        Some(e) => Err(e),
        None => Ok(()),
    }
}

/// 验签 → 已装且已装版本不低于程序自带版本则跳过（`Ok(None)`，不写库不发事件）→ 否则安装。
pub(super) async fn install_builtin_package(
    db: &aidog_db::Db,
    root: &std::path::Path,
    bytes: &[u8],
    sig: &str,
    pubkey: &PublicKey,
) -> Result<Option<PluginInstallReport>, String> {
    aidog_plugin::verify_signature(bytes, sig, pubkey).map_err(|e| format!("builtin package signature: {e}"))?;
    let manifest = aidog_plugin::parse_package_manifest(
        std::str::from_utf8(bytes).map_err(|e| format!("包清单非 UTF-8：{e}"))?,
    )
    .map_err(|e| e.to_string())?;
    let _guard = VERSION_SWITCH_LOCK.lock().await;
    // 首次启动才装；之后只有程序自带版本严格高于已装版本才升级。已装版本相同或更高（含从市场
    // 装的新版）一律不动，停用状态也随之保持。已装版本号解析不出时按需要升级处理。
    if let Some(row) = aidog_db::get_plugin_package(db, manifest.id.clone()).await?
        && let Ok(installed) = aidog_plugin::PluginVersion::parse(&row.version)
        && manifest.version <= installed
    {
        return Ok(None);
    }
    install_package_bytes(db, root, None, bytes, Some(sig), pubkey, &[], &[], None, None, "builtin")
        .await
        .map(Some)
}
