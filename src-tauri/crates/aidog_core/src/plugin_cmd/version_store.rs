use std::path::{Path, PathBuf};

fn copy_tree(source: &Path, target: &Path) -> std::io::Result<()> {
    for entry in std::fs::read_dir(source)? {
        let entry = entry?;
        let kind = entry.file_type()?;
        let destination = target.join(entry.file_name());
        if kind.is_dir() {
            std::fs::create_dir(&destination)?;
            copy_tree(&entry.path(), &destination)?;
        } else if kind.is_file() {
            std::fs::copy(entry.path(), destination)?;
        } else {
            return Err(std::io::Error::new(std::io::ErrorKind::InvalidData, "unsupported package entry"));
        }
    }
    Ok(())
}

pub(super) fn stage_package(root: &Path, source: &Path) -> Result<tempfile::TempDir, String> {
    std::fs::create_dir_all(root).map_err(|e| e.to_string())?;
    let stage = tempfile::Builder::new().prefix(".staging-").tempdir_in(root).map_err(|e| e.to_string())?;
    let source_path = std::fs::canonicalize(source).map_err(|e| e.to_string())?;
    let stage_path = std::fs::canonicalize(stage.path()).map_err(|e| e.to_string())?;
    if stage_path.starts_with(&source_path) {
        return Err("package directory contains the staging directory".into());
    }
    copy_tree(&source_path, stage.path()).map_err(|e| e.to_string())?;
    Ok(stage)
}

fn component(value: &str) -> bool {
    let mut parts = Path::new(value).components();
    matches!(parts.next(), Some(std::path::Component::Normal(_))) && parts.next().is_none()
}

pub(super) fn find_version(root: &Path, id: &str, version: &str) -> Result<PathBuf, String> {
    if !component(id) || !component(version) {
        return Err("invalid package id or version".into());
    }
    let mut found = None;
    for kind in ["platform", "middleware"] {
        let path = root.join(kind).join(id).join(version);
        match std::fs::symlink_metadata(&path) {
            Ok(metadata) if metadata.file_type().is_dir() => {
                if found.is_some() { return Err("package version exists in both kinds".into()); }
                found = Some(path);
            }
            Ok(_) => return Err("invalid package version path".into()),
            Err(error) if error.kind() == std::io::ErrorKind::NotFound => {},
            Err(error) => return Err(error.to_string()),
        }
    }
    found.ok_or_else(|| "package version not found".into())
}

pub(super) fn save_version(root: &Path, id: &str, version: &str, source: &Path) -> Result<PathBuf, String> {
    fn same_tree(left: &Path, right: &Path) -> std::io::Result<bool> {
        let mut count = 0;
        for entry in std::fs::read_dir(left)? {
            let entry = entry?;
            count += 1;
            let other = right.join(entry.file_name());
            let other_type = match std::fs::symlink_metadata(&other) {
                Ok(metadata) => metadata.file_type(),
                Err(e) if e.kind() == std::io::ErrorKind::NotFound => return Ok(false),
                Err(e) => return Err(e),
            };
            let kind = entry.file_type()?;
            if kind.is_dir() && other_type.is_dir() {
                if !same_tree(&entry.path(), &other)? { return Ok(false); }
            } else if kind.is_file() && other_type.is_file() {
                if std::fs::read(entry.path())? != std::fs::read(other)? { return Ok(false); }
            } else {
                return Ok(false);
            }
        }
        Ok(count == std::fs::read_dir(right)?.count())
    }
    if !component(id) || !component(version) {
        return Err("invalid package id or version".into());
    }
    let parent = root.join(id);
    std::fs::create_dir_all(&parent).map_err(|e| e.to_string())?;
    let target = parent.join(version);
    let temp = tempfile::Builder::new().prefix(".staging-").tempdir_in(&parent).map_err(|e| e.to_string())?;
    copy_tree(source, temp.path()).map_err(|e| e.to_string())?;
    if !temp.path().join("package.json").is_file() {
        return Err("package manifest missing".into());
    }
    if target.exists() {
        return if same_tree(temp.path(), &target).map_err(|e| e.to_string())? {
            Ok(target)
        } else {
            Err("package version conflicts with existing contents".into())
        };
    }
    std::fs::rename(temp.path(), &target).map_err(|e| e.to_string())?;
    Ok(target)
}

