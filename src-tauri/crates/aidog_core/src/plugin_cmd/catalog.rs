//! Versioned official catalog and confined package downloads.

use std::sync::Arc;

use minisign_verify::PublicKey;
use serde::Deserialize;
use sha2::{Digest, Sha256};

use super::{install_package_bytes, PluginInstallReport};

/// Catalog v1 entry; URLs are paths relative to the catalog directory.
#[derive(Debug, Clone, Deserialize, serde::Serialize)]
pub struct CatalogEntry {
    pub id: String,
    pub version: String,
    pub url: String,
    pub signature_url: String,
    pub sha256: String,
}

fn catalog_base(url: &str) -> Result<reqwest::Url, String> {
    let url = reqwest::Url::parse(url).map_err(|e| format!("catalog: invalid URL: {e}"))?;
    let allowed = url.scheme() == "https";
    #[cfg(test)]
    let allowed = allowed || (url.scheme() == "http" && url.host_str() == Some("127.0.0.1"));
    if !allowed || !url.username().is_empty() || url.password().is_some() || url.query().is_some() || url.fragment().is_some() {
        return Err("catalog: URL must be HTTPS without credentials, query or fragment".into());
    }
    Ok(url)
}

fn resolve_path(base: &reqwest::Url, path: &str) -> Result<reqwest::Url, String> {
    if path.is_empty() || path.split('/').any(|segment| segment.is_empty() || segment == "." || segment == ".." || !segment.bytes().all(|b| b.is_ascii_alphanumeric() || b"-_.".contains(&b))) {
        return Err("validation: invalid relative catalog path".into());
    }
    let resolved = base.join(path).map_err(|e| format!("validation: {e}"))?;
    let directory = base.path().rsplit_once('/').map_or("/", |(prefix, _)| prefix);
    if resolved.origin() != base.origin() || !resolved.path().starts_with(&format!("{directory}/")) {
        return Err("validation: catalog path outside directory".into());
    }
    Ok(resolved)
}

async fn fetch(client: &reqwest::Client, url: &str, stage: &str, limit: usize) -> Result<Vec<u8>, String> {
    let mut response = client.get(url).send().await
        .map_err(|e| format!("{stage}: {e}"))?;
    if !response.status().is_success() {
        return Err(format!("{stage}: HTTP {}", response.status()));
    }
    let mut bytes = Vec::new();
    while let Some(chunk) = response.chunk().await.map_err(|e| format!("{stage}: {e}"))? {
        if chunk.len() > limit.saturating_sub(bytes.len()) {
            return Err(format!("{stage}: response exceeds {limit} bytes"));
        }
        bytes.extend_from_slice(&chunk);
    }
    Ok(bytes)
}

/// Fetch the configured catalog without following redirects.
pub async fn list(db: &aidog_db::Db, url: &str) -> Result<Vec<CatalogEntry>, String> {
    let url = catalog_base(url)?;
    // Catalog and package requests are non-platform outbound traffic.
    let client = crate::gateway::http_client::build_http_client_system_no_redirect(&Arc::new(db.clone())).await?;
    let bytes = fetch(&client, url.as_str(), "catalog", 2 * 1024 * 1024).await?;
    serde_json::from_slice(&bytes).map_err(|e| format!("catalog: {e}"))
}

async fn verified_manifest(
    db: &aidog_db::Db,
    catalog_url: &str,
    entry: &CatalogEntry,
    pubkey: &PublicKey,
) -> Result<(Vec<u8>, String), String> {
    let base = catalog_base(catalog_url)?;
    let package_url = resolve_path(&base, &entry.url)?;
    let signature_url = resolve_path(&base, &entry.signature_url)?;
    let client = crate::gateway::http_client::build_http_client_system_no_redirect(&Arc::new(db.clone())).await?;
    let bytes = fetch(&client, package_url.as_str(), "download", 16 * 1024 * 1024).await?;
    let hash: String = Sha256::digest(&bytes).iter().map(|byte| format!("{byte:02x}")).collect();
    if !hash.eq_ignore_ascii_case(&entry.sha256) {
        return Err("validation: SHA-256 mismatch".into());
    }
    let signature = fetch(&client, signature_url.as_str(), "download signature", 16 * 1024).await?;
    let signature = std::str::from_utf8(&signature).map_err(|e| format!("validation: signature UTF-8: {e}"))?;
    aidog_plugin::verify_signature(&bytes, signature, pubkey).map_err(|e| format!("validation: {e}"))?;
    let text = std::str::from_utf8(&bytes).map_err(|e| format!("validation: manifest UTF-8: {e}"))?;
    let manifest = aidog_plugin::parse_package_manifest(text).map_err(|e| format!("validation: {e}"))?;
    if manifest.id != entry.id || manifest.version.to_string() != entry.version {
        return Err("validation: catalog id or version does not match signed manifest".into());
    }
    Ok((bytes, signature.to_owned()))
}

