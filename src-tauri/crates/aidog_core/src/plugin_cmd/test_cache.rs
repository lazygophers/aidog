//! 插件缓存维护：卸载删文件、启动清孤儿目录、手动清理缓存。

use super::super::test_plugin_cmd::{non_official_package, test_pubkey, write_package};
use super::super::{install_package_with_root, pinned_version, uninstall_with_root, VERSION_SWITCH_LOCK};
use super::*;
use aidog_db::test_support::{three_file_db, HomeGuard};
use std::path::PathBuf;

async fn install_acme(db: &aidog_db::Db, root: &Path, source: &Path, version: &str) {
    let mut pkg = non_official_package("acme", &["acme/a"]);
    pkg["version"] = serde_json::json!(version);
    let dir = write_package(source, &pkg, false);
    install_package_with_root(db, &dir, &test_pubkey(), &[], root).await.unwrap();
}

fn version_dir(root: &Path, version: &str) -> PathBuf {
    root.join("platform").join("acme").join(version)
}

#[tokio::test]
async fn uninstall_removes_every_version_directory() {
    let _home = HomeGuard::new();
    let (db, _dir) = three_file_db().await;
    let tmp = tempfile::tempdir().unwrap();
    let root = tmp.path().join("plugins");
    install_acme(&db, &root, &tmp.path().join("src"), "1.0.0").await;
    install_acme(&db, &root, &tmp.path().join("src"), "2.0.0").await;
    assert!(version_dir(&root, "1.0.0").is_dir() && version_dir(&root, "2.0.0").is_dir());
    uninstall_with_root(&db, &root, "acme".into()).await.unwrap();
    assert!(!root.join("platform").join("acme").exists(), "卸载后该包全部版本文件立即删除");
    assert!(aidog_db::get_plugin_package(&db, "acme".into()).await.unwrap().is_none());
}

#[tokio::test]
async fn uninstall_keeps_version_pinned_by_in_flight_request_until_orphan_cleanup() {
    let _home = HomeGuard::new();
    let (db, _dir) = three_file_db().await;
    let tmp = tempfile::tempdir().unwrap();
    let root = tmp.path().join("plugins");
    install_acme(&db, &root, &tmp.path().join("src"), "1.0.0").await;
    install_acme(&db, &root, &tmp.path().join("src"), "2.0.0").await;
    let pin = {
        let guard = VERSION_SWITCH_LOCK.lock().await;
        pinned_version("acme", "2.0.0", &guard)
    };
    uninstall_with_root(&db, &root, "acme".into()).await.unwrap();
    assert!(!version_dir(&root, "1.0.0").exists());
    assert!(version_dir(&root, "2.0.0").is_dir(), "在途请求持有的版本不删");
    drop(pin);
    let removed = cleanup_orphan_dirs(&db, &root).await.unwrap();
    assert_eq!(removed.dirs, 1);
    assert!(!root.join("platform").join("acme").exists(), "引用释放后由孤儿清理收走");
}

#[tokio::test]
async fn orphan_cleanup_removes_only_dirs_without_package_row() {
    let _home = HomeGuard::new();
    let (db, _dir) = three_file_db().await;
    let tmp = tempfile::tempdir().unwrap();
    let root = tmp.path().join("plugins");
    install_acme(&db, &root, &tmp.path().join("src"), "1.0.0").await;
    for orphan in [root.join("platform/ghost/1.0.0"), root.join("middleware/ghost-mw/0.1.0")] {
        std::fs::create_dir_all(&orphan).unwrap();
        std::fs::write(orphan.join("package.json"), "{}").unwrap();
    }
    // 安装中断留下的临时目录（根下与包目录下）。
    std::fs::create_dir_all(root.join(".staging-abc")).unwrap();
    std::fs::create_dir_all(root.join("platform/acme/.stage-xyz")).unwrap();
    // 符号链接目录：不跟随、不删目标。
    let outside = tmp.path().join("outside");
    std::fs::create_dir_all(&outside).unwrap();
    std::fs::write(outside.join("keep.txt"), "x").unwrap();
    #[cfg(unix)]
    std::os::unix::fs::symlink(&outside, root.join("platform/linked")).unwrap();

    let removed = cleanup_orphan_dirs(&db, &root).await.unwrap();
    assert_eq!(removed.dirs, 4, "ghost、ghost-mw、根下临时目录、包目录下临时目录");
    assert!(removed.bytes >= 4, "两个 package.json 各 2 字节：{}", removed.bytes);
    assert!(!root.join("platform/ghost").exists() && !root.join("middleware/ghost-mw").exists());
    assert!(!root.join(".staging-abc").exists() && !root.join("platform/acme/.stage-xyz").exists());
    assert!(version_dir(&root, "1.0.0").is_dir(), "有记录的包不动");
    assert!(outside.join("keep.txt").is_file(), "符号链接目标不能被删");
    // 幂等。
    assert_eq!(cleanup_orphan_dirs(&db, &root).await.unwrap().dirs, 0);
}

