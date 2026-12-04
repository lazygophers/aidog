use std::{collections::HashSet, env, fs, path::Path};

use serde::Deserialize;
use sha2::{Digest, Sha256};

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Entry {
    id: String,
    version: String,
    url: String,
    signature_url: String,
    sha256: String,
}

fn read_confined(root: &Path, path: &str, limit: u64) -> Result<Vec<u8>, String> {
    let mut current = root.to_path_buf();
    for segment in path.split('/') {
        if segment.is_empty()
            || segment == "."
            || segment == ".."
            || !segment.bytes().all(|b| b.is_ascii_alphanumeric() || b"-_.".contains(&b))
        {
            return Err(format!("invalid relative path: {path}"));
        }
        current.push(segment);
        let metadata = fs::symlink_metadata(&current).map_err(|e| format!("{path}: {e}"))?;
        if metadata.file_type().is_symlink() {
            return Err(format!("symlink rejected: {path}"));
        }
    }
    let metadata = fs::metadata(&current).map_err(|e| format!("{path}: {e}"))?;
    if !metadata.is_file() || metadata.len() > limit {
        return Err(format!("invalid file or size: {path}"));
    }
    fs::read(&current).map_err(|e| format!("{path}: {e}"))
}

fn run() -> Result<(), String> {
    let mut args = env::args_os().skip(1);
    let root = args.next().ok_or("usage: verify_platform_catalog <candidate-directory>")?;
    if args.next().is_some() {
        return Err("usage: verify_platform_catalog <candidate-directory>".into());
    }
    let root = Path::new(&root).canonicalize().map_err(|e| e.to_string())?;
    let index = read_confined(&root, "index.json", 2 * 1024 * 1024)?;
    let entries: Vec<Entry> = serde_json::from_slice(&index).map_err(|e| e.to_string())?;
    if entries.is_empty() {
        return Err("catalog has no entries".into());
    }
    let key = aidog_plugin::official_pubkey().map_err(|e| e.to_string())?;
    let mut ids = HashSet::new();
    let mut paths = HashSet::new();
    for entry in &entries {
        if !ids.insert(&entry.id) {
            return Err(format!("duplicate id: {}", entry.id));
        }
        let prefix = format!("packages/{}/{}", entry.id, entry.version);
        if entry.url != format!("{prefix}/package.json")
            || entry.signature_url != format!("{prefix}/package.sig")
            || !paths.insert(&entry.url)
            || !paths.insert(&entry.signature_url)
        {
            return Err(format!("invalid or duplicate package paths: {}", entry.id));
        }
        let bytes = read_confined(&root, &entry.url, 16 * 1024 * 1024)?;
        let hash: String = Sha256::digest(&bytes).iter().map(|byte| format!("{byte:02x}")).collect();
        if entry.sha256 != hash {
            return Err(format!("SHA-256 mismatch: {}", entry.id));
        }
        let signature = read_confined(&root, &entry.signature_url, 16 * 1024)?;
        let signature = std::str::from_utf8(&signature).map_err(|e| e.to_string())?;
        aidog_plugin::verify_signature(&bytes, signature, &key)
            .map_err(|e| format!("signature rejected for {}: {e}", entry.id))?;
        let text = std::str::from_utf8(&bytes).map_err(|e| e.to_string())?;
        let manifest = aidog_plugin::parse_package_manifest(text).map_err(|e| format!("{e:?}"))?;
        if manifest.id != entry.id || manifest.version.to_string() != entry.version {
            return Err(format!("manifest identity mismatch: {}", entry.id));
        }
    }
    println!("Verified {} official catalog entries", entries.len());
    Ok(())
}

fn main() {
    if let Err(error) = run() {
        eprintln!("catalog rejected: {error}");
        std::process::exit(1);
    }
}
