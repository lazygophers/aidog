//! 包签名验定测试：测试密钥构造 minisign 签名，覆盖验签通过 / 篡改拒绝 / 非官方判定。

use crate::signature::{detect_official, official_pubkey, pubkey_from_b64, verify_signature};
use ed25519_dalek::{Signer, SigningKey};

fn b64(data: &[u8]) -> String {
    const TABLE: &[u8; 64] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    let mut out = String::new();
    for chunk in data.chunks(3) {
        let b = [chunk[0], *chunk.get(1).unwrap_or(&0), *chunk.get(2).unwrap_or(&0)];
        let n = ((b[0] as u32) << 16) | ((b[1] as u32) << 8) | b[2] as u32;
        out.push(TABLE[(n >> 18) as usize & 63] as char);
        out.push(TABLE[(n >> 12) as usize & 63] as char);
        out.push(if chunk.len() > 1 { TABLE[(n >> 6) as usize & 63] as char } else { '=' });
        out.push(if chunk.len() > 2 { TABLE[n as usize & 63] as char } else { '=' });
    }
    out
}

/// 测试签名 helper：构造 minisign 签名文件文本（Ed + keynum + 64B sig，
/// global sig 覆盖 sig || trusted comment）。
fn sign_minisign(msg: &[u8], signing: &SigningKey, keynum: [u8; 8]) -> String {
    let sig = signing.sign(msg);
    let mut blob = Vec::new();
    blob.extend_from_slice(b"Ed");
    blob.extend_from_slice(&keynum);
    blob.extend_from_slice(&sig.to_bytes());
    let trusted = "trusted comment: test";
    let global = signing.sign(&[&sig.to_bytes()[..], trusted.as_bytes()].concat());
    format!(
        "untrusted comment: signature from ed25519 key\n{}\ntrusted comment: {trusted}\n{}\n",
        b64(&blob),
        b64(&global.to_bytes())
    )
}

fn test_pubkey_text(signing: &SigningKey, keynum: [u8; 8]) -> String {
    let mut blob = Vec::new();
    blob.extend_from_slice(b"Ed");
    blob.extend_from_slice(&keynum);
    blob.extend_from_slice(&signing.verifying_key().to_bytes());
    format!(
        "untrusted comment: minisign public key: TESTKEY\n{}\n",
        b64(&blob)
    )
}

fn b64_text(text: &str) -> String {
    b64(text.as_bytes())
}

#[test]
fn signed_package_verifies_as_official() {
    let signing = SigningKey::from_bytes(&[7u8; 32]);
    let keynum = [0xABu8; 8];
    let manifest = br#"{"id":"zhipu"}"#;
    let pubkey =
        pubkey_from_b64(&b64_text(&test_pubkey_text(&signing, keynum))).expect("pubkey decodes");
    let sig = sign_minisign(manifest, &signing, keynum);
    verify_signature(manifest, &sig, &pubkey).expect("valid signature verifies");

    let official = detect_official(manifest, Some(&sig), &pubkey).expect("official detection");
    assert!(official);
}

#[test]
fn tampered_manifest_rejected() {
    let signing = SigningKey::from_bytes(&[7u8; 32]);
    let keynum = [0xABu8; 8];
    let manifest = br#"{"id":"zhipu"}"#;
    let pubkey =
        pubkey_from_b64(&b64_text(&test_pubkey_text(&signing, keynum))).expect("pubkey decodes");
    let sig = sign_minisign(manifest, &signing, keynum);
    let tampered = br#"{"id":"evil"}"#;
    let err = verify_signature(tampered, &sig, &pubkey).expect_err("tamper must fail");
    assert!(matches!(err, crate::signature::SignatureError::Invalid));
}

#[test]
fn other_key_signature_rejected() {
    let signing = SigningKey::from_bytes(&[7u8; 32]);
    let other = SigningKey::from_bytes(&[9u8; 32]);
    let keynum = [0xABu8; 8];
    let manifest = br#"{"id":"zhipu"}"#;
    let pubkey =
        pubkey_from_b64(&b64_text(&test_pubkey_text(&signing, keynum))).expect("pubkey decodes");
    let sig = sign_minisign(manifest, &other, keynum);
    let err = verify_signature(manifest, &sig, &pubkey).expect_err("foreign key must fail");
    assert!(matches!(err, crate::signature::SignatureError::Invalid));
}