#[tokio::test]
async fn clear_cache_drops_index_cache_and_retired_versions_but_not_current() {
    let _home = HomeGuard::new();
    let (db, _dir) = three_file_db().await;
    let tmp = tempfile::tempdir().unwrap();
    let root = tmp.path().join("plugins");
    install_acme(&db, &root, &tmp.path().join("src"), "1.0.0").await;
    install_acme(&db, &root, &tmp.path().join("src"), "2.0.0").await;
    assert!(root.join("platform/acme/.retired-1.0.0").is_file());
    aidog_db::put_plugin_index_cache(
        &db,
        aidog_db::PluginIndexCacheRow {
            url: "https://x/index.json".into(),
            body: b"[]".to_vec(),
            etag: String::new(),
            last_modified: String::new(),
            fetched_at: 5,
        },
    )
    .await
    .unwrap();
    let report = clear_cache(&db, &root).await.unwrap();
    assert_eq!((report.index_entries, report.retired_versions), (1, 1));
    assert!(report.bytes > 2, "含清单正文与旧版本目录：{}", report.bytes);
    assert!(!version_dir(&root, "1.0.0").exists() && !root.join("platform/acme/.retired-1.0.0").exists());
    assert!(version_dir(&root, "2.0.0").is_dir(), "在用版本不动");
    assert!(aidog_db::get_plugin_index_cache(&db, "https://x/index.json".into()).await.unwrap().is_none());
}

#[tokio::test]
async fn clear_cache_keeps_retired_version_pinned_by_in_flight_request() {
    let _home = HomeGuard::new();
    let (db, _dir) = three_file_db().await;
    let tmp = tempfile::tempdir().unwrap();
    let root = tmp.path().join("plugins");
    install_acme(&db, &root, &tmp.path().join("src"), "1.0.0").await;
    install_acme(&db, &root, &tmp.path().join("src"), "2.0.0").await;
    let pin = {
        let guard = VERSION_SWITCH_LOCK.lock().await;
        pinned_version("acme", "1.0.0", &guard)
    };
    let report = clear_cache(&db, &root).await.unwrap();
    assert_eq!(report.retired_versions, 0);
    assert!(version_dir(&root, "1.0.0").is_dir());
    drop(pin);
}

#[tokio::test]
async fn retire_claude_code_package_removes_package_files_and_preset_rows_idempotently() {
    use super::super::retire_claude_code_package;
    let _home = HomeGuard::new();
    let (db, _dir) = three_file_db().await;
    let tmp = tempfile::tempdir().unwrap();
    let root = tmp.path().join("plugins");
    install_acme(&db, &root, &tmp.path().join("src"), "1.0.0").await;
    let dir = write_package(&tmp.path().join("cc-src"), &non_official_package("claude-code", &["claude-code/cc"]), false);
    install_package_with_root(&db, &dir, &test_pubkey(), &[], &root).await.unwrap();
    let preset_codes = |db: &aidog_db::Db| {
        let db = db.clone();
        async move { aidog_db::list_platform_presets(&db).await.unwrap().into_iter().map(|p| p.code).collect::<Vec<_>>() }
    };
    assert!(preset_codes(&db).await.contains(&"claude-code/cc".to_string()));

    retire_claude_code_package(&db, &root).await;
    assert!(aidog_db::get_plugin_package(&db, "claude-code".into()).await.unwrap().is_none());
    assert!(!root.join("platform").join("claude-code").exists());
    assert!(!preset_codes(&db).await.contains(&"claude-code/cc".to_string()), "镜像预设行随包清掉");
    assert!(aidog_db::get_plugin_package(&db, "acme".into()).await.unwrap().is_some(), "其它包不动");

    retire_claude_code_package(&db, &root).await; // 未装：空转不报错
}