async fn stage_modules(db: &aidog_db::Db, catalog_url: &str, entry: &CatalogEntry, bytes: &[u8]) -> Result<tempfile::TempDir, String> {
    let manifest = aidog_plugin::parse_package_manifest(std::str::from_utf8(bytes).map_err(|e| e.to_string())?)
        .map_err(|e| e.to_string())?;
    let stage = tempfile::tempdir().map_err(|e| format!("staging: {e}"))?;
    let base = catalog_base(catalog_url)?;
    let client = crate::gateway::http_client::build_http_client_system_no_redirect(&Arc::new(db.clone())).await?;
    let prefix = entry.url.rsplit_once('/').map_or("", |(prefix, _)| prefix);
    for item in &manifest.entries {
        if let Some(wasm) = &item.wasm {
            let relative = if prefix.is_empty() { wasm.path.clone() } else { format!("{prefix}/{}", wasm.path) };
            let url = resolve_path(&base, &relative)?;
            let module = fetch(&client, url.as_str(), "download WASM", 16 * 1024 * 1024).await?;
            let hash: String = Sha256::digest(&module).iter().map(|byte| format!("{byte:02x}")).collect();
            if hash != wasm.sha256 {
                return Err("validation: WASM SHA-256 mismatch".into());
            }
            std::fs::write(stage.path().join(&wasm.path), module).map_err(|e| format!("staging WASM: {e}"))?;
        }
    }
    Ok(stage)
}

/// Returns built-in platform codes requiring confirmation, after signature verification.
pub async fn preview(db: &aidog_db::Db, catalog_url: &str, entry: &CatalogEntry, pubkey: &PublicKey) -> Result<Vec<String>, String> {
    let (bytes, _) = verified_manifest(db, catalog_url, entry, pubkey).await?;
    let text = std::str::from_utf8(&bytes).map_err(|e| format!("validation: {e}"))?;
    let manifest = aidog_plugin::parse_package_manifest(text).map_err(|e| format!("validation: {e}"))?;
    let builtins = aidog_db::registry::bundled_platform_files();
    Ok(manifest.entries.iter().filter(|entry| entry.kind == aidog_plugin::EntryKind::Platform && builtins.iter().any(|(code, _)| *code == entry.code)).map(|entry| entry.code.clone()).collect())
}

#[cfg(test)]
#[test]
fn catalog_path_validation() {
    let base = catalog_base("https://example.invalid/v1/index.json").unwrap();
    assert_eq!(resolve_path(&base, "packages/demo/package.json").unwrap().path(), "/v1/packages/demo/package.json");
    assert!(catalog_base("http://example.invalid/v1/index.json").is_err());
    assert!(catalog_base("https://example.invalid/v1/index.json?source=x").is_err());
    for path in ["", "../package", "/package", "package?x", "package#x", "packages/%2e%2e/package", "//example.invalid/package"] {
        assert!(resolve_path(&base, path).is_err(), "{path}");
    }
}

async fn verified_history(db: &aidog_db::Db, catalog_url: &str, id: &str, version: &str, pubkey: &PublicKey) -> Result<Vec<u8>, String> {
    semver::Version::parse(version).map_err(|e| format!("invalid installed version: {e}"))?;
    let base = catalog_base(catalog_url)?;
    let prefix = format!("packages/{id}/{version}");
    let package_url = resolve_path(&base, &format!("{prefix}/package.json"))?;
    let signature_url = resolve_path(&base, &format!("{prefix}/package.sig"))?;
    let client = crate::gateway::http_client::build_http_client_system_no_redirect(&Arc::new(db.clone())).await?;
    let bytes = fetch(&client, package_url.as_str(), "historical package", 16 * 1024 * 1024).await?;
    let signature = fetch(&client, signature_url.as_str(), "historical signature", 16 * 1024).await?;
    let signature = std::str::from_utf8(&signature).map_err(|e| format!("validation: signature UTF-8: {e}"))?;
    aidog_plugin::verify_signature(&bytes, signature, pubkey).map_err(|e| format!("validation: {e}"))?;
    let text = std::str::from_utf8(&bytes).map_err(|e| format!("validation: manifest UTF-8: {e}"))?;
    let manifest = aidog_plugin::parse_package_manifest(text).map_err(|e| format!("validation: {e}"))?;
    if manifest.id != id || manifest.version.to_string() != version {
        return Err("validation: historical id or version does not match signed manifest".into());
    }
    Ok(bytes)
}