#[test]
fn missing_sig_file_means_non_official() {
    let signing = SigningKey::from_bytes(&[7u8; 32]);
    let keynum = [0xABu8; 8];
    let pubkey =
        pubkey_from_b64(&b64_text(&test_pubkey_text(&signing, keynum))).expect("pubkey decodes");
    let official =
        detect_official(br#"{"id":"acme"}"#, None, &pubkey).expect("missing sig is non-official");
    assert!(!official);
}

#[test]
fn malformed_sig_rejected() {
    let signing = SigningKey::from_bytes(&[7u8; 32]);
    let keynum = [0xABu8; 8];
    let pubkey =
        pubkey_from_b64(&b64_text(&test_pubkey_text(&signing, keynum))).expect("pubkey decodes");
    let err = verify_signature(br#"{}"#, "not a signature", &pubkey)
        .expect_err("malformed sig must fail");
    assert!(matches!(err, crate::signature::SignatureError::Malformed(_)));
}

#[test]
fn official_updater_pubkey_decodes() {
    // 信任锚与桌面 updater 同钥：解开即合法 minisign 公钥（42 字节 = Ed2 + keynum8 + pub32）。
    official_pubkey().expect("bundled updater pubkey decodes");
}

// ── #273 侧载信任：作者公钥指纹 + 验签链 ──

use crate::signature::{classify_signature, fingerprint_from_b64, SigOutcome};

#[test]
fn fingerprint_is_sha256_of_raw_ed25519_key() {
    use sha2::{Digest, Sha256};
    let signing = SigningKey::from_bytes(&[7u8; 32]);
    let keynum = [0xABu8; 8];
    let text = test_pubkey_text(&signing, keynum);
    let fp = fingerprint_from_b64(&b64_text(&text)).expect("fingerprint computes");
    // 期望值独立推导：blob 解码 → 末 32 字节 = ed25519 公钥 → sha256 hex 前 16。
    let blob = {
        let key_line = text.lines().last().expect("key line");
        crate::signature::b64_decode_for_test(key_line).expect("blob decodes")
    };
    let raw = &blob[blob.len() - 32..];
    let expected = Sha256::digest(raw).iter().map(|b| format!("{b:02x}")).collect::<String>()[..16].to_string();
    assert_eq!(fp, expected);
    assert_eq!(fp.len(), 16, "指纹 = 16 hex 字符");
}

#[test]
fn fingerprint_differs_per_key_and_rejects_garbage() {
    let a = SigningKey::from_bytes(&[7u8; 32]);
    let b = SigningKey::from_bytes(&[9u8; 32]);
    let fa = fingerprint_from_b64(&b64_text(&test_pubkey_text(&a, [1u8; 8]))).expect("a");
    let fb = fingerprint_from_b64(&b64_text(&test_pubkey_text(&b, [1u8; 8]))).expect("b");
    assert_ne!(fa, fb, "不同公钥指纹必不同");
    assert!(fingerprint_from_b64("!!!not base64!!!").is_err());
}

#[test]
fn classify_chain_official_trusted_unmatched_unsigned() {
    let official_signing = SigningKey::from_bytes(&[7u8; 32]);
    let author_signing = SigningKey::from_bytes(&[9u8; 32]);
    let official = pubkey_from_b64(&b64_text(&test_pubkey_text(&official_signing, [0xABu8; 8]))).unwrap();
    let author_fp =
        fingerprint_from_b64(&b64_text(&test_pubkey_text(&author_signing, [0xCDu8; 8]))).unwrap();
    let author = pubkey_from_b64(&b64_text(&test_pubkey_text(&author_signing, [0xCDu8; 8]))).unwrap();
    let manifest = br#"{"id":"acme"}"#;
    let trusted = vec![(author_fp.clone(), author.clone())];

    // 官方签名 → Official。
    let sig = sign_minisign(manifest, &official_signing, [0xABu8; 8]);
    assert_eq!(
        classify_signature(manifest, Some(&sig), &official, &trusted).expect("official branch"),
        SigOutcome::Official
    );
    // 受信作者签名 → Trusted(指纹)。
    let sig = sign_minisign(manifest, &author_signing, [0xCDu8; 8]);
    assert_eq!(
        classify_signature(manifest, Some(&sig), &official, &trusted).expect("trusted branch"),
        SigOutcome::Trusted(author_fp)
    );
    // 未知第三方签名 → Unmatched（不拒绝安装）。
    let stranger = SigningKey::from_bytes(&[11u8; 32]);
    let sig = sign_minisign(manifest, &stranger, [0x11u8; 8]);
    assert_eq!(
        classify_signature(manifest, Some(&sig), &official, &trusted).expect("unmatched branch"),
        SigOutcome::Unmatched
    );
    // 无签名 → Unsigned。
    assert_eq!(
        classify_signature(manifest, None, &official, &trusted).expect("unsigned branch"),
        SigOutcome::Unsigned
    );
    // 畸形签名 → Err（包损坏，拒绝）。
    assert!(classify_signature(manifest, Some("garbage"), &official, &trusted).is_err());
}
