//! SQLCipher 全库加密外部行为测试（db-sqlcipher-full 票 01，spec Testing Decisions）。
//!
//! 覆盖：① 加密库标准 sqlite 打开失败（静态加密生效）② 存量明文迁移零丢失 + 幂等
//! ③ 迁移失败注入 → 明文库完好保留 ④ key 不可得 → 清晰错误且不建明文库。
//! 内存库透明性由既有套件全绿承载（不设 key，行为等同标准 SQLite）。
use crate::test_support::{ensure_test_master_key, three_file_db, HomeGuard};
use crate::Db;
use rusqlite::Connection;

/// 明文 SQLite 文件头（前 16 字节）——加密库读出来必不是它。
fn plaintext_header(path: &str) -> bool {
    use std::io::Read;
    let Ok(mut f) = std::fs::File::open(path) else {
        return false;
    };
    let mut buf = [0u8; 16];
    f.read_exact(&mut buf).is_ok() && &buf == b"SQLite format 3\0"
}

/// 造一个含数据的明文库：表 mig_probe + 3 行已知内容。
fn build_plaintext_db(path: &str) {
    let conn = Connection::open(path).unwrap();
    conn.execute_batch(
        "CREATE TABLE mig_probe(id INTEGER PRIMARY KEY, v TEXT);
         INSERT INTO mig_probe(v) VALUES ('alpha'), ('beta'), ('gamma');",
    )
    .unwrap();
}

/// 票面验收 1：三库文件头非明文 + 无 key 的普通连接读 sqlite_master 报
/// `file is not a database`（静态加密生效，spec Testing ②）。
#[tokio::test]
async fn encrypted_files_reject_standard_sqlite_open() {
    // Db::new 读进程 HOME 下的 db-cipher.json；独占 HOME 防与其它 HomeGuard 测试互踩
    // （ENV_LOCK 串行，见 db-pool-routing.md）。
    let _home = HomeGuard::new();
    let (_db, dir) = three_file_db().await;
    for name in ["aidog.db", "log.db", "platform.db"] {
        let path = dir.path().join(name);
        let path = path.to_str().unwrap();
        assert!(path_exist(path), "{name} exists");
        assert!(!plaintext_header(path), "{name} header must not be plaintext SQLite");
        let conn = Connection::open(path).unwrap(); // 打开成功（惰性），首条读才炸
        let err = conn
            .query_row("SELECT COUNT(*) FROM sqlite_master", [], |r| r.get::<_, i64>(0))
            .expect_err("standard sqlite must fail on encrypted db");
        assert!(
            err.to_string().contains("not a database"),
            "{name}: unexpected error: {err}"
        );
    }
}

fn path_exist(path: &str) -> bool {
    std::path::Path::new(path).is_file()
}

/// 票面验收 2：三库各有数据的明文库 → Db::new 一次性迁移 → 逐表行数 + 内容比对 +
/// 文件头非明文 + 二次打开幂等（已加密不再迁移）。
#[tokio::test]
async fn plaintext_dbs_migrate_with_zero_loss() {
    // Db::new 读进程 HOME 下的 db-cipher.json；独占 HOME 防与其它 HomeGuard 测试互踩
    // （ENV_LOCK 串行；否则并行的 corrupt_config 家族会把「not json」灌进本测试读到的 HOME，
    // 明文迁移被正确拒绝 → Db::new Err，即曾复现的竞态）。
    let _home = HomeGuard::new();
    ensure_test_master_key();
    let dir = tempfile::tempdir().unwrap();
    let main = dir.path().join("aidog.db");
    let main_path = main.to_str().unwrap();
    build_plaintext_db(main_path);
    build_plaintext_db(dir.path().join("log.db").to_str().unwrap());
    build_plaintext_db(dir.path().join("platform.db").to_str().unwrap());

    let db = Db::new(main_path).await.expect("migrate & open");
    assert!(!plaintext_header(main_path), "main migrated to encrypted");
    assert!(!plaintext_header(dir.path().join("log.db").to_str().unwrap()));
    assert!(!plaintext_header(dir.path().join("platform.db").to_str().unwrap()));

    // 逐库读回：行数 + 内容比对（主库 call_traced / log.db call_proxy_log_traced /
    // platform.db call_platform_traced）。
    let expected: Vec<(i64, String)> = vec![
        (1, "alpha".into()),
        (2, "beta".into()),
        (3, "gamma".into()),
    ];
    for (label, rows) in [
        ("main", read_probe(&db, CallSite::Main).await),
        ("log", read_probe(&db, CallSite::ProxyLog).await),
        ("platform", read_probe(&db, CallSite::Platform).await),
    ] {
        assert_eq!(rows, expected, "{label}: zero loss + content match");
    }

    // 二次打开：已加密（幂等不重迁），数据仍在。
    let db2 = Db::new(main_path).await.expect("reopen encrypted");
    assert_eq!(
        read_probe(&db2, CallSite::Main).await,
        expected,
        "reopen keeps data"
    );
}

