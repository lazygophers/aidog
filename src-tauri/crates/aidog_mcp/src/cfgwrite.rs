//! 统一客户端配置写入入口（issue #269）：读 → 合并 → 原子写三段式。
//!
//! 宿主侧唯一落盘通道；独立 SDK/插件 crate 不依赖本模块（宿主统一负责写）。
//! 语义：
//! - 合并语义由调用方闭包实现（只动插件管理的子树），无关字段不经过本模块之手；
//!   JSON 走 serde_json（workspace 全局 preserve_order，键序保留），TOML 走
//!   toml_edit（格式与注释保留）。
//! - 完整性：写前读记 SHA-256、写后回读结果再记一次；回读哈希与写入字节不符即中止。
//! - 原子性：临时文件 + `rename` 原子替换，中断不产生半截配置文件；替换前备份上一版
//!   到 `<file>.aidog-bak`。
//! - 损坏文件：JSON/TOML 解析失败返回带 `path` 的 [`ConfigWriteError`]，不静默覆盖。

use std::fs;
use std::io::Write as _;
use std::path::{Path, PathBuf};

use sha2::{Digest, Sha256};

const TMP_SUFFIX: &str = ".aidog-tmp";
const BAK_SUFFIX: &str = ".aidog-bak";

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum ConfigErrorKind {
    /// 目标文件非法（JSON/TOML 解析失败），文件未被覆盖。
    Parse(String),
    /// 合并闭包失败（根不是对象 / 管理子树形状异常），文件未被覆盖。
    Merge(String),
    /// 序列化合并结果失败，文件未被覆盖。
    Serialize(String),
    /// 写后回读哈希与写入字节不符，已中止并尽力从备份恢复。
    HashMismatch,
    /// 写前复核发现目标在入口读之后被并发修改，中止不写。
    ConcurrentModify,
    Io(String),
    Backup(String),
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ConfigWriteError {
    pub path: PathBuf,
    pub kind: ConfigErrorKind,
}

impl std::fmt::Display for ConfigWriteError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "{}: {}", self.path.display(), self.kind)
    }
}

impl std::error::Error for ConfigErrorKind {}

impl std::fmt::Display for ConfigErrorKind {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            Self::Parse(m) => write!(f, "config file is not valid, not overwritten: {m}"),
            Self::Merge(m) => write!(f, "merge failed, not overwritten: {m}"),
            Self::Serialize(m) => write!(f, "serialize failed: {m}"),
            Self::HashMismatch => write!(f, "post-write hash mismatch, aborted"),
            Self::ConcurrentModify => write!(f, "file changed concurrently, aborted without writing"),
            Self::Io(m) => write!(f, "io error: {m}"),
            Self::Backup(m) => write!(f, "backup failed: {m}"),
        }
    }
}

/// 一次成功写入的完整性记录。
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct WriteReport {
    /// 写前读到的内容 SHA-256（hex；目标文件不存在时为 None）。
    pub sha_before: Option<String>,
    /// 写后回读内容的 SHA-256（hex）。
    pub sha_after: String,
    /// 上一版备份路径（目标文件原本不存在时为 None）。
    pub backup: Option<PathBuf>,
}

fn err(path: &Path, kind: ConfigErrorKind) -> ConfigWriteError {
    ConfigWriteError {
        path: path.to_path_buf(),
        kind,
    }
}

fn sha256_hex(bytes: &[u8]) -> String {
    let mut h = Sha256::new();
    h.update(bytes);
    let out = h.finalize();
    out.iter().map(|b| format!("{b:02x}")).collect()
}

pub(crate) fn sibling(path: &Path, suffix: &str) -> PathBuf {
    let mut s = path.as_os_str().to_os_string();
    s.push(suffix);
    PathBuf::from(s)
}

/// 读目标文件原始字节；不存在返回 None。
fn read_existing(path: &Path) -> Result<Option<Vec<u8>>, ConfigWriteError> {
    if !path.exists() {
        return Ok(None);
    }
    fs::read(path).map(Some).map_err(|e| err(path, ConfigErrorKind::Io(e.to_string())))
}

