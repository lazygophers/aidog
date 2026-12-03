//! 包签名验定（#273 签名要求的验签半边）：官方包 = Ed25519（minisign 形态）验签通过。
//!
//! 信任锚 = 应用更新器的 minisign 公钥（与桌面 Tauri updater 同一把发布密钥，
//! `tauri.conf.json` 的 `pubkey`）。`package.json` 旁的 `package.sig` 为 minisign
//! 签名文件；缺失 = 非官方包（命名空间前缀强制）；存在但验签失败 = 安装拒绝。

use minisign_verify::{PublicKey, Signature};

/// 应用更新器发布公钥（minisign 公钥文件全文的 base64，来源 `tauri.conf.json` pubkey）。
pub const UPDATER_RPK_B64: &str = "dW50cnVzdGVkIGNvbW1lbnQ6IG1pbmlzaWduIHB1YmxpYyBrZXk6IDMyMjQ0QTA3QzkxMzY2RUUKUldUdVpoUEpCMG9rTW9DekF0aytXYUcyaDM0cWV0cS9kbXlJdDh1S0JiMzByNmVxNTdmMzVpSXEK";

/// 包清单文件名与签名文件名。
pub const PACKAGE_FILE: &str = "package.json";
pub const PACKAGE_SIG_FILE: &str = "package.sig";

/// 验签失败原因（安装确认与失败提示直接展示）。
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum SignatureError {
    /// 签名文件存在但不是合法 minisign 签名。
    Malformed(String),
    /// 签名不属于本公钥或内容被篡改。
    Invalid,
    /// 公钥本身解不开（配置损坏）。
    BadPubkey(String),
}

impl std::fmt::Display for SignatureError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            Self::Malformed(m) => write!(f, "签名文件格式非法：{m}"),
            Self::Invalid => write!(f, "包签名验签失败：签名无效或包内容被篡改"),
            Self::BadPubkey(m) => write!(f, "官方公钥解不开：{m}"),
        }
    }
}

impl std::error::Error for SignatureError {}

/// 解出验签公钥（外层 base64 → minisign 公钥文件文本 → key base64 行）。
pub fn official_pubkey() -> Result<PublicKey, SignatureError> {
    pubkey_from_b64(UPDATER_RPK_B64)
}

/// 同 [`official_pubkey`]，接受任意公钥文件全文 base64（测试注入用）。
pub fn pubkey_from_b64(b64: &str) -> Result<PublicKey, SignatureError> {
    let bytes = b64_decode(b64).ok_or_else(|| SignatureError::BadPubkey("not valid base64".into()))?;
    let text = String::from_utf8(bytes)
        .map_err(|_| SignatureError::BadPubkey("not valid utf8".into()))?;
    let key_line = text
        .lines()
        .filter(|l| !l.starts_with("untrusted comment:"))
        .find(|l| !l.trim().is_empty())
        .ok_or_else(|| SignatureError::BadPubkey("missing key line".into()))?;
    PublicKey::from_base64(key_line.trim())
        .map_err(|e| SignatureError::BadPubkey(e.to_string()))
}

/// 验签 `package.json` 字节：签名有效 = 官方包。`allow_legacy = true`（无预哈希的
/// 纯 ed25519 签名，minisign 标准形态）。
pub fn verify_signature(
    manifest_bytes: &[u8],
    sig_text: &str,
    pubkey: &PublicKey,
) -> Result<(), SignatureError> {
    let sig = Signature::decode(sig_text).map_err(|e| SignatureError::Malformed(e.to_string()))?;
    pubkey
        .verify(manifest_bytes, &sig, true)
        .map_err(|_| SignatureError::Invalid)
}

/// 读取包目录并判定官方性：无 `package.sig` → Ok(false)（非官方）；有 → 验签
/// 通过 Ok(true)，失败 Err。
pub fn detect_official(
    package_json_bytes: &[u8],
    sig_text: Option<&str>,
    pubkey: &PublicKey,
) -> Result<bool, SignatureError> {
    match sig_text {
        None => Ok(false),
        Some(sig) => verify_signature(package_json_bytes, sig, pubkey).map(|_| true),
    }
}