pub async fn adopt(db: &aidog_db::Db, catalog_url: &str, entry: &CatalogEntry, pubkey: &PublicKey) -> Result<(), String> {
    let identity = aidog_db::plugin_package_install_identity(db, entry.id.clone()).await?
        .ok_or("package is not installed")?;
    if identity.1 != "unknown" {
        return Err("only an unknown-source package can be adopted".into());
    }
    let installed = aidog_db::get_plugin_package(db, entry.id.clone()).await?
        .ok_or("package is not installed")?;
    let bytes = if identity.0 == entry.version {
        verified_manifest(db, catalog_url, entry, pubkey).await?.0
    } else {
        verified_history(db, catalog_url, &entry.id, &identity.0, pubkey).await?
    };
    let saved: serde_json::Value = serde_json::from_str(&installed.manifest_json).map_err(|e| format!("invalid installed manifest: {e}"))?;
    let official: serde_json::Value = serde_json::from_slice(&bytes).map_err(|e| format!("invalid catalog manifest: {e}"))?;
    if saved != official {
        return Err("installed manifest differs from catalog manifest".into());
    }
    let _guard = super::VERSION_SWITCH_LOCK.lock().await;
    aidog_db::adopt_catalog_package(db, entry.id.clone(), identity.0, identity.2, installed.manifest_json).await
}

pub async fn update(db: &aidog_db::Db, catalog_url: &str, entry: &CatalogEntry, pubkey: &PublicKey, confirm_override_codes: &[String]) -> Result<PluginInstallReport, String> {
    let identity = aidog_db::plugin_package_install_identity(db, entry.id.clone()).await?
        .ok_or("package is not installed")?;
    if identity.1 != "official_catalog" || identity.2.is_empty() {
        return Err("package is not installed from the official catalog".into());
    }
    let current = semver::Version::parse(&identity.0).map_err(|e| format!("invalid installed version: {e}"))?;
    let target = semver::Version::parse(&entry.version).map_err(|e| format!("invalid target version: {e}"))?;
    if target <= current {
        return Err("update requires a newer version".into());
    }
    let (bytes, signature) = verified_manifest(db, catalog_url, entry, pubkey).await?;
    let stage = stage_modules(db, catalog_url, entry, &bytes).await?;
    let root = crate::shared::aidog_data_dir()?.join("plugins");
    let _guard = super::VERSION_SWITCH_LOCK.lock().await;
    if aidog_db::plugin_package_install_identity(db, entry.id.clone()).await?.as_ref() != Some(&identity) {
        return Err("package changed during update".into());
    }
    install_package_bytes(db, &root, Some(stage.path()), &bytes, Some(&signature), pubkey, &[], confirm_override_codes, None, None, "official_catalog").await
        .map_err(|e| format!("installation: {e}"))
}

/// Downloads a manifest and its existing minisign signature, then uses the local installer.
pub async fn install(db: &aidog_db::Db, catalog_url: &str, entry: &CatalogEntry, pubkey: &PublicKey, confirm_override_codes: &[String]) -> Result<PluginInstallReport, String> {
    let (bytes, signature) = verified_manifest(db, catalog_url, entry, pubkey).await?;
    let stage = stage_modules(db, catalog_url, entry, &bytes).await?;
    let root = crate::shared::aidog_data_dir()?.join("plugins");
    let _guard = super::VERSION_SWITCH_LOCK.lock().await;
    if aidog_db::plugin_package_install_identity(db, entry.id.clone()).await?.is_some() {
        return Err("package is already installed; use update".into());
    }
    install_package_bytes(db, &root, Some(stage.path()), &bytes, Some(&signature), pubkey, &[], confirm_override_codes, None, None, "official_catalog").await
        .map_err(|e| format!("installation: {e}"))
}