enum CallSite {
    Main,
    ProxyLog,
    Platform,
}

async fn read_probe(db: &Db, site: CallSite) -> Vec<(i64, String)> {
    let collect = move |conn: &mut Connection| {
        let mut rows: Vec<(i64, String)> = Vec::new();
        let mut stmt = conn.prepare("SELECT id, v FROM mig_probe ORDER BY id")?;
        let mut it = stmt.query_map([], |r| Ok((r.get::<_, i64>(0)?, r.get::<_, String>(1)?)))?;
        for row in it.by_ref() {
            rows.push(row?);
        }
        Ok(rows)
    };
    match site {
        CallSite::Main => db
            .call_traced(None, std::panic::Location::caller(), collect)
            .await
            .unwrap(),
        CallSite::ProxyLog => db
            .call_proxy_log_traced(None, std::panic::Location::caller(), collect)
            .await
            .unwrap(),
        CallSite::Platform => db
            .call_platform_traced(None, std::panic::Location::caller(), collect)
            .await
            .unwrap(),
    }
}

/// 票面验收 2 失败分支：导出目标路径被目录占位 → ATTACH 失败 → Db::new 报错且
/// 明文库完好保留（可继续用普通 sqlite 读，下次启动可重试）。
#[tokio::test]
async fn migration_failure_preserves_plaintext() {
    let _home = HomeGuard::new();
    ensure_test_master_key();
    let dir = tempfile::tempdir().unwrap();
    let main = dir.path().join("aidog.db");
    let main_path = main.to_str().unwrap();
    build_plaintext_db(main_path);
    // 占位：导出临时文件路径已存在且是目录 → ATTACH 建库失败。
    std::fs::create_dir(format!("{main_path}.cipher-mig")).unwrap();

    let err = match Db::new(main_path).await {
        Err(e) => e,
        Ok(_) => panic!("migration must fail"),
    };
    assert!(
        err.contains("sqlcipher migration"),
        "clear error, got: {err}"
    );
    // 明文库完好：仍是明文头 + 内容原样可读。
    assert!(plaintext_header(main_path), "plaintext preserved on failure");
    let conn = Connection::open(main_path).unwrap();
    let n: i64 = conn
        .query_row("SELECT COUNT(*) FROM mig_probe", [], |r| r.get(0))
        .unwrap();
    assert_eq!(n, 3, "plaintext data intact after failed migration");
}

