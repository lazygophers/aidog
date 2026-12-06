//! 内置插件（智谱）启动安装：包与签名编进二进制，启动时验签入库。
//!
//! 与侧载 / 目录安装的区别：来源写 `builtin`、镜像行 `source='builtin'`（灌种与 prune
//! 都跳过非 bundled 行）、不建平台行、覆盖内置 registry 无需逐项确认。

use minisign_verify::PublicKey;

use super::{install_package_bytes, sha256_hex, PluginInstallReport, VERSION_SWITCH_LOCK};

include!(concat!(env!("OUT_DIR"), "/builtin_sig.rs"));

pub(super) const ZHIPU_PACKAGE: &[u8] = include_bytes!("../../../../defaults/builtin-plugins/zhipu/package.json");

/// 内置包 id；非 builtin 来源的安装一律拒绝使用。
pub const BUILTIN_PACKAGE_ID: &str = "zhipu";
/// 内置包声明的平台 code；其他包声明同名 code 一律拒绝。
pub const BUILTIN_RESERVED_CODES: [&str; 4] = ["glm", "glm_coding", "glm_en", "glm_coding_en"];

/// 启动入口：安装编进程序的内置包。失败只记 error 日志并返回 Err，不 panic。
pub async fn install_builtin_plugins(db: &aidog_db::Db) -> Result<(), String> {
    let result = async {
        let sig = ZHIPU_SIG.ok_or("builtin package signature missing")?;
        let pubkey = aidog_plugin::official_pubkey().map_err(|e| e.to_string())?;
        let root = crate::shared::aidog_data_dir()?.join("plugins");
        install_builtin_package(db, &root, ZHIPU_PACKAGE, sig, &pubkey).await.map(|_| ())
    }
    .await;
    if let Err(error) = &result {
        tracing::error!(%error, "install built-in plugin failed");
    }
    result
}

/// 验签 → 版本与摘要都一致则跳过（`Ok(None)`，不写库不发事件）→ 否则安装。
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
    if let Some(row) = aidog_db::get_plugin_package(db, manifest.id.clone()).await?
        && row.install_source == "builtin"
        && row.version == manifest.version.to_string()
        && sha256_hex(row.manifest_json.as_bytes()) == sha256_hex(bytes)
    {
        return Ok(None);
    }
    install_package_bytes(db, root, None, bytes, Some(sig), pubkey, &[], &[], None, None, "builtin")
        .await
        .map(Some)
}
