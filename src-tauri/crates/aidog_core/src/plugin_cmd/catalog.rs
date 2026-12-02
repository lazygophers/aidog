//! Internal catalog adapter; the production source and wire format are not yet defined.

use std::sync::Arc;

use minisign_verify::PublicKey;
use serde::Deserialize;
use sha2::{Digest, Sha256};

use super::{install_package_bytes, PluginInstallReport};

/// Provisional in-process representation, not a published catalog contract.
#[derive(Debug, Clone, Deserialize, serde::Serialize)]
pub struct CatalogEntry {
    pub id: String,
    pub version: String,
    pub url: String,
    pub signature_url: String,
    pub sha256: String,
}

async fn fetch(client: &reqwest::Client, url: &str, stage: &str, limit: usize) -> Result<Vec<u8>, String> {
    let mut response = client.get(url).send().await
        .map_err(|e| format!("{stage}: {e}"))?
        .error_for_status().map_err(|e| format!("{stage}: {e}"))?;
    let mut bytes = Vec::new();
    while let Some(chunk) = response.chunk().await.map_err(|e| format!("{stage}: {e}"))? {
        if chunk.len() > limit.saturating_sub(bytes.len()) {
            return Err(format!("{stage}: response exceeds {limit} bytes"));
        }
        bytes.extend_from_slice(&chunk);
    }
    Ok(bytes)
}

/// Explicit URL allows local fixtures until an official source is defined.
pub async fn list(db: &aidog_db::Db, url: &str) -> Result<Vec<CatalogEntry>, String> {
    // Catalog and package requests are non-platform outbound traffic.
    let client = crate::gateway::http_client::build_http_client_system(&Arc::new(db.clone()), 30, 10).await;
    let bytes = fetch(&client, url, "catalog", 2 * 1024 * 1024).await?;
    serde_json::from_slice(&bytes).map_err(|e| format!("catalog: {e}"))
}

async fn verified_manifest(
    db: &aidog_db::Db,
    entry: &CatalogEntry,
    pubkey: &PublicKey,
) -> Result<(Vec<u8>, String), String> {
    let client = crate::gateway::http_client::build_http_client_system(&Arc::new(db.clone()), 30, 10).await;
    let bytes = fetch(&client, &entry.url, "download", 16 * 1024 * 1024).await?;
    let hash: String = Sha256::digest(&bytes).iter().map(|byte| format!("{byte:02x}")).collect();
    if !hash.eq_ignore_ascii_case(&entry.sha256) {
        return Err("validation: SHA-256 mismatch".into());
    }
    let signature = fetch(&client, &entry.signature_url, "download signature", 16 * 1024).await?;
    let signature = std::str::from_utf8(&signature).map_err(|e| format!("validation: signature UTF-8: {e}"))?;
    aidog_plugin::verify_signature(&bytes, signature, pubkey).map_err(|e| format!("validation: {e}"))?;
    let text = std::str::from_utf8(&bytes).map_err(|e| format!("validation: manifest UTF-8: {e}"))?;
    let manifest = aidog_plugin::parse_package_manifest(text).map_err(|e| format!("validation: {e}"))?;
    if manifest.id != entry.id || manifest.version.to_string() != entry.version {
        return Err("validation: catalog id or version does not match signed manifest".into());
    }
    Ok((bytes, signature.to_owned()))
}

/// Returns built-in platform codes requiring confirmation, after signature verification.
pub async fn preview(db: &aidog_db::Db, entry: &CatalogEntry, pubkey: &PublicKey) -> Result<Vec<String>, String> {
    let (bytes, _) = verified_manifest(db, entry, pubkey).await?;
    let text = std::str::from_utf8(&bytes).map_err(|e| format!("validation: {e}"))?;
    let manifest = aidog_plugin::parse_package_manifest(text).map_err(|e| format!("validation: {e}"))?;
    let builtins = aidog_db::registry::bundled_platform_files();
    Ok(manifest.entries.iter().filter(|entry| entry.kind == aidog_plugin::EntryKind::Platform && builtins.iter().any(|(code, _)| *code == entry.code)).map(|entry| entry.code.clone()).collect())
}

/// Downloads a manifest and its existing minisign signature, then uses the local installer.
pub async fn install(db: &aidog_db::Db, entry: &CatalogEntry, pubkey: &PublicKey, confirm_override_codes: &[String]) -> Result<PluginInstallReport, String> {
    let (bytes, signature) = verified_manifest(db, entry, pubkey).await?;
    install_package_bytes(db, &bytes, Some(&signature), pubkey, confirm_override_codes).await
        .map_err(|e| format!("installation: {e}"))
}