/// 原子提交：备份上一版 → 临时文件全量写 + fsync → rename 原子替换 → 回读校验 SHA-256。
/// pub(crate)：哈希不匹配中止路径可直接测（test_cfgwrite）。
pub(crate) fn commit(
    path: &Path,
    bytes: &[u8],
    sha_before: Option<String>,
) -> Result<WriteReport, ConfigWriteError> {
    if let Some(parent) = path.parent() {
        fs::create_dir_all(parent).map_err(|e| err(path, ConfigErrorKind::Io(e.to_string())))?;
    }
    // 写前复核：入口读与写之间目标被并发修改（如用户客户端同时写）→ 中止不写。
    let current = read_existing(path)?;
    if current.as_ref().map(|b| sha256_hex(b)) != sha_before {
        return Err(err(path, ConfigErrorKind::ConcurrentModify));
    }
    let backup = if path.exists() {
        let bak = sibling(path, BAK_SUFFIX);
        fs::copy(path, &bak)
            .map(|_| ())
            .map_err(|e| err(path, ConfigErrorKind::Backup(e.to_string())))?;
        Some(bak)
    } else {
        None
    };
    let tmp = sibling(path, TMP_SUFFIX);
    {
        let mut f = fs::File::create(&tmp)
            .map_err(|e| err(path, ConfigErrorKind::Io(e.to_string())))?;
        f.write_all(bytes).map_err(|e| err(path, ConfigErrorKind::Io(e.to_string())))?;
        f.sync_all().map_err(|e| err(path, ConfigErrorKind::Io(e.to_string())))?;
    }
    fs::rename(&tmp, path).map_err(|e| err(path, ConfigErrorKind::Io(e.to_string())))?;
    let sha_after = sha256_hex(bytes);
    verify_or_restore(path, backup.as_deref(), &sha_after)?;

    tracing::info!(
        path = %path.display(),
        sha_before = ?sha_before,
        sha_after = %sha_after,
        "client config written via unified entry"
    );
    Ok(WriteReport {
        sha_before,
        sha_after,
        backup,
    })
}

/// 回读校验：磁盘内容哈希与期望不符即中止，并尽力从备份恢复旧版。
/// pub(crate)：篡改中止路径可直接测（test_cfgwrite）。
pub(crate) fn verify_or_restore(
    path: &Path,
    backup: Option<&Path>,
    expected_sha: &str,
) -> Result<(), ConfigWriteError> {
    let written = fs::read(path).map_err(|e| err(path, ConfigErrorKind::Io(e.to_string())))?;
    if sha256_hex(&written) == expected_sha {
        return Ok(());
    }
    if let Some(b) = backup {
        let _ = fs::copy(b, path);
    }
    Err(err(path, ConfigErrorKind::HashMismatch))
}

/// JSON 配置统一写入：读 → `merge`（只动管理子树）→ 原子写。
/// 空文件 / 文件不存在按空对象进入合并。解析失败带 `path` 报错、不覆盖。
pub fn update_json<F>(path: &Path, merge: F) -> Result<WriteReport, ConfigWriteError>
where
    F: FnOnce(&mut serde_json::Value) -> Result<(), String>,
{
    let existing = read_existing(path)?;
    let sha_before = existing.as_ref().map(|b| sha256_hex(b));
    let mut root = match existing {
        Some(b) if !b.iter().all(|c| c.is_ascii_whitespace()) => serde_json::from_slice(&b)
            .map_err(|e| err(path, ConfigErrorKind::Parse(e.to_string())))?,
        _ => serde_json::json!({}),
    };
    merge(&mut root).map_err(|m| err(path, ConfigErrorKind::Merge(m)))?;
    let bytes = serde_json::to_vec_pretty(&root)
        .map_err(|e| err(path, ConfigErrorKind::Serialize(e.to_string())))?;
    commit(path, &bytes, sha_before)
}

/// TOML 配置统一写入：读 → `merge`（只动管理子树）→ 原子写。
/// 走 toml_edit：无关段落的格式与注释原样保留。解析失败带 `path` 报错、不覆盖。
pub fn update_toml<F>(path: &Path, merge: F) -> Result<WriteReport, ConfigWriteError>
where
    F: FnOnce(&mut toml_edit::DocumentMut) -> Result<(), String>,
{
    let existing = read_existing(path)?;
    let sha_before = existing.as_ref().map(|b| sha256_hex(b));
    let mut doc = match existing {
        Some(b) if !b.iter().all(|c| c.is_ascii_whitespace()) => {
            let text = String::from_utf8(b)
                .map_err(|e| err(path, ConfigErrorKind::Parse(e.to_string())))?;
            text.parse::<toml_edit::DocumentMut>()
                .map_err(|e| err(path, ConfigErrorKind::Parse(e.to_string())))?
        }
        _ => toml_edit::DocumentMut::new(),
    };
    merge(&mut doc).map_err(|m| err(path, ConfigErrorKind::Merge(m)))?;
    commit(path, doc.to_string().as_bytes(), sha_before)
}