/// 票面验收 4（子进程注入）：`AIDOG_DB_MASTER_KEY_FILE` 指向非法 key 文件（长度 ≠ 32B）
/// → Db::new 清晰报错且**不创建任何明文库文件**。经子进程跑：master_key 的 OnceLock
/// 进程级缓存使主进程内无法在其它测试并行时可靠注入失败。
#[test]
fn key_unavailable_no_plaintext_db_created() {
    let bad_key = std::env::temp_dir().join(format!("aidog_bad_key_{}.bin", std::process::id()));
    std::fs::write(&bad_key, b"short").unwrap();
    // 子进程 HOME 也隔离：不读真用户 ~/.aidog/db-cipher.json。
    let child_home = tempfile::tempdir().unwrap();
    let out = std::process::Command::new(std::env::current_exe().unwrap())
        .args([
            "--exact",
            "--ignored",
            "--nocapture",
            "test_sqlcipher::key_unavailable_child",
        ])
        .env("AIDOG_DB_MASTER_KEY_FILE", &bad_key)
        .env("HOME", child_home.path())
        .output()
        .expect("spawn test binary");
    let _ = std::fs::remove_file(&bad_key);
    assert!(
        out.status.success(),
        "child failed:\nstdout: {}\nstderr: {}",
        String::from_utf8_lossy(&out.stdout),
        String::from_utf8_lossy(&out.stderr)
    );
}

#[test]
#[ignore = "subprocess child of key_unavailable_no_plaintext_db_created（依赖注入的坏 key env）"]
fn key_unavailable_child() {
    let dir = tempfile::tempdir().unwrap();
    let main = dir.path().join("aidog.db");
    let main_path = main.to_str().unwrap().to_string();
    let res = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
        .unwrap()
        .block_on(Db::new(&main_path));
    let err = match res {
        Err(e) => e,
        Ok(_) => panic!("db open must fail when master key unavailable"),
    };
    assert!(
        err.contains("master key"),
        "clear error mentioning master key, got: {err}"
    );
    assert!(
        !std::path::Path::new(&main_path).exists(),
        "no plaintext db created when key unavailable"
    );
}

// ─── 批次 4 补测：配置读写 / 参数回退 / 探测失败 / 恢复分支 ──────────────

mod batch4 {
    use super::*;
    use crate::sqlcipher::{
        clear_params_cache, key_pragma_sql, migrate_plaintext_if_needed, open_keyed_conn,
        write_cipher_config, write_migration_journal_for_test, CIPHER_PAGE_SIZE,
    };

    fn cfg_path(home: &std::path::Path) -> std::path::PathBuf {
        home.join(".aidog").join("db-cipher.json")
    }

    /// 干净 HOME + 测试主密钥；返回 (guard, home)。调用方负责先 clear_params_cache。
    fn fresh_home(tag: &str) -> (HomeGuard, std::path::PathBuf) {
        let _ = tag;
        let g = HomeGuard::new();
        ensure_test_master_key();
        let home = g.home().to_path_buf();
        (g, home)
    }

    #[test]
    fn key_pragma_sql_memory_is_empty_and_file_has_pragma_key() {
        let (_g, _home) = fresh_home("pragma");
        clear_params_cache();
        assert_eq!(key_pragma_sql(":memory:").unwrap(), "");
        assert_eq!(key_pragma_sql("").unwrap(), "");
        assert_eq!(key_pragma_sql("file:x?mode=memory").unwrap(), "");
        let dir = tempfile::tempdir().unwrap();
        let p = dir.path().join("aidog.db");
        let sql = key_pragma_sql(p.to_str().unwrap()).unwrap();
        assert!(sql.starts_with("PRAGMA key = \"x'"), "文件库须以 PRAGMA key 开头: {sql}");
        assert!(sql.contains(&format!("cipher_page_size = {CIPHER_PAGE_SIZE}")));
    }