/// 侧载验签链结果（#273）：按 官方 → 受信作者 → 无匹配 分档。
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum SigOutcome {
    /// 无签名文件。
    Unsigned,
    /// 官方发布密钥验签通过。
    Official,
    /// 命中用户导入的受信作者公钥（携带其指纹）。
    Trusted(String),
    /// 签名合法但不属于任何已知密钥（不拒绝安装，按未受信处理）。
    Unmatched,
}

/// 侧载验签链：签名文件缺失 = Unsigned；畸形签名 = Err（包损坏，拒绝）；
/// 依次试官方与受信作者公钥；全不中 = Unmatched（对齐「缺签名不拒绝」语义的扩展）。
pub fn classify_signature(
    manifest_bytes: &[u8],
    sig_text: Option<&str>,
    official: &PublicKey,
    trusted: &[(String, PublicKey)],
) -> Result<SigOutcome, SignatureError> {
    let Some(sig_text) = sig_text else {
        return Ok(SigOutcome::Unsigned);
    };
    let sig = Signature::decode(sig_text).map_err(|e| SignatureError::Malformed(e.to_string()))?;
    if official.verify(manifest_bytes, &sig, true).is_ok() {
        return Ok(SigOutcome::Official);
    }
    for (fp, key) in trusted {
        if key.verify(manifest_bytes, &sig, true).is_ok() {
            return Ok(SigOutcome::Trusted(fp.clone()));
        }
    }
    Ok(SigOutcome::Unmatched)
}

/// 作者公钥指纹（#273 第三方信任口径）：SHA-256(ed25519 原始 32 字节公钥) 的 hex
/// 小写前 16 字符（64 bit）。展示分组由前端负责；用户与作者独立渠道公布的指纹核对。
pub fn fingerprint_from_b64(pubkey_b64: &str) -> Result<String, SignatureError> {
    use sha2::{Digest, Sha256};
    let bytes = b64_decode(pubkey_b64).ok_or_else(|| SignatureError::BadPubkey("not valid base64".into()))?;
    let text = String::from_utf8(bytes)
        .map_err(|_| SignatureError::BadPubkey("not valid utf8".into()))?;
    let key_line = text
        .lines()
        .filter(|l| !l.starts_with("untrusted comment:"))
        .find(|l| !l.trim().is_empty())
        .ok_or_else(|| SignatureError::BadPubkey("missing key line".into()))?;
    let blob = b64_decode(key_line.trim())
        .ok_or_else(|| SignatureError::BadPubkey("key line not valid base64".into()))?;
    // minisign 公钥 blob = "Ed" + keynum(8) + ed25519 公钥(32)；指纹只取原始公钥 32 字节。
    let raw = blob.get(blob.len().saturating_sub(32)..).ok_or_else(|| {
        SignatureError::BadPubkey("key blob shorter than 32 bytes".into())
    })?;
    let digest = Sha256::digest(raw);
    let hex = digest.iter().map(|b| format!("{b:02x}")).collect::<String>();
    Ok(hex[..16].to_string())
}

/// 标准 base64 解码（minisign-verify 不公开其解码路径）。
fn b64_decode(input: &str) -> Option<Vec<u8>> {
    const TABLE: &[u8; 64] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    let mut out = Vec::with_capacity(input.len() * 3 / 4);
    let mut buf = 0u32;
    let mut bits = 0u32;
    for c in input.bytes() {
        if c == b'=' || c == b'\n' || c == b'\r' {
            continue;
        }
        let v = TABLE.iter().position(|t| *t == c)? as u32;
        buf = (buf << 6) | v;
        bits += 6;
        if bits >= 8 {
            bits -= 8;
            out.push((buf >> bits) as u8);
        }
    }
    Some(out)
}

/// 测试专用：解 key line blob（指纹期望值独立推导用）。
#[cfg(test)]
pub(crate) fn b64_decode_for_test(input: &str) -> Option<Vec<u8>> {
    b64_decode(input)
}

#[cfg(test)]
#[path = "test_signature.rs"]
mod test_signature;
