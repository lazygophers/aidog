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

#[cfg(test)]
#[path = "test_signature.rs"]
mod test_signature;