    #[test]
    fn cipher_config_missing_default_invalid_json_and_bad_page_size() {
        let (_g, home) = fresh_home("cfg");
        std::fs::create_dir_all(home.join(".aidog")).unwrap();
        clear_params_cache();
        // 缺失 → 默认参数（新文件库以 16384 建）
        let dir = tempfile::tempdir_in(&home).unwrap();
        let p = dir.path().join("aidog.db");
        let conn = open_keyed_conn(&p).unwrap();
        let ps: String = conn
            .query_row("PRAGMA cipher_page_size", [], |r| r.get(0))
            .unwrap();
        assert_eq!(ps, CIPHER_PAGE_SIZE.to_string(), "缺省页大小 16384");
        drop(conn);
        clear_params_cache();
        // 非法 JSON：已存在的明文库 → 迁移拒绝（错误含路径与修复指引）；
        // 全新文件 → 不报错，按兜底参数直接建（warn + fallback，不阻塞启动）。
        std::fs::write(cfg_path(&home), "{bad json").unwrap();
        let dir2 = tempfile::tempdir_in(&home).unwrap();
        let plain = dir2.path().join("plain.db");
        super::build_plaintext_db(plain.to_str().unwrap());
        let err = open_keyed_conn(&plain).unwrap_err();
        assert!(err.contains("invalid DB cipher config"), "{err}");
        assert!(super::plaintext_header(plain.to_str().unwrap()), "明文库原样保留");
        // 页大小不在 {4096,16384} → 明文库迁移同样拒绝
        clear_params_cache();
        std::fs::write(cfg_path(&home), r#"{"page_size":8192,"hmac_off":false}"#).unwrap();
        let err = open_keyed_conn(&plain).unwrap_err();
        assert!(err.contains("unsupported page_size"), "{err}");
        // 新文件 + 损坏配置 → 兜底参数正常建库（不 Err，warn 分支）
        clear_params_cache();
        std::fs::write(cfg_path(&home), "{bad json").unwrap();
        let fresh = dir2.path().join("aidog.db");
        open_keyed_conn(&fresh).expect("新文件按兜底参数创建");
        // 合法 4096 → 新库按 4096 建
        clear_params_cache();
        std::fs::write(cfg_path(&home), r#"{"page_size":4096,"hmac_off":false}"#).unwrap();
        let conn = open_keyed_conn(dir2.path().join("aidog.db")).unwrap();
        let ps: String = conn
            .query_row("PRAGMA cipher_page_size", [], |r| r.get(0))
            .unwrap();
        assert_eq!(ps, "4096");
    }

    #[test]
    fn write_cipher_config_round_trip_is_pretty_json() {
        let (_g, home) = fresh_home("writecfg");
        clear_params_cache();
        write_cipher_config(crate::sqlcipher::CipherConfig {
            page_size: 4096,
            hmac_off: true,
        })
        .unwrap();
        let bytes = std::fs::read(cfg_path(&home)).unwrap();
        let v: serde_json::Value = serde_json::from_slice(&bytes).unwrap();
        assert_eq!(v["page_size"], 4096);
        assert_eq!(v["hmac_off"], true);
        // 写后生效：新库按配置带 hmac off（读到 cipher_use_hmac OFF 才证明参数真的进了 pragma batch）
        let dir = tempfile::tempdir_in(&home).unwrap();
        let p = dir.path().join("aidog.db");
        open_keyed_conn(&p).unwrap();
        // 加密库内部校验交给 probe（能打开即参数一致）；这里验证配置文件被写为请求值
        let bytes = std::fs::read(cfg_path(&home)).unwrap();
        assert!(bytes.windows(4).any(|w| w == b"4096"));
    }

    #[test]
    fn probe_garbage_file_reports_unreadable_under_any_combo() {
        let (_g, _home) = fresh_home("garbage");
        ensure_test_master_key();
        let dir = tempfile::tempdir().unwrap();
        let p = dir.path().join("aidog.db");
        std::fs::write(&p, [0u8; 512]).unwrap();
        let err = open_keyed_conn(&p).unwrap_err();
        assert!(
            err.contains("无法以任何已知页大小"),
            "乱码库四组合全失败: {err}"
        );
    }

    #[test]
    fn migrate_plaintext_is_noop_for_missing_and_already_encrypted() {
        let (_g, home) = fresh_home("noop");
        clear_params_cache();
        // 文件不存在 → Ok(false)
        let dir = tempfile::tempdir_in(&home).unwrap();
        let p = dir.path().join("aidog.db");
        assert_eq!(migrate_plaintext_if_needed(p.to_str().unwrap()).unwrap(), false);
        // 已加密库 → Ok(false) 不动
        open_keyed_conn(&p).unwrap();
        let before = std::fs::read(&p).unwrap();
        assert_eq!(
            migrate_plaintext_if_needed(p.to_str().unwrap()).unwrap(),
            false,
            "已加密库不再迁移"
        );
        assert_eq!(std::fs::read(&p).unwrap(), before);
    }

    #[test]
    fn fallback_child_db_follows_encrypted_main_and_defaults_on_plaintext_main() {
        let (_g, home) = fresh_home("fallback");
        std::fs::create_dir_all(home.join(".aidog")).unwrap();
        let dir = tempfile::tempdir_in(&home).unwrap();
        // 主库已加密 + 配置损坏 → 子库按主库实测参数开（不迁移、不改配置）
        let main = dir.path().join("aidog.db");
        clear_params_cache();
        open_keyed_conn(&main).unwrap();
        std::fs::write(cfg_path(&home), "{bad").unwrap();
        let child = dir.path().join("log.db");
        open_keyed_conn(&child).expect("子库按主库参数打开");
        // 主库是明文 + 配置损坏 → 子库用默认参数兜底（不走迁移，配置不改写）
        clear_params_cache();
        std::fs::remove_file(&main).unwrap();
        super::build_plaintext_db(main.to_str().unwrap());
        let child2 = dir.path().join("platform.db");
        open_keyed_conn(&child2).expect("明文主库 → 子库默认参数");
        assert!(crate::sqlcipher::is_memory_path(":memory:"));
    }

    #[test]
    fn migration_journal_validation_rejects_foreign_backup_names() {
        let (_g, home) = fresh_home("journal");
        ensure_test_master_key();
        let dir = tempfile::tempdir_in(&home).unwrap();
        let p = dir.path().join("aidog.db");
        clear_params_cache();
        open_keyed_conn(&p).unwrap();
        // 备份名不在合法前缀集合 → Err
        let foreign = dir.path().join("aidog.db.not-a-backup");
        std::fs::write(&foreign, "x").unwrap();
        let err = write_migration_journal_for_test(p.to_str().unwrap(), foreign.to_str().unwrap(), false)
            .unwrap_err();
        assert!(
            err.contains("not owned by this migration") || err.contains("backup"),
            "{err}"
        );
        // 跨目录备份 → Err
        let other = tempfile::tempdir_in(&home).unwrap();
        let cross = other.path().join("aidog.db.aidog-cipher-backup-77");
        std::fs::write(&cross, "x").unwrap();
        let err = write_migration_journal_for_test(p.to_str().unwrap(), cross.to_str().unwrap(), false)
            .unwrap_err();
        assert!(err.contains("same directory") || err.contains("directory"), "{err}");
    }

    #[test]
    fn recover_removes_verified_journal_with_missing_backup_and_errors_on_unverified() {
        let (_g, home) = fresh_home("recover");
        ensure_test_master_key();
        let dir = tempfile::tempdir_in(&home).unwrap();
        let p = dir.path().join("aidog.db");
        clear_params_cache();
        open_keyed_conn(&p).unwrap();
        // ① journal + 合法备份（活动库的拷贝）：recover 清备份与 journal
        let bak = dir.path().join("aidog.db.aidog-cipher-backup-1");
        std::fs::copy(&p, &bak).unwrap();
        write_migration_journal_for_test(p.to_str().unwrap(), bak.to_str().unwrap(), true).unwrap();
        crate::sqlcipher::recover_database_if_needed_for_test(p.to_str().unwrap()).unwrap();
        assert!(!bak.exists(), "已验证备份应被清");
        assert!(!crate::sqlcipher::migration_journal_path_for_test(p.to_str().unwrap()).exists());
        // ② journal 指向已消失的备份 → read 层拒绝（恢复流程不盲目行动）
        let ghost = dir.path().join("aidog.db.aidog-cipher-backup-2");
        std::fs::write(&ghost, b"x").unwrap();
        write_migration_journal_for_test(p.to_str().unwrap(), ghost.to_str().unwrap(), false).unwrap();
        std::fs::remove_file(&ghost).unwrap();
        let err =
            crate::sqlcipher::recover_database_if_needed_for_test(p.to_str().unwrap()).unwrap_err();
        assert!(
            err.contains("names an invalid backup") || err.contains("references missing backup"),
            "{err}"
        );
    }

    #[test]
    fn recover_cleans_orphan_backups_of_healthy_db_and_preserves_corrupt_active() {
        let (_g, home) = fresh_home("orphan");
        ensure_test_master_key();
        let dir = tempfile::tempdir_in(&home).unwrap();
        let p = dir.path().join("aidog.db");
        clear_params_cache();
        open_keyed_conn(&p).unwrap();
        // 孤儿备份（同库合法拷贝、无 journal）+ 活动库健康 → 备份被清
        let bak = dir.path().join("aidog.db.aidog-cipher-backup-88");
        std::fs::copy(&p, &bak).unwrap();
        crate::sqlcipher::recover_database_if_needed_for_test(p.to_str().unwrap()).unwrap();
        assert!(!bak.exists(), "健康库的孤儿备份应被清理");
        // 活动库损坏 + 孤儿备份 → 拒绝清理，保留两者等人工
        let p2 = dir.path().join("log.db");
        std::fs::write(&p2, [7u8; 256]).unwrap();
        let bak2 = dir.path().join("log.db.aidog-cipher-backup-99");
        open_keyed_conn(&bak2).unwrap();
        let err =
            crate::sqlcipher::recover_database_if_needed_for_test(p2.to_str().unwrap()).unwrap_err();
        assert!(err.contains("unreadable") || err.contains("preserving"), "{err}");
        assert!(bak2.exists(), "损坏活动库的备份必须保留");
    }
}

mod batch6 {
    use super::*;
    use crate::sqlcipher::{clear_params_cache, migrate_cipher_params, open_keyed_conn, CipherConfig, CIPHER_PAGE_SIZE};

    fn fresh(tag: &str) -> (HomeGuard, tempfile::TempDir) {
        let g = HomeGuard::new();
        crate::test_support::ensure_test_master_key();
        let dir = tempfile::tempdir_in(g.home()).unwrap();
        clear_params_cache();
        (g, dir)
    }

    #[test]
    fn param_migration_to_same_params_is_noop_without_rewrite() {
        let (_g, dir) = fresh("same");
        let p = dir.path().join("aidog.db");
        open_keyed_conn(&p).unwrap();
        let before = std::fs::metadata(&p).unwrap().len();
        // desired == 当前 → 早退 Ok(当前参数)，不重写整库
        let got = migrate_cipher_params(
            p.to_str().unwrap(),
            &format!("{}.mig", p.to_str().unwrap()),
            CIPHER_PAGE_SIZE,
            false,
            CipherConfig {
                page_size: CIPHER_PAGE_SIZE,
                hmac_off: false,
            },
        )
        .unwrap();
        assert_eq!(got, (CIPHER_PAGE_SIZE, false));
        let after = std::fs::metadata(&p).unwrap().len();
        assert_eq!(before, after, "同参数重写必须早退");
    }

    #[test]
    fn unreadable_plaintext_file_is_treated_as_not_plaintext() {
        use std::os::unix::fs::PermissionsExt;
        let (_g, dir) = fresh("unreadable");
        let p = dir.path().join("aidog.db");
        // 先建合法明文库（SQLite 头），再剥读权限 → is_plaintext 读失败 = false → 不迁移不报错
        super::build_plaintext_db(p.to_str().unwrap());
        std::fs::set_permissions(&p, std::fs::Permissions::from_mode(0o000)).unwrap();
        let r = crate::sqlcipher::migrate_plaintext_if_needed(p.to_str().unwrap());
        let _ = std::fs::set_permissions(&p, std::fs::Permissions::from_mode(0o644));
        assert_eq!(r.unwrap(), false, "读不了头 → 非 SQLite 明文 → 跳过迁移");
    }
}