fn retirement_marker(version_path: &Path) -> Result<PathBuf, String> {
    let parent = version_path.parent().ok_or("version path has no parent")?;
    let version = version_path.file_name().ok_or("version path has no name")?.to_string_lossy();
    Ok(parent.join(format!(".retired-{version}")))
}

pub(super) fn clear_retirement(version_path: &Path) -> Result<(), String> {
    match std::fs::remove_file(retirement_marker(version_path)?) {
        Ok(()) => Ok(()),
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => Ok(()),
        Err(error) => Err(error.to_string()),
    }
}

pub(super) fn mark_retired(version_path: &Path, now: i64) -> Result<(), String> {
    use std::io::Write;
    let path = retirement_marker(version_path)?;
    let mut marker = tempfile::NamedTempFile::new_in(path.parent().ok_or("marker has no parent")?)
        .map_err(|e| e.to_string())?;
    write!(marker, "{now}").map_err(|e| e.to_string())?;
    marker.as_file().sync_all().map_err(|e| e.to_string())?;
    marker.persist_noclobber(path).map_err(|e| e.to_string())?;
    Ok(())
}

pub(super) fn may_remove_version(retired_at: i64, now: i64, current: bool, in_flight: bool) -> bool {
    const RETENTION_SECONDS: i64 = 7 * 24 * 60 * 60;
    !current && !in_flight && now.saturating_sub(retired_at) >= RETENTION_SECONDS
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn retirement_marker_records_latest_retirement_time() {
        let temp = tempfile::tempdir().unwrap();
        let path = temp.path().join("1.0.0");
        std::fs::create_dir(&path).unwrap();
        mark_retired(&path, 1_000_000).unwrap();
        assert_eq!(std::fs::read_to_string(temp.path().join(".retired-1.0.0")).unwrap(), "1000000");
        clear_retirement(&path).unwrap();
        mark_retired(&path, 2_000_000).unwrap();
        assert_eq!(std::fs::read_to_string(temp.path().join(".retired-1.0.0")).unwrap(), "2000000");
    }

    #[test]
    fn staging_rejects_a_source_containing_its_destination() {
        let temp = tempfile::tempdir().unwrap();
        let root = temp.path().join("plugins");
        assert!(stage_package(&root, temp.path()).is_err());
    }

    #[test]
    fn retention_uses_retirement_time_and_keeps_active_versions() {
        let retired_at = 1_000_000;
        let seven_days = 7 * 24 * 60 * 60;
        assert!(!may_remove_version(retired_at, retired_at - 1, false, false));
        assert!(!may_remove_version(retired_at, retired_at + seven_days - 1, false, false));
        assert!(may_remove_version(retired_at, retired_at + seven_days, false, false));
        assert!(!may_remove_version(retired_at, retired_at + seven_days, true, false));
        assert!(!may_remove_version(retired_at, retired_at + seven_days, false, true));
    }

    #[test]
    fn saves_immutable_package_for_later_restore() {
        let temp = tempfile::tempdir().unwrap();
        let source = temp.path().join("source");
        std::fs::create_dir(&source).unwrap();
        std::fs::write(source.join("package.json"), "old").unwrap();
        let root = temp.path().join("plugins");
        let saved = save_version(&root, "vendor", "1.0.0", &source).unwrap();
        assert_eq!(save_version(&root, "vendor", "1.0.0", &source).unwrap(), saved);
        std::fs::write(source.join("package.json"), "new").unwrap();
        assert_eq!(std::fs::read_to_string(saved.join("package.json")).unwrap(), "old");
        assert!(save_version(&root, "vendor", "1.0.0", &source).is_err());
        assert_eq!(std::fs::read_to_string(saved.join("package.json")).unwrap(), "old");
    }
}
